package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
)

func (app *App) newMediaCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "media",
		Short: "Inspect and archive local media attachments (files, videos, voice, images)",
		Long: `media archives local WeChat media into the vault's content-addressed
media/ store and audits which attachments are stored, pending, or missing on
this Mac (never downloaded or cleared from WeChat's cache).

Running "chatvault media" without a subcommand shows the media status summary.`,
		GroupID: groupSync,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.mediaStatus(cmd.Context(), "", 15)
		},
	}
	cmd.AddCommand(
		app.newMediaStatusCommand(),
		app.newMediaMissingCommand(),
		app.newMediaSyncCommand(),
	)
	return cmd
}

func (app *App) newMediaStatusCommand() *cobra.Command {
	var role string
	var top int
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show stored, pending and missing attachment counts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.mediaStatus(cmd.Context(), strings.ToLower(strings.TrimSpace(role)), top)
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "filter per-chat missing breakdown by role: file, video, thumb, voice, image")
	cmd.Flags().IntVar(&top, "top", 15, "number of chats with the most missing items to show (0 to hide)")
	return cmd
}

func (app *App) mediaStatus(ctx context.Context, role string, top int) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()

	roles, uniqueBytes, err := v.MediaSummary(ctx)
	if err != nil {
		return err
	}
	if len(roles) == 0 {
		fmt.Fprintln(app.Out, "No media attachments audited yet. Run `chatvault media sync` or `chatvault sync`.")
		return nil
	}

	tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ROLE\tSTORED\tPENDING\tMISSING\tTOTAL\tSIZE")
	var totStored, totPending, totMissing int
	for _, r := range roles {
		if role != "" && r.Role != role {
			continue
		}
		totStored += r.Stored
		totPending += r.Pending
		totMissing += r.Missing
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n",
			r.Role, r.Stored, r.Pending, r.Missing, r.Stored+r.Pending+r.Missing, humanSize(r.Bytes))
	}
	if role == "" {
		fmt.Fprintf(tw, "total\t%d\t%d\t%d\t%d\t%s (dedup)\n",
			totStored, totPending, totMissing, totStored+totPending+totMissing, humanSize(uniqueBytes))
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	if top <= 0 {
		return nil
	}
	chats, err := v.MissingMediaByChat(ctx, role, top)
	if err != nil {
		return err
	}
	if len(chats) == 0 {
		return nil
	}
	fmt.Fprintln(app.Out)
	fmt.Fprintln(app.Out, "Top chats with missing attachments:")
	ctw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(ctw, "NAME\tKIND\tMISSING\tPENDING\tSTORED\tCHAT")
	for _, c := range chats {
		fmt.Fprintf(ctw, "%s\t%s\t%d\t%d\t%d\t%s\n", c.Name, c.Kind, c.Missing, c.Pending, c.Stored, c.Chat)
	}
	return ctw.Flush()
}

func (app *App) newMediaMissingCommand() *cobra.Command {
	var (
		role    string
		chat    string
		pending bool
		top     int
		asCSV   bool
	)
	cmd := &cobra.Command{
		Use:   "missing",
		Short: "List missing attachments so you know what to re-download or migrate",
		Example: `  # list the newest 50 missing files (PDFs, docs, etc.)
  chatvault media missing --role file --top 50

  # export all missing files for a specific chat as CSV
  chatvault media missing --role file --chat 家人群 --top 0 --csv > missing.csv`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			rows, err := v.MissingAttachments(cmd.Context(), strings.ToLower(strings.TrimSpace(role)), strings.TrimSpace(chat), pending, top)
			if err != nil {
				return err
			}
			if asCSV {
				cw := csv.NewWriter(app.Out)
				_ = cw.Write([]string{"time", "chat_name", "chat", "role", "status", "filename", "text"})
				for _, r := range rows {
					_ = cw.Write([]string{
						time.Unix(r.Time, 0).Format("2006-01-02 15:04"),
						r.ChatName, r.Chat, r.Role, r.Status, r.Filename, strings.ReplaceAll(r.Text, "\n", " "),
					})
				}
				cw.Flush()
				return cw.Error()
			}
			if len(rows) == 0 {
				fmt.Fprintln(app.Out, "No matching missing attachments.")
				return nil
			}
			tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "TIME\tCHAT\tROLE\tSTATUS\tITEM")
			for _, r := range rows {
				item := r.Filename
				if item == "" {
					item = strings.ReplaceAll(r.Text, "\n", " ")
				}
				if len([]rune(item)) > 60 {
					item = string([]rune(item)[:59]) + "…"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					time.Unix(r.Time, 0).Format("2006-01-02 15:04"),
					r.ChatName, r.Role, r.Status, item)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "filter by role: file, video, thumb, voice, image")
	cmd.Flags().StringVar(&chat, "chat", "", "filter by chat name, alias, or username substring")
	cmd.Flags().BoolVar(&pending, "pending", false, "also include pending attachments waiting for a decoder")
	cmd.Flags().IntVar(&top, "top", 50, "maximum rows to print (0 for all)")
	cmd.Flags().BoolVar(&asCSV, "csv", false, "output as CSV")
	return cmd
}

