package mcp

import (
	"context"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

// ---- list_sources ----

type noArgs struct{}

type sourceOut struct {
	SourceID int64  `json:"source_id"`
	Platform string `json:"platform" jsonschema:"wechat or qq"`
	Account  string `json:"account"`
	Self     string `json:"self,omitempty" jsonschema:"the account's own username: messages from it are the user's own"`
	Chats    int    `json:"chats"`
	Messages int    `json:"messages"`
	LastSync string `json:"last_sync,omitempty" jsonschema:"when the account was last synced (ISO 8601)"`
}

type listSourcesOut struct {
	Sources             []sourceOut `json:"sources"`
	SchemaVersion       int         `json:"schema_version"`
	SearchIndexComplete bool        `json:"search_index_complete" jsonschema:"false: search falls back to slower substring matching"`
}

func (s *Server) sources(ctx context.Context) ([]sourceOut, error) {
	stats, err := s.v.SourceStats(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]sourceOut, 0, len(stats))
	for _, st := range stats {
		out = append(out, sourceOut{
			SourceID: st.ID, Platform: st.Platform, Account: st.Account, Self: st.Self,
			Chats: st.Chats, Messages: st.Messages, LastSync: iso(st.LastRun),
		})
	}
	return out, nil
}

func (s *Server) listSources(ctx context.Context, _ *sdk.CallToolRequest, _ noArgs) (*sdk.CallToolResult, listSourcesOut, error) {
	var out listSourcesOut
	var err error
	if out.Sources, err = s.sources(ctx); err != nil {
		return nil, out, err
	}
	if err := s.v.DB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&out.SchemaVersion); err != nil {
		return nil, out, err
	}
	if out.SearchIndexComplete, err = s.v.SearchIndexComplete(ctx); err != nil {
		return nil, out, err
	}
	return nil, out, nil
}

// sourceMap is every source by id.
func (s *Server) sourceMap(ctx context.Context) (map[int64]vault.Source, error) {
	srcs, err := s.v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[int64]vault.Source, len(srcs))
	for _, src := range srcs {
		m[src.ID] = src
	}
	return m, nil
}

// ---- find_contacts ----

type findContactsIn struct {
	Query               string `json:"query,omitempty" jsonschema:"text to find (case-insensitive substring) in alias, remark, nickname, contact name, WeChat/QQ ID, username, tags, note or folder; empty lists the most active"`
	SourceID            int64  `json:"source_id,omitempty" jsonschema:"only this account (see list_sources)"`
	Platform            string `json:"platform,omitempty" jsonschema:"only this platform: wechat or qq"`
	Account             string `json:"account,omitempty" jsonschema:"only this account, by its account name"`
	Kind                string `json:"kind,omitempty" jsonschema:"only this kind: direct, group, member (speaks only in groups), official, openim, other"`
	IncludeHidden       bool   `json:"include_hidden,omitempty" jsonschema:"also return chats the user hid"`
	ExcludeGroupMembers bool   `json:"exclude_group_members,omitempty" jsonschema:"leave out people who only speak in groups"`
	Limit               int    `json:"limit,omitempty" jsonschema:"results per page: default 20, max 100"`
	Offset              int    `json:"offset,omitempty" jsonschema:"results to skip, for paging"`
}

type sharedGroupOut struct {
	Chat     string `json:"chat"`
	Name     string `json:"name"`
	Messages int    `json:"messages" jsonschema:"messages the person sent there"`
	First    string `json:"first,omitempty"`
	Last     string `json:"last,omitempty"`
}

