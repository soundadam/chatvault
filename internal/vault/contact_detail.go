package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Snippet is one recent message from a contact.
type Snippet struct {
	Time     int64
	Chat     string
	ChatName string
	Text     string // one line, cut to about 80 characters
}

// ContactDetail is everything that helps recognise a contact.
type ContactDetail struct {
	Contact
	History []string      // earlier remarks and nicknames, newest first
	Groups  []SharedGroup // group chats it spoke in, most messages first
	Recent  []Snippet     // its last readable messages, newest first
}

// snippetKinds are the parsed kinds whose text says what was written.
const snippetKinds = `'text', 'quote', 'link', 'file', 'forward', 'location', 'card', 'solitaire', 'channels', 'miniprogram'`

// ContactDetail describes one chat or group-only speaker.
func (v *Vault) ContactDetail(ctx context.Context, sourceID int64, username string) (*ContactDetail, error) {
	d := &ContactDetail{}
	c := &d.Contact
	var kind sql.NullString
	var known bool
	dst, finish := contactDest(c, &kind, &c.DirectMessages, &c.First, &c.Last, &known)
	err := v.DB.QueryRowContext(ctx, `
		SELECT c.kind, coalesce(c.message_count, 0), coalesce(c.first_time, 0), coalesce(c.last_time, 0),
		       (c.chat IS NOT NULL OR ct.username IS NOT NULL OR p.chat IS NOT NULL), `+contactCols+`
		FROM (SELECT ? AS source_id, ? AS username) u
		LEFT JOIN chats c ON c.source_id = u.source_id AND c.chat = u.username
		LEFT JOIN contacts ct ON ct.source_id = u.source_id AND ct.username = u.username
		LEFT JOIN chat_prefs p ON p.source_id = u.source_id AND p.chat = u.username`, sourceID, username).
		Scan(dst...)
	if err != nil {
		return nil, err
	}
	c.SourceID, c.Username = sourceID, username
	finish()
	c.Kind = kind.String
	if !kind.Valid {
		c.Kind, c.GroupOnly = "member", true
	}

	groups, err := v.groupActivity(ctx, sourceID, username)
	if err != nil {
		return nil, err
	}
	d.Groups = groups[PrefID{sourceID, username}]
	if !known && len(d.Groups) == 0 {
		return nil, fmt.Errorf("no chat or contact %q in source %d", username, sourceID)
	}
	addGroupActivity(c, d.Groups)

	drift, err := v.legacyDrift(ctx, username)
	if err != nil {
		return nil, err
	}
	c.Drifted = c.Drifted || drift[PrefID{sourceID, username}]
	if c.Collides, err = v.collides(ctx, sourceID, username, c.Name); err != nil {
		return nil, err
	}
	hist, err := v.nameHistory(ctx, "h.source_id = ? AND h.username = ?", sourceID, username)
	if err != nil {
		return nil, err
	}
	d.History = hist[PrefID{sourceID, username}]
	d.Recent, err = v.recent(ctx, d, 5)
	return d, err
}

// collides reports whether another chat, or contact with prefs, in the
// source has the same effective name. Group-only speakers without prefs
// are not looked at (ContactList with IncludeGroupMembers does).
func (v *Vault) collides(ctx context.Context, sourceID int64, username, name string) (bool, error) {
	var n int
	err := v.DB.QueryRowContext(ctx, `
		SELECT count(*) FROM (SELECT chat FROM chats WHERE source_id = ?1 UNION SELECT chat FROM chat_prefs WHERE source_id = ?1) u
		LEFT JOIN contacts ct ON ct.source_id = ?1 AND ct.username = u.chat
		LEFT JOIN chat_prefs p ON p.source_id = ?1 AND p.chat = u.chat
		WHERE u.chat != ?2 AND lower(trim(coalesce(nullif(p.alias, ''), nullif(ct.name, ''), u.chat))) = ?3`,
		sourceID, username, nameKey(name)).Scan(&n)
	return n > 0, err
}

