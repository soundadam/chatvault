package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

// attachmentBrief summarises an attachment inside a message.
type attachmentBrief struct {
	ID       int64  `json:"id" jsonschema:"attachment_id for get_attachment"`
	Role     string `json:"role" jsonschema:"image, video, file, voice, thumb"`
	Variant  string `json:"variant,omitempty"`
	Status   string `json:"status" jsonschema:"stored (archived in the vault), pending or missing"`
	Filename string `json:"filename,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// messageOut is one message as the tools return it.
type messageOut struct {
	ID         int64             `json:"id" jsonschema:"message id: around_message_id for get_messages, message_id for get_attachment"`
	SourceID   int64             `json:"source_id,omitempty"`
	Platform   string            `json:"platform,omitempty"`
	Chat       string            `json:"chat,omitempty"`
	ChatName   string            `json:"chat_name,omitempty"`
	ChatKind   string            `json:"chat_kind,omitempty"`
	Time       string            `json:"time" jsonschema:"local time, ISO 8601"`
	TS         int64             `json:"ts" jsonschema:"unix seconds"`
	Sender     string            `json:"sender,omitempty"`
	SenderName string            `json:"sender_name,omitempty"`
	Self       bool              `json:"self,omitempty" jsonschema:"sent by the account owner (the user)"`
	Kind       string            `json:"kind" jsonschema:"text, image, file, link, quote, voice, video, system, ..."`
	Text       string            `json:"text"`
	Truncated  bool              `json:"truncated,omitempty" jsonschema:"text was cut to max_chars; ask again with a larger max_chars for all of it"`
	Snippet    string            `json:"snippet,omitempty" jsonschema:"the text around the first match, when text was cut"`
	Recalled   bool              `json:"recalled,omitempty" jsonschema:"the sender recalled (unsent) it: mark it [recalled] when quoting"`
	Attach     []attachmentBrief `json:"attachments,omitempty"`
	Data       any               `json:"data,omitempty" jsonschema:"the parsed message's structured fields (include_data)"`
	DataCut    bool              `json:"data_omitted,omitempty" jsonschema:"data was too large to include"`
}

// enrich adds recalled state and attachments to messages, by id.
func (s *Server) enrich(ctx context.Context, msgs []messageOut, recalled bool) error {
	if len(msgs) == 0 {
		return nil
	}
	ids := make([]int64, len(msgs))
	at := make(map[int64]int, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
		at[m.ID] = i
	}
	if recalled {
		rec, err := s.v.RecalledMessages(ctx, ids)
		if err != nil {
			return err
		}
		for id := range rec {
			msgs[at[id]].Recalled = true
		}
	}
	atts, err := s.v.AttachmentsForMessages(ctx, ids)
	if err != nil {
		return err
	}
	for i := range msgs {
		for _, a := range atts[msgs[i].ID] {
			msgs[i].Attach = append(msgs[i].Attach, attachmentBrief{
				ID: a.ID, Role: a.Role, Variant: a.Variant, Status: a.Status, Filename: a.Filename, Size: a.Size,
			})
		}
	}
	return nil
}

// ---- search_messages ----

type searchIn struct {
	Query         string   `json:"query,omitempty" jsonschema:"space-separated terms that must all occur in the text or an attachment's filename (substring, case-insensitive); needs role or has_media when empty"`
	SourceID      int64    `json:"source_id,omitempty" jsonschema:"only this account (see list_sources)"`
	Platform      string   `json:"platform,omitempty" jsonschema:"only this platform: wechat or qq"`
	Account       string   `json:"account,omitempty" jsonschema:"only this account, by its account name"`
	Chat          string   `json:"chat,omitempty" jsonschema:"only this chat: its username, or its exact name or alias"`
	ChatKinds     []string `json:"chat_kinds,omitempty" jsonschema:"only these chat kinds: direct, group, official, openim, other"`
	MsgKinds      []string `json:"msg_kinds,omitempty" jsonschema:"only these message kinds: text, file, link, quote, image, voice, video, sticker, forward, system, mixed (one message with several media, e.g. QQ text+images+file; see data.elements), ..."`
	Sender        string   `json:"sender,omitempty" jsonschema:"only from this sender: username, alias or contact name, or me for the user"`
	Role          string   `json:"role,omitempty" jsonschema:"only messages with an attachment of this role: image, video, file, voice"`
	HasMedia      bool     `json:"has_media,omitempty" jsonschema:"only messages with a file archived in the vault"`
	Since         any      `json:"since,omitempty" jsonschema:"from this time on (inclusive): ISO 8601 or unix seconds"`
	Until         any      `json:"until,omitempty" jsonschema:"before this time (exclusive; a date means the end of that day): ISO 8601 or unix seconds"`
	IncludeHidden bool     `json:"include_hidden,omitempty" jsonschema:"also search chats the user hid"`
	// IncludeOutOfScope searches the cold archive too.
	IncludeOutOfScope bool `json:"include_out_of_scope,omitempty" jsonschema:"also search chats outside the active curated scope (the cold archive); by default only chats in scope are searched. Set it only when the user asks about such a chat or the past it holds"`
	Limit             int  `json:"limit,omitempty" jsonschema:"results per page: default 20, max 100"`
	Offset            int  `json:"offset,omitempty" jsonschema:"results to skip, for paging"`
	MaxChars          int  `json:"max_chars,omitempty" jsonschema:"characters of text per message: default 500, max 4000"`
}

type searchOut struct {
	Messages   []messageOut `json:"messages"`
	HasMore    bool         `json:"has_more"`
	NextOffset int          `json:"next_offset,omitempty"`
	Note       string       `json:"note,omitempty"`
}

func (s *Server) searchMessages(ctx context.Context, _ *sdk.CallToolRequest, in searchIn) (*sdk.CallToolResult, searchOut, error) {
	var out searchOut
	limit := clampLimit(in.Limit, 20)
	maxChars := clampChars(in.MaxChars)
	q := vault.SearchQuery{
		Query: in.Query, SourceID: in.SourceID, Platform: strings.ToLower(in.Platform), Account: in.Account,
		ChatKinds: in.ChatKinds, MsgKinds: in.MsgKinds, Sender: strings.TrimSpace(in.Sender),
		Role: in.Role, HasMedia: in.HasMedia, IncludeHidden: in.IncludeHidden,
		InScopeOnly: !in.IncludeOutOfScope, // the active curated set by default
		Limit:       limit + 1, Offset: max(in.Offset, 0),
	}
	cold := false // the chat asked for is in the cold archive and not searched
	var err error
	if q.Since, err = parseTime(in.Since, false); err != nil {
		return nil, out, err
	}
	if q.Until, err = parseTime(in.Until, true); err != nil {
		return nil, out, err
	}
	if in.Chat != "" {
		cs, err := s.findChats(ctx, in.SourceID, in.Chat)
		if err != nil {
			return nil, out, err
		}
		// One username in several accounts searches them all; different
		// chats sharing a name need narrowing down.
		if slices.ContainsFunc(cs, func(c chatOut) bool { return c.Chat != cs[0].Chat }) {
			return nil, out, ambiguous(in.Chat, cs)
		}
		q.Chat = cs[0].Chat
		if len(cs) == 1 && cs[0].Hidden && !in.IncludeHidden {
			out.Note = "that chat is hidden by the user: pass include_hidden: true only if the user asked about it"
		}
		if slices.ContainsFunc(cs, func(c chatOut) bool { return !c.InScope }) {
			if in.IncludeOutOfScope {
				out.Note = joinNotes(out.Note, outOfScopeNote)
			} else {
				cold = true
				out.Note = joinNotes(out.Note, coldArchiveNote)
			}
		}
	}
	hits, err := s.v.Search(ctx, q)
	if errors.Is(err, vault.ErrEmptySearch) {
		return nil, out, fmt.Errorf("search_messages: give query terms, or role or has_media")
	}
	if err != nil {
		return nil, out, err
	}
	if len(hits) > limit {
		hits = hits[:limit]
		out.HasMore, out.NextOffset = true, q.Offset+limit
	}
	out.Messages = make([]messageOut, 0, len(hits))
	for _, h := range hits {
		m := messageOut{
			ID: h.MessageID, SourceID: h.SourceID, Platform: h.Platform, Chat: h.Chat, ChatName: h.ChatName,
			ChatKind: h.ChatKind, Time: iso(h.Time), TS: h.Time, Sender: h.Sender, SenderName: h.SenderName,
			Self: h.Self, Kind: h.MsgKind,
		}
		if m.Text, m.Truncated = clip(h.Text, maxChars); m.Truncated {
			// The text around the first match, within the same budget.
			m.Snippet = vault.SearchSnippet(h.Text, vault.SearchTerms(in.Query), min(maxChars, 200))
		}
		out.Messages = append(out.Messages, m)
	}
	if err := s.enrich(ctx, out.Messages, true); err != nil {
		return nil, out, err
	}
	if len(out.Messages) == 0 && !strings.Contains(out.Note, "hidden") && !cold {
		out.Note = joinNotes(out.Note, "no matches: try fewer or shorter terms, another spelling, or drop filters")
		if !in.IncludeOutOfScope && in.Chat == "" {
			hasCold, err := s.hasColdArchive(ctx)
			if err != nil {
				return nil, out, err
			}
			if hasCold {
				out.Note = joinNotes(out.Note, coldArchiveSearchNote)
			}
		}
	}
	return nil, out, nil
}

// hasColdArchive reports whether any account has archived chats outside
// the active curated scope.
func (s *Server) hasColdArchive(ctx context.Context) (bool, error) {
	scopes, err := s.v.ScopeSummaries(ctx)
	if err != nil {
		return false, err
	}
	for _, sc := range scopes {
		if sc.ColdArchive > 0 {
			return true, nil
		}
	}
	return false, nil
}

// outOfScopeNote warns that a chat's archive may be incomplete: it is in
// the cold archive, read on purpose.
const outOfScopeNote = "note: this chat is in the cold archive (currently excluded from sync scope, outside the active curated scope); results only cover previously archived messages, so tell the user the archive may be incomplete"

// coldArchiveNote: search_messages left a named chat out because it is in
// the cold archive, so an empty result does not mean it was never said.
const coldArchiveNote = "that chat is outside the active curated scope (cold archive): pass include_out_of_scope: true if the user asked about it"

// coldArchiveSearchNote: a search found nothing in the active curated set
// while a cold archive exists.
const coldArchiveSearchNote = "only the active curated scope was searched; the cold archive (chats out of scope) was not: pass include_out_of_scope: true if the user asked about the past or a chat outside it"

// joinNotes joins non-empty notes with "; ".
func joinNotes(notes ...string) string {
	var out []string
	for _, n := range notes {
		if n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "; ")
}

// ---- get_messages ----

type getMessagesIn struct {
	SourceID        int64  `json:"source_id,omitempty" jsonschema:"the chat's account; needed only when the chat name is ambiguous"`
	Chat            string `json:"chat,omitempty" jsonschema:"the chat: its username, or its exact name or alias; optional with around_message_id"`
	AroundMessageID int64  `json:"around_message_id,omitempty" jsonschema:"read the messages around this one (from search_messages)"`
	Before          *int   `json:"before,omitempty" jsonschema:"with around_message_id: messages before it, default 20"`
	After           *int   `json:"after,omitempty" jsonschema:"with around_message_id: messages after it, default 20"`
	Month           string `json:"month,omitempty" jsonschema:"read this local month, YYYY-MM"`
	Since           any    `json:"since,omitempty" jsonschema:"read from this time on (inclusive): ISO 8601 or unix seconds"`
	Until           any    `json:"until,omitempty" jsonschema:"read up to this time (exclusive; a date means the end of that day)"`
	Limit           int    `json:"limit,omitempty" jsonschema:"for month, since/until or the latest messages: messages per page, default 50, max 100"`
	Offset          int    `json:"offset,omitempty" jsonschema:"messages to skip: from the start of a period, or back from the newest"`
	MaxChars        int    `json:"max_chars,omitempty" jsonschema:"characters of text per message: default 500, max 4000"`
	IncludeData     bool   `json:"include_data,omitempty" jsonschema:"also return each message's structured fields (small ones only)"`
	IncludeHidden   bool   `json:"include_hidden,omitempty" jsonschema:"allow reading a chat the user hid"`
}

type getMessagesOut struct {
	SourceID   int64        `json:"source_id"`
	Platform   string       `json:"platform"`
	Account    string       `json:"account"`
	Chat       string       `json:"chat"`
	ChatName   string       `json:"chat_name"`
	ChatKind   string       `json:"chat_kind"`
	Mode       string       `json:"mode" jsonschema:"around, period or latest"`
	Messages   []messageOut `json:"messages" jsonschema:"oldest first"`
	HasEarlier bool         `json:"has_earlier" jsonschema:"older messages exist before the first one returned"`
	HasLater   bool         `json:"has_later" jsonschema:"newer messages exist after the last one returned"`
	NextOffset int          `json:"next_offset,omitempty" jsonschema:"offset for the next page in the same mode"`
	InScope    bool         `json:"in_scope" jsonschema:"false: later syncs leave this chat out, so its archive may be incomplete"`
	Note       string       `json:"note,omitempty"`
}

func (s *Server) getMessages(ctx context.Context, _ *sdk.CallToolRequest, in getMessagesIn) (*sdk.CallToolResult, getMessagesOut, error) {
	var out getMessagesOut
	maxChars := clampChars(in.MaxChars)
	period := in.Month != "" || in.Since != nil && in.Since != "" || in.Until != nil && in.Until != ""
	switch {
	case in.AroundMessageID != 0 && period:
		return nil, out, fmt.Errorf("get_messages: give around_message_id, or month, or since/until, not several")
	case in.Month != "" && (in.Since != nil && in.Since != "" || in.Until != nil && in.Until != ""):
		return nil, out, fmt.Errorf("get_messages: give month or since/until, not both")
	case in.AroundMessageID == 0 && (in.Before != nil || in.After != nil):
		return nil, out, fmt.Errorf("get_messages: before/after need around_message_id")
	}

	// The chat.
	var anchor vault.MessageView
	sourceID, chat := in.SourceID, in.Chat
	if in.AroundMessageID != 0 {
		var err error
		if anchor, err = s.v.MessageByID(ctx, in.AroundMessageID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, out, fmt.Errorf("no message %d", in.AroundMessageID)
			}
			return nil, out, err
		}
		if sourceID != 0 && sourceID != anchor.SourceID {
			return nil, out, fmt.Errorf("message %d is in source %d, not %d", in.AroundMessageID, anchor.SourceID, sourceID)
		}
		if chat != "" {
			cs, err := s.findChats(ctx, anchor.SourceID, chat)
			if err != nil {
				return nil, out, err
			}
			if !slices.ContainsFunc(cs, func(x chatOut) bool { return x.Chat == anchor.Chat }) {
				return nil, out, fmt.Errorf("message %d is not in chat %q", in.AroundMessageID, chat)
			}
		}
		sourceID, chat = anchor.SourceID, anchor.Chat
	}
	ch, err := s.resolveChat(ctx, sourceID, chat, in.IncludeHidden)
	if err != nil {
		return nil, out, err
	}
	out.SourceID, out.Platform, out.Account, out.Chat, out.ChatName, out.ChatKind, out.InScope =
		ch.SourceID, ch.Platform, ch.Account, ch.Chat, ch.Name, ch.Kind, ch.InScope
	if !ch.InScope {
		out.Note = outOfScopeNote
	}
	src, err := s.v.Source(ctx, ch.SourceID)
	if err != nil {
		return nil, out, err
	}
	self := src.Self

	var page vault.MessagePage
	switch {
	case in.AroundMessageID != 0:
		out.Mode = "around"
		before, after := 20, 20
		if in.Before != nil {
			before = max(*in.Before, 0)
		}
		if in.After != nil {
			after = max(*in.After, 0)
		}
		// The anchor plus before and after: at most maxLimit.
		if budget := maxLimit - 1; before+after > budget {
			half := budget / 2
			switch {
			case before <= half:
				after = budget - before
			case after <= half:
				before = budget - after
			default:
				before, after = half, budget-half
			}
		}
		page, err = s.v.MessagesAround(ctx, anchor, before, after)
	case period:
		out.Mode = "period"
		var from, to int64
		if in.Month != "" {
			if from, to, err = monthRange(in.Month); err != nil {
				return nil, out, err
			}
		} else {
			if from, err = parseTime(in.Since, false); err != nil {
				return nil, out, err
			}
			if to, err = parseTime(in.Until, true); err != nil {
				return nil, out, err
			}
		}
		page, err = s.v.MessagesInPeriod(ctx, ch.SourceID, ch.Chat, from, to, clampLimit(in.Limit, 50), max(in.Offset, 0))
	default:
		out.Mode = "latest"
		page, err = s.v.LatestMessages(ctx, ch.SourceID, ch.Chat, clampLimit(in.Limit, 50), max(in.Offset, 0))
	}
	if err != nil {
		return nil, out, err
	}
	out.HasEarlier, out.HasLater, out.NextOffset = page.HasEarlier, page.HasLater, page.NextOffset

	msgs := make([]messageOut, len(page.Messages))
	for i := range msgs {
		m := &msgs[i]
		*m = messageOf(&page.Messages[i])
		m.Self = self != "" && m.Sender == self
		m.Text, m.Truncated = clip(m.Text, maxChars)
		raw, _ := m.Data.(string)
		m.Data = nil
		if in.IncludeData && raw != "" {
			if len(raw) > maxDataBytes {
				m.DataCut = true
			} else if err := json.Unmarshal([]byte(raw), &m.Data); err != nil {
				m.Data, m.DataCut = nil, true
			}
		}
	}
	if err := s.enrich(ctx, msgs, false); err != nil {
		return nil, out, err
	}
	out.Messages = msgs
	return nil, out, nil
}

// messageOf is a v_messages row as get_messages returns it, before
// clipping. The raw data JSON is left in Data as a string.
func messageOf(v *vault.MessageView) messageOut {
	m := messageOut{ID: v.ID, Time: iso(v.Time), TS: v.Time, Sender: v.Sender, SenderName: v.SenderName,
		Kind: v.Kind, Text: v.Text, Recalled: v.Recalled, Data: v.Data}
	if m.SenderName == m.Sender {
		m.SenderName = ""
	}
	return m
}
