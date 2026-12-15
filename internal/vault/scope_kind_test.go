package vault

import (
	"context"
	"testing"
)

// TestScopePriority is the four-level rule in Go: a chat exclude, then a chat
// include, then its kind's mode, then the source's mode (default all).
func TestScopePriority(t *testing.T) {
	s := &SyncScope{
		Mode:      ScopeSelected,
		KindModes: map[string]string{"direct": ScopeAll, "group": ScopeSelected},
		Include:   map[string]bool{"inc@chatroom": true, "both": true},
		Exclude:   map[string]bool{"ex": true, "both": true},
	}
	for _, c := range []struct {
		chat, kind string
		in         bool
		reason     string
	}{
		{"both", "direct", false, ScopeReasonChatExclude},
		{"ex", "direct", false, ScopeReasonChatExclude},
		{"inc@chatroom", "group", true, ScopeReasonChatInclude},
		{"alice", "direct", true, ScopeReasonKindAll},
		{"x@chatroom", "group", false, ScopeReasonKindSelected},
		{"gh_news", "official", false, ScopeReasonSourceSelected},
		{"unknown", "", false, ScopeReasonSourceSelected},
	} {
		in, reason := s.Reason(c.chat, c.kind)
		if in != c.in || reason != c.reason || s.InScope(c.chat, c.kind) != c.in {
			t.Errorf("%s/%s = %v %s, want %v %s", c.chat, c.kind, in, reason, c.in, c.reason)
		}
	}
	if !s.Narrowed() {
		t.Error("selected source not narrowed")
	}

	all := &SyncScope{Mode: ScopeAll, KindModes: map[string]string{"official": ScopeSelected}}
	if in, reason := all.Reason("gh_news", "official"); in || reason != ScopeReasonKindSelected {
		t.Errorf("official = %v %s", in, reason)
	}
	if in, reason := all.Reason("bob", "direct"); !in || reason != ScopeReasonSourceAll {
		t.Errorf("bob = %v %s", in, reason)
	}
	if !all.Narrowed() {
		t.Error("a selected kind should narrow an all source")
	}
	if (&SyncScope{Mode: ScopeAll, KindModes: map[string]string{"group": ScopeAll}}).Narrowed() {
		t.Error("all everywhere is not narrowed")
	}
	if got := (&SyncScope{}).EffectiveKindMode("group"); got != ScopeAll {
		t.Errorf("zero scope kind mode = %q", got)
	}
}

func TestSetScopeKindMode(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	if err := v.SetScopeKindMode(ctx, src.ID, "nope", ScopeAll); err == nil {
		t.Error("unknown kind accepted")
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "group", "some"); err == nil {
		t.Error("unknown mode accepted")
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "group", ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "group", ScopeAll); err != nil {
		t.Fatal(err)
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "official", ScopeSelected); err != nil {
		t.Fatal(err)
	}
	km, err := v.ScopeKindModes(ctx, src.ID)
	if err != nil || len(km) != 2 || km["group"] != ScopeAll || km["official"] != ScopeSelected {
		t.Fatalf("kind modes = %v, %v", km, err)
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "official", ""); err != nil {
		t.Fatal(err)
	}
	s, err := v.SyncScope(ctx, src.ID)
	if err != nil || len(s.KindModes) != 1 || s.KindModes["group"] != ScopeAll {
		t.Fatalf("scope = %+v, %v", s, err)
	}
}

// TestCuratedPresetIngest: the curated preset stores direct chats and only
// the groups marked include; full brings everything back and keeps marks.
func TestCuratedPresetIngest(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	if err := v.ApplyScopePreset(ctx, src.ID, "bogus"); err == nil {
		t.Error("unknown preset accepted")
	}
	if err := v.ApplyScopePreset(ctx, src.ID, ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, MarkExclude, []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	fixture := scopeFixture()
	fixture["gh_news"] = []Message{{ServerID: 9, LocalType: 1, Time: 1700000400, Sender: "gh_news", Content: []byte("ad")}}
	ingestAll(t, ctx, v, src, fixture)
	for chat, want := range map[string]int{"alice": 2, "bob": 0, "team@chatroom": 0, "gh_news": 0} {
		if got := countMessages(t, v, chat); got != want {
			t.Errorf("%s has %d messages, want %d", chat, got, want)
		}
	}

	// Including the group makes it pending and the next read backfills it.
	if err := v.MarkChats(ctx, src.ID, MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending = %d, want 1", n)
	}
	ingestAll(t, ctx, v, src, fixture)
	if countMessages(t, v, "team@chatroom") != 1 {
		t.Fatal("included group not backfilled")
	}
	if err := v.ClearSkipped(ctx, src.ID); err != nil { // as the pipeline does after a full read
		t.Fatal(err)
	}
	keys, err := v.CuratedChatKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for chat, want := range map[string]bool{"alice": true, "team@chatroom": true, "bob": false, "gh_news": false} {
		if keys[PrefID{src.ID, chat}] != want {
			t.Errorf("curated %s = %v, want %v", chat, keys[PrefID{src.ID, chat}], want)
		}
	}

	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	byChat := map[string]ScopeChat{}
	for _, c := range chats {
		byChat[c.Chat.Chat] = c
	}
	if a := byChat["alice"]; a.KindMode != ScopeAll || a.EffectiveMode() != ScopeAll || !a.InScope || a.Remark != "Alice" {
		t.Errorf("alice = %+v", a)
	}
	if g := byChat["gh_news"]; g.KindMode != "" || g.EffectiveMode() != ScopeSelected || g.InScope || !g.Skipped {
		t.Errorf("gh_news = %+v", g)
	}
	if tm := byChat["team@chatroom"]; tm.Nickname != "Team" || !tm.InScope {
		t.Errorf("team = %+v", tm)
	}

	// Full: source all, kind overrides gone, the exclude on bob kept.
	if err := v.ApplyScopePreset(ctx, src.ID, ScopePresetFull); err != nil {
		t.Fatal(err)
	}
	s, err := v.SyncScope(ctx, src.ID)
	if err != nil || s.Mode != ScopeAll || len(s.KindModes) != 0 || !s.Exclude["bob"] || !s.Include["team@chatroom"] {
		t.Fatalf("full scope = %+v, %v", s, err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending after full = %d, want 1 (gh_news)", n)
	}
}

// TestKindModeBackfill: flipping a kind from selected to all makes its
// skipped chats pending, as a chat include does.
func TestKindModeBackfill(t *testing.T) {
	ctx := context.Background()
	v, src := scopeVault(t)
	if err := v.SetScopeKindMode(ctx, src.ID, "group", ScopeSelected); err != nil {
		t.Fatal(err)
	}
	ingestAll(t, ctx, v, src, scopeFixture())
	if countMessages(t, v, "team@chatroom") != 0 || countMessages(t, v, "bob") != 1 {
		t.Fatal("group kind selected did not skip the group")
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending = %d", n)
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "group", ScopeAll); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending after group=all = %d, want 1", n)
	}
	ingestAll(t, ctx, v, src, scopeFixture())
	if countMessages(t, v, "team@chatroom") != 1 {
		t.Fatal("group not backfilled")
	}
}
