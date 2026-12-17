package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/view"
)

// printMultiReport prints a sync of several accounts: each account's
// decrypt, merge and media outcome, then the totals and the shared stages.
func printMultiReport(w io.Writer, r *pipeline.Report) {
	d := func(s string) string { return r.Durations[s].Round(time.Millisecond).String() }
	_, media := r.Durations[pipeline.StageMedia]
	for i := range r.Accounts {
		a := &r.Accounts[i]
		fmt.Fprintf(w, "account   %s\n", a.Account)
		if a.Err != nil && len(a.Changed)+len(a.Failed)+a.Added+a.Revised == 0 && a.Media == (pipeline.MediaReport{}) {
			fmt.Fprintf(w, "          not synced: %v\n", a.Err)
			continue
		}
		printDecrypt(w, a.Changed, a.FailedEssential(), a.FailedAuxiliary(), "")
		fmt.Fprintf(w, "merge     %d new, %d revised\n", a.Added, a.Revised)
		if media {
			fmt.Fprintln(w, mediaLine(a.Media, ""))
		}
		if a.Err != nil {
			fmt.Fprintf(w, "          stopped: %v\n", a.Err)
		}
	}
	fmt.Fprintf(w, "total     %d accounts: %d new, %d revised, %d databases changed (decrypt %s, merge %s)\n",
		len(r.Accounts), r.Added, r.Revised, len(r.Changed), d(pipeline.StageDecrypt), d(pipeline.StageMerge))
	fmt.Fprintf(w, "parse     %d (%s)\n", r.Parsed, d(pipeline.StageParse))
	if media {
		printMediaReport(w, r.Media, r.Durations[pipeline.StageMedia])
	}
	printExports(w, r.Exports)
	printBackups(w, r.Backups)
}

// printDecrypt is the decrypt line and what no key opened; took, if not
// empty, is how long it took.
func printDecrypt(w io.Writer, changed, essential, aux []string, took string) {
	failed := ""
	if len(essential) > 0 {
		failed = fmt.Sprintf(", %d failed", len(essential))
	}
	if took != "" {
		took = " (" + took + ")"
	}
	fmt.Fprintf(w, "decrypt   %d changed%s%s\n", len(changed), failed, took)
	for _, f := range essential {
		fmt.Fprintf(w, "          no key for %s\n", f)
	}
	if len(essential) > 0 {
		fmt.Fprintln(w, "          the rest synced; for these, import a fresh keys.json (`chatvault keys import`)")
	}
	if len(aux) > 0 {
		fmt.Fprintf(w, "          skipped %d unused database%s no key opens (%s); nothing synced is missing\n",
			len(aux), view.Plural(len(aux)), strings.Join(aux, ", "))
	}
}

// mediaLine is the media stage's counts; took, if not empty, is how long
// it took.
func mediaLine(rep pipeline.MediaReport, took string) string {
	upgraded := ""
	if rep.Upgraded > 0 {
		upgraded = fmt.Sprintf(", %d upgraded", rep.Upgraded)
	}
	if took != "" {
		took = ", " + took
	}
	return fmt.Sprintf("media     %d stored%s, %d pending, %d missing (%d checked%s)",
		rep.Stored, upgraded, rep.Pending, rep.Missing, rep.Checked, took)
}

// printMediaSync prints `chatvault media sync`'s outcome: with several
// accounts, each one's counts and then the total.
func printMediaSync(w io.Writer, r *pipeline.Report, took time.Duration) {
	if len(r.Accounts) > 1 {
		for _, a := range r.Accounts {
			fmt.Fprintf(w, "account   %s\n", a.Account)
			fmt.Fprintln(w, mediaLine(a.Media, ""))
			if a.Err != nil {
				fmt.Fprintf(w, "          stopped: %v\n", a.Err)
			}
		}
		fmt.Fprintf(w, "total     %d accounts\n", len(r.Accounts))
	}
	printMediaReport(w, r.Media, took)
}
