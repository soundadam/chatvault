package vault

import (
	"context"
	"strings"
)

// Read-only chat queries over the v_chats view (docs/vault-contract.md).
// They work on a vault opened with OpenReadOnly.

// ChatView is one row of v_chats: a Chat with the user's tags and note.
// Name() is the view's display_name.
type ChatView struct {
	Chat
	Tags []string
	Note string
}

// ChatFilter selects chats for ListChats; zero fields match every chat.
type ChatFilter struct {
	SourceID int64
	Platform string // compared lowercased
	Account  string
	Kind     string
	// Folder keeps chats in this folder or its subfolders; surrounding
	// space and slashes are ignored.
	Folder string
	// Query is a case-insensitive substring of the display name, alias,
	// contact name, username, tags or note.
	Query         string
	IncludeHidden bool
	Limit         int // 0 or less: no limit
	Offset        int
}

const chatViewCols = `source_id, platform, account, chat, kind, alias, contact_name,
	folder, hidden, tags, note, message_count, first_time, last_time`

func scanChatView(sc interface{ Scan(...any) error }) (ChatView, error) {
	var c ChatView
	var tags string
	err := sc.Scan(&c.SourceID, &c.Platform, &c.Account, &c.Chat.Chat, &c.Kind, &c.Alias, &c.ContactName,
		&c.Folder, &c.Hidden, &tags, &c.Note, &c.Count, &c.First, &c.Last)
	c.Tags = SplitTags(tags)
	return c, err
}

// ListChats lists the chats f selects, most recently active first (ties by
// source and username), one page of them, and how many match in all.
func (v *Vault) ListChats(ctx context.Context, f ChatFilter) ([]ChatView, int, error) {
	where := []string{"1 = 1"}
	var args []any
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.SourceID != 0 {
		add("source_id = ?", f.SourceID)
	}
	if f.Platform != "" {
		add("platform = ?", strings.ToLower(f.Platform))
	}
	if f.Account != "" {
		add("account = ?", f.Account)
	}
	if f.Kind != "" {
		add("kind = ?", f.Kind)
	}
	if folder := strings.Trim(strings.TrimSpace(f.Folder), "/"); folder != "" {
		add(`(folder = ? OR folder LIKE ? ESCAPE '\')`, folder, likeEscape(folder)+"/%")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add(`lower(display_name || ' ' || alias || ' ' || contact_name || ' ' || chat || ' ' || tags || ' ' || note) LIKE lower(?) ESCAPE '\'`,
			"%"+likeEscape(q)+"%")
	}
	if !f.IncludeHidden {
		add("hidden = 0")
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := v.DB.QueryRowContext(ctx, "SELECT count(*) FROM v_chats WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	rows, err := v.DB.QueryContext(ctx, "SELECT "+chatViewCols+" FROM v_chats WHERE "+cond+
		" ORDER BY last_time DESC, source_id, chat LIMIT ? OFFSET ?", append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ChatView{}
	for rows.Next() {
		c, err := scanChatView(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// FindChats finds the chats arg names, most recently active first and at
// most 20: those whose username is arg, or else those whose display name,
// alias or contact name is arg ignoring case. sourceID 0 looks in every
// source. None found is an empty result, not an error.
func (v *Vault) FindChats(ctx context.Context, sourceID int64, arg string) ([]ChatView, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, nil
	}
	for _, cond := range []string{
		"chat = ?1",
		"(lower(display_name) = lower(?1) OR lower(alias) = lower(?1) OR lower(contact_name) = lower(?1))",
	} {
		args := []any{arg}
		q := "SELECT " + chatViewCols + " FROM v_chats WHERE " + cond
		if sourceID != 0 {
			q += " AND source_id = ?2"
			args = append(args, sourceID)
		}
		out, err := v.queryChatViews(ctx, q+" ORDER BY last_time DESC LIMIT 20", args...)
		if err != nil || len(out) > 0 {
			return out, err
		}
	}
	return nil, nil
}

func (v *Vault) queryChatViews(ctx context.Context, q string, args ...any) ([]ChatView, error) {
	rows, err := v.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatView
	for rows.Next() {
		c, err := scanChatView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UserVersion is the vault's schema version (PRAGMA user_version).
func (v *Vault) UserVersion(ctx context.Context) (int, error) {
	var n int
	err := v.DB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&n)
	return n, err
}
