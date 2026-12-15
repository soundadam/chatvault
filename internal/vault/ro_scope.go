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
	// Excluded counts the source's chats later syncs leave out (in_scope 0):
	// their archived messages stay, new ones are not stored.
	Excluded int
	// PendingBackfill counts the chats in scope now that an earlier sync
	// left messages out of (skipped): the next full sync stores them.
	PendingBackfill int
}

// Narrowed reports whether the scope leaves anything out.
func (s ScopeSummary) Narrowed() bool { return s.Mode == ScopeSelected || s.Excluded > 0 }

// ScopeSummaries returns every source's ScopeSummary by source id; a source
// never configured is ScopeAll with nothing excluded.
func (v *Vault) ScopeSummaries(ctx context.Context) (map[int64]ScopeSummary, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT s.id,
		       coalesce(max(x.mode), (SELECT mode FROM sync_scope ss WHERE ss.source_id = s.id), 'all'),
		       coalesce(sum(x.in_scope = 0), 0),
		       coalesce(sum(x.skipped = 1 AND x.in_scope = 1), 0)
		FROM v_sources s
		LEFT JOIN v_chat_scope x ON x.source_id = s.id
		GROUP BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]ScopeSummary{}
	for rows.Next() {
		var s ScopeSummary
		if err := rows.Scan(&s.SourceID, &s.Mode, &s.Excluded, &s.PendingBackfill); err != nil {
			return nil, err
		}
		out[s.SourceID] = s
	}
	return out, rows.Err()
}

// ChatScope is one chat's sync scope.
type ChatScope struct {
	SourceID int64
	Chat     string
	Mode     string // the source's mode
	Mark     string // MarkInclude, MarkExclude or ""
	InScope  bool   // later syncs store its messages
	Skipped  bool   // an earlier sync left messages of it out
}

// ChatScopes returns the scope of the chats ids names. A chat v_chat_scope
// does not know is left out of the map: callers treat it as in scope.
func (v *Vault) ChatScopes(ctx context.Context, ids []PrefID) (map[PrefID]ChatScope, error) {
	out := map[PrefID]ChatScope{}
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
		rows, err := v.DB.QueryContext(ctx, `SELECT source_id, chat, mode, mark, in_scope, skipped
			FROM v_chat_scope WHERE `+strings.Join(conds, " OR "), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c ChatScope
			if err := rows.Scan(&c.SourceID, &c.Chat, &c.Mode, &c.Mark, &c.InScope, &c.Skipped); err != nil {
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
