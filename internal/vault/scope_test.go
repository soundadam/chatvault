package vault

import (
	"context"
	"testing"
)

func scopeVault(t *testing.T) (*Vault, Source) {
	t.Helper()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, err := v.EnsureSource(context.Background(), "wechat", "acct1", "self1")
	if err != nil {
		t.Fatal(err)
	}
	return v, src
}

// ingestAll is one run offering every chat its messages, as a driver does.
func ingestAll(t *testing.T, ctx context.Context, v *Vault, src Source, chats map[string][]Message) *Run {
	t.Helper()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []UpstreamContact{
		{Username: "alice", Remark: "Alice", Raw: map[string]any{"remark": "Alice"}},
		{Username: "team@chatroom", Nickname: "Team", Raw: map[string]any{"nick": "Team"}},
	}); err != nil {
		t.Fatal(err)
	}
	for chat, msgs := range chats {
		if err := run.Messages(ctx, chat, msgs); err != nil {
			t.Fatal(err)
		}
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	return run
}

func scopeFixture() map[string][]Message {
	return map[string][]Message{
		"alice": {
			{ServerID: 1, LocalType: 1, Time: 1700000000, Sender: "alice", Content: []byte("hi")},
			{ServerID: 2, LocalType: 1, Time: 1700000100, Content: []byte("hello")},
		},
		"team@chatroom": {
			{ServerID: 3, LocalType: 1, Time: 1700000200, Sender: "bob", Content: []byte("team")},
		},
		"bob": {
			{ServerID: 4, LocalType: 1, Time: 1700000300, Sender: "bob", Content: []byte("yo")},
		},
	}
}

