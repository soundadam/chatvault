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
	// Sync scope (v_chat_scope): which chats later syncs store.
	SyncScopeMode   string `json:"sync_scope_mode" jsonschema:"all: syncs store every chat but excluded ones; selected: only chats the user included"`
	ExcludedChats   int    `json:"excluded_chats" jsonschema:"chats later syncs leave out (in_scope false): their archive may be incomplete"`
	PendingBackfill int    `json:"pending_backfill" jsonschema:"chats in scope whose older messages the next full sync still has to store"`
	// Curation (sync_scope_kinds + v_chat_scope): what the default retrieval covers.
	KindPolicies     map[string]string `json:"kind_policies,omitempty" jsonschema:"per chat kind (direct, group, openim, official, system, other): all or selected, overriding sync_scope_mode for that kind"`
	ActiveChats      int               `json:"active_chats" jsonschema:"archived chats in the active curated scope: what list_chats, find_contacts and search_messages cover by default"`
	ColdArchiveChats int               `json:"cold_archive_chats" jsonschema:"archived chats out of scope (cold archive): their messages stay, reach them with include_out_of_scope: true"`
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
	scopes, err := s.v.ScopeSummaries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]sourceOut, 0, len(stats))
	for _, st := range stats {
		sc, ok := scopes[st.ID]
		if !ok {
			sc.Mode = vault.ScopeAll
		}
		out = append(out, sourceOut{
			SourceID: st.ID, Platform: st.Platform, Account: st.Account, Self: st.Self,
			Chats: st.Chats, Messages: st.Messages, LastSync: iso(st.LastRun),
			SyncScopeMode: sc.Mode, ExcludedChats: sc.Excluded, PendingBackfill: sc.PendingBackfill,
			ActiveChats: sc.Active, ColdArchiveChats: sc.ColdArchive,
		})
		if len(sc.KindModes) > 0 {
			out[len(out)-1].KindPolicies = sc.KindModes
		}
	}
	return out, nil
}

// narrowed reports whether the source's curated scope leaves chats out.
func (o *sourceOut) narrowed() bool {
	if o.SyncScopeMode == vault.ScopeSelected || o.ExcludedChats > 0 || o.ColdArchiveChats > 0 {
		return true
	}
	for _, m := range o.KindPolicies {
		if m == vault.ScopeSelected {
			return true
		}
	}
	return false
}

// kindPolicies is the source's kind policies as "direct:all, group:selected",
// in vault.ScopeKinds order; "" when there are none.
func (o *sourceOut) kindPolicies() string {
	var parts []string
	for _, k := range vault.ScopeKinds {
		if m := o.KindPolicies[k]; m != "" {
			parts = append(parts, k+":"+m)
		}
	}
	var extra []string // kinds the vault may add later
	for k, m := range o.KindPolicies {
		if !vault.IsScopeKind(k) {
			extra = append(extra, k+":"+m)
		}
	}
	slices.Sort(extra)
	return strings.Join(append(parts, extra...), ", ")
}

