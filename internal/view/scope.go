package view

import (
	"slices"

	"github.com/soundadam/chatvault/internal/vault"
)

// Track is one kind of chat of an account: the mode its unmarked chats
// follow and how many of its known chats are in scope.
type Track struct {
	Kind, Mode string
	In, Total  int
}

func KindTrack(s *vault.SyncScope, chats []vault.ScopeChat, kind string) Track {
	t := Track{Kind: kind, Mode: s.EffectiveKindMode(kind)}
	for i := range chats {
		if chats[i].Kind == kind {
			t.Total++
			if chats[i].InScope {
				t.In++
			}
		}
	}
	return t
}

// platformKinds are the tracks shown for a platform even with no chat:
// other ones show only when they have a chat or an override.
var platformKinds = map[string][]string{
	"wechat": {"direct", "group", "openim", "official"},
	"qq":     {"direct", "group", "system"},
}

// ScopeTracks lists the account's tracks in vault.ScopeKinds order: the
// platform's own kinds, and any other kind that has a chat or an override.
func ScopeTracks(src vault.Source, s *vault.SyncScope, chats []vault.ScopeChat) []Track {
	base, ok := platformKinds[src.Platform]
	if !ok {
		base = []string{"direct", "group"}
	}
	var out []Track
	for _, k := range vault.ScopeKinds {
		t := KindTrack(s, chats, k)
		if t.Total == 0 && s.KindModes[k] == "" && !slices.Contains(base, k) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// ScopeState is a chat's column in the listings: in, out, or out with
// messages kept.
func ScopeState(c *vault.ScopeChat) string {
	switch {
	case c.InScope && c.Skipped:
		return "backfill"
	case c.InScope:
		return "in"
	case c.Kept():
		return "out·kept"
	}
	return "out"
}
