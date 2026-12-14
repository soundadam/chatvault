package mcp

import (
	"context"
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
	ids := make([]any, len(msgs))
	at := make(map[int64]int, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
		at[m.ID] = i
	}
	if recalled {
		rows, err := s.v.DB.QueryContext(ctx, "SELECT id FROM v_messages WHERE recalled != 0 AND id IN ("+marks(len(ids))+")", ids...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			msgs[at[id]].Recalled = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	rows, err := s.v.DB.QueryContext(ctx, `SELECT message_id, id, role, variant, status, filename, size
		FROM v_attachments WHERE message_id IN (`+marks(len(ids))+`) ORDER BY message_id, id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mid int64
		var a attachmentBrief
		if err := rows.Scan(&mid, &a.ID, &a.Role, &a.Variant, &a.Status, &a.Filename, &a.Size); err != nil {
			return err
		}
		msgs[at[mid]].Attach = append(msgs[at[mid]].Attach, a)
	}
	return rows.Err()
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
	Limit         int      `json:"limit,omitempty" jsonschema:"results per page: default 20, max 100"`
	Offset        int      `json:"offset,omitempty" jsonschema:"results to skip, for paging"`
	MaxChars      int      `json:"max_chars,omitempty" jsonschema:"characters of text per message: default 500, max 4000"`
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
		Limit: limit + 1, Offset: max(in.Offset, 0),
	}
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
	if len(out.Messages) == 0 && out.Note == "" {
		out.Note = "no matches: try fewer or shorter terms, another spelling, or drop filters"
	}
	return nil, out, nil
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
}

const msgCols = "id, time, sender, sender_name, kind, text, data, recalled"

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
	var anchorTime int64
	sourceID, chat := in.SourceID, in.Chat
	if in.AroundMessageID != 0 {
		var src int64
		var c string
		err := s.v.DB.QueryRowContext(ctx, "SELECT source_id, chat, time FROM v_messages WHERE id = ?", in.AroundMessageID).
			Scan(&src, &c, &anchorTime)
		if err != nil {
			return nil, out, fmt.Errorf("no message %d", in.AroundMessageID)
		}
		if sourceID != 0 && sourceID != src {
			return nil, out, fmt.Errorf("message %d is in source %d, not %d", in.AroundMessageID, src, sourceID)
		}
		if chat != "" {
			cs, err := s.findChats(ctx, src, chat)
			if err != nil {
				return nil, out, err
			}
			if !slices.ContainsFunc(cs, func(x chatOut) bool { return x.Chat == c }) {
				return nil, out, fmt.Errorf("message %d is not in chat %q", in.AroundMessageID, chat)
			}
		}
		sourceID, chat = src, c
	}
	ch, err := s.resolveChat(ctx, sourceID, chat, in.IncludeHidden)
	if err != nil {
		return nil, out, err
	}
	out.SourceID, out.Platform, out.Account, out.Chat, out.ChatName, out.ChatKind =
		ch.SourceID, ch.Platform, ch.Account, ch.Chat, ch.Name, ch.Kind
	var self string
	if err := s.v.DB.QueryRowContext(ctx, "SELECT self FROM v_sources WHERE id = ?", ch.SourceID).Scan(&self); err != nil {
		return nil, out, err
	}
	base := "SELECT " + msgCols + " FROM v_messages WHERE source_id = ? AND chat = ? AND "
	args := func(a ...any) []any { return append([]any{ch.SourceID, ch.Chat}, a...) }

	var msgs []messageOut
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
		id := in.AroundMessageID
		earlier, err := s.queryMessages(ctx, base+"(time < ? OR (time = ? AND id < ?)) ORDER BY time DESC, id DESC LIMIT ?",
			args(anchorTime, anchorTime, id, before+1)...)
		if err != nil {
			return nil, out, err
		}
		if len(earlier) > before {
			earlier, out.HasEarlier = earlier[:before], true
		}
		slices.Reverse(earlier)
		anchor, err := s.queryMessages(ctx, base+"id = ?", args(id)...)
		if err != nil {
			return nil, out, err
		}
		later, err := s.queryMessages(ctx, base+"(time > ? OR (time = ? AND id > ?)) ORDER BY time, id LIMIT ?",
			args(anchorTime, anchorTime, id, after+1)...)
		if err != nil {
			return nil, out, err
		}
		if len(later) > after {
			later, out.HasLater = later[:after], true
		}
		msgs = slices.Concat(earlier, anchor, later)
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
		cond := "time >= ?"
		a := args(from)
		if to != 0 {
			cond += " AND time < ?"
			a = append(a, to)
		}
		limit, offset := clampLimit(in.Limit, 50), max(in.Offset, 0)
		msgs, err = s.queryMessages(ctx, base+cond+" ORDER BY time, id LIMIT ? OFFSET ?", append(a, limit+1, offset)...)
		if err != nil {
			return nil, out, err
		}
		if len(msgs) > limit {
			msgs, out.HasLater, out.NextOffset = msgs[:limit], true, offset+limit
		}
		if offset > 0 {
			out.HasEarlier = true
		} else if err := s.v.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM v_messages WHERE source_id = ? AND chat = ? AND time < ?)",
			args(from)...).Scan(&out.HasEarlier); err != nil {
			return nil, out, err
		}
		if !out.HasLater && to != 0 {
			if err := s.v.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM v_messages WHERE source_id = ? AND chat = ? AND time >= ?)",
				args(to)...).Scan(&out.HasLater); err != nil {
				return nil, out, err
			}
		}
	default:
		out.Mode = "latest"
		limit, offset := clampLimit(in.Limit, 50), max(in.Offset, 0)
		msgs, err = s.queryMessages(ctx, base+"1 = 1 ORDER BY time DESC, id DESC LIMIT ? OFFSET ?", args(limit+1, offset)...)
		if err != nil {
			return nil, out, err
		}
		if len(msgs) > limit {
			msgs, out.HasEarlier, out.NextOffset = msgs[:limit], true, offset+limit
		}
		out.HasLater = offset > 0
		slices.Reverse(msgs)
	}

	for i := range msgs {
		m := &msgs[i]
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
	if msgs == nil {
		msgs = []messageOut{}
	}
	out.Messages = msgs
	return nil, out, nil
}

// queryMessages runs a v_messages query selecting msgCols. The raw data
// JSON is left in Data as a string.
func (s *Server) queryMessages(ctx context.Context, q string, args ...any) ([]messageOut, error) {
	rows, err := s.v.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []messageOut
	for rows.Next() {
		var m messageOut
		var data string
		if err := rows.Scan(&m.ID, &m.TS, &m.Sender, &m.SenderName, &m.Kind, &m.Text, &data, &m.Recalled); err != nil {
			return nil, err
		}
		m.Time = iso(m.TS)
		if m.SenderName == m.Sender {
			m.SenderName = ""
		}
		m.Data = data
		out = append(out, m)
	}
	return out, rows.Err()
}
