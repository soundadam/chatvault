package vault

import (
	"context"
	"fmt"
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
	// PeriodCount and PeriodLast are the chat's message count and newest
	// message time within ChatFilter's Since/Until; zero without a period.
	PeriodCount int
	PeriodLast  int64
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
	// Since and Until (unix seconds, 0 = open; Until exclusive) keep only
	// chats with messages in [Since, Until) and count those messages.
	Since, Until int64
	// Sort is ChatSortLastActive (the default, also "") or ChatSortMessages:
	// most messages first, counting the period's when one is set.
	Sort string
	// OutOfScope keeps only chats later syncs leave out (v_chat_scope
	// in_scope 0).
	OutOfScope bool
	// InScopeOnly keeps only chats in scope (the active curated set): a
	// chat v_chat_scope does not know counts as in scope.
	InScopeOnly bool
	Limit       int // 0 or less: no limit
	Offset      int
}

// ChatFilter.Sort orders.
const (
	ChatSortLastActive = "last_active"
	ChatSortMessages   = "messages"
)

// Period reports whether f restricts chats to a time period.
func (f *ChatFilter) Period() bool { return f.Since > 0 || f.Until > 0 }

const chatViewCols = `source_id, platform, account, chat, kind, alias, contact_name,
	folder, hidden, tags, note, message_count, first_time, last_time`

func scanChatView(sc interface{ Scan(...any) error }, extra ...any) (ChatView, error) {
	var c ChatView
	var tags string
	err := sc.Scan(append([]any{&c.SourceID, &c.Platform, &c.Account, &c.Chat.Chat, &c.Kind, &c.Alias, &c.ContactName,
		&c.Folder, &c.Hidden, &tags, &c.Note, &c.Count, &c.First, &c.Last}, extra...)...)
	c.Tags = SplitTags(tags)
	return c, err
}

// ListChats lists the chats f selects, most recently active first (ties by
// source and username) unless f.Sort says otherwise, one page of them, and
// how many match in all. With a period (f.Since/f.Until) only chats with
// messages in it match, "most recently active" means within it, and each
// ChatView carries its PeriodCount and PeriodLast.
func (v *Vault) ListChats(ctx context.Context, f ChatFilter) ([]ChatView, int, error) {
	if f.Sort != "" && f.Sort != ChatSortLastActive && f.Sort != ChatSortMessages {
		return nil, 0, fmt.Errorf("sort %q: want %q or %q", f.Sort, ChatSortLastActive, ChatSortMessages)
	}
	if f.Since > 0 && f.Until > 0 && f.Until <= f.Since {
		return nil, 0, fmt.Errorf("until must be after since")
	}
	from := "v_chats c"
	var args []any
	period := f.Period()
	if period {
		pw := []string{"1 = 1"}
		if f.Since > 0 {
			pw = append(pw, "time >= ?")
			args = append(args, f.Since)
		}
		if f.Until > 0 {
			pw = append(pw, "time < ?")
			args = append(args, f.Until)
		}
		from += ` JOIN (SELECT source_id AS pm_source, chat AS pm_chat, count(*) AS period_n, max(time) AS period_last
			FROM v_messages WHERE ` + strings.Join(pw, " AND ") + ` GROUP BY source_id, chat) pm
			ON pm.pm_source = c.source_id AND pm.pm_chat = c.chat`
	}
	where := []string{"1 = 1"}
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if f.SourceID != 0 {
		add("c.source_id = ?", f.SourceID)
	}
	if f.Platform != "" {
		add("c.platform = ?", strings.ToLower(f.Platform))
	}
	if f.Account != "" {
		add("c.account = ?", f.Account)
	}
	if f.Kind != "" {
		add("c.kind = ?", f.Kind)
	}
	if folder := strings.Trim(strings.TrimSpace(f.Folder), "/"); folder != "" {
		add(`(c.folder = ? OR c.folder LIKE ? ESCAPE '\')`, folder, likeEscape(folder)+"/%")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add(`lower(c.display_name || ' ' || c.alias || ' ' || c.contact_name || ' ' || c.chat || ' ' || c.tags || ' ' || c.note) LIKE lower(?) ESCAPE '\'`,
			"%"+likeEscape(q)+"%")
	}
	if !f.IncludeHidden {
		add("c.hidden = 0")
	}
	if f.OutOfScope {
		add("EXISTS (SELECT 1 FROM v_chat_scope x WHERE x.source_id = c.source_id AND x.chat = c.chat AND x.in_scope = 0)")
	}
	if f.InScopeOnly {
		add(notOutOfScopeSQL("c.source_id", "c.chat"))
	}
	cond := strings.Join(where, " AND ")
	var total int
	if err := v.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+from+" WHERE "+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = -1 // SQLite: no limit
	}
	cols, order := "0, 0", "c.last_time DESC"
	if period {
		cols, order = "pm.period_n, pm.period_last", "pm.period_last DESC"
	}
	if f.Sort == ChatSortMessages {
		if period {
			order = "pm.period_n DESC, " + order
		} else {
			order = "c.message_count DESC, " + order
		}
	}
	rows, err := v.DB.QueryContext(ctx, "SELECT "+qualified("c", chatViewCols)+", "+cols+" FROM "+from+" WHERE "+cond+
		" ORDER BY "+order+", c.source_id, c.chat LIMIT ? OFFSET ?", append(args, limit, max(f.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []ChatView{}
	for rows.Next() {
		var n int
		var last int64
		c, err := scanChatView(rows, &n, &last)
		if err != nil {
			return nil, 0, err
		}
		c.PeriodCount, c.PeriodLast = n, last
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// qualified prefixes each of the comma-separated columns cols with alias.
func qualified(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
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
