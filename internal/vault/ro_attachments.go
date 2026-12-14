package vault

import (
	"context"
	"slices"
	"strings"
)

// Read-only attachment queries over the v_attachments view
// (docs/vault-contract.md). They work on a vault opened with OpenReadOnly.
// The view has no source_path or updated_at, so those stay zero.

// AttachmentsForMessages loads every attachment of the given messages,
// whatever its status, keyed by message ID and in attachment id order.
func (v *Vault) AttachmentsForMessages(ctx context.Context, ids []int64) (map[int64][]Attachment, error) {
	out := map[int64][]Attachment{}
	for c := range slices.Chunk(ids, idChunk) {
		rows, err := v.DB.QueryContext(ctx, `SELECT id, message_id, source_id, role, variant, status,
			sha256, ext, filename, size, rel_path
			FROM v_attachments WHERE message_id IN (`+marks(len(c))+`) ORDER BY message_id, id`, int64s(c)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var a Attachment
			if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &a.Role, &a.Variant, &a.Status,
				&a.SHA256, &a.Ext, &a.Filename, &a.Size, &a.RelPath); err != nil {
				rows.Close()
				return nil, err
			}
			out[a.MessageID] = append(out[a.MessageID], a)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AttachmentDetail is an attachment with the message and chat it belongs
// to.
type AttachmentDetail struct {
	Attachment
	Platform   string
	Chat       string
	ChatName   string // the chat's display name; its username if it has no chat row
	ChatHidden bool
	Time       int64 // the message's, unix seconds
	Sender     string
}

// AttachmentFilter picks attachments for AttachmentDetails: one by ID, or
// a message's (optionally of one role).
type AttachmentFilter struct {
	ID        int64
	MessageID int64
	Role      string // with MessageID
	Limit     int    // 0 or less: 100
}

// AttachmentDetails lists the attachments f picks, in id order, hidden
// chats included (ChatHidden says which). An empty filter matches nothing.
func (v *Vault) AttachmentDetails(ctx context.Context, f AttachmentFilter) ([]AttachmentDetail, error) {
	var where []string
	var args []any
	if f.ID != 0 {
		where, args = append(where, "a.id = ?"), append(args, f.ID)
	}
	if f.MessageID != 0 {
		where, args = append(where, "a.message_id = ?"), append(args, f.MessageID)
		if f.Role != "" {
			where, args = append(where, "a.role = ?"), append(args, f.Role)
		}
	}
	if len(where) == 0 {
		return nil, nil
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	rows, err := v.DB.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.source_id, a.platform, a.chat, coalesce(c.display_name, a.chat), coalesce(c.hidden, 0),
		       m.time, m.sender, a.role, a.variant, a.status, a.filename, a.ext, a.size, a.sha256, a.rel_path
		FROM v_attachments a
		JOIN v_messages m ON m.id = a.message_id
		LEFT JOIN v_chats c ON c.source_id = a.source_id AND c.chat = a.chat
		WHERE `+strings.Join(where, " AND ")+` ORDER BY a.id LIMIT ?`, append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AttachmentDetail
	for rows.Next() {
		var d AttachmentDetail
		a := &d.Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &d.Platform, &d.Chat, &d.ChatName, &d.ChatHidden,
			&d.Time, &d.Sender, &a.Role, &a.Variant, &a.Status, &a.Filename, &a.Ext, &a.Size, &a.SHA256, &a.RelPath); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