// recent returns the contact's last n readable messages, in its own chat or
// the groups it spoke in, newest first.
func (v *Vault) recent(ctx context.Context, d *ContactDetail, n int) ([]Snippet, error) {
	names := map[string]string{d.Username: d.Name}
	args := []any{d.SourceID, d.Username}
	for _, g := range d.Groups {
		names[g.Chat] = g.Name
		args = append(args, g.Chat)
	}
	args = append(args, d.Username, n)
	rows, err := v.DB.QueryContext(ctx, `
		SELECT m.time, m.chat, p.text FROM messages m JOIN parsed p ON p.message_id = m.id
		WHERE m.source_id = ? AND m.chat IN (?`+strings.Repeat(", ?", len(d.Groups))+`)
		  AND coalesce(m.sender, p.sender) = ? AND p.kind IN (`+snippetKinds+`) AND trim(coalesce(p.text, '')) != ''
		ORDER BY m.time DESC, m.id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snippet
	for rows.Next() {
		var s Snippet
		if err := rows.Scan(&s.Time, &s.Chat, &s.Text); err != nil {
			return nil, err
		}
		s.ChatName = names[s.Chat]
		s.Text = OneLine(s.Text, 80)
		out = append(out, s)
	}
	return out, rows.Err()
}

// OneLine folds s onto one line and cuts it to at most max characters,
// ending a cut with "…".
func OneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

// ResolveContact finds the contact arg names: "<source>:<username>", an
// exact username, else a unique alias, contact name, remark or WeChat ID
// (exact, then ignoring case). Several matches are an error that lists them.
func (v *Vault) ResolveContact(ctx context.Context, arg string) (int64, string, error) {
	return v.ResolveContactIn(ctx, arg, nil)
}

// ResolveContactIn is ResolveContact among the contacts of these sources
// (accounts); none is every source.
func (v *Vault) ResolveContactIn(ctx context.Context, arg string, sources []int64) (int64, string, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return 0, "", errors.New("no contact given")
	}
	if i := strings.IndexByte(arg, ':'); i > 0 {
		if id, err := strconv.ParseInt(arg[:i], 10, 64); err == nil {
			arg2 := arg[i+1:]
			ids, err := v.matchContacts(ctx, sources, "u.source_id = ? AND u.username = ?", id, arg2)
			if err == nil && len(ids) == 1 {
				return ids[0].SourceID, ids[0].Chat, nil
			}
		}
	}
	for _, where := range []string{
		"u.username = ?1",
		"(p.alias = ?1 OR ct.name = ?1 OR ct.remark = ?1 OR ct.alias = ?1)",
		"(lower(p.alias) = lower(?1) OR lower(ct.name) = lower(?1) OR lower(ct.remark) = lower(?1) OR lower(ct.alias) = lower(?1))",
	} {
		ids, err := v.matchContacts(ctx, sources, where, arg)
		if err != nil {
			return 0, "", err
		}
		switch len(ids) {
		case 0:
			continue
		case 1:
			return ids[0].SourceID, ids[0].Chat, nil
		}
		return 0, "", ambiguous(ids, arg)
	}
	// A group-only speaker known only from the messages it sent.
	rows, err := v.DB.QueryContext(ctx, `SELECT DISTINCT m.source_id FROM messages m
		JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat AND c.kind = 'group'
		LEFT JOIN parsed p ON p.message_id = m.id
		WHERE coalesce(m.sender, p.sender) = ? ORDER BY m.source_id`, arg)
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	var srcs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, "", err
		}
		if len(sources) == 0 || slices.Contains(sources, id) {
			srcs = append(srcs, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", err
	}
	switch len(srcs) {
	case 0:
		return v.resolvePartial(ctx, arg, sources)
	case 1:
		return srcs[0], arg, nil
	}
	return 0, "", fmt.Errorf("%q spoke in groups of %d sources (give <source>:<username>)", arg, len(srcs))
}

// resolvePartial is the last resort of ResolveContact: the one contact
// whose alias, name, remark, nickname or username contains arg, ignoring
// case.
func (v *Vault) resolvePartial(ctx context.Context, arg string, sources []int64) (int64, string, error) {
	ids, err := v.matchContacts(ctx, sources, `(instr(lower(p.alias), lower(?1)) > 0 OR instr(lower(ct.name), lower(?1)) > 0
		OR instr(lower(ct.remark), lower(?1)) > 0 OR instr(lower(ct.nickname), lower(?1)) > 0
		OR instr(lower(u.username), lower(?1)) > 0)`, arg)
	switch {
	case err != nil:
		return 0, "", err
	case len(ids) == 1:
		return ids[0].SourceID, ids[0].Chat, nil
	case len(ids) > 1:
		return 0, "", ambiguous(ids, arg)
	}
	return 0, "", fmt.Errorf("no chat or contact matches %q", arg)
}

// ambiguous says which contacts arg matched.
func ambiguous(ids []PrefID, arg string) error {
	var list []string
	for _, id := range ids[:min(len(ids), 8)] {
		list = append(list, fmt.Sprintf("%d:%s", id.SourceID, id.Chat))
	}
	return fmt.Errorf("%d contacts match %q: %s (give <source>:<username>)", len(ids), arg, strings.Join(list, ", "))
}

// matchContacts lists the chats, contacts and prefs rows of sources (none:
// all) matching where; when some of them are chats, only those.
func (v *Vault) matchContacts(ctx context.Context, sources []int64, where string, args ...any) ([]PrefID, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT u.source_id, u.username, EXISTS (SELECT 1 FROM chats c WHERE c.source_id = u.source_id AND c.chat = u.username)
		FROM (SELECT source_id, chat AS username FROM chats UNION SELECT source_id, username FROM contacts
		      UNION SELECT source_id, chat FROM chat_prefs) u
		LEFT JOIN contacts ct ON ct.source_id = u.source_id AND ct.username = u.username
		LEFT JOIN chat_prefs p ON p.source_id = u.source_id AND p.chat = u.username
		WHERE `+where+` ORDER BY u.source_id, u.username`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all, chats []PrefID
	for rows.Next() {
		var id PrefID
		var isChat bool
		if err := rows.Scan(&id.SourceID, &id.Chat, &isChat); err != nil {
			return nil, err
		}
		if len(sources) > 0 && !slices.Contains(sources, id.SourceID) {
			continue
		}
		all = append(all, id)
		if isChat {
			chats = append(chats, id)
		}
	}
	if len(chats) > 0 {
		return chats, rows.Err()
	}
	return all, rows.Err()
}