func (s *Server) listSources(ctx context.Context, _ *sdk.CallToolRequest, _ noArgs) (*sdk.CallToolResult, listSourcesOut, error) {
	var out listSourcesOut
	var err error
	if out.Sources, err = s.sources(ctx); err != nil {
		return nil, out, err
	}
	if out.SchemaVersion, err = s.v.UserVersion(ctx); err != nil {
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
	Query               string `json:"query,omitempty" jsonschema:"text to find (case-insensitive substring) in alias, remark, nickname, contact name, WeChat/QQ ID, username, tags, note, folder or a former remark/nickname; empty lists the most active"`
	SourceID            int64  `json:"source_id,omitempty" jsonschema:"only this account (see list_sources)"`
	Platform            string `json:"platform,omitempty" jsonschema:"only this platform: wechat or qq"`
	Account             string `json:"account,omitempty" jsonschema:"only this account, by its account name"`
	Kind                string `json:"kind,omitempty" jsonschema:"only this kind: direct, group, member (speaks only in groups), official, openim, other"`
	IncludeHidden       bool   `json:"include_hidden,omitempty" jsonschema:"also return chats the user hid"`
	IncludeOutOfScope   bool   `json:"include_out_of_scope,omitempty" jsonschema:"also return people and chats outside the active curated scope (the cold archive), and count groups out of scope in shared_groups; set it only when the user asks about the cold archive or nothing in scope fits"`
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
	InScope          bool             `json:"in_scope" jsonschema:"false: outside the active curated scope (cold archive; only returned with include_out_of_scope): later syncs leave its chat out, so its archive may be incomplete"`
	DirectMessages   int              `json:"direct_messages"`
	GroupMessages    int              `json:"group_messages"`
	First            string           `json:"first,omitempty"`
	Last             string           `json:"last,omitempty"`
	FormerNames      []string         `json:"former_names,omitempty" jsonschema:"earlier remarks and nicknames the platform showed for this person, newest first (at most 10)"`
	MatchedFields    []string         `json:"matched_fields,omitempty" jsonschema:"the fields query matched; former_names when it matched a name the person had before"`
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
	// By default only the active curated set: the vault leaves cold chats,
	// their group activity and people who only speak in cold groups out.
	all, err := s.v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: !in.ExcludeGroupMembers, InScopeOnly: !in.IncludeOutOfScope})
	if err != nil {
		return nil, out, err
	}
	// active is the identities the curated query returns, to mark the
	// others in_scope: false; nil means all of them are active.
	var active map[vault.PrefID]bool
	if in.IncludeOutOfScope {
		cur, err := s.v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: !in.ExcludeGroupMembers, InScopeOnly: true})
		if err != nil {
			return nil, out, err
		}
		active = make(map[vault.PrefID]bool, len(cur))
		for _, c := range cur {
			active[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}] = true
		}
	}
	inScope := func(c *vault.Contact) bool {
		return active == nil || active[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}]
	}
	groups, err := s.v.GroupActivity(ctx)
	if err != nil {
		return nil, out, err
	}
	if !in.IncludeOutOfScope {
		if groups, err = s.inScopeGroups(ctx, groups); err != nil {
			return nil, out, err
		}
	}
	former, err := s.v.NameHistory(ctx)
	if err != nil {
		return nil, out, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	type match struct {
		c      *vault.Contact
		fields []string
		exact  bool
		// formerOnly: only a former name matched; these come after every
		// match on a current field, so earlier pages stay as they were.
		formerOnly bool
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
			if slices.ContainsFunc(former[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}], func(n string) bool {
				return strings.Contains(strings.ToLower(n), q)
			}) {
				m.formerOnly = len(m.fields) == 0
				m.fields = append(m.fields, "former_names")
			}
			if len(m.fields) == 0 {
				continue
			}
		}
		found = append(found, m)
	}
	// Exact matches first, matches on former names only last; otherwise
	// ContactList's order (most active first).
	rank := func(m match) int {
		switch {
		case m.exact:
			return 0
		case m.formerOnly:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(found, func(a, b match) int { return rank(a) - rank(b) })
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
			PlatformID: c.PlatformID, Folder: c.Folder, Tags: c.Tags, Note: c.Note, Hidden: c.Hidden, InScope: inScope(c),
			DirectMessages: c.DirectMessages, GroupMessages: c.GroupMessages,
			First: iso(c.First), Last: iso(c.Last), MatchedFields: m.fields,
		}
		id := vault.PrefID{SourceID: c.SourceID, Chat: c.Username}
		fn := former[id]
		co.FormerNames = fn[:min(len(fn), maxFormerNames)]
		gs := groups[id]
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
				// all holds only the active curated set unless
				// include_out_of_scope, so cold identities stay out too.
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

// inScopeGroups drops the groups out of scope (cold archive) from each
// person's group activity, and people left with none.
func (s *Server) inScopeGroups(ctx context.Context, groups map[vault.PrefID][]vault.SharedGroup) (map[vault.PrefID][]vault.SharedGroup, error) {
	var ids []vault.PrefID
	seen := map[vault.PrefID]bool{}
	for id, gs := range groups {
		for _, g := range gs {
			gid := vault.PrefID{SourceID: id.SourceID, Chat: g.Chat}
			if !seen[gid] {
				seen[gid] = true
				ids = append(ids, gid)
			}
		}
	}
	scopes, err := s.v.ChatScopes(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[vault.PrefID][]vault.SharedGroup, len(groups))
	for id, gs := range groups {
		var keep []vault.SharedGroup
		for _, g := range gs {
			// A group v_chat_scope does not know counts as in scope.
			if sc, ok := scopes[vault.PrefID{SourceID: id.SourceID, Chat: g.Chat}]; !ok || sc.InScope {
				keep = append(keep, g)
			}
		}
		if len(keep) > 0 {
			out[id] = keep
		}
	}
	return out, nil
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
	Since         any    `json:"since,omitempty" jsonschema:"only chats with messages from this time on (inclusive): ISO 8601 or unix seconds; adds period_messages"`
	Until         any    `json:"until,omitempty" jsonschema:"only chats with messages before this time (exclusive; a date means the end of that day); adds period_messages"`
	Sort          string `json:"sort,omitempty" jsonschema:"last_active (default: most recently active first, within since/until when given) or messages (most messages first, counting only since/until when given)"`
	// OutOfScopeOnly lists the chats later syncs leave out.
	OutOfScopeOnly bool `json:"out_of_scope_only,omitempty" jsonschema:"only chats outside the active curated scope (the cold archive, in_scope false): their archive may be incomplete"`
	// IncludeOutOfScope lists the cold archive along with the active set.
	IncludeOutOfScope bool `json:"include_out_of_scope,omitempty" jsonschema:"also list chats outside the active curated scope (the cold archive, in_scope false); by default only chats in scope are listed"`
	Limit             int  `json:"limit,omitempty" jsonschema:"results per page: default 30, max 100"`
	Offset            int  `json:"offset,omitempty" jsonschema:"results to skip, for paging"`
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
	// Sync scope (v_chat_scope).
	InScope   bool   `json:"in_scope" jsonschema:"false: later syncs leave this chat out, so its archive may be incomplete (only previously archived messages)"`
	ScopeMark string `json:"scope_mark,omitempty" jsonschema:"include or exclude: the user's sync-scope mark on the chat"`
	Skipped   bool   `json:"skipped,omitempty" jsonschema:"an earlier sync left messages of this chat out; if in scope, the next full sync stores them"`
	// With since/until: the chat's messages within the period.
	PeriodMessages int    `json:"period_messages,omitempty" jsonschema:"with since/until: the chat's messages within that period"`
	PeriodLast     string `json:"period_last,omitempty" jsonschema:"with since/until: its newest message within that period"`
}

type listChatsOut struct {
	Chats      []chatOut `json:"chats"`
	Total      int       `json:"total"`
	HasMore    bool      `json:"has_more"`
	NextOffset int       `json:"next_offset,omitempty"`
}

// chatOf is a v_chats row as the tools return it.
func chatOf(c *vault.ChatView) chatOut {
	return chatOut{
		SourceID: c.SourceID, Platform: c.Platform, Account: c.Account, Chat: c.Chat.Chat, Name: c.Name(),
		Kind: c.Kind, Alias: c.Alias, ContactName: c.ContactName, Folder: c.Folder, Tags: c.Tags, Note: c.Note,
		Hidden: c.Hidden, MessageCount: c.Count, First: iso(c.First), Last: iso(c.Last),
		InScope: true, PeriodMessages: c.PeriodCount, PeriodLast: iso(c.PeriodLast),
	}
}

// withScope fills in the chats' sync scope from v_chat_scope; a chat it
// does not know stays in scope.
func (s *Server) withScope(ctx context.Context, cs []chatOut) error {
	if len(cs) == 0 {
		return nil
	}
	ids := make([]vault.PrefID, len(cs))
	for i, c := range cs {
		ids[i] = vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}
	}
	scopes, err := s.v.ChatScopes(ctx, ids)
	if err != nil {
		return err
	}
	for i := range cs {
		if sc, ok := scopes[ids[i]]; ok {
			cs[i].InScope, cs[i].ScopeMark, cs[i].Skipped = sc.InScope, sc.Mark, sc.Skipped
		}
	}
	return nil
}

