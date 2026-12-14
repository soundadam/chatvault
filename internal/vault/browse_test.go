package vault

import (
	"context"
	"testing"
	"time"
)

func TestMediaItemsRunsAndKinds(t *testing.T) {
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
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "123@chatroom", []Message{
		{ServerID: 3, LocalType: 1, Time: ts + 20, Sender: "wxid_bob", Content: []byte("hi")},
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
	if err != nil || len(cands) != 2 {
		t.Fatalf("candidates %d, %v", len(cands), err)
	}
	alias := "Alice"
	if err := v.SetPref(ctx, src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []Attachment{
		{MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Status: MediaMissing, Filename: "a.pdf"},
		{MessageID: cands[1].MessageID, SourceID: src.ID, Role: "image", Variant: "std", Status: MediaStored,
			SHA256: "ab12", Ext: "jpg", Size: 9, RelPath: "media/ab/ab12.jpg"},
	}); err != nil {
		t.Fatal(err)
	}

	all, err := v.MediaItems(ctx, MediaQuery{})
	if err != nil || len(all) != 2 {
		t.Fatalf("all: %d, %v", len(all), err)
	}
	if all[0].Role != "image" || all[0].ChatName != "Alice" || all[0].Kind != "direct" || all[0].Time != ts+10 {
		t.Fatalf("newest first with chat name: %+v", all[0])
	}
	for _, q := range []MediaQuery{{Status: MediaMissing}, {Role: "file"}, {Status: MediaMissing, Role: "file"}, {Limit: 1}} {
		got, err := v.MediaItems(ctx, q)
		if err != nil || len(got) != 1 {
			t.Fatalf("%+v: %d, %v", q, len(got), err)
		}
	}
	if got, _ := v.MediaItems(ctx, MediaQuery{Status: MediaPending}); len(got) != 0 {
		t.Fatalf("pending: %d", len(got))
	}

	runs, err := v.RecentRuns(ctx, 5)
	if err != nil || len(runs) != 1 || runs[0].Added != 3 || runs[0].Finished == 0 {
		t.Fatalf("runs %+v, %v", runs, err)
	}
	kinds, err := v.ChatKinds(ctx)
	if err != nil || len(kinds) != 2 || kinds[0].Kind != "direct" || kinds[0].Messages != 2 || kinds[1].Kind != "group" {
		t.Fatalf("kinds %+v, %v", kinds, err)
	}
}
