package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newExportCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Bring every export target up to date (or manage targets)",
		Long: `An export target is a folder the vault keeps current: one file per chat
and month, at <dir>/<platform>/<account>/<kind>/<folder>/<chat ID>/<YYYY-MM>.<format>
(kind is direct, group, official, openim, system or other), with chats.json
listing the chats. --layout flat drops the platform/account/kind levels.
Re-running rewrites only months with new messages, moves or removes files
when chats are refiled or hidden, and rewrites a platform's chats when its
parser changes. Targets written in the older flat layout move to the tiered
one on their next run.

A new vault has no targets: add one with ` + "`chatvault export add`" + `.`,
		GroupID: groupSync,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runExports(cmd.Context(), "")
		},
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List export targets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			ts, err := export.Targets(cmd.Context(), v)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tFORMAT\tLAYOUT\tPLATFORMS\tMEDIA\tVOICE\tACCOUNTS\tFILTER\tUPDATED\tDIR")
			for _, t := range ts {
				up := "never"
				if t.Updated > 0 {
					up = time.Unix(t.Updated, 0).Format("2006-01-02 15:04")
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Name, t.Config.Format,
					cmp.Or(t.Config.Layout, export.LayoutTiered), cmp.Or(strings.Join(t.Config.Platforms, ","), "all"),
					cmp.Or(t.Config.MediaMode, export.MediaRelative), cmp.Or(t.Config.Voice, "orig"),
					cmp.Or(strings.Join(t.Config.Accounts, ","), "all"), exportFilter(t.Config), up, t.Dir)
			}
			return tw.Flush()
		},
	}
	var cfg export.Config
	var dir string
	var accounts, chatArgs []string
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or change an export target",
		Example: `  chatvault export add groups-md --format md --kind group --dir ~/Documents/群聊
  chatvault export add everything --format jsonl --hidden
  chatvault export add work --format md --account wxid_work_1a2b
  chatvault export add qq-md --format md --platform qq
  chatvault export add legacy --format md --layout flat

  # only the curated set (see chatvault scope), or chats tagged work, from 2025 on
  chatvault export add curated --format md --curated
  chatvault export add work --format md --tag work --since-month 2025-01

  # a fixed list of chats (by name or ID), or one folder and its subfolders
  chatvault export add family --format txt --chat 老妈 --chat wxid_dad
  chatvault export add clients --format md --folder work/clients

  # into an Obsidian vault: attachments copied (APFS clones) under _assets/,
  # files under their own names, voice notes playable
  chatvault export add obsidian --format md --dir ~/Obsidian/WeChat --media-mode clone --voice m4a`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := app.open(true)
			if err != nil {
				return err
			}
			defer v.Close()
			if strings.HasPrefix(dir, "~/") {
				home, _ := os.UserHomeDir()
				dir = home + dir[1:]
			}
			if cfg.Accounts, err = exportAccounts(cmd.Context(), v, accounts); err != nil {
				return err
			}
			if cfg.Chats, err = exportChats(cmd.Context(), v, chatArgs, accounts); err != nil {
				return err
			}
			if err := export.Save(cmd.Context(), v, args[0], dir, cfg); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "export %s saved; `chatvault export` writes it\n", args[0])
			if abs, err := filepath.Abs(cmp.Or(dir, v.Dir)); err == nil && cmp.Or(cfg.MediaMode, export.MediaRelative) == export.MediaRelative {
				if rel, err := filepath.Rel(v.Dir, abs); err != nil || !filepath.IsLocal(rel) {
					fmt.Fprintln(app.Out, "its attachment links point into the vault, outside this folder; for a self-contained folder (Obsidian) add --media-mode clone")
				}
			}
			return nil
		},
	}
	add.Flags().StringVar(&cfg.Format, "format", "md", "file format: "+strings.Join(export.Formats, ", "))
	add.Flags().StringVar(&dir, "dir", "", "where to write (default <vault>/export/<name>)")
	add.Flags().BoolVar(&cfg.Hidden, "hidden", false, "include hidden chats")
	add.Flags().StringSliceVar(&cfg.Kinds, "kind", nil, "only these chat kinds: direct, group, official, openim, system, other")
	add.Flags().StringSliceVar(&cfg.Platforms, "platform", nil, "only these platforms, e.g. wechat, qq (default: every platform)")
	add.Flags().StringVar(&cfg.Layout, "layout", export.LayoutTiered, "folder layout: "+strings.Join(export.Layouts, ", ")+
		" (tiered: <platform>/<account>/<kind>/<folder>/<chat>; flat: <folder>/<chat>)")
	add.Flags().StringArrayVar(&accounts, "account", nil, "only this WeChat account (directory ID, username or source number); repeat for several (default: every account)")
	add.Flags().StringVar(&cfg.MediaMode, "media-mode", export.MediaRelative, "how files link attachments: relative (into the vault's media/), "+
		"clone (copies under <dir>/_assets/, named after the original files; for Obsidian and other folders outside the vault), none (no links)")
	add.Flags().BoolVar(&cfg.CuratedOnly, "curated", false, "only chats in the curated set (in scope; see `chatvault scope`)")
	add.Flags().StringArrayVar(&cfg.Tags, "tag", nil, "only chats with this tag (any of them, ignoring case); repeat for several")
	add.Flags().StringVar(&cfg.Folder, "folder", "", "only chats filed in this folder or a folder under it")
	add.Flags().StringArrayVar(&chatArgs, "chat", nil, "only this chat, by name, username or number as `chatvault chats` lists it; repeat for several")
	add.Flags().StringVar(&cfg.SinceMonth, "since-month", "", "only months from this one on (YYYY-MM)")
	add.Flags().StringVar(&cfg.UntilMonth, "until-month", "", "only months up to this one (YYYY-MM)")
	add.Flags().StringVar(&cfg.Voice, "voice", "orig", "link voice notes as: "+strings.Join(export.VoiceFormats, ", ")+
		" (SILK decoding is built in; mp3/opus/amr use ffmpeg, falling back to the recording)")
	var files bool
	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove an export target",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			return export.Remove(cmd.Context(), v, args[0], files)
		},
	}
	rm.Flags().BoolVar(&files, "files", false, "also delete the files it wrote")
	var rebuild bool
	run := &cobra.Command{
		Use:   "run [name]",
		Short: "Update one target, or all",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			if rebuild {
				if err := app.rebuildExports(cmd.Context(), name); err != nil {
					return err
				}
			}
			return app.runExports(cmd.Context(), name)
		},
	}
	run.Flags().BoolVar(&rebuild, "rebuild", false, "rewrite every file, not only what changed")
	cmd.AddCommand(list, add, rm, run)
	return cmd
}