func (s *Server) listChats(ctx context.Context, _ *sdk.CallToolRequest, in listChatsIn) (*sdk.CallToolResult, listChatsOut, error) {
	var out listChatsOut
	limit, offset := clampLimit(in.Limit, 30), max(in.Offset, 0)
	f := vault.ChatFilter{
		SourceID: in.SourceID, Platform: in.Platform, Account: in.Account, Kind: in.Kind, Folder: in.Folder,
		Query: in.Query, IncludeHidden: in.IncludeHidden, Sort: strings.ToLower(strings.TrimSpace(in.Sort)),
		OutOfScope: in.OutOfScopeOnly, Limit: limit, Offset: offset,
		// By default the agent sees the active curated set only.
		InScopeOnly: !in.IncludeOutOfScope && !in.OutOfScopeOnly,
	}
	var err error
	if f.Since, err = parseTime(in.Since, false); err != nil {
		return nil, out, err
	}
	if f.Until, err = parseTime(in.Until, true); err != nil {
		return nil, out, err
	}
	chats, total, err := s.v.ListChats(ctx, f)
	if err != nil {
		return nil, out, fmt.Errorf("list_chats: %w", err)
	}
	out.Total = total
	out.Chats = make([]chatOut, 0, len(chats))
	for i := range chats {
		out.Chats = append(out.Chats, chatOf(&chats[i]))
	}
	if err := s.withScope(ctx, out.Chats); err != nil {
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
	cs, err := s.v.FindChats(ctx, sourceID, chat)
	if err != nil {
		return nil, err
	}
	if len(cs) > 0 {
		out := make([]chatOut, len(cs))
		for i := range cs {
			out[i] = chatOf(&cs[i])
		}
		return out, s.withScope(ctx, out)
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
