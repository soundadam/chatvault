package cli

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/pipeline"
)

func TestPrintReportSummarisesAuxiliaryDBsAndPendingMedia(t *testing.T) {
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(string) (string, error) { return "", errors.New("not found") }

	rep := &pipeline.Report{
		Account: "wxid_me",
		Failed: []string{
			filepath.FromSlash("message/message_resource.db"),
			filepath.FromSlash("session/session.db"),
		},
		Media:     pipeline.MediaReport{Stored: 3, Pending: 2, Checked: 5},
		Durations: map[string]time.Duration{pipeline.StageDecrypt: time.Second, pipeline.StageMedia: time.Second},
	}
	var b strings.Builder
	printReport(&b, rep)
	out := b.String()
	if strings.Contains(out, "no key for") || strings.Contains(out, "failed") {
		t.Fatalf("auxiliary databases reported as failures:\n%s", out)
	}
	if strings.Count(out, "skipped 2 unused databases") != 1 {
		t.Fatalf("auxiliary databases not summed up on one line:\n%s", out)
	}
	if !strings.Contains(out, "brew install ffmpeg") || !strings.Contains(out, "media missing --pending") {
		t.Fatalf("no pending hint:\n%s", out)
	}

	rep.Failed = append(rep.Failed, filepath.FromSlash("message/message_2.db"))
	rep.Media.Pending = 0
	b.Reset()
	printReport(&b, rep)
	out = b.String()
	if !strings.Contains(out, "1 failed") || !strings.Contains(out, "no key for "+filepath.FromSlash("message/message_2.db")) {
		t.Fatalf("essential failure not reported:\n%s", out)
	}
	if strings.Contains(out, "ffmpeg") {
		t.Fatalf("pending hint without pending media:\n%s", out)
	}

	lookPath = func(string) (string, error) { return "/usr/bin/ffmpeg", nil }
	if h := strings.Join(pendingMediaHint(), "\n"); strings.Contains(h, "brew install ffmpeg") || !strings.Contains(h, "--rescan") {
		t.Fatalf("hint with ffmpeg installed: %s", h)
	}
}
