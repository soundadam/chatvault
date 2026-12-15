package vault

import (
	"context"
	"slices"
	"strings"
)

// Contact is one person, group or account the user can name: a chat of the
// vault, or a group-only speaker (someone who only ever spoke in group
// chats), with the upstream contact fields, the user's prefs and activity.
type Contact struct {
	SourceID     int64    `json:"source_id"`
	Username     string   `json:"username"`
	Kind         string   `json:"kind"`                    // the chat's kind (direct, group, official, openim, other); "member" for group-only speakers
	GroupOnly    bool     `json:"group_only,omitempty"`    // no chat of its own: only speaks in group chats
	Name         string   `json:"name"`                    // effective display name: alias, else contacts.name, else username
	UpstreamName string   `json:"upstream_name,omitempty"` // contacts.name
	Remark       string   `json:"remark,omitempty"`        // contacts.remark
	Nickname     string   `json:"nickname,omitempty"`      // contacts.nickname
	PlatformID   string   `json:"platform_id,omitempty"`   // contacts.alias: the WeChat ID
	Alias        string   `json:"alias,omitempty"`
	Folder       string   `json:"folder,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Note         string   `json:"note,omitempty"`
	Hidden       bool     `json:"hidden,omitempty"`
	ReviewedName string   `json:"reviewed_name,omitempty"`
	ReviewedAt   int64    `json:"reviewed_at,omitempty"` // unix seconds; 0 if never reviewed
	// DirectMessages is the message count of its own chat (for a group
	// chat, all of its messages); GroupMessages is how many it sent in
	// group chats. First and Last span both.
	DirectMessages int   `json:"direct_messages"`
	GroupMessages  int   `json:"group_messages"`
	First          int64 `json:"first,omitempty"`
	Last           int64 `json:"last,omitempty"`
	// Drifted: the upstream name moved on since it was last reviewed (see
	// docs/data-model.md, "Contacts").
	Drifted bool `json:"drifted,omitempty"`
	// Collides: another username in the same source, among the contacts
	// listed with it, has the same effective name (ignoring case and
	// surrounding space).
	Collides bool `json:"collides,omitempty"`
}

// Messages is the contact's total activity: its own chat plus what it sent
// in group chats.
func (c *Contact) Messages() int { return c.DirectMessages + c.GroupMessages }

// ContactQuery selects what ContactList returns.
type ContactQuery struct {
	// IncludeGroupMembers adds group-only speakers: senders in group chats
	// that have no chat of their own (not the account itself), and contacts
	// without a chat that have prefs, such as an alias set on a member.
	IncludeGroupMembers bool
	// InScopeOnly keeps the active curated set: chats out of scope
	// (v_chat_scope in_scope 0) are left out, group activity counts only
	// groups in scope, and a group-only speaker stays if they spoke in one of
	// those or have prefs and are not out of scope themselves.
	InScopeOnly bool
}

// SharedGroup is a group chat a contact spoke in.
type SharedGroup struct {
	Chat     string `json:"chat"`
	Name     string `json:"name"`     // the group's effective name
	Messages int    `json:"messages"` // messages the contact sent there
	First    int64  `json:"first"`
	Last     int64  `json:"last"`
}

// contactCols reads a contact's upstream fields and prefs; the query must
// name the contacts row ct and the chat_prefs row p.
const contactCols = `coalesce(ct.name, ''), coalesce(ct.remark, ''), coalesce(ct.nickname, ''),
	coalesce(ct.alias, ''), coalesce(p.alias, ''), coalesce(p.folder, ''), coalesce(p.hidden, 0),
	coalesce(p.tags, ''), coalesce(p.note, ''), coalesce(p.reviewed_name, ''), coalesce(p.reviewed_at, 0),
	(p.reviewed_at IS NOT NULL AND coalesce(ct.name, '') != coalesce(p.reviewed_name, ''))`

// contactDest is the Scan destination for lead followed by contactCols;
// call finish once the row is scanned.
func contactDest(c *Contact, lead ...any) (dst []any, finish func()) {
	var tags string
	dst = append(lead, &c.UpstreamName, &c.Remark, &c.Nickname, &c.PlatformID, &c.Alias, &c.Folder,
		&c.Hidden, &tags, &c.Note, &c.ReviewedName, &c.ReviewedAt, &c.Drifted)
	return dst, func() {
		c.Tags = SplitTags(tags)
		c.Name = firstNonEmpty(c.Alias, c.UpstreamName, c.Username)
	}
}

func scanContact(s interface{ Scan(...any) error }, c *Contact, lead ...any) error {
	dst, finish := contactDest(c, lead...)
	if err := s.Scan(dst...); err != nil {
		return err
	}
	finish()
	return nil
}

// ContactList lists chats and, if asked, group-only speakers, most active
// (own chat plus group messages) first; ties go by source and username.
func (v *Vault) ContactList(ctx context.Context, q ContactQuery) ([]Contact, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT c.source_id, c.chat, c.kind, c.message_count, coalesce(c.first_time, 0), coalesce(c.last_time, 0),
		       `+contactCols+`
		FROM chats c
		LEFT JOIN contacts ct ON ct.source_id = c.source_id AND ct.username = c.chat
		LEFT JOIN chat_prefs p ON p.source_id = c.source_id AND p.chat = c.chat`)
	if err != nil {
		return nil, err
	}
	var out []Contact
	isChat := map[PrefID]bool{}
	for rows.Next() {
		var c Contact
		if err := scanContact(rows, &c, &c.SourceID, &c.Username, &c.Kind, &c.DirectMessages, &c.First, &c.Last); err != nil {
			rows.Close()
			return nil, err
		}
		isChat[PrefID{c.SourceID, c.Username}] = true
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	groups, err := v.GroupActivity(ctx)
	if err != nil {
		return nil, err
	}
	var cold map[PrefID]bool
	if q.InScopeOnly {
		if cold, err = v.outOfScopeChats(ctx); err != nil {
			return nil, err
		}
		out = slices.DeleteFunc(out, func(c Contact) bool { return cold[PrefID{c.SourceID, c.Username}] })
		for id, gs := range groups {
			gs = slices.DeleteFunc(gs, func(g SharedGroup) bool { return cold[PrefID{id.SourceID, g.Chat}] })
			if len(gs) == 0 {
				delete(groups, id)
			} else {
				groups[id] = gs
			}
		}
	}
	if q.IncludeGroupMembers {
		members, err := v.groupOnly(ctx, groups, isChat)
		if err != nil {
			return nil, err
		}
		members = slices.DeleteFunc(members, func(c Contact) bool { return cold[PrefID{c.SourceID, c.Username}] })
		out = append(out, members...)
	}

	drift, err := v.legacyDrift(ctx, "")
	if err != nil {
		return nil, err
	}
	names := map[PrefID]int{}
	for i := range out {
		c := &out[i]
		id := PrefID{c.SourceID, c.Username}
		addGroupActivity(c, groups[id])
		if drift[id] {
			c.Drifted = true
		}
		names[PrefID{c.SourceID, nameKey(c.Name)}]++
	}
	for i := range out {
		c := &out[i]
		c.Collides = names[PrefID{c.SourceID, nameKey(c.Name)}] > 1
	}
	slices.SortStableFunc(out, func(a, b Contact) int {
		if d := b.Messages() - a.Messages(); d != 0 {
			return d
		}
		if a.SourceID != b.SourceID {
			return int(a.SourceID - b.SourceID)
		}
		return strings.Compare(a.Username, b.Username)
	})
	return out, nil
}

