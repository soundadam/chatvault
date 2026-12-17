package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// seedMedia gives alice, in October 2026, a stored file, thirty lines of
// text, a missing file, a pending HD image and a stored image, and returns
// the stored file's and image's paths.
func seedMedia(t *testing.T, v *vault.Vault) (file, image string) {
	t.Helper()
	ctx := context.Background()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 2, 10, 0, 0, 0, time.Local).Unix()
	msgs := []vault.Message{{ServerID: 5001, LocalType: 49 | (6 << 32), Time: ts, Sender: "alice",
		Content: []byte(`<msg><appmsg><title>report.pdf</title><type>6</type></appmsg></msg>`)}}
	for i := range 30 {
		msgs = append(msgs, vault.Message{ServerID: 5100 + int64(i), LocalType: 1, Time: ts + 60 + int64(i),
			Sender: "alice", Content: []byte(fmt.Sprintf("line %d", i))})
	}
	msgs = append(msgs,
		vault.Message{ServerID: 5002, LocalType: 49 | (6 << 32), Time: ts + 600, Sender: "alice",
			Content: []byte(`<msg><appmsg><title>missing.docx</title><type>6</type></appmsg></msg>`)},
		vault.Message{ServerID: 5003, LocalType: 3, Time: ts + 660, Sender: "alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`)},
		vault.Message{ServerID: 5004, LocalType: 3, Time: ts + 720, Sender: "alice",
			Content: []byte(`<msg><img md5="def" length="10"/></msg>`)},
	)
	if err := run.Messages(ctx, "alice", msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 4 {
		t.Fatalf("%d media candidates, want 4", len(cands))
	}
	pdfSHA, pdfRel, pdfSize, err := v.StoreMediaBytes([]byte("pdf-data"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	jpgSHA, jpgRel, jpgSize, err := v.StoreMediaBytes([]byte("jpg-data-jpg-data"), "jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{
		{MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Variant: "orig", Status: vault.MediaStored,
			SHA256: pdfSHA, Ext: "pdf", Filename: "report.pdf", Size: pdfSize, RelPath: pdfRel},
		{MessageID: cands[1].MessageID, SourceID: src.ID, Role: "file", Status: vault.MediaMissing, Filename: "missing.docx"},
		{MessageID: cands[2].MessageID, SourceID: src.ID, Role: "image", Variant: "hd", Status: vault.MediaPending},
		{MessageID: cands[3].MessageID, SourceID: src.ID, Role: "image", Variant: "std", Status: vault.MediaStored,
			SHA256: jpgSHA, Ext: "jpg", Size: jpgSize, RelPath: jpgRel},
	}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(v.Dir, filepath.FromSlash(pdfRel)), filepath.Join(v.Dir, filepath.FromSlash(jpgRel))
}

func TestShowAttachmentBadges(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedMedia(t, v)
	v.Close()
	code, out, errOut := runCLI(dir, "", "show", "alice", "--month", "2026-10")
	if code != 0 {
		t.Fatalf("show failed (%d): %s", code, errOut)
	}
	for _, want := range []string{
		"alice: [文件] report.pdf [pdf · 8 B]",
		"alice: [文件] missing.docx [file · missing]",
		"alice: [图片] [HD · pending]",
		"alice: [图片] [std · 17 B]",
		"alice: line 3\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("show has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("show printed escape codes:\n%q", out)
	}
}
