package vault

import "context"

// AttachmentsForRange loads every attachment of a chat's messages with
// from <= time < to, whatever its status, keyed by message ID and in the
// order Entries attaches stored ones.
func (v *Vault) AttachmentsForRange(ctx context.Context, sourceID int64, chat string, from, to int64) (map[int64][]Attachment, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.source_id, a.role, a.variant, a.status,
		       coalesce(a.sha256, ''), coalesce(a.ext, ''), coalesce(a.filename, ''),
		       a.size, coalesce(a.rel_path, ''), coalesce(a.source_path, ''), a.updated_at
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE m.source_id = ? AND m.chat = ? AND m.time >= ? AND m.time < ?
		ORDER BY a.message_id, CASE a.role
			WHEN 'image' THEN 1
			WHEN 'file'  THEN 2
			WHEN 'video' THEN 3
			WHEN 'thumb' THEN 4
			WHEN 'voice' THEN 5
			ELSE 6 END, a.id`, sourceID, chat, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &a.Role, &a.Variant, &a.Status,
			&a.SHA256, &a.Ext, &a.Filename, &a.Size, &a.RelPath, &a.SourcePath, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out[a.MessageID] = append(out[a.MessageID], a)
	}
	return out, rows.Err()
}

// EntriesWithMedia is Entries with every attachment of each message, stored,
// pending or missing, for showing what is archived and what is not. Exports
// use Entries, which attaches only stored ones.
func (v *Vault) EntriesWithMedia(ctx context.Context, sourceID int64, chat string, from, to int64, fn func(*Entry) error) error {
	atts, err := v.AttachmentsForRange(ctx, sourceID, chat, from, to)
	if err != nil {
		return err
	}
	return v.Entries(ctx, sourceID, chat, from, to, func(e *Entry) error {
		e.Attachments = atts[e.ID]
		return fn(e)
	})
}
