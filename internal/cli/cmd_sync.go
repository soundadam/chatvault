package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/view"
)

func (app *App) newSyncCommand() *cobra.Command {
	var opt pipeline.Options
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Copy, decrypt, merge, parse and export what is new",
		Long: `sync brings the vault and its exports up to date with WeChat and QQ.
Databases that have not changed since the last sync are skipped, as are
messages the vault already has; configured exports rewrite only the months
that gained messages, and backup targets get a new copy of the vault only
if it changed.

WeChat and QQ can stay open: sync copies their databases (instantly on APFS)
and works on the copies.`,
		GroupID: groupSync,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := app.open(true)
			if err != nil {
				return err
			}
			defer v.Close()
			opt.ToolVersion = app.Identity.Version
			p := newProgress(app.Err, app.StderrTTY)
			rep, err := pipeline.Sync(cmd.Context(), v, opt, p.event)
			p.clear()
			printReport(app.Out, rep)
			return err
		},
	}
	cmd.Flags().StringVar(&opt.Platform, "platform", "", "sync only this platform: wechat, qq (default: all configured platforms)")
	cmd.Flags().StringVar(&opt.Account, "account", "", "sync only this account: directory, username, path or <platform>:<account> (default: every account with keys)")
	cmd.Flags().BoolVar(&opt.NoMedia, "no-media", false, "skip archiving local media attachments")
	cmd.Flags().BoolVar(&opt.NoExport, "no-export", false, "stop after parsing; leave exports as they are")
	cmd.Flags().BoolVar(&opt.NoBackup, "no-backup", false, "do not run the backup targets")
	addCatalogFlag(cmd, &opt)
	return cmd
}

// progress draws one updating line on a terminal, and nothing elsewhere.
type progress struct {
	w    io.Writer
	tty  bool
	last time.Time
}

func newProgress(w io.Writer, tty bool) *progress { return &progress{w: w, tty: tty} }

func (p *progress) event(e pipeline.Event) {
	if e.Err != nil {
		p.clear()
		fmt.Fprintf(p.w, "%s: %v\n", e.Stage, e.Err)
		return
	}
	if !p.tty || (time.Since(p.last) < 80*time.Millisecond && e.Done != e.Total) {
		return
	}
	p.last = time.Now()
	fmt.Fprintf(p.w, "\r\033[K%-7s %d/%d %s", e.Stage, e.Done, e.Total, e.Item)
}

func (p *progress) clear() {
	if p.tty {
		fmt.Fprint(p.w, "\r\033[K")
	}
}

func printReport(w io.Writer, r *pipeline.Report) {
	if r == nil || len(r.Durations) == 0 {
		return
	}
	d := func(s string) string { return r.Durations[s].Round(time.Millisecond).String() }
	if len(r.Accounts) > 1 {
		printMultiReport(w, r)
		return
	}
	fmt.Fprintf(w, "account   %s\n", r.Account)
	printDecrypt(w, r.Changed, r.FailedEssential(), r.FailedAuxiliary(), d(pipeline.StageDecrypt))
	fmt.Fprintf(w, "merge     %d new, %d revised (%s)\n", r.Added, r.Revised, d(pipeline.StageMerge))
	fmt.Fprintf(w, "parse     %d (%s)\n", r.Parsed, d(pipeline.StageParse))
	if md, ok := r.Durations[pipeline.StageMedia]; ok {
		printMediaReport(w, r.Media, md)
	}
	printExports(w, r.Exports)
	printBackups(w, r.Backups)
}

func printBackups(w io.Writer, rs []backup.Result) {
	for _, b := range rs {
		what := "up to date"
		if !b.Skipped {
			what = fmt.Sprintf("%s, %s", filepath.Base(b.File), view.HumanSize(b.Size))
			if b.Pruned > 0 {
				what += fmt.Sprintf(", %d older removed", b.Pruned)
			}
		}
		switch {
		case b.MediaAdded > 0:
			what += fmt.Sprintf("; media +%d files, %s", b.MediaAdded, view.HumanSize(b.MediaBytes))
		case b.Media:
			what += "; media up to date"
		}
		fmt.Fprintf(w, "backup    %s: %s (%s)\n", b.Target, what, b.Took.Round(time.Millisecond))
	}
}

func printExports(w io.Writer, rs []export.Result) {
	for _, e := range rs {
		what := "up to date"
		if e.Written > 0 || e.Removed > 0 {
			what = fmt.Sprintf("%d files in %d chats, %d removed", e.Written, e.Chats, e.Removed)
			if e.Full {
				what += ", full rebuild"
			}
		}
		if e.Transcoded > 0 {
			what += fmt.Sprintf(", %d voice notes made playable", e.Transcoded)
		}
		if e.AssetsCloned > 0 || e.AssetsRemoved > 0 {
			what += fmt.Sprintf(", _assets: %d added, %d removed", e.AssetsCloned, e.AssetsRemoved)
		}
		fmt.Fprintf(w, "export    %s: %s (%s)\n", e.Target, what, e.Took.Round(time.Millisecond))
		if e.Unavailable > 0 {
			fmt.Fprintf(w, "          %d attachments not linked, their archived file is unreadable (first: %v)\n", e.Unavailable, e.AssetErr)
		}
		if e.VoiceFallback > 0 {
			fmt.Fprintf(w, "          %d voice notes linked as recorded: install ffmpeg (`brew install ffmpeg`) for full format support, then `chatvault export run %s --rebuild`\n",
				e.VoiceFallback, e.Target)
		}
	}
}
