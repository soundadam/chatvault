package view

import (
	"slices"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestScopeTracks(t *testing.T) {
	chat := func(kind string, in bool) vault.ScopeChat {
		return vault.ScopeChat{Chat: vault.Chat{Kind: kind}, InScope: in}
	}
	all, sel := vault.ScopeAll, vault.ScopeSelected
	for _, tc := range []struct {
		name, platform string
		scope          vault.SyncScope
		chats          []vault.ScopeChat
		want           []Track
	}{
		{"wechat with no chats", "wechat", vault.SyncScope{Mode: all}, nil,
			[]Track{{"direct", all, 0, 0}, {"group", all, 0, 0}, {"openim", all, 0, 0}, {"official", all, 0, 0}}},
		{"qq with no chats", "qq", vault.SyncScope{Mode: sel}, nil,
			[]Track{{"direct", sel, 0, 0}, {"group", sel, 0, 0}, {"system", sel, 0, 0}}},
		{"unknown platform", "telegram", vault.SyncScope{}, nil, // no mode is all
			[]Track{{"direct", all, 0, 0}, {"group", all, 0, 0}}},
		// The display order is ScopeKinds', not that of the chats.
		{"counts, and a kind only a chat brings", "qq", vault.SyncScope{Mode: all, KindModes: map[string]string{"group": sel}},
			[]vault.ScopeChat{chat("other", true), chat("group", true), chat("group", false), chat("direct", true)},
			[]Track{{"direct", all, 1, 1}, {"group", sel, 1, 2}, {"system", all, 0, 0}, {"other", all, 1, 1}}},
		{"a kind only an override brings", "qq", vault.SyncScope{Mode: all, KindModes: map[string]string{"official": sel}}, nil,
			[]Track{{"direct", all, 0, 0}, {"group", all, 0, 0}, {"official", sel, 0, 0}, {"system", all, 0, 0}}},
	} {
		if got := ScopeTracks(vault.Source{Platform: tc.platform}, &tc.scope, tc.chats); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %v\nwant %v", tc.name, got, tc.want)
		}
	}

	// A source with no scope row syncs everything.
	if got, want := KindTrack(nil, []vault.ScopeChat{chat("group", true)}, "group"), (Track{"group", all, 1, 1}); got != want {
		t.Errorf("KindTrack without a scope = %v, want %v", got, want)
	}
}

func TestScopeState(t *testing.T) {
	kept := vault.Chat{Count: 3}
	for _, tc := range []struct {
		c    vault.ScopeChat
		want string
	}{
		{vault.ScopeChat{InScope: true, Chat: kept}, "in"},
		{vault.ScopeChat{InScope: true, Skipped: true}, "backfill"},
		{vault.ScopeChat{Chat: kept, Skipped: true}, "out·kept"},
		{vault.ScopeChat{Skipped: true}, "out"},
	} {
		if got := ScopeState(&tc.c); got != tc.want {
			t.Errorf("ScopeState(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}