type identityRef struct {
	SourceID int64  `json:"source_id"`
	Platform string `json:"platform"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Why      string `json:"why" jsonschema:"same_name or same_platform_id"`
}

type contactOut struct {
	SourceID         int64            `json:"source_id"`
	Platform         string           `json:"platform"`
	Account          string           `json:"account"`
	Username         string           `json:"username" jsonschema:"the stable ID: pass it as chat or sender to the other tools"`
	Kind             string           `json:"kind"`
	GroupOnly        bool             `json:"group_only,omitempty" jsonschema:"no chat of its own: only speaks in groups"`
	Name             string           `json:"name" jsonschema:"effective display name: alias, else contact name, else username"`
	Alias            string           `json:"alias,omitempty" jsonschema:"the user's own alias in chatvault"`
	ContactName      string           `json:"contact_name,omitempty"`
	Remark           string           `json:"remark,omitempty"`
	Nickname         string           `json:"nickname,omitempty"`
	PlatformID       string           `json:"platform_id,omitempty" jsonschema:"WeChat ID / QQ number"`
	Folder           string           `json:"folder,omitempty"`
	Tags             []string         `json:"tags,omitempty"`
	Note             string           `json:"note,omitempty"`
	Hidden           bool             `json:"hidden,omitempty"`
	DirectMessages   int              `json:"direct_messages"`
	GroupMessages    int              `json:"group_messages"`
	First            string           `json:"first,omitempty"`
	Last             string           `json:"last,omitempty"`
	MatchedFields    []string         `json:"matched_fields,omitempty"`
	SharedGroups     []sharedGroupOut `json:"shared_groups,omitempty" jsonschema:"group chats the person speaks in, most active first (at most 10)"`
	SharedGroupCount int              `json:"shared_group_count,omitempty"`
	AlsoAs           []identityRef    `json:"also_as,omitempty" jsonschema:"possibly the same person under another username or account"`
}

type findContactsOut struct {
	Contacts   []contactOut `json:"contacts"`
	Total      int          `json:"total"`
	HasMore    bool         `json:"has_more"`
	NextOffset int          `json:"next_offset,omitempty"`
}

// contactFields are the searchable fields of a contact, by output name.
func contactFields(c *vault.Contact) [][2]string {
	return [][2]string{
		{"alias", c.Alias}, {"remark", c.Remark}, {"nickname", c.Nickname},
		{"contact_name", c.UpstreamName}, {"name", c.Name}, {"platform_id", c.PlatformID},
		{"username", c.Username}, {"tags", strings.Join(c.Tags, ",")}, {"note", c.Note},
		{"folder", c.Folder},
	}
}

func (s *Server) findContacts(ctx context.Context, _ *sdk.CallToolRequest, in findContactsIn) (*sdk.CallToolResult, findContactsOut, error) {
	var out findContactsOut
	limit := clampLimit(in.Limit, 20)
	srcs, err := s.sourceMap(ctx)
	if err != nil {
		return nil, out, err
	}
	all, err := s.v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: !in.ExcludeGroupMembers})
	if err != nil {
		return nil, out, err
	}
	groups, err := s.v.GroupActivity(ctx)
	if err != nil {
		return nil, out, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	type match struct {
		c      *vault.Contact
		fields []string
		exact  bool
	}
	var found []match
	for i := range all {
		c := &all[i]
		src := srcs[c.SourceID]
		switch {
		case in.SourceID != 0 && c.SourceID != in.SourceID,
			in.Platform != "" && !strings.EqualFold(src.Platform, in.Platform),
			in.Account != "" && src.Account != in.Account,
			in.Kind != "" && c.Kind != in.Kind,
			c.Hidden && !in.IncludeHidden:
			continue
		}
		m := match{c: c}
		if q != "" {
			for _, f := range contactFields(c) {
				v := strings.ToLower(f[1])
				if v == "" || !strings.Contains(v, q) {
					continue
				}
				if !slices.Contains(m.fields, f[0]) {
					m.fields = append(m.fields, f[0])
				}
				if v == q {
					m.exact = true
				}
				if f[0] == "tags" && slices.ContainsFunc(c.Tags, func(t string) bool { return strings.EqualFold(t, q) }) {
					m.exact = true
				}
			}
			if len(m.fields) == 0 {
				continue
			}
		}
		found = append(found, m)
	}
	// Exact matches first; otherwise ContactList's order (most active first).
	slices.SortStableFunc(found, func(a, b match) int {
		switch {
		case a.exact == b.exact:
			return 0
		case a.exact:
			return -1
		}
		return 1
	})
	out.Total = len(found)
	start := min(max(in.Offset, 0), len(found))
	end := min(start+limit, len(found))
	out.HasMore = end < len(found)
	if out.HasMore {
		out.NextOffset = end
	}

	// Index every contact by name and platform ID, to point at the same
	// person elsewhere.
	byName := map[string][]*vault.Contact{}
	byPID := map[string][]*vault.Contact{}
	for i := range all {
		c := &all[i]
		if k := strings.ToLower(strings.TrimSpace(c.Name)); k != "" && k != strings.ToLower(c.Username) {
			byName[k] = append(byName[k], c)
		}
		if c.PlatformID != "" {
			byPID[strings.ToLower(c.PlatformID)] = append(byPID[strings.ToLower(c.PlatformID)], c)
		}
	}

	out.Contacts = make([]contactOut, 0, end-start)
	for _, m := range found[start:end] {
		c := m.c
		src := srcs[c.SourceID]
		co := contactOut{
			SourceID: c.SourceID, Platform: src.Platform, Account: src.Account,
			Username: c.Username, Kind: c.Kind, GroupOnly: c.GroupOnly, Name: c.Name,
			Alias: c.Alias, ContactName: c.UpstreamName, Remark: c.Remark, Nickname: c.Nickname,
			PlatformID: c.PlatformID, Folder: c.Folder, Tags: c.Tags, Note: c.Note, Hidden: c.Hidden,
			DirectMessages: c.DirectMessages, GroupMessages: c.GroupMessages,
			First: iso(c.First), Last: iso(c.Last), MatchedFields: m.fields,
		}
		gs := groups[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}]
		co.SharedGroupCount = len(gs)
		for _, g := range gs[:min(len(gs), maxSharedGroups)] {
			co.SharedGroups = append(co.SharedGroups, sharedGroupOut{
				Chat: g.Chat, Name: g.Name, Messages: g.Messages, First: iso(g.First), Last: iso(g.Last),
			})
		}
		seen := map[vault.PrefID]bool{{SourceID: c.SourceID, Chat: c.Username}: true}
		add := func(cs []*vault.Contact, why string) {
			for _, o := range cs {
				id := vault.PrefID{SourceID: o.SourceID, Chat: o.Username}
				if seen[id] || len(co.AlsoAs) >= 5 || (o.Hidden && !in.IncludeHidden) {
					continue
				}
				seen[id] = true
				co.AlsoAs = append(co.AlsoAs, identityRef{
					SourceID: o.SourceID, Platform: srcs[o.SourceID].Platform, Username: o.Username, Name: o.Name, Why: why,
				})
			}
		}
		if c.PlatformID != "" {
			add(byPID[strings.ToLower(c.PlatformID)], "same_platform_id")
		}
		if k := strings.ToLower(strings.TrimSpace(c.Name)); k != "" {
			add(byName[k], "same_name")
		}
		out.Contacts = append(out.Contacts, co)
	}
	return nil, out, nil
}

// ---- list_chats ----

type listChatsIn struct {
	SourceID      int64  `json:"source_id,omitempty" jsonschema:"only this account (see list_sources)"`
	Platform      string `json:"platform,omitempty" jsonschema:"only this platform: wechat or qq"`
	Account       string `json:"account,omitempty" jsonschema:"only this account, by its account name"`
	Kind          string `json:"kind,omitempty" jsonschema:"only this kind: direct, group, official, openim, other"`
	Folder        string `json:"folder,omitempty" jsonschema:"only chats in this folder or its subfolders"`
	Query         string `json:"query,omitempty" jsonschema:"case-insensitive substring of the chat's name, alias, contact name, username, tags or note"`
	IncludeHidden bool   `json:"include_hidden,omitempty" jsonschema:"also list chats the user hid"`
	Limit         int    `json:"limit,omitempty" jsonschema:"results per page: default 30, max 100"`
	Offset        int    `json:"offset,omitempty" jsonschema:"results to skip, for paging"`
}

type chatOut struct {
	SourceID     int64    `json:"source_id"`
	Platform     string   `json:"platform"`
	Account      string   `json:"account"`
	Chat         string   `json:"chat" jsonschema:"the chat's username: pass it as chat to the other tools"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Alias        string   `json:"alias,omitempty"`
	ContactName  string   `json:"contact_name,omitempty"`
	Folder       string   `json:"folder,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Note         string   `json:"note,omitempty"`
	Hidden       bool     `json:"hidden,omitempty"`
	MessageCount int      `json:"message_count"`
	First        string   `json:"first,omitempty"`
	Last         string   `json:"last,omitempty"`
}

type listChatsOut struct {
	Chats      []chatOut `json:"chats"`
	Total      int       `json:"total"`
	HasMore    bool      `json:"has_more"`
	NextOffset int       `json:"next_offset,omitempty"`
}

const chatCols = `source_id, platform, account, chat, kind, display_name, alias, contact_name,
	folder, hidden, tags, note, message_count, first_time, last_time`

func scanChat(sc interface{ Scan(...any) error }) (chatOut, error) {
	var c chatOut
	var tags string
	var first, last int64
	err := sc.Scan(&c.SourceID, &c.Platform, &c.Account, &c.Chat, &c.Kind, &c.Name, &c.Alias, &c.ContactName,
		&c.Folder, &c.Hidden, &tags, &c.Note, &c.MessageCount, &first, &last)
	c.Tags = vault.SplitTags(tags)
	c.First, c.Last = iso(first), iso(last)
	return c, err
}

func (s *Server) listChats(ctx context.Context, _ *sdk.CallToolRequest, in listChatsIn) (*sdk.CallToolResult, listChatsOut, error) {
	var out listChatsOut
	limit := clampLimit(in.Limit, 30)
	var where []string
	var args []any
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	add("1 = 1")
	if in.SourceID != 0 {
		add("source_id = ?", in.SourceID)
	}
	if in.Platform != "" {
		add("platform = ?", strings.ToLower(in.Platform))
	}
	if in.Account != "" {
		add("account = ?", in.Account)
	}
	if in.Kind != "" {
		add("kind = ?", in.Kind)
	}
	if f := strings.Trim(strings.TrimSpace(in.Folder), "/"); f != "" {
		add(`(folder = ? OR folder LIKE ? ESCAPE '\')`, f, strings.TrimSuffix(strings.TrimPrefix(likePattern(f), "%"), "%")+"/%")
	}
	if q := strings.TrimSpace(in.Query); q != "" {
		add(`lower(display_name || ' ' || alias || ' ' || contact_name || ' ' || chat || ' ' || tags || ' ' || note) LIKE lower(?) ESCAPE '\'`, likePattern(q))
	}
	if !in.IncludeHidden {
		add("hidden = 0")
	}
	cond := strings.Join(where, " AND ")
	if err := s.v.DB.QueryRowContext(ctx, "SELECT count(*) FROM v_chats WHERE "+cond, args...).Scan(&out.Total); err != nil {
		return nil, out, err
	}
	offset := max(in.Offset, 0)
	rows, err := s.v.DB.QueryContext(ctx, "SELECT "+chatCols+" FROM v_chats WHERE "+cond+
		" ORDER BY last_time DESC, source_id, chat LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, out, err
	}
	defer rows.Close()
	out.Chats = []chatOut{}
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, out, err
		}
		out.Chats = append(out.Chats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, out, err
	}
	if end := offset + len(out.Chats); end < out.Total {
		out.HasMore, out.NextOffset = true, end
	}
	return nil, out, nil
}

