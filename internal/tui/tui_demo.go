package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/demo"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// The demo is a made-up vault (internal/demo) in a folder of its own,
// browsed in a program of its own: Run quits the real workspace, runs the
// demo, removes its folder and starts the real workspace again. Two
// programs instead of one swapping vaults means nothing of either can
// reach the other: no stale reply from the real vault lands in the demo,
// and the real model's onboarding and "set up" state is never touched.
//
// In a demo nothing reads this machine: Sources shows accounts made up
// from the demo vault (demoPlatforms), never inspectPlatforms or
// startPlatformSetup; Storage measures with withSandbox, so neither
// probeHelperTools nor cleanHelperTool runs; every sync, rescan and export
// is refused in runSync.

// demoState marks a model as browsing the demo.
type demoState struct {
	dir      string // the demo vault's folder
	dataLang string // language the demo vault's messages were generated in ("en" or "zh")
	back     bool   // opened from onboarding: q goes back there
}

// What Run does once a program ends.
const (
	nextNone = iota // quit
	nextDemo        // run the demo, then come back
	nextBack        // the demo ended with q: back to the real workspace
)

// demoVersion stands for the app version on the demo's made-up platforms.
const demoVersion = "demo"

// enterDemo is d on onboarding: end this program so Run can run the demo.
func (m *uiModel) enterDemo() tea.Cmd {
	if m.demo != nil {
		return nil
	}
	m.next = nextDemo
	return tea.Quit
}

// demoRefusal says why what cannot run in the demo.
func (m *uiModel) demoRefusal(what string) string {
	return m.loc.Tf("demo: %s is off here (it would read this computer's apps); run chatvault without demo to use your own", what)
}

// storageCtx is the context Storage measures and cleans with: the screen's
// language and, in a demo, the sandbox that keeps it inside the demo
// folder.
func (m *uiModel) storageCtx() context.Context {
	ctx := withUILang(m.ctx, m.loc.code())
	if m.demo != nil {
		ctx = withSandbox(ctx)
	}
	return ctx
}

// demoPlatforms are the demo's Sources: one made-up WeChat and one QQ
// account, built from the demo vault alone.
func demoPlatforms(ctx context.Context, l loc, v *vault.Vault) []PlatformOverview {
	stats, _ := v.SourceStats(ctx)
	ps := []PlatformOverview{
		{Platform: "wechat", DisplayName: l.T("WeChat")},
		{Platform: "qq", DisplayName: "QQ (NTQQ)"},
	}
	for i := range ps {
		p := &ps[i]
		p.Installed, p.AppVersion, p.CanSetup = true, demoVersion, false
		p.Summary = l.T("Made-up sample account: nothing on this computer is read.")
		p.Checks = []EnvCheck{
			{Label: l.T("Demo"), Status: "ok", Detail: l.T("This account and its messages are generated sample data in a temporary folder.")},
			{Label: l.T("Your apps"), Status: "muted", Detail: l.T("Not checked in the demo. Quit the demo and run chatvault to set up your own accounts.")},
		}
		p.Steps = []string{
			l.T("In your own vault, chatvault finds the app's local data and asks you to set the account up once."),
			l.T("Then s syncs: messages are copied into one plaintext vault you own."),
		}
		for _, s := range stats {
			if view.Or(s.Platform, "wechat") != p.Platform {
				continue
			}
			p.Accounts = append(p.Accounts, AccountStatus{
				Platform: p.Platform, ID: s.Account, Self: s.Self, SourceID: s.ID,
				InVault: true, OnDisk: false, Configured: true,
				Chats: s.Chats, Messages: s.Messages, LastRun: s.LastRun,
				Status: "ok", StateLabel: l.T("demo"),
			})
		}
	}
	return ps
}

// staleDemoAge is how old a leftover demo folder (from a demo that did not
// end cleanly) must be before a new demo removes it.
const staleDemoAge = 24 * time.Hour

// demoTempPrefix names the temporary folders demos are built in.
const demoTempPrefix = "chatvault-demo-"

// DemoOptions are how a demo runs.
type DemoOptions struct {
	Dir    string // "" builds in a temporary folder
	Keep   bool   // keep the temporary folder
	NoTour bool

	lang string
	back bool // opened from onboarding: q goes back to it
}

// DemoLang is the language a demo is built and opened in: cfg.Lang, the
// environment, then the locale. No saved choice is read, since the user's
// own vault is never opened for a demo.
func DemoLang(cfg Config) string {
	lang, _ := resolveUILang(cfg.Lang, cfg.getenv, "", false)
	return lang
}

// RunDemo builds the demo vault (or reopens one at opt.Dir) and browses it
// until the user quits.
func RunDemo(ctx context.Context, cfg Config, opt DemoOptions) error {
	opt.lang = DemoLang(cfg)
	_, _, err := runDemo(ctx, cfg, opt)
	return err
}

// runDemo builds the demo vault (or reopens one at opt.Dir) and browses it.
// It returns the language the demo ended in, whether q asked to go back to
// the real workspace, and what went wrong. A temporary folder is removed
// when the demo ends unless opt.Keep.
func runDemo(ctx context.Context, cfg Config, opt DemoOptions) (lang string, back bool, err error) {
	sweepStaleDemos(os.TempDir(), time.Now())
	dir, temp := opt.Dir, opt.Dir == ""
	if temp {
		if dir, err = os.MkdirTemp("", demoTempPrefix); err != nil {
			return opt.lang, false, err
		}
		if !opt.Keep {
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
	m := newUIModel(ctx, cfg, v)
	m.demo = &demoState{dir: v.Dir, dataLang: demo.Lang(v.Dir), back: opt.back}
	m.setLoc(newLoc(opt.lang))
	m.tourOnStart = !opt.NoTour
	err = runProgram(ctx, cfg, m)
	if !temp || opt.Keep {
		fmt.Fprintf(cfg.Err, "demo vault kept at %s (open it again: chatvault demo --dir %s)\n", v.Dir, v.Dir)
	}
	return m.loc.code(), m.next == nextBack && ctx.Err() == nil, err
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
