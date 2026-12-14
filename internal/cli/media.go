package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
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
			return app.mediaStatus(cmd.Context(), "", 15, &accountScope{})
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
	var scope accountScope
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show stored, pending and missing attachment counts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.mediaStatus(cmd.Context(), strings.ToLower(strings.TrimSpace(role)), top, &scope)
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "filter per-chat missing breakdown by role: file, video, thumb, voice, image")
	cmd.Flags().IntVar(&top, "top", 15, "number of chats with the most missing items to show (0 to hide)")
	scope.flag(cmd)
	return cmd
}

func (app *App) mediaStatus(ctx context.Context, role string, top int, scope *accountScope) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	if err := scope.load(ctx, v); err != nil {
		return err
	}

	roles, uniqueBytes, err := v.MediaSummaryOf(ctx, scope.only)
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
	chats, err := v.MissingMediaByChatOf(ctx, scope.only, role, top)
	if err != nil {
		return err
	}
	if len(chats) == 0 {
		return nil
	}
	fmt.Fprintln(app.Out)
	fmt.Fprintln(app.Out, "Top chats with missing attachments:")
	ctw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
	head := "NAME\tKIND\tMISSING\tPENDING\tSTORED\tCHAT"
	if scope.multi() {
		head += "\tACCOUNT"
	}
	fmt.Fprintln(ctw, head)
	for _, c := range chats {
		fmt.Fprintf(ctw, "%s\t%s\t%d\t%d\t%d\t%s", c.Name, c.Kind, c.Missing, c.Pending, c.Stored, c.Chat)
		if scope.multi() {
			fmt.Fprintf(ctw, "\t%s", scope.label(c.SourceID))
		}
		fmt.Fprintln(ctw)
	}
	return ctw.Flush()
}

func (app *App) newMediaMissingCommand() *cobra.Command {
	var (
		f            vault.MissingFilter
		since, until string
		asCSV        bool
		scope        accountScope
	)
	cmd := &cobra.Command{
		Use:   "missing",
		Short: "List missing attachments so you know what to re-download or migrate",
		Long: `missing lists attachments that were not on this Mac when media were last
synced (never downloaded, or cleared from WeChat's cache), newest first. After
opening them in WeChat so it downloads them, run
` + "`chatvault media sync --rescan --export`" + ` to archive them.`,
		Example: `  # list the newest 50 missing files (PDFs, docs, etc.)
  chatvault media missing --role file --top 50

  # what group chats lost in October 2026, chat by chat
  chatvault media missing --kind group --since 2026-10-01 --until 2026-10-31 --sort chat

  # export all missing files for a specific chat as CSV
  chatvault media missing --role file --chat 家人群 --top 0 --csv > missing.csv`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			f.Role = strings.ToLower(strings.TrimSpace(f.Role))
			f.Chat = strings.TrimSpace(f.Chat)
			f.Kind = strings.ToLower(strings.TrimSpace(f.Kind))
			if f.Kind != "" && !slices.Contains(chatKinds, f.Kind) {
				return fmt.Errorf("unknown --kind %q (want %s)", f.Kind, strings.Join(chatKinds, ", "))
			}
			if f.Sort != "time" && f.Sort != "chat" {
				return fmt.Errorf("unknown --sort %q (want time or chat)", f.Sort)
			}
			var err error
			if f.Since, err = parseDay("--since", since, 0); err != nil {
				return err
			}
			if f.Until, err = parseDay("--until", until, 1); err != nil {
				return err
			}
			if f.Since != 0 && f.Until != 0 && f.Since >= f.Until {
				return fmt.Errorf("--since %s is after --until %s", since, until)
			}
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := scope.load(cmd.Context(), v); err != nil {
				return err
			}
			f.SourceID = scope.only
			rows, err := v.MissingAttachments(cmd.Context(), f)
			if err != nil {
				return err
			}
			tot, err := v.CountMissing(cmd.Context(), f)
			if err != nil {
				return err
			}
			what := "missing"
			if f.IncludePending {
				what = "missing or pending"
			}
			summary := fmt.Sprintf("%d %s in %d chats", tot.Items, what, tot.Chats)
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
				if err := cw.Error(); err != nil {
					return err
				}
				// stdout stays pure CSV.
				fmt.Fprintf(app.Err, "%s (%d rows written)\n", summary, len(rows))
				return nil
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
			if err := tw.Flush(); err != nil {
				return err
			}
			fmt.Fprintln(app.Out)
			if len(rows) < tot.Items {
				summary += fmt.Sprintf("; showing %d (--top 0 for all)", len(rows))
			}
			fmt.Fprintln(app.Out, summary)
			fmt.Fprintln(app.Out, "open them in WeChat so it downloads them, then `chatvault media sync --rescan --export`")
			return nil
		},
	}
	cmd.Flags().StringVar(&f.Role, "role", "", "filter by role: file, video, thumb, voice, image")
	cmd.Flags().StringVar(&f.Chat, "chat", "", "filter by chat name, alias, or username substring")
	cmd.Flags().StringVar(&f.Kind, "kind", "", "filter by chat kind: direct, group, official, openim")
	cmd.Flags().StringVar(&since, "since", "", "only messages on or after this day (YYYY-MM-DD, local time)")
	cmd.Flags().StringVar(&until, "until", "", "only messages on or before this day (YYYY-MM-DD, local time)")
	cmd.Flags().StringVar(&f.Sort, "sort", "time", "order: time (newest first) or chat (by chat, newest first within each)")
	cmd.Flags().BoolVar(&f.IncludePending, "pending", false, "also include pending attachments waiting for a decoder")
	cmd.Flags().IntVar(&f.Limit, "top", 50, "maximum rows to print (0 for all)")
	cmd.Flags().BoolVar(&asCSV, "csv", false, "output as CSV (the summary goes to stderr)")
	scope.flag(cmd)
	return cmd
}

// chatKinds are the values of chats.kind a filter can ask for.
var chatKinds = []string{"direct", "group", "official", "openim", "other"}

// parseDay turns a YYYY-MM-DD flag into the Unix time of that day's start,
// plus days, in local time; empty is 0.
func parseDay(flag, s string, days int) (int64, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
	if err != nil {
		return 0, fmt.Errorf("%s %q: want a day as YYYY-MM-DD", flag, s)
	}
	return d.AddDate(0, 0, days).Unix(), nil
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
			if len(rep.Accounts) > 1 {
				printMediaSync(app.Out, rep, time.Since(t)) // what the other accounts did
			}
			if err != nil {
				return err
			}
			if len(rep.Accounts) <= 1 {
				printMediaSync(app.Out, rep, time.Since(t))
			}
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
	cmd.Flags().StringVar(&opt.Account, "account", "", "only this WeChat account: directory, username or path (default: every account with keys)")
	cmd.Flags().BoolVar(&opt.RescanMedia, "rescan", false, "re-check previously audited missing and pending attachments")
	cmd.Flags().BoolVar(&opt.UpgradeThumbs, "upgrade-thumbs", false, "replace images archived only as a thumbnail with the standard or HD original when it is now on disk")
	cmd.Flags().BoolVar(&runExp, "export", false, "update export targets after archiving media")
	return cmd
}

// printMediaReport prints the media stage's counts and, when attachments
// were left pending, why and what to do about it.
func printMediaReport(w io.Writer, rep pipeline.MediaReport, took time.Duration) {
	fmt.Fprintln(w, mediaLine(rep, took.Round(time.Millisecond).String()))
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