// ---- chat resolution ----

// findChats finds the chats a chat argument names: its username exactly, or
// else its display name, alias or contact name ignoring case.
func (s *Server) findChats(ctx context.Context, sourceID int64, chat string) ([]chatOut, error) {
	chat = strings.TrimSpace(chat)
	if chat == "" {
		return nil, fmt.Errorf("chat: give a chat username or name (see list_chats)")
	}
	for _, cond := range []string{
		"chat = ?",
		"(lower(display_name) = lower(?1) OR lower(alias) = lower(?1) OR lower(contact_name) = lower(?1))",
	} {
		args := []any{chat}
		q := "SELECT " + chatCols + " FROM v_chats WHERE " + cond
		if sourceID != 0 {
			q += " AND source_id = ?2"
			args = append(args, sourceID)
		}
		rows, err := s.v.DB.QueryContext(ctx, q+" ORDER BY last_time DESC LIMIT 20", args...)
		if err != nil {
			return nil, err
		}
		var out []chatOut
		for rows.Next() {
			c, err := scanChat(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, fmt.Errorf("no chat %q: find its username with list_chats or find_contacts", chat)
}

// resolveChat is the one chat a chat argument names.
func (s *Server) resolveChat(ctx context.Context, sourceID int64, chat string, includeHidden bool) (chatOut, error) {
	cs, err := s.findChats(ctx, sourceID, chat)
	if err != nil {
		return chatOut{}, err
	}
	if len(cs) > 1 {
		return chatOut{}, ambiguous(chat, cs)
	}
	c := cs[0]
	if c.Hidden && !includeHidden {
		return chatOut{}, fmt.Errorf("chat %q is hidden by the user; pass include_hidden: true only if the user asked about it", chat)
	}
	return c, nil
}

func ambiguous(chat string, cs []chatOut) error {
	var b strings.Builder
	fmt.Fprintf(&b, "chat %q is ambiguous; pass source_id and the chat username:", chat)
	for _, c := range cs {
		fmt.Fprintf(&b, "\n- source_id %d (%s:%s) chat %q: %s, %s, %d messages", c.SourceID, c.Platform, c.Account, c.Chat, c.Name, c.Kind, c.MessageCount)
	}
	return fmt.Errorf("%s", b.String())
}
