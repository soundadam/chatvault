package vault

import (
	"context"
	"testing"
	"time"
)

func TestEntriesWithMedia(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_1234", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2025, 10, 12, 9, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "wxid_alice", []Message{
		{ServerID: 1, LocalType: 49 | (6 << 32), Time: ts, Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>a.pdf</title><type>6</type></appmsg></msg>`)},
		{ServerID: 2, LocalType: 3, Time: ts + 10, Sender: "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="9"/></msg>`)},
		{ServerID: 3, LocalType: 1, Time: ts + 20, Sender: "wxid_alice", Content: []byte("hi")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	from, to := ts-1, ts+3600
	if err := v.Entries(ctx, src.ID, "wxid_alice", from, to, func(e *Entry) error {
		ids = append(ids, e.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := v.StoreMediaBytes([]byte("pdf"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []Attachment{
		{MessageID: ids[0], SourceID: src.ID, Role: "file", Variant: "orig", Status: MediaStored,
			SHA256: sha, Ext: "pdf", Filename: "a.pdf", Size: size, RelPath: rel},
		{MessageID: ids[1], SourceID: src.ID, Role: "image", Variant: "hd", Status: MediaMissing},
	}); err != nil {
		t.Fatal(err)
	}

	count := func(entries func(context.Context, int64, string, int64, int64, func(*Entry) error) error) []int {
		var n []int
		if err := entries(ctx, src.ID, "wxid_alice", from, to, func(e *Entry) error {
			n = append(n, len(e.Attachments))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count(v.Entries); got[0] != 1 || got[1] != 0 || got[2] != 0 {
		t.Fatalf("Entries attachments = %v, want only the stored one", got)
	}
	if got := count(v.EntriesWithMedia); got[0] != 1 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("EntriesWithMedia attachments = %v, want stored and missing", got)
	}
	all, err := v.AttachmentsForRange(ctx, src.ID, "wxid_alice", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if a := all[ids[1]]; len(a) != 1 || a[0].Status != MediaMissing || a[0].Variant != "hd" {
		t.Fatalf("missing attachment = %+v", a)
	}
}
