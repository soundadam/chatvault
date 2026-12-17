package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// The vaults the screen tests start from. internal/cli's tests seed the same
// ones; neither package can import the other's test files.

func seedAliasVault(t *testing.T) (string, vault.Source) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}

	// Run 1: initial contacts and messages.
	run1, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run1.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Nickname: "AliceOldNick", Raw: map[string]any{"username": "wxid_alice", "remark": "AliceR", "nick_name": "AliceOldNick"}},
		{Username: "wxid_bob", Nickname: "BobNick", Raw: map[string]any{"username": "wxid_bob", "nick_name": "BobNick"}},
		{Username: "room1@chatroom", Nickname: "WorkGroup", Raw: map[string]any{"username": "room1@chatroom", "nick_name": "WorkGroup"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "wxid_alice", []vault.Message{
		{ServerID: 1, LocalType: 1, Time: 1700000001, Sender: "wxid_alice", Content: []byte("a1")},
		{ServerID: 2, LocalType: 1, Time: 1700000002, Sender: "wxid_alice", Content: []byte("a2")},
		{ServerID: 3, LocalType: 1, Time: 1700000003, Sender: "wxid_alice", Content: []byte("a3")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 4, LocalType: 1, Time: 1700000004, Sender: "wxid_bob", Content: []byte("g1")},
		{ServerID: 5, LocalType: 1, Time: 1700000005, Sender: "wxid_alice", Content: []byte("g2")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "wxid_bob", []vault.Message{
		{ServerID: 6, LocalType: 1, Time: 1700000006, Sender: "wxid_bob", Content: []byte("b1")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Finish(ctx); err != nil {
		t.Fatal(err)
	}

	// Run 2: Alice changes her nickname so contact_history records AliceOldNick.
	run2, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run2.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Nickname: "AliceNewNick", Raw: map[string]any{"username": "wxid_alice", "remark": "AliceR", "nick_name": "AliceNewNick"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run2.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	return dir, src
}

// seedContactsVault is seedAliasVault plus wxid_lurker, who only speaks in
// room1@chatroom, with every message parsed.
func seedContactsVault(t *testing.T) (string, vault.Source) {
	t.Helper()
	dir, src := seedAliasVault(t)
	ctx := context.Background()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 20, LocalType: 1, Time: 1700000020, Content: []byte("wxid_lurker:\nfirst words")},
		{ServerID: 21, LocalType: 1, Time: 1700000021, Content: []byte("wxid_lurker:\nlatest words")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return dir, src
}

// seedTwoAccounts fills v with two WeChat accounts that share a friend,
// wxid_shared ("Shared"): wxid_a_1111 (self wxid_a) also has wxid_onlya,
// wxid_b_2222 (self wxid_b) a group; every chat has one missing file.
func seedTwoAccounts(t *testing.T, v *vault.Vault) (a, b vault.Source) {
	t.Helper()
	ctx := context.Background()
	ts := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local).Unix()
	file := func(id int64, sender, name string) vault.Message {
		return vault.Message{ServerID: id, LocalType: 49 | (6 << 32), Time: ts + id, Sender: sender,
			Content: []byte(`<msg><appmsg><title>` + name + `</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`)}
	}
	seed := func(account, self string, base int64, chats map[string]string) vault.Source {
		src, err := v.EnsureSource(ctx, "wechat", account, self)
		if err != nil {
			t.Fatal(err)
		}
		run, err := v.BeginRun(ctx, src, "test")
		if err != nil {
			t.Fatal(err)
		}
		var cs []vault.UpstreamContact
		for user, name := range chats {
			cs = append(cs, vault.UpstreamContact{Username: user, Remark: name, Raw: map[string]any{"remark": name}})
		}
		if err := run.Contacts(ctx, cs); err != nil {
			t.Fatal(err)
		}
		i := base
		for user := range chats {
			i++
			msgs := []vault.Message{
				{ServerID: i * 10, LocalType: 1, Time: ts + i, Sender: user, Content: []byte("hi from " + user)},
				file(i*10+1, user, user+".pdf"),
			}
			if err := run.Messages(ctx, user, msgs); err != nil {
				t.Fatal(err)
			}
		}
		if err := run.Finish(ctx); err != nil {
			t.Fatal(err)
		}
		return src
	}
	a = seed("wxid_a_1111", "wxid_a", 0, map[string]string{"wxid_shared": "Shared", "wxid_onlya": "OnlyA"})
	b = seed("wxid_b_2222", "wxid_b", 100, map[string]string{"wxid_shared": "Shared", "room9@chatroom": "GroupB"})
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, src := range []vault.Source{a, b} {
		cands, err := v.PendingMedia(ctx, src.ID, false, false)
		if err != nil || len(cands) != 2 {
			t.Fatalf("candidates of %s: %d %v", src.Account, len(cands), err)
		}
		var atts []vault.Attachment
		for _, c := range cands {
			atts = append(atts, vault.Attachment{MessageID: c.MessageID, SourceID: src.ID, Role: "file",
				Status: vault.MediaMissing, Filename: fmt.Sprintf("m%d.pdf", c.ServerID)})
		}
		if _, err := v.UpsertAttachments(ctx, atts); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

// seedCacheVault is a scratch vault holding one voice note, with a cache
// that has a playable copy of it, a copy of a voice note the vault does not
// hold, unfinished transcodes old and new, and a file of unknown origin.
func seedCacheVault(t *testing.T) (dir, keepRel string) {
	t.Helper()
	ctx := context.Background()
	dir = t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_0001", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{{ServerID: 1, LocalType: 34,
		Time: time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local).Unix(), Sender: "wxid_alice", Content: []byte("<msg/>")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	var msgID int64
	if err := v.DB.QueryRow(`SELECT id FROM messages LIMIT 1`).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := v.StoreMediaBytes([]byte("#!SILK_V3 voice"), "silk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: msgID, SourceID: src.ID, Role: "voice",
		Status: vault.MediaStored, SHA256: sha, Ext: "silk", Size: size, RelPath: rel}}); err != nil {
		t.Fatal(err)
	}

	gone := strings.Repeat("ab", 32)
	keepRel = "cache/audio/" + sha[:2] + "/" + sha + ".m4a"
	old := time.Now().Add(-time.Hour)
	for rel, mtime := range map[string]time.Time{
		keepRel:                           {},
		"cache/audio/ab/" + gone + ".m4a": {},
		"cache/audio/ab/" + gone + ".m4a.tmp.m4a": old,
		"cache/audio/cd/fresh.m4a.tmp.m4a":        {},
		"cache/notes.txt":                         {},
	} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !mtime.IsZero() {
			os.Chtimes(p, mtime, mtime)
		}
	}
	return dir, keepRel
}

func exists(dir, rel string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// folded is s with its whitespace, such as the wrapping of an error box,
// folded to single spaces.
func folded(s string) string { return strings.Join(strings.Fields(s), " ") }
