package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedMergePair makes a target vault (seedDoctor: wechat/acct with an alias
// for alice) and another vault that overlaps it: the same account with two
// shared messages, one message in another form, new messages with a stored
// file, a newer form of alice, a new contact, prefs for alice (which the
// target keeps) and bob (which it lacks), plus a QQ account the target has
// not seen.
func seedMergePair(t *testing.T) (target *Vault, from string, fileRel string) {
	t.Helper()
	ctx := context.Background()
	s, _ := seedDoctor(t)

	o, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, err := o.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	other := &contactSeed{v: o, src: src}
	other.run(t, []UpstreamContact{
		person("wxid_alice", "AliceR", "AliceNick"),
		person("wxid_carol", "", "Carol"),
	}, map[string][]Message{
		"wxid_alice": {
			txt(1, 1000, "wxid_alice", "hello\nthere"),
			txt(2, 1001, "me", "hi alice"),
			txt(3, 1002, "wxid_alice", "edited elsewhere"),
			fileMsg(100, 2000, "wxid_alice", "report.pdf"),
		},
		"wxid_carol": {txt(101, 2001, "wxid_carol", "hi from carol")},
	})
	// A later run (by its clock) where alice renamed herself.
	other.run(t, []UpstreamContact{person("wxid_alice", "AliceR", "AliceRenamed")}, nil)
	if _, err := o.DB.Exec("UPDATE runs SET started_at = started_at + 1000 WHERE id = (SELECT max(id) FROM runs)"); err != nil {
		t.Fatal(err)
	}
	var mid int64
	if err := o.DB.QueryRow("SELECT id FROM messages WHERE server_id = 100").Scan(&mid); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := o.StoreMediaBytes([]byte("%PDF-1.7 from the other mac"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.UpsertAttachments(ctx, []Attachment{{MessageID: mid, SourceID: src.ID, Role: "file",
		Status: MediaStored, SHA256: sha, Ext: "pdf", Size: size, RelPath: rel, Filename: "report.pdf"}}); err != nil {
		t.Fatal(err)
	}
	theirs, bobby := "Alice (other mac)", "Bobby"
	if err := o.SetPref(ctx, src.ID, "wxid_alice", Pref{Alias: &theirs}); err != nil {
		t.Fatal(err)
	}
	if err := o.SetPref(ctx, src.ID, "wxid_bob", Pref{Alias: &bobby}); err != nil {
		t.Fatal(err)
	}
	qq, err := o.EnsureSource(ctx, "qq", "10001", "10001")
	if err != nil {
		t.Fatal(err)
	}
	(&contactSeed{v: o, src: qq}).run(t, nil, map[string][]Message{
		"20002": {txt(1, 3000, "20002", "qq hello"), txt(2, 3001, "10001", "qq reply")},
	})
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
	return s.v, o.Dir, rel
}

func countRows(t *testing.T, v *Vault, q string, args ...any) int {
	t.Helper()
	var n int
	if err := v.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestMergeDryRunThenMergeIsLosslessAndIdempotent(t *testing.T) {
	ctx := context.Background()
	v, from, rel := seedMergePair(t)
	before := layer1(t, v)

	ro, err := OpenReadOnly(from)
	if err != nil {
		t.Fatal(err)
	}
	fromBefore := layer1(t, ro)
	ro.Close()

	dry, err := v.Merge(ctx, from, MergeOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	want := MergeReport{
		SourcesAdded: 1, MessagesAdded: 4, RevisionsAdded: 1,
		ContactsAdded: 1, ContactsUpdated: 1, ContactHistoryAdded: 0,
		AttachmentsAdded: 1, MediaFilesCopied: 1, MediaBytesCopied: int64(len("%PDF-1.7 from the other mac")),
		PrefsAdded: 1,
	}
	if *dry != want {
		t.Errorf("dry run:\n got %+v\nwant %+v", *dry, want)
	}
	if got := layer1(t, v); got != before {
		t.Errorf("dry run wrote:\n%s\nvs\n%s", before, got)
	}
	if _, err := os.Lstat(v.MigrationsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry run made a snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry run copied media: %v", err)
	}

	rep, err := v.Merge(ctx, from, MergeOptions{ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(rep.Snapshot), "pre-merge-") {
		t.Errorf("snapshot %q", rep.Snapshot)
	}
	got := *rep
	got.Snapshot = ""
	if got != want {
		t.Errorf("merge:\n got %+v\nwant %+v", got, want)
	}

	if n := countRows(t, v, "SELECT count(*) FROM sources"); n != 2 {
		t.Errorf("sources %d", n)
	}
	if n := countRows(t, v, "SELECT count(*) FROM messages"); n != 11+4 {
		t.Errorf("messages %d", n)
	}
	// The target's form of message 3 stays; the other one is a revision.
	if n := countRows(t, v, `SELECT count(*) FROM revisions r JOIN messages m ON m.id = r.message_id
		WHERE m.server_id = 3 AND CAST(m.content AS TEXT) = ? AND CAST(r.content AS TEXT) = ?`, strings.Repeat("长", 100), "edited elsewhere"); n != 1 {
		t.Errorf("revision of message 3: %d", n)
	}
	var nick string
	if err := v.DB.QueryRow("SELECT nickname FROM contacts WHERE username = 'wxid_alice'").Scan(&nick); err != nil || nick != "AliceRenamed" {
		t.Errorf("alice: %q %v", nick, err)
	}
	if n := countRows(t, v, "SELECT count(*) FROM contact_history WHERE username = 'wxid_alice' AND raw LIKE '%AliceNick%'"); n != 1 {
		t.Errorf("alice's earlier form not in history: %d", n)
	}
	var alias string
	if err := v.DB.QueryRow("SELECT alias FROM chat_prefs WHERE chat = 'wxid_alice'").Scan(&alias); err != nil || alias != "Ally" {
		t.Errorf("target alias clobbered: %q %v", alias, err)
	}
	if err := v.DB.QueryRow("SELECT alias FROM chat_prefs WHERE chat = 'wxid_bob'").Scan(&alias); err != nil || alias != "Bobby" {
		t.Errorf("missing pref not merged: %q %v", alias, err)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel))); err != nil {
		t.Errorf("media not copied: %v", err)
	}
	hits, err := v.Search(ctx, SearchQuery{Query: "carol"})
	if err != nil || len(hits) != 1 {
		t.Errorf("merged message not searchable: %d %v", len(hits), err)
	}
	rep2 := runDoctor(t, v.Dir, DoctorOptions{Deep: true, VerifyMedia: true})
	for _, id := range []string{"integrity", "foreign-keys", "chat-summaries", "parsed", "search-index", "media"} {
		if c := checkOf(t, rep2, id); c.Status != CheckOK {
			t.Errorf("after merge %s = %s (%s)", id, c.Status, c.Detail)
		}
	}

	// The other vault is untouched.
	ro, err = OpenReadOnly(from)
	if err != nil {
		t.Fatal(err)
	}
	if got := layer1(t, ro); got != fromBefore {
		t.Errorf("source vault changed")
	}
	ro.Close()
	if _, err := os.Lstat(filepath.Join(from, MigrationsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("merge wrote into the source vault: %v", err)
	}

	// Twice: nothing to add, nothing written.
	after := layer1(t, v)
	snaps, _ := v.ListSnapshots()
	again, err := v.Merge(ctx, from, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if again.Total() != 0 || again.Snapshot != "" || again.MediaFilesCopied != 0 {
		t.Errorf("second merge: %+v", again)
	}
	if got := layer1(t, v); got != after {
		t.Errorf("second merge wrote")
	}
	if snaps2, _ := v.ListSnapshots(); len(snaps2) != len(snaps) {
		t.Errorf("second merge took a snapshot: %d -> %d", len(snaps), len(snaps2))
	}
}

func TestMergeNoMediaThenFillIn(t *testing.T) {
	ctx := context.Background()
	v, from, rel := seedMergePair(t)
	rep, err := v.Merge(ctx, from, MergeOptions{NoMedia: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MediaFilesCopied != 0 || rep.AttachmentsAdded != 1 {
		t.Errorf("no-media: %+v", rep)
	}
	var status string
	if err := v.DB.QueryRow(`SELECT a.status FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE m.server_id = 100`).Scan(&status); err != nil || status != MediaPending {
		t.Errorf("no-media attachment: %q %v", status, err)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no-media copied a file: %v", err)
	}

	rep, err = v.Merge(ctx, from, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.AttachmentsUpgraded != 1 || rep.MediaFilesCopied != 1 || rep.MessagesAdded != 0 {
		t.Errorf("fill-in: %+v", rep)
	}
	if err := v.DB.QueryRow(`SELECT a.status FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE m.server_id = 100`).Scan(&status); err != nil || status != MediaStored {
		t.Errorf("filled-in attachment: %q %v", status, err)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel))); err != nil {
		t.Errorf("media not copied: %v", err)
	}
}

func TestMergeKeepsExistingMediaAndSkipsDamagedFiles(t *testing.T) {
	ctx := context.Background()
	v, from, rel := seedMergePair(t)
	// The other vault's copy is damaged: the attachment comes over pending.
	if err := os.WriteFile(filepath.Join(from, filepath.FromSlash(rel)), []byte("rot"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := v.Merge(ctx, from, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MediaUnavailable != 1 || rep.MediaFilesCopied != 0 {
		t.Errorf("damaged source media: %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a damaged file was copied: %v", err)
	}
}

func TestMergeRefusals(t *testing.T) {
	ctx := context.Background()
	s, _ := seedDoctor(t)
	if _, err := s.v.Merge(ctx, s.v.Dir, MergeOptions{}); !errors.Is(err, ErrMergeSelf) {
		t.Errorf("self: %v", err)
	}
	if _, err := s.v.Merge(ctx, s.v.Dir+string(filepath.Separator)+".", MergeOptions{}); !errors.Is(err, ErrMergeSelf) {
		t.Errorf("self via another spelling: %v", err)
	}
	if _, err := s.v.Merge(ctx, filepath.Join(t.TempDir(), "nope"), MergeOptions{}); !errors.Is(err, ErrNoVault) {
		t.Errorf("missing: %v", err)
	}
}
