package vault

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMediaStoreAndAttachments(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	if SchemaVersion() < 3 {
		t.Fatalf("schema version = %d, want >= 3", SchemaVersion())
	}

	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_1234", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []UpstreamContact{{Username: "wxid_alice", Remark: "Alice", Raw: map[string]any{"remark": "Alice"}}}); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2025, 10, 12, 9, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "wxid_alice", []Message{
		{
			ServerID: 101, LocalID: 1, SortSeq: 1, LocalType: 49 | (6 << 32), Time: ts,
			Sender:  "wxid_alice",
			Content: []byte(`<msg><appmsg><title>report.pdf</title><type>6</type><appattach><fileext>pdf</fileext><totallen>12</totallen></appattach></appmsg></msg>`),
		},
		{
			ServerID: 102, LocalID: 2, SortSeq: 2, LocalType: 34, Time: ts + 10,
			Sender:  "wxid_alice",
			Content: []byte(`<msg><voicemsg voicelength="3200"/></msg>`),
		},
		{
			ServerID: 103, LocalID: 3, SortSeq: 3, LocalType: 3, Time: ts + 20,
			Sender:  "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="999"/></msg>`),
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

	// Store a file and verify content-addressed dedup.
	srcFile := filepath.Join(t.TempDir(), "report.pdf")
	if err := os.WriteFile(srcFile, []byte("hello-pdf-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	sha1, rel1, size1, err := v.StoreMediaFile(srcFile, ".PDF!")
	if err != nil {
		t.Fatal(err)
	}
	sha2, rel2, size2, err := v.StoreMediaBytes([]byte("hello-pdf-data"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if sha1 != sha2 || rel1 != rel2 || size1 != size2 || size1 != 14 {
		t.Fatalf("dedup mismatch: (%s,%s,%d) vs (%s,%s,%d)", sha1, rel1, size1, sha2, rel2, size2)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel1))); err != nil {
		t.Fatalf("stored file missing: %v", err)
	}

	// PendingMedia should return all 3 messages initially.
	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 3 {
		t.Fatalf("initial PendingMedia = %d, want 3", len(cands))
	}

	// Upsert 1 stored, 1 missing, 1 pending image.
	t1 := int64(1000)
	n, err := v.UpsertAttachments(ctx, []Attachment{
		{
			MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Variant: "orig",
			Status: MediaStored, SHA256: sha1, Ext: "pdf", Filename: "report.pdf",
			Size: size1, RelPath: rel1, SourcePath: "msg/file/2025-10/report.pdf", UpdatedAt: t1,
		},
		{
			MessageID: cands[1].MessageID, SourceID: src.ID, Role: "voice",
			Status: MediaMissing, UpdatedAt: t1,
		},
		{
			MessageID: cands[2].MessageID, SourceID: src.ID, Role: "image", Variant: "hd",
			Status: MediaPending, SourcePath: "msg/attach/abc/2025-10/Img/xyz_h.dat", UpdatedAt: t1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("first upsert changed = %d, want 3", n)
	}

	// Re-upserting identical data with a newer timestamp must NOT change rows.
	t2 := int64(2000)
	n, err = v.UpsertAttachments(ctx, []Attachment{
		{
			MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Variant: "orig",
			Status: MediaStored, SHA256: sha1, Ext: "pdf", Filename: "report.pdf",
			Size: size1, RelPath: rel1, SourcePath: "msg/file/2025-10/report.pdf", UpdatedAt: t2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("idempotent upsert changed = %d, want 0", n)
	}

	// Attempting to downgrade a stored attachment to missing must be ignored.
	n, err = v.UpsertAttachments(ctx, []Attachment{
		{
			MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file",
			Status: MediaMissing, UpdatedAt: t2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("downgrade upsert changed = %d, want 0", n)
	}

	// Routine PendingMedia skips stored file and already-audited pending image,
	// leaving only the missing voice for retry.
	cands2, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands2) != 1 || cands2[0].Kind != "voice" {
		t.Fatalf("routine PendingMedia = %+v, want only voice", cands2)
	}
	// With includePendingImages=true (when a decoder is attached), image returns too.
	cands3, err := v.PendingMedia(ctx, src.ID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands3) != 2 {
		t.Fatalf("decoder PendingMedia = %d, want 2", len(cands3))
	}

	// Entries should include only stored attachments.
	var got []Entry
	if err := v.Entries(ctx, src.ID, "wxid_alice", ts-60, ts+60, func(e *Entry) error {
		cp := *e
		got = append(got, cp)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("Entries count = %d, want 3", len(got))
	}
	if len(got[0].Attachments) != 1 || got[0].Attachments[0].RelPath != rel1 {
		t.Fatalf("file entry attachments = %+v, want 1 stored", got[0].Attachments)
	}
	if len(got[1].Attachments) != 0 || len(got[2].Attachments) != 0 {
		t.Fatalf("non-stored entries unexpectedly have attachments: %+v %+v", got[1].Attachments, got[2].Attachments)
	}

	// Summary & missing queries.
	roles, uniqBytes, err := v.MediaSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 3 || uniqBytes != size1 {
		t.Fatalf("MediaSummary = %+v, bytes=%d", roles, uniqBytes)
	}
	chats, err := v.MissingMediaByChat(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || chats[0].Name != "Alice" || chats[0].Missing != 1 {
		t.Fatalf("MissingMediaByChat = %+v", chats)
	}
	missing, err := v.MissingAttachments(ctx, MissingFilter{Chat: "alice", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0].Role != "voice" {
		t.Fatalf("MissingAttachments = %+v", missing)
	}

	// Marking the image missing excludes it from routine decoder syncs, but --rescan includes it.
	if _, err := v.UpsertAttachments(ctx, []Attachment{
		{MessageID: cands[2].MessageID, SourceID: src.ID, Role: "image", Status: MediaMissing},
	}); err != nil {
		t.Fatal(err)
	}
	cands4, err := v.PendingMedia(ctx, src.ID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands4) != 1 || cands4[0].Kind != "voice" {
		t.Fatalf("routine decoder PendingMedia after image missing = %+v, want only voice", cands4)
	}
	cands5, err := v.PendingMedia(ctx, src.ID, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands5) != 2 {
		t.Fatalf("rescan PendingMedia = %d, want 2", len(cands5))
	}
}
