package vault

import (
	"context"
	"strings"
)

// Read-only sync-scope queries over the v_chat_scope view
// (docs/vault-contract.md). They only read, so they work on a vault opened
// with OpenReadOnly.

// ScopeSummary is one source's sync scope at a glance.
type ScopeSummary struct {
	SourceID int64
	Mode     string // ScopeAll or ScopeSelected
	// KindModes holds the source's per-kind overrides (sync_scope_kinds);
	// a kind it lacks follows Mode.
	KindModes map[string]string
	// Active counts the archived chats (messages > 0) in scope: the active
	// curated set.
	Active int
	// ColdArchive counts the archived chats out of scope: their messages
	// stay in the vault, later syncs add none.
	ColdArchive int
	// Excluded counts the source's chats later syncs leave out (in_scope 0):
	// their archived messages stay, new ones are not stored.
	Excluded int
	// PendingBackfill counts the chats in scope now that an earlier sync
	// left messages out of (skipped): the next full sync stores them.
	PendingBackfill int
}

// Narrowed reports whether the scope leaves anything out.
func (s ScopeSummary) Narrowed() bool {
	if s.Mode == ScopeSelected || s.Excluded > 0 {
		return true
	}
	for _, m := range s.KindModes {
		if m == ScopeSelected {
			return true
		}
	}
	return false
}

// ScopeSummaries returns every source's ScopeSummary by source id; a source
// never configured is ScopeAll with nothing excluded and no kind overrides.
func (v *Vault) ScopeSummaries(ctx context.Context) (map[int64]ScopeSummary, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT s.id,
		       coalesce(max(x.mode), (SELECT mode FROM sync_scope ss WHERE ss.source_id = s.id), 'all'),
		       coalesce(sum(x.in_scope = 0), 0),
		       coalesce(sum(x.skipped = 1 AND x.in_scope = 1), 0),
		       coalesce(sum(x.in_scope = 1 AND x.message_count > 0), 0),
		       coalesce(sum(x.in_scope = 0 AND x.message_count > 0), 0)
		FROM v_sources s
		LEFT JOIN v_chat_scope x ON x.source_id = s.id
		GROUP BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]ScopeSummary{}
	for rows.Next() {
		s := ScopeSummary{KindModes: map[string]string{}}
		if err := rows.Scan(&s.SourceID, &s.Mode, &s.Excluded, &s.PendingBackfill, &s.Active, &s.ColdArchive); err != nil {
			return nil, err
		}
		out[s.SourceID] = s
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if ok, err := v.hasTable(ctx, "sync_scope_kinds"); err != nil || !ok {
		return out, err
	}
	krows, err := v.DB.QueryContext(ctx, "SELECT source_id, kind, mode FROM sync_scope_kinds")
	if err != nil {
		return nil, err
	}
	defer krows.Close()
	for krows.Next() {
		var id int64
		var kind, mode string
		if err := krows.Scan(&id, &kind, &mode); err != nil {
			return nil, err
		}
		if s, ok := out[id]; ok {
			s.KindModes[kind] = mode
		}
	}
	return out, krows.Err()
}

// notOutOfScopeSQL is the InScopeOnly condition: the chat at sourceCol,
// chatCol is not out of scope in v_chat_scope. A chat the view does not know
// counts as in scope, as everywhere else.
func notOutOfScopeSQL(sourceCol, chatCol string) string {
	return "NOT EXISTS (SELECT 1 FROM v_chat_scope x WHERE x.source_id = " + sourceCol +
		" AND x.chat = " + chatCol + " AND x.in_scope = 0)"
}

// ChatScope is one chat's sync scope.
type ChatScope struct {
	SourceID int64
	Chat     string
	Mode     string // the source's mode
	Mark     string // MarkInclude, MarkExclude or ""
	InScope  bool   // later syncs store its messages
	Skipped  bool   // an earlier sync left messages of it out
	KindMode string // its kind's override (sync_scope_kinds), "" if it follows Mode
}

// ChatScopes returns the scope of the chats ids names. A chat v_chat_scope
// does not know is left out of the map: callers treat it as in scope.
func (v *Vault) ChatScopes(ctx context.Context, ids []PrefID) (map[PrefID]ChatScope, error) {
	out := map[PrefID]ChatScope{}
	kindModeCol := "kind_mode"
	if ok, err := v.hasTable(ctx, "sync_scope_kinds"); err != nil {
		return nil, err
	} else if !ok {
		kindModeCol = "''"
	}
	const chunk = 200
	for len(ids) > 0 {
		n := min(len(ids), chunk)
		part := ids[:n]
		ids = ids[n:]
		conds := make([]string, len(part))
		args := make([]any, 0, 2*len(part))
		for i, id := range part {
			conds[i] = "(source_id = ? AND chat = ?)"
			args = append(args, id.SourceID, id.Chat)
		}
		rows, err := v.DB.QueryContext(ctx, `SELECT source_id, chat, mode, mark, in_scope, skipped, `+kindModeCol+`
			FROM v_chat_scope WHERE `+strings.Join(conds, " OR "), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c ChatScope
			if err := rows.Scan(&c.SourceID, &c.Chat, &c.Mode, &c.Mark, &c.InScope, &c.Skipped, &c.KindMode); err != nil {
				rows.Close()
				return nil, err
			}
			out[PrefID{SourceID: c.SourceID, Chat: c.Chat}] = c
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