func countMessages(t *testing.T, v *Vault, chat string) int {
	t.Helper()
	var n int
	if err := v.DB.QueryRow("SELECT count(*) FROM messages WHERE chat = ?", chat).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSyncScopeStorage(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)

	s, err := v.SyncScope(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.Mode != ScopeAll || s.Narrowed() || !s.InScope("anyone", "") {
		t.Fatalf("default scope = %+v", s)
	}
	if err := v.SetScopeMode(ctx, src.ID, "some"); err == nil {
		t.Fatal("bad mode accepted")
	}
	if err := v.MarkChats(ctx, src.ID, "maybe", []string{"x"}); err == nil {
		t.Fatal("bad mark accepted")
	}
	if err := v.SetScopeMode(ctx, src.ID, ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, MarkInclude, []string{"alice", "bob"}); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, MarkExclude, []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	s, err = v.SyncScope(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.Mode != ScopeSelected || !s.InScope("alice", "") || s.InScope("bob", "") || s.InScope("carol", "") {
		t.Fatalf("scope = %+v", s)
	}
	if err := v.MarkChats(ctx, src.ID, "", []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	if err := v.SetScopeMode(ctx, src.ID, ScopeAll); err != nil {
		t.Fatal(err)
	}
	s, _ = v.SyncScope(ctx, src.ID)
	if s.Mode != ScopeAll || !s.InScope("bob", "") || !s.InScope("carol", "") || len(s.Include) != 1 {
		t.Fatalf("after clear = %+v", s)
	}
}

func TestDefaultScopeStoresEverything(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	run := ingestAll(t, ctx, v, src, scopeFixture())
	if run.Added != 4 {
		t.Fatalf("added = %d, want 4", run.Added)
	}
	n, err := v.PendingBackfill(ctx, src.ID)
	if err != nil || n != 0 {
		t.Fatalf("pending backfill = %d, %v", n, err)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 3 {
		t.Fatalf("scope chats = %d, want 3", len(chats))
	}
	for _, c := range chats {
		if !c.InScope || c.Skipped || c.Mode != ScopeAll || c.Count == 0 || c.Seen != c.Count {
			t.Fatalf("chat %+v", c)
		}
	}
}

func TestScopeFiltersIngestAndBackfills(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	if err := v.MarkChats(ctx, src.ID, MarkExclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	run := ingestAll(t, ctx, v, src, scopeFixture())
	if run.Added != 3 || countMessages(t, v, "team@chatroom") != 0 {
		t.Fatalf("added %d, team has %d", run.Added, countMessages(t, v, "team@chatroom"))
	}
	var contacts int
	v.DB.QueryRow("SELECT count(*) FROM contacts WHERE source_id = ?", src.ID).Scan(&contacts)
	if contacts != 2 {
		t.Fatalf("contacts = %d: they are stored whatever the scope", contacts)
	}
	// Excluded but still known to the catalog, and nothing to backfill yet.
	chats, _ := v.ScopeChats(ctx, src.ID)
	var team *ScopeChat
	for i := range chats {
		if chats[i].Chat.Chat == "team@chatroom" {
			team = &chats[i]
		}
	}
	if team == nil || team.InScope || !team.Skipped || team.Seen != 1 || team.Count != 0 ||
		team.Mark != MarkExclude || team.Name() != "Team" || team.Kind != "group" {
		t.Fatalf("team = %+v", team)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("excluded chat pending backfill = %d", n)
	}

	// Re-including it makes it pending; the next full read stores the
	// history it missed, once, and duplicates nothing.
	if err := v.MarkChats(ctx, src.ID, "", []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending backfill = %d, want 1", n)
	}
	run = ingestAll(t, ctx, v, src, scopeFixture())
	if run.Added != 1 || countMessages(t, v, "team@chatroom") != 1 || countMessages(t, v, "alice") != 2 {
		t.Fatalf("backfill added %d", run.Added)
	}
	if err := v.ClearSkipped(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending after clear = %d", n)
	}
	run = ingestAll(t, ctx, v, src, scopeFixture())
	if run.Added != 0 {
		t.Fatalf("third run added %d", run.Added)
	}
}

func TestSelectedModeAndKeptMessages(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	ingestAll(t, ctx, v, src, scopeFixture())

	if err := v.SetScopeMode(ctx, src.ID, ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, MarkInclude, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	more := scopeFixture()
	more["alice"] = append(more["alice"], Message{ServerID: 10, LocalType: 1, Time: 1700001000, Content: []byte("new")})
	more["bob"] = append(more["bob"], Message{ServerID: 11, LocalType: 1, Time: 1700001000, Content: []byte("new")})
	run := ingestAll(t, ctx, v, src, more)
	if run.Added != 1 || countMessages(t, v, "alice") != 3 || countMessages(t, v, "bob") != 1 {
		t.Fatalf("added %d, alice %d, bob %d", run.Added, countMessages(t, v, "alice"), countMessages(t, v, "bob"))
	}
	chats, _ := v.ScopeChats(ctx, src.ID)
	kept := 0
	for _, c := range chats {
		if c.Kept() {
			kept++
		}
	}
	if kept != 2 { // bob and team keep what the vault had
		t.Fatalf("kept = %d, want 2", kept)
	}
	// Back to all: both left-out chats are pending, and bob's new message
	// arrives with the next full read.
	if err := v.SetScopeMode(ctx, src.ID, ScopeAll); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 2 {
		t.Fatalf("pending = %d, want 2", n)
	}
	run = ingestAll(t, ctx, v, src, more)
	if run.Added != 1 || countMessages(t, v, "bob") != 2 {
		t.Fatalf("backfill added %d", run.Added)
	}
}

func TestCatalogOnlyRun(t *testing.T) {
	ctx := CatalogOnly(context.Background())
	if !IsCatalogOnly(ctx) || IsCatalogOnly(context.Background()) {
		t.Fatal("IsCatalogOnly")
	}
	v, src := scopeVault(t)
	run := ingestAll(t, ctx, v, src, scopeFixture())
	if run.Added != 0 || countMessages(t, v, "alice") != 0 {
		t.Fatalf("catalog run stored messages: %d", run.Added)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 3 {
		t.Fatalf("catalog = %d chats, %v", len(chats), err)
	}
	for _, c := range chats {
		if !c.Skipped || c.Seen == 0 || c.Last == 0 {
			t.Fatalf("catalog chat %+v", c)
		}
	}
	var n int
	v.DB.QueryRow("SELECT count(*) FROM contacts").Scan(&n)
	if n != 2 {
		t.Fatalf("catalog contacts = %d", n)
	}
	// Choosing chats after the catalog: only the selected one is pending.
	v.SetScopeMode(ctx, src.ID, ScopeSelected)
	v.MarkChats(ctx, src.ID, MarkInclude, []string{"bob"})
	if p, _ := v.PendingBackfill(ctx, src.ID); p != 1 {
		t.Fatalf("pending = %d, want 1", p)
	}
	run = ingestAll(t, context.Background(), v, src, scopeFixture())
	if run.Added != 1 || countMessages(t, v, "bob") != 1 || countMessages(t, v, "alice") != 0 {
		t.Fatalf("first selected sync added %d", run.Added)
	}
}

func TestMediaFollowsScope(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	img := func(id int64) []Message {
		return []Message{{ServerID: id, LocalType: 3, Time: 1700000000 + id, Content: []byte(`<msg><img md5="abc" length="9"/></msg>`)}}
	}
	ingestAll(t, ctx, v, src, map[string][]Message{"alice": img(1), "bob": img(2)})
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	pending := func() int {
		cs, err := v.PendingMedia(ctx, src.ID, true, true)
		if err != nil {
			t.Fatal(err)
		}
		return len(cs)
	}
	if n := pending(); n != 2 {
		t.Fatalf("pending media = %d, want 2", n)
	}
	v.MarkChats(ctx, src.ID, MarkExclude, []string{"bob"})
	if n := pending(); n != 1 {
		t.Fatalf("pending media with bob excluded = %d, want 1", n)
	}
	v.SetScopeMode(ctx, src.ID, ScopeSelected)
	if n := pending(); n != 0 {
		t.Fatalf("pending media with nothing selected = %d, want 0", n)
	}
	if _, err := v.UpgradableImages(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMigration8OnOldVault(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v7, err := openAt(dir, 7)
	if err != nil {
		t.Fatal(err)
	}
	src, _ := v7.EnsureSource(ctx, "qq", "10001", "")
	// A run on a schema without the scope tables stores everything.
	run := ingestAll(t, ctx, v7, src, map[string][]Message{"group:1": {{ServerID: 1, LocalType: 1, Time: 1, Content: []byte("x")}}})
	if run.Added != 1 {
		t.Fatalf("added %d", run.Added)
	}
	v7.Close()
	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 1 || !chats[0].InScope || chats[0].Kind != "group" || chats[0].Count != 1 {
		t.Fatalf("chats %+v, %v", chats, err)
	}
	var mode string
	if err := v.DB.QueryRow("SELECT mode FROM v_chat_scope").Scan(&mode); err != nil || mode != ScopeAll {
		t.Fatalf("v_chat_scope mode %q, %v", mode, err)
	}
}

func TestEmptyChatIgnoredByCatalog(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "qq", "10001", "")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "", []Message{{ServerID: 1, LocalType: 1, Time: 1, Content: []byte("orphan")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 0 {
		t.Fatalf("empty chat polluted catalog: %+v, %v", chats, err)
	}
}