func (app *App) newMediaSyncCommand() *cobra.Command {
	var (
		opt    pipeline.Options
		runExp bool
	)
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Archive local media files, videos, voice and images into the vault",
		Long: `media sync scans vault messages and copies available local WeChat media
into the vault's content-addressed media/ directory (instant APFS clones on
macOS). Use --rescan after downloading older files or images in WeChat, and
--upgrade-thumbs after opening images that were archived only as thumbnails:
an archived image is only ever replaced by a better one (thumb < std < hd),
and the thumbnail stays in media/.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			p := newProgress(app.Err, app.StderrTTY)
			t := time.Now()
			rep, err := pipeline.SyncMedia(cmd.Context(), v, opt, p.event)
			p.clear()
			if err != nil {
				return err
			}
			printMediaReport(app.Out, rep, time.Since(t))
			if runExp {
				es, err := pipeline.Export(cmd.Context(), v, p.event)
				p.clear()
				if err != nil {
					return err
				}
				printExports(app.Out, es)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&opt.Account, "account", "", "WeChat account directory or username")
	cmd.Flags().BoolVar(&opt.RescanMedia, "rescan", false, "re-check previously audited missing and pending attachments")
	cmd.Flags().BoolVar(&opt.UpgradeThumbs, "upgrade-thumbs", false, "replace images archived only as a thumbnail with the standard or HD original when it is now on disk")
	cmd.Flags().BoolVar(&runExp, "export", false, "update export targets after archiving media")
	return cmd
}

// printMediaReport prints the media stage's counts and, when attachments
// were left pending, why and what to do about it.
func printMediaReport(w io.Writer, rep pipeline.MediaReport, took time.Duration) {
	upgraded := ""
	if rep.Upgraded > 0 {
		upgraded = fmt.Sprintf(", %d upgraded", rep.Upgraded)
	}
	fmt.Fprintf(w, "media     %d stored%s, %d pending, %d missing (%d checked, %s)\n",
		rep.Stored, upgraded, rep.Pending, rep.Missing, rep.Checked, took.Round(time.Millisecond))
	if rep.Errors > 0 {
		fmt.Fprintf(w, "          %d could not be read (left pending; the errors are above)\n", rep.Errors)
	}
	if rep.Pending > 0 {
		for _, l := range pendingMediaHint() {
			fmt.Fprintf(w, "          %s\n", l)
		}
	}
}

// lookPath finds a program on PATH; a variable so tests choose the answer.
var lookPath = exec.LookPath

// pendingMediaHint says why images are left pending and how to resolve them.
// Pending images are on disk but could not be decoded yet: HEVC (WXGF)
// images need ffmpeg, and newer encrypted images need the image key.
func pendingMediaHint() []string {
	var out []string
	if _, err := lookPath("ffmpeg"); err != nil {
		out = append(out, "pending images are usually HEVC (WXGF), which needs ffmpeg: `brew install ffmpeg`, then `chatvault media sync`")
	} else {
		out = append(out, "pending images could not be decoded yet (newer encrypted images need the image key); open them once in WeChat, then `chatvault media sync --rescan`")
	}
	return append(out, "see which: `chatvault media missing --pending`")
}