// outOfScopeChats is every chat v_chat_scope has out of scope (in_scope 0).
func (v *Vault) outOfScopeChats(ctx context.Context) (map[PrefID]bool, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT source_id, chat FROM v_chat_scope WHERE in_scope = 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[PrefID]bool{}
	for rows.Next() {
		var id PrefID
		if err := rows.Scan(&id.SourceID, &id.Chat); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// groupOnly lists the group-only speakers: senders in groups and contacts
// with prefs that have no chat of their own, leaving out the account itself.
func (v *Vault) groupOnly(ctx context.Context, groups map[PrefID][]SharedGroup, isChat map[PrefID]bool) ([]Contact, error) {
	self, err := v.selves(ctx)
	if err != nil {
		return nil, err
	}
	platforms, err := v.sourcePlatforms(ctx)
	if err != nil {
		return nil, err
	}
	skip := func(id PrefID) bool {
		return isChat[id] || id.Chat == "" || id.Chat == self[id.SourceID] || IsGroupID(platforms[id.SourceID], id.Chat)
	}
	// Every contact or prefs row without a chat; those that never spoke in
	// a group and have no prefs are dropped below.
	rows, err := v.DB.QueryContext(ctx, `
		SELECT u.source_id, u.username, p.chat IS NOT NULL, `+contactCols+`
		FROM (SELECT source_id, username FROM contacts UNION SELECT source_id, chat FROM chat_prefs) u
		LEFT JOIN contacts ct ON ct.source_id = u.source_id AND ct.username = u.username
		LEFT JOIN chat_prefs p ON p.source_id = u.source_id AND p.chat = u.username
		WHERE NOT EXISTS (SELECT 1 FROM chats c WHERE c.source_id = u.source_id AND c.chat = u.username)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	seen := map[PrefID]bool{}
	for rows.Next() {
		var c Contact
		var hasPrefs bool
		if err := scanContact(rows, &c, &c.SourceID, &c.Username, &hasPrefs); err != nil {
			return nil, err
		}
		id := PrefID{c.SourceID, c.Username}
		if skip(id) || (!hasPrefs && len(groups[id]) == 0) {
			continue
		}
		c.Kind, c.GroupOnly = "member", true
		seen[id] = true
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Speakers the contact list never had.
	for id := range groups {
		if !seen[id] && !skip(id) {
			out = append(out, Contact{SourceID: id.SourceID, Username: id.Chat, Name: id.Chat, Kind: "member", GroupOnly: true})
		}
	}
	return out, nil
}

// GroupActivity maps each sender in group chats (by source and username)
// to the groups they spoke in, most messages first. Messages without a
// known sender and the groups' own usernames are left out.
func (v *Vault) GroupActivity(ctx context.Context) (map[PrefID][]SharedGroup, error) {
	return v.groupActivity(ctx, 0, "")
}

// groupActivity is GroupActivity for one sender, or every one with
// username "".
func (v *Vault) groupActivity(ctx context.Context, sourceID int64, username string) (map[PrefID][]SharedGroup, error) {
	filter := ""
	var args []any
	if username != "" {
		filter = " AND m.source_id = ? AND coalesce(m.sender, p.sender) = ?"
		args = append(args, sourceID, username)
	}
	rows, err := v.DB.QueryContext(ctx, `
		SELECT a.source_id, s.platform, a.u, a.chat, a.n, a.first, a.last,
		       coalesce(nullif(gp.alias, ''), nullif(gc.name, ''), a.chat)
		FROM (
			SELECT m.source_id, coalesce(m.sender, p.sender) AS u, m.chat, count(*) AS n, min(m.time) AS first, max(m.time) AS last
			FROM chats c
			JOIN messages m ON m.source_id = c.source_id AND m.chat = c.chat
			LEFT JOIN parsed p ON p.message_id = m.id
			WHERE c.kind = 'group' AND coalesce(m.sender, p.sender, '') != ''`+filter+`
			GROUP BY m.source_id, coalesce(m.sender, p.sender), m.chat
		) a
		JOIN sources s ON s.id = a.source_id
		LEFT JOIN contacts gc ON gc.source_id = a.source_id AND gc.username = a.chat
		LEFT JOIN chat_prefs gp ON gp.source_id = a.source_id AND gp.chat = a.chat
		ORDER BY a.n DESC, a.last DESC, a.chat`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[PrefID][]SharedGroup{}
	for rows.Next() {
		var id PrefID
		var platform string
		var g SharedGroup
		if err := rows.Scan(&id.SourceID, &platform, &id.Chat, &g.Chat, &g.Messages, &g.First, &g.Last, &g.Name); err != nil {
			return nil, err
		}
		if IsGroupID(platform, id.Chat) {
			continue
		}
		out[id] = append(out[id], g)
	}
	return out, rows.Err()
}

// addGroupActivity adds what c sent in groups to its counts and span.
func addGroupActivity(c *Contact, gs []SharedGroup) {
	for _, g := range gs {
		c.GroupMessages += g.Messages
		if c.First == 0 || (g.First != 0 && g.First < c.First) {
			c.First = g.First
		}
		if g.Last > c.Last {
			c.Last = g.Last
		}
	}
}

// selves maps each source to the account's own username.
func (v *Vault) selves(ctx context.Context) (map[int64]string, error) {
	srcs, err := v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, s := range srcs {
		out[s.ID] = s.Self
	}
	return out, nil
}

// sourcePlatforms maps each source ID to its platform name.
func (v *Vault) sourcePlatforms(ctx context.Context) (map[int64]string, error) {
	srcs, err := v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, s := range srcs {
		out[s.ID] = s.Platform
	}
	return out, nil
}

func nameKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
