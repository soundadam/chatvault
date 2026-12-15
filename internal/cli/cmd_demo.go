package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/demo"
	"github.com/soundadam/chatvault/internal/vault"
)

// demoTempPrefix names the temporary folders demos are built in.
const demoTempPrefix = "chatvault-demo-"

func (app *App) newDemoCommand() *cobra.Command {
	var opt demoOptions
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Try the interactive screen on a small made-up vault (reads nothing on this computer)",
		Long: `demo opens the interactive screen on a small vault of made-up chats: one
WeChat and one QQ account, six chats, a recalled message the vault kept,
quotes, files (some missing), name history, a chat left out of sync and a
little cache to clean. A guided tour walks the seven screens.

Nothing on this computer is read, and your own vault is not opened. The demo
vault is built in a temporary folder and removed when you quit, unless --keep
or --dir says otherwise. Sync, setup and exports are switched off in it.`,
		Example: `  chatvault demo
  chatvault demo --lang zh --no-tour
  chatvault demo --dir /tmp/cv-demo     # build it there and keep it
  chatvault demo create /tmp/cv-demo    # only build it`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !opt.dirSet() && cmd.Flags().Changed("vault") {
				opt.dir = app.VaultDir
			}
			if !app.StdinTTY || !app.StdoutTTY {
				return errors.New("demo needs a terminal; to only build the demo vault: chatvault demo create <folder>")
			}
			opt.lang, _ = resolveUILang(app.Lang, app.getenv, "", false)
			_, _, err := app.runDemo(cmd.Context(), opt)
			return err
		},
	}
	cmd.Flags().StringVar(&opt.dir, "dir", "", "build the demo vault in this folder (new or empty) and keep it, or reopen one built before")
	cmd.Flags().BoolVar(&opt.keep, "keep", false, "keep the temporary demo folder after quitting and print where it is")
	cmd.Flags().BoolVar(&opt.noTour, "no-tour", false, "do not open the guided tour (T opens it)")
	cmd.AddCommand(&cobra.Command{
		Use:   "create <folder>",
		Short: "Build the demo vault in a new or empty folder and print where it is",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lang, _ := resolveUILang(app.Lang, app.getenv, "", false)
			info, err := demo.Build(cmd.Context(), args[0], lang)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "demo vault: %s (%d messages, %d KB)\nopen it: chatvault demo --dir %s\n", info.Dir, info.Messages, (info.Bytes+1023)/1024, info.Dir)
			return nil
		},
	})
	return cmd
}

// demoOptions are how a demo runs.
type demoOptions struct {
	dir    string // "" builds in a temporary folder
	keep   bool   // keep the temporary folder
	noTour bool
	lang   string
	back   bool // opened from onboarding: q goes back to it
}

func (o demoOptions) dirSet() bool { return o.dir != "" }

// runDemo builds the demo vault (or reopens one at opt.dir) and browses it.
// It returns the language the demo ended in, whether q asked to go back to
// the real workspace, and what went wrong. A temporary folder is removed
// when the demo ends unless opt.keep.
func (app *App) runDemo(ctx context.Context, opt demoOptions) (lang string, back bool, err error) {
	sweepStaleDemos(os.TempDir(), time.Now())
	dir, temp := opt.dir, opt.dir == ""
	if temp {
		if dir, err = os.MkdirTemp("", demoTempPrefix); err != nil {
			return opt.lang, false, err
		}
		if !opt.keep {
			defer removeDemo(dir)
		}
	}
	// A folder built before (demo create, or --dir last time) is reopened;
	// Build refuses any other folder that is not empty.
	if !demo.IsDemo(dir) {
		if _, err := demo.Build(ctx, dir, opt.lang); err != nil {
			return opt.lang, false, fmt.Errorf("demo: %w", err)
		}
	}
	v, err := vault.Open(dir)
	if err != nil {
		return opt.lang, false, err
	}
	defer v.Close()
	m := newUIModel(ctx, app, v)
	m.demo = &demoState{dir: v.Dir, dataLang: demo.Lang(v.Dir), back: opt.back}
	m.setLoc(newLoc(opt.lang))
	m.tourOnStart = !opt.noTour
	err = app.runProgram(ctx, m)
	if !temp || opt.keep {
		fmt.Fprintf(app.Err, "demo vault kept at %s (open it again: chatvault demo --dir %s)\n", v.Dir, v.Dir)
	}
	return m.loc.code(), m.next == nextBack && ctx.Err() == nil, err
}

// runProgram runs one interactive program over m until it quits.
func (app *App) runProgram(ctx context.Context, m *uiModel) error {
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(app.In), tea.WithOutput(app.Out)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// setLoc sets the screen's language.
func (m *uiModel) setLoc(l loc) {
	m.loc = l
	m.relabel()
}

// removeDemo deletes a demo folder, and only a demo folder: one holding
// demo.Marker.
func removeDemo(dir string) error {
	if !demo.IsDemo(dir) {
		// An empty folder MkdirTemp made but Build never filled.
		if ents, err := os.ReadDir(dir); err == nil && len(ents) == 0 {
			return os.Remove(dir)
		}
		return fmt.Errorf("%s is not a demo vault; left alone", dir)
	}
	return os.RemoveAll(dir)
}

// sweepStaleDemos removes demo folders in tmp left by demos that did not
// end cleanly (killed, crashed) more than staleDemoAge ago. Only folders
// named like ours that hold demo.Marker are touched; a recent one may
// belong to a demo still running in another terminal.
func sweepStaleDemos(tmp string, now time.Time) {
	ents, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), demoTempPrefix) {
			continue
		}
		dir := filepath.Join(tmp, e.Name())
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || now.Sub(fi.ModTime()) < staleDemoAge || !demo.IsDemo(dir) {
			continue
		}
		_ = os.RemoveAll(dir)
	}
}
