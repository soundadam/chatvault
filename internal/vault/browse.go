package vault

import (
	"context"
	"strings"
)

// MediaQuery picks attachments for browsing; empty fields match all.
type MediaQuery struct {
	Status string // stored, pending, missing
	Role   string // image, video, file, voice, thumb
	Query  string // space-separated terms, each in the filename, chat name or message text
	Limit  int    // newest first; 0: 1000
	// SourceID keeps one source's (account's) attachments; 0 keeps all.
	SourceID int64
	// InScopeOnly keeps only chats in scope (the active curated set).
	InScopeOnly bool
}

// MediaItem is one attachment with the message and chat it belongs to.
type MediaItem struct {
	Attachment
	Chat     string
	ChatName string // alias, else contact name, else username
	Kind     string // the chat's kind
	Time     int64  // the message's
	Text     string // the message's readable text
}

// MediaItems lists attachments matching q, newest message first.
func (v *Vault) MediaItems(ctx context.Context, q MediaQuery) ([]MediaItem, error) {
	var where []string
	var args []any
	if q.Status != "" {
		where, args = append(where, "a.status = ?"), append(args, q.Status)
	}
	if q.Role != "" {
		where, args = append(where, "a.role = ?"), append(args, q.Role)
	}
	if q.SourceID != 0 {
		where, args = append(where, "a.source_id = ?"), append(args, q.SourceID)
	}
	if q.InScopeOnly {
		where = append(where, notOutOfScopeSQL("m.source_id", "m.chat"))
	}
	for _, t := range SearchTerms(q.Query) {
		pat := "%" + likeEscape(t) + "%"
		where = append(where, `(a.filename LIKE ? ESCAPE '\' OR pa.text LIKE ? ESCAPE '\'
			OR p.alias LIKE ? ESCAPE '\' OR ct.name LIKE ? ESCAPE '\' OR m.chat LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	cond := ""
	if len(where) > 0 {
		cond = "WHERE " + strings.Join(where, " AND ")
	}
	if q.Limit <= 0 {
		q.Limit = 1000
	}
	args = append(args, q.Limit)
	rows, err := v.DB.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.source_id, a.role, a.variant, a.status,
		       coalesce(a.sha256, ''), coalesce(a.ext, ''), coalesce(a.filename, ''),
		       a.size, coalesce(a.rel_path, ''), coalesce(a.source_path, ''), a.updated_at,
		       m.chat, coalesce(nullif(p.alias, ''), nullif(ct.name, ''), m.chat),
		       coalesce(c.kind, ''), m.time, coalesce(pa.text, '')
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		LEFT JOIN parsed pa ON pa.message_id = m.id
		LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
		LEFT JOIN contacts ct ON ct.source_id = m.source_id AND ct.username = m.chat
		LEFT JOIN chat_prefs p ON p.source_id = m.source_id AND p.chat = m.chat
		`+cond+`
		ORDER BY m.time DESC, a.id DESC
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaItem
	for rows.Next() {
		var it MediaItem
		a := &it.Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &a.Role, &a.Variant, &a.Status,
			&a.SHA256, &a.Ext, &a.Filename, &a.Size, &a.RelPath, &a.SourcePath, &a.UpdatedAt,
			&it.Chat, &it.ChatName, &it.Kind, &it.Time, &it.Text); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// RunSummary is one sync run.
type RunSummary struct {
	ID, SourceID      int64
	Started, Finished int64 // unix seconds; Finished 0 if it did not finish
	Version           string
	Added, Revised    int
}

// RecentRuns lists the latest n sync runs, newest first.
func (v *Vault) RecentRuns(ctx context.Context, n int) ([]RunSummary, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT id, source_id, started_at, coalesce(finished_at, 0), coalesce(tool_version, ''), added, revised
		FROM runs ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunSummary
	for rows.Next() {
		var r RunSummary
		if err := rows.Scan(&r.ID, &r.SourceID, &r.Started, &r.Finished, &r.Version, &r.Added, &r.Revised); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// KindCount is how many chats of one kind there are and their messages.
type KindCount struct {
	Kind            string
	Chats, Messages int
}

// ChatKinds counts chats and messages by kind, most messages first.
func (v *Vault) ChatKinds(ctx context.Context) ([]KindCount, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT kind, count(*), coalesce(sum(message_count), 0) FROM chats
		GROUP BY kind ORDER BY 3 DESC, kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KindCount
	for rows.Next() {
		var k KindCount
		if err := rows.Scan(&k.Kind, &k.Chats, &k.Messages); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
