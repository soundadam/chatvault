package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestMediaStatusAndMissingCLI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_0001", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "Alice", Raw: map[string]any{"remark": "Alice"}},
	}); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{
		{
			ServerID: 1, LocalType: 49 | (6 << 32), Time: ts, Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>stored.pdf</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`),
		},
		{
			ServerID: 2, LocalType: 49 | (6 << 32), Time: ts + 60, Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>missing.docx</title><type>6</type><appattach><fileext>docx</fileext></appattach></appmsg></msg>`),
		},
		{
			ServerID: 3, LocalType: 3, Time: ts + 120, Sender: "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`),
		},
	}); err != nil {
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
	shaHex, relPath, size, err := v.StoreMediaBytes([]byte("pdf-data"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{
		{
			MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Variant: "orig",
			Status: vault.MediaStored, SHA256: shaHex, Ext: "pdf", Filename: "stored.pdf",
			Size: size, RelPath: relPath,
		},
		{
			MessageID: cands[1].MessageID, SourceID: src.ID, Role: "file",
			Status: vault.MediaMissing, Filename: "missing.docx",
		},
		{
			MessageID: cands[2].MessageID, SourceID: src.ID, Role: "image", Variant: "hd",
			Status: vault.MediaPending, SourcePath: "msg/attach/x/2026-10/Img/y_h.dat",
		},
	}); err != nil {
		t.Fatal(err)
	}
	v.Close()

	execCLI := func(args ...string) string {
		t.Helper()
		code, out, errOut := runCLI(dir, "", args...)
		if code != 0 {
			t.Fatalf("cli %v failed (code %d): %s", args, code, errOut)
		}
		return out
	}

	statusOut := execCLI("media", "status")
	if !strings.Contains(statusOut, "file") || !strings.Contains(statusOut, "Alice") || !strings.Contains(statusOut, "total") {
		t.Fatalf("unexpected media status output:\n%s", statusOut)
	}

	missingOut := execCLI("media", "missing", "--role", "file")
	if !strings.Contains(missingOut, "missing.docx") || strings.Contains(missingOut, "stored.pdf") {
		t.Fatalf("unexpected media missing output:\n%s", missingOut)
	}

	csvOut := execCLI("media", "missing", "--role", "file", "--csv")
	if !strings.Contains(csvOut, "time,chat_name,chat,role,status,filename,text") || !strings.Contains(csvOut, "missing.docx") {
		t.Fatalf("unexpected media missing csv output:\n%s", csvOut)
	}

	vaultStatusOut := execCLI("status")
	if !strings.Contains(vaultStatusOut, "media     1 stored") {
		t.Fatalf("vault status missing media summary:\n%s", vaultStatusOut)
	}
}