// exportChats resolves `export add --chat` values, each a chat's name,
// username or number as `chatvault chats` lists it, to chat references; with
// one --account, among that account's chats.
func exportChats(ctx context.Context, v *vault.Vault, names, accounts []string) ([]export.ChatRef, error) {
	if len(names) == 0 {
		return nil, nil
	}
	var scope accountScope
	if len(accounts) == 1 && !strings.Contains(accounts[0], ",") {
		scope.name = strings.TrimSpace(accounts[0])
	}
	if err := scope.load(ctx, v); err != nil {
		return nil, err
	}
	chats, err := v.Chats(ctx)
	if err != nil {
		return nil, err
	}
	chats = scope.chats(chats)
	var out []export.ChatRef
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		c, err := findChat(chats, n, &scope)
		if err != nil {
			return nil, err
		}
		out = append(out, export.ChatRef{SourceID: c.SourceID, Chat: c.Chat})
	}
	return out, nil
}

// exportFilter sums up which chats and months a target takes in beyond
// platform and account: "-" for no further filter.
func exportFilter(c export.Config) string {
	var parts []string
	if c.CuratedOnly {
		parts = append(parts, "curated")
	}
	if len(c.Kinds) > 0 {
		parts = append(parts, "kind:"+strings.Join(c.Kinds, ","))
	}
	if c.Folder != "" {
		parts = append(parts, "folder:"+c.Folder)
	}
	if len(c.Tags) > 0 {
		parts = append(parts, "tag:"+strings.Join(c.Tags, ","))
	}
	if len(c.Chats) > 0 {
		parts = append(parts, fmt.Sprintf("chats:%d", len(c.Chats)))
	}
	if c.SinceMonth != "" || c.UntilMonth != "" {
		parts = append(parts, "months:"+c.SinceMonth+".."+c.UntilMonth)
	}
	if c.Hidden {
		parts = append(parts, "+hidden")
	}
	return cmp.Or(strings.Join(parts, " "), "-")
}

// rebuildExports marks target name (empty: all) to be rewritten whole.
func (app *App) rebuildExports(ctx context.Context, name string) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return err
	}
	for _, t := range ts {
		if name == "" || t.Name == name {
			if err := export.Rebuild(ctx, v, t.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (app *App) runExports(ctx context.Context, name string) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	if _, err := v.Reparse(ctx, nil); err != nil {
		return err
	}
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return errors.New("no export targets; add one with `chatvault export add`")
	}
	p := newProgress(app.Err, app.StderrTTY)
	found := false
	for _, t := range ts {
		if name != "" && t.Name != name {
			continue
		}
		found = true
		r, err := export.Run(ctx, v, t, func(n string, done, total int) {
			p.event(pipeline.Event{Stage: pipeline.StageExport, Item: n, Done: done, Total: total})
		})
		p.clear()
		if err != nil {
			return fmt.Errorf("export %s: %w", t.Name, err)
		}
		printExports(app.Out, []export.Result{r})
	}
	if !found {
		return fmt.Errorf("no export named %q", name)
	}
	return nil
}
