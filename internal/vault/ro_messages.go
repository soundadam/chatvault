package vault

import (
	"context"
	"slices"
)

// Read-only message queries over the v_messages view
// (docs/vault-contract.md). They work on a vault opened with OpenReadOnly.
// Messages of one chat are ordered by time, then id.

// MessageView is one row of v_messages.
type MessageView struct {
	ID         int64
	SourceID   int64
	Platform   string
	Account    string
	Chat       string
	ChatKind   string
	Time       int64 // unix seconds
	Sender     string
	SenderName string // alias, else contact name, else the sender's username
	Kind       string // parsed kind; "pending" if not parsed yet
	Text       string
	Data       string // the parsed message's JSON fields; "" if none
	Recalled   bool
}

// MessagePage is a window of one chat's messages, oldest first.
type MessagePage struct {
	Messages []MessageView
	// HasEarlier and HasLater: the chat has messages before the first and
	// after the last one returned.
	HasEarlier, HasLater bool
	// NextOffset is the offset of the next page in the same direction
	// (LatestMessages: older; MessagesInPeriod: later); 0 if none.
	NextOffset int
}

const messageViewCols = "id, source_id, platform, account, chat, chat_kind, time, sender, sender_name, kind, text, data, recalled"

func (v *Vault) queryMessageViews(ctx context.Context, q string, args ...any) ([]MessageView, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT "+messageViewCols+" FROM v_messages WHERE "+q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageView
	for rows.Next() {
		var m MessageView
		if err := rows.Scan(&m.ID, &m.SourceID, &m.Platform, &m.Account, &m.Chat, &m.ChatKind, &m.Time,
			&m.Sender, &m.SenderName, &m.Kind, &m.Text, &m.Data, &m.Recalled); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MessageByID is one message; sql.ErrNoRows if there is none.
func (v *Vault) MessageByID(ctx context.Context, id int64) (MessageView, error) {
	var m MessageView
	err := v.DB.QueryRowContext(ctx, "SELECT "+messageViewCols+" FROM v_messages WHERE id = ?", id).
		Scan(&m.ID, &m.SourceID, &m.Platform, &m.Account, &m.Chat, &m.ChatKind, &m.Time,
			&m.Sender, &m.SenderName, &m.Kind, &m.Text, &m.Data, &m.Recalled)
	return m, err
}

// MessagesAround is anchor with up to before messages before it and after
// messages after it in its chat. NextOffset is always 0.
func (v *Vault) MessagesAround(ctx context.Context, anchor MessageView, before, after int) (MessagePage, error) {
	var p MessagePage
	before, after = max(before, 0), max(after, 0)
	earlier, err := v.queryMessageViews(ctx, "source_id = ? AND chat = ? AND (time < ? OR (time = ? AND id < ?)) ORDER BY time DESC, id DESC LIMIT ?",
		anchor.SourceID, anchor.Chat, anchor.Time, anchor.Time, anchor.ID, before+1)
	if err != nil {
		return p, err
	}
	if len(earlier) > before {
		earlier, p.HasEarlier = earlier[:before], true
	}
	slices.Reverse(earlier)
	later, err := v.queryMessageViews(ctx, "source_id = ? AND chat = ? AND (time > ? OR (time = ? AND id > ?)) ORDER BY time, id LIMIT ?",
		anchor.SourceID, anchor.Chat, anchor.Time, anchor.Time, anchor.ID, after+1)
	if err != nil {
		return p, err
	}
	if len(later) > after {
		later, p.HasLater = later[:after], true
	}
	p.Messages = slices.Concat(earlier, []MessageView{anchor}, later)
	return p, nil
}

// MessagesInPeriod pages through a chat's messages with from <= time < to
// (to 0: no end), oldest first: limit of them (0 or less: 50) after
// skipping offset. HasEarlier and HasLater look beyond the period too.
func (v *Vault) MessagesInPeriod(ctx context.Context, sourceID int64, chat string, from, to int64, limit, offset int) (MessagePage, error) {
	var p MessagePage
	if limit <= 0 {
		limit = 50
	}
	offset = max(offset, 0)
	cond := "source_id = ? AND chat = ? AND time >= ?"
	args := []any{sourceID, chat, from}
	if to != 0 {
		cond += " AND time < ?"
		args = append(args, to)
	}
	msgs, err := v.queryMessageViews(ctx, cond+" ORDER BY time, id LIMIT ? OFFSET ?", append(args, limit+1, offset)...)
	if err != nil {
		return p, err
	}
	if len(msgs) > limit {
		msgs, p.HasLater, p.NextOffset = msgs[:limit], true, offset+limit
	}
	p.Messages = msgs
	if offset > 0 {
		p.HasEarlier = true
	} else if err := v.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM v_messages WHERE source_id = ? AND chat = ? AND time < ?)",
		sourceID, chat, from).Scan(&p.HasEarlier); err != nil {
		return p, err
	}
	if !p.HasLater && to != 0 {
		if err := v.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM v_messages WHERE source_id = ? AND chat = ? AND time >= ?)",
			sourceID, chat, to).Scan(&p.HasLater); err != nil {
			return p, err
		}
	}
	return p, nil
}

// LatestMessages pages back from a chat's newest message: limit messages
// (0 or less: 50) after skipping the offset newest, returned oldest first.
func (v *Vault) LatestMessages(ctx context.Context, sourceID int64, chat string, limit, offset int) (MessagePage, error) {
	var p MessagePage
	if limit <= 0 {
		limit = 50
	}
	offset = max(offset, 0)
	msgs, err := v.queryMessageViews(ctx, "source_id = ? AND chat = ? ORDER BY time DESC, id DESC LIMIT ? OFFSET ?",
		sourceID, chat, limit+1, offset)
	if err != nil {
		return p, err
	}
	if len(msgs) > limit {
		msgs, p.HasEarlier, p.NextOffset = msgs[:limit], true, offset+limit
	}
	p.HasLater = offset > 0
	slices.Reverse(msgs)
	p.Messages = msgs
	return p, nil
}

// idChunk bounds the ids bound in one IN (...) list.
const idChunk = 500

// RecalledMessages reports which of ids are messages their sender
// recalled.
func (v *Vault) RecalledMessages(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	for c := range slices.Chunk(ids, idChunk) {
		rows, err := v.DB.QueryContext(ctx, "SELECT id FROM v_messages WHERE recalled != 0 AND id IN ("+marks(len(c))+")", int64s(c)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func int64s(ns []int64) []any {
	out := make([]any, len(ns))
	for i, n := range ns {
		out[i] = n
	}
	return out
}
