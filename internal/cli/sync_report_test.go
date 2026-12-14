package cli

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/pipeline"
)

func TestPrintReportPerAccount(t *testing.T) {
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(string) (string, error) { return "/usr/bin/ffmpeg", nil }

	rep := &pipeline.Report{
		Account: "wxid_a_0001, wxid_b_0002", Changed: []string{"x", "y"}, Added: 7, Revised: 1, Parsed: 8,
		Media: pipeline.MediaReport{Stored: 3, Checked: 3},
		Durations: map[string]time.Duration{pipeline.StageDecrypt: time.Second, pipeline.StageMerge: time.Second,
			pipeline.StageParse: time.Second, pipeline.StageMedia: time.Second},
		Accounts: []pipeline.AccountReport{
			{Account: "wxid_a_0001", Changed: []string{"x", "y"}, Failed: []string{"session/session.db"}, Added: 7, Revised: 1,
				Media: pipeline.MediaReport{Stored: 3, Checked: 3}},
			{Account: "wxid_b_0002", Err: errors.New("broken layout")},
		},
	}
	var b strings.Builder
	printReport(&b, rep)
	out := b.String()
	for _, want := range []string{
		"account   wxid_a_0001\ndecrypt   2 changed\n          skipped 1 unused database",
		"merge     7 new, 1 revised\nmedia     3 stored, 0 pending, 0 missing (3 checked)\n",
		"account   wxid_b_0002\n          not synced: broken layout\n",
		"total     2 accounts: 7 new, 1 revised, 2 databases changed",
		"parse     8 (1s)",
		"media     3 stored, 0 pending, 0 missing (3 checked, 1s)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}

	// One account: as before, no per-account sections.
	rep.Accounts = rep.Accounts[:1]
	b.Reset()
	printReport(&b, rep)
	if out := b.String(); strings.Contains(out, "total") || !strings.Contains(out, "decrypt   2 changed (1s)") {
		t.Fatalf("one account:\n%s", out)
	}
}
