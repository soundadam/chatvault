package vault

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Attachment statuses recorded in the attachments table.
const (
	MediaStored  = "stored"
	MediaPending = "pending"
	MediaMissing = "missing"
)

// Attachment is one media asset belonging to a message.
type Attachment struct {
	ID         int64  `json:"-"`
	MessageID  int64  `json:"-"`
	SourceID   int64  `json:"-"`
	Role       string `json:"role"`              // file, video, thumb, voice, image
	Variant    string `json:"variant,omitempty"` // hd, std, thumb, orig
	Status     string `json:"status,omitempty"`  // stored, pending, missing
	SHA256     string `json:"sha256,omitempty"`
	Ext        string `json:"ext,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Size       int64  `json:"size,omitempty"`
	RelPath    string `json:"vault_path,omitempty"` // relative to vault dir, slash-separated
	SourcePath string `json:"-"`
	UpdatedAt  int64  `json:"-"`
}

// MediaCandidate is one vault message eligible for media archiving.
type MediaCandidate struct {
	MessageID  int64
	SourceID   int64
	Chat       string
	Time       int64
	ServerID   int64
	LocalID    int64
	Kind       string
	PackedInfo []byte
	Data       json.RawMessage
	HasThumb   bool
	// StoredVariant is the variant already archived when the candidate is a
	// stored image offered for an upgrade (see UpgradableImages); empty
	// otherwise. Resolution then only stores a strictly better variant.
	StoredVariant string
}

// VariantRank orders the resolutions an image can be archived at: thumb <
// std < hd. orig (files, videos, voice notes as sent) ranks above all; an
// unknown or empty variant ranks lowest.
func VariantRank(variant string) int {
	switch variant {
	case "thumb":
		return 1
	case "std":
		return 2
	case "hd":
		return 3
	case "orig":
		return 4
	}
	return 0
}

// variantRankSQL is VariantRank over a column, for use in queries.
func variantRankSQL(col string) string {
	return "(CASE " + col + " WHEN 'thumb' THEN 1 WHEN 'std' THEN 2 WHEN 'hd' THEN 3 WHEN 'orig' THEN 4 ELSE 0 END)"
}

// MediaRoleSummary aggregates attachments for one role.
type MediaRoleSummary struct {
	Role    string
	Stored  int
	Pending int
	Missing int
	Bytes   int64
}

// MediaChatSummary aggregates missing attachments for one chat.
type MediaChatSummary struct {
	SourceID int64
	Chat     string
	Name     string
	Kind     string
	Missing  int
	Pending  int
	Stored   int
}

// MissingAttachment describes one missing or pending attachment for auditing.
type MissingAttachment struct {
	SourceID   int64
	Chat       string
	ChatName   string
	MessageID  int64
	Time       int64
	Role       string
	Status     string
	Filename   string
	Text       string
	SourcePath string
}

// MediaDir is where archived media assets live inside the vault.
func (v *Vault) MediaDir() string {
	return filepath.Join(v.Dir, "media")
}

// StoreMediaFile archives srcPath into the vault's content-addressed media/
// directory, deduplicating by SHA-256 and preferring an APFS clone on macOS.
func (v *Vault) StoreMediaFile(srcPath, ext string) (shaHex, relPath string, size int64, err error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", "", 0, err
	}
	shaHex = hex.EncodeToString(h.Sum(nil))
	relPath = mediaRelPath(shaHex, ext)
	dst := filepath.Join(v.Dir, filepath.FromSlash(relPath))
	if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() && st.Size() == n {
		return shaHex, relPath, n, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", "", 0, err
	}
	if err := CloneFile(srcPath, dst, 0o600); err != nil {
		return "", "", 0, err
	}
	return shaHex, relPath, n, nil
}

// StoreMediaBytes archives raw bytes into the vault's content-addressed media/
// directory, deduplicating by SHA-256.
func (v *Vault) StoreMediaBytes(data []byte, ext string) (shaHex, relPath string, size int64, err error) {
	sum := sha256.Sum256(data)
	shaHex = hex.EncodeToString(sum[:])
	size = int64(len(data))
	relPath = mediaRelPath(shaHex, ext)
	dst := filepath.Join(v.Dir, filepath.FromSlash(relPath))
	if st, err := os.Stat(dst); err == nil && st.Mode().IsRegular() && st.Size() == size {
		return shaHex, relPath, size, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", "", 0, err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".media-*.tmp")
	if err != nil {
		return "", "", 0, err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", "", 0, err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return "", "", 0, err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return "", "", 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", "", 0, err
	}
	return shaHex, relPath, size, nil
}

func mediaRelPath(shaHex, ext string) string {
	name := shaHex
	if e := CleanExt(ext); e != "" {
		name += "." + e
	}
	return "media/" + shaHex[:2] + "/" + name
}

// CleanExt normalizes a file extension to lowercase ASCII alphanumerics without
// a leading dot.
func CleanExt(ext string) string {
	ext = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(ext), "."))
	if ext == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range ext {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
		if b.Len() >= 12 {
			break
		}
	}
	return b.String()
}

func plainCopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// PendingMedia lists messages for sourceID whose media assets still need to be
// resolved. With rescan false and includePendingImages false, already-audited
// image rows (pending/missing) are skipped so routine syncs stay fast while
// newly downloaded files, videos and voices are picked up automatically.
// Chats out of the source's sync scope are left out.
func (v *Vault) PendingMedia(ctx context.Context, sourceID int64, rescan, includePendingImages bool) ([]MediaCandidate, error) {
	imageCond := "a.message_id IS NULL"
	switch {
	case rescan:
		imageCond = "(a.message_id IS NULL OR a.status != 'stored')"
	case includePendingImages:
		imageCond = "(a.message_id IS NULL OR a.status = 'pending')"
	}
	q := fmt.Sprintf(`
		SELECT m.id, m.source_id, m.chat, m.time, coalesce(m.server_id, 0), coalesce(m.local_id, 0),
		       p.kind, m.packed_info, p.data,
		       EXISTS (SELECT 1 FROM attachments t WHERE t.message_id = m.id AND t.role = 'thumb' AND t.status = 'stored')
		FROM messages m
		JOIN parsed p ON p.message_id = m.id
		LEFT JOIN attachments a ON a.message_id = m.id AND a.role = p.kind
		WHERE m.source_id = ?
		  AND %s
		  AND (
		        (p.kind IN ('file', 'video', 'voice') AND (a.message_id IS NULL OR a.status != 'stored'))
		     OR (p.kind = 'image' AND %s)
		  )
		ORDER BY m.time, m.id`, inScopeSQL("m.source_id", "m.chat", "(SELECT ck.kind FROM chats ck WHERE ck.source_id = m.source_id AND ck.chat = m.chat)"), imageCond)
	rows, err := v.DB.QueryContext(ctx, q, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaCandidate
	for rows.Next() {
		var c MediaCandidate
		var data sql.NullString
		if err := rows.Scan(&c.MessageID, &c.SourceID, &c.Chat, &c.Time, &c.ServerID, &c.LocalID,
			&c.Kind, &c.PackedInfo, &data, &c.HasThumb); err != nil {
			return nil, err
		}
		if data.Valid {
			c.Data = json.RawMessage(data.String)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpgradableImages lists the stored images of sourceID archived only as a
// thumbnail, so `media sync --upgrade-thumbs` can look for the standard or
// HD original the user may have opened in WeChat since.
func (v *Vault) UpgradableImages(ctx context.Context, sourceID int64) ([]MediaCandidate, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT m.id, m.source_id, m.chat, m.time, coalesce(m.server_id, 0), coalesce(m.local_id, 0),
		       p.kind, m.packed_info, p.data, a.variant
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		JOIN parsed p ON p.message_id = m.id
		WHERE m.source_id = ? AND p.kind = 'image' AND a.role = 'image'
		  AND a.status = 'stored' AND a.variant = 'thumb'
		  AND `+inScopeSQL("m.source_id", "m.chat", "(SELECT ck.kind FROM chats ck WHERE ck.source_id = m.source_id AND ck.chat = m.chat)")+`
		ORDER BY m.time, m.id`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaCandidate
	for rows.Next() {
		var c MediaCandidate
		var data sql.NullString
		if err := rows.Scan(&c.MessageID, &c.SourceID, &c.Chat, &c.Time, &c.ServerID, &c.LocalID,
			&c.Kind, &c.PackedInfo, &data, &c.StoredVariant); err != nil {
			return nil, err
		}
		if data.Valid {
			c.Data = json.RawMessage(data.String)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertAttachments records resolved attachment rows in one transaction.
// Stored attachments are never downgraded back to missing or pending, and
// once stored, a row changes only to a strictly better variant (an image
// thumb -> std -> hd), never sideways or down. The blob it pointed at stays
// in media/. Unchanged rows keep their previous updated_at timestamp so
// incremental exports do not rewrite untouched months.
func (v *Vault) UpsertAttachments(ctx context.Context, atts []Attachment) (int, error) {
	if len(atts) == 0 {
		return 0, nil
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO attachments
			(message_id, source_id, role, variant, status, sha256, ext, filename, size, rel_path, source_path, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (message_id, role) DO UPDATE SET
			variant     = excluded.variant,
			status      = excluded.status,
			sha256      = excluded.sha256,
			ext         = excluded.ext,
			filename    = excluded.filename,
			size        = excluded.size,
			rel_path    = excluded.rel_path,
			source_path = excluded.source_path,
			updated_at  = excluded.updated_at
		WHERE (
		        attachments.status != 'stored'
		    AND (
		          attachments.variant     IS NOT excluded.variant
		       OR attachments.status      IS NOT excluded.status
		       OR attachments.sha256      IS NOT excluded.sha256
		       OR attachments.ext         IS NOT excluded.ext
		       OR attachments.filename    IS NOT excluded.filename
		       OR attachments.size        IS NOT excluded.size
		       OR attachments.rel_path    IS NOT excluded.rel_path
		       OR attachments.source_path IS NOT excluded.source_path
		    )
		) OR (
		        attachments.status = 'stored' AND excluded.status = 'stored'
		    AND `+variantRankSQL("excluded.variant")+` > `+variantRankSQL("attachments.variant")+`
		)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	now := time.Now().UnixNano()
	changed := 0
	for _, a := range atts {
		ts := a.UpdatedAt
		if ts == 0 {
			ts = now
		}
		res, err := stmt.ExecContext(ctx,
			a.MessageID, a.SourceID, a.Role, a.Variant, a.Status,
			nullStr(a.SHA256), nullStr(CleanExt(a.Ext)), nullStr(a.Filename),
			a.Size, nullStr(a.RelPath), nullStr(a.SourcePath), ts)
		if err != nil {
			return changed, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed += int(n)
			// A filename is searchable as soon as it is known.
			if err := indexMessage(ctx, tx, a.MessageID); err != nil {
				return changed, err
			}
		}
	}
	return changed, tx.Commit()
}

// MediaSummary returns per-role attachment counts and deduplicated stored bytes.
func (v *Vault) MediaSummary(ctx context.Context) ([]MediaRoleSummary, int64, error) {
	return v.MediaSummaryOf(ctx, 0)
}

// MediaSummaryOf is MediaSummary for one source; 0 is every source.
func (v *Vault) MediaSummaryOf(ctx context.Context, sourceID int64) ([]MediaRoleSummary, int64, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT role,
		       sum(CASE WHEN status = 'stored'  THEN 1 ELSE 0 END),
		       sum(CASE WHEN status = 'pending' THEN 1 ELSE 0 END),
		       sum(CASE WHEN status = 'missing' THEN 1 ELSE 0 END),
		       coalesce(sum(CASE WHEN status = 'stored' THEN size ELSE 0 END), 0)
		FROM attachments
		WHERE ?1 = 0 OR source_id = ?1
		GROUP BY role
		ORDER BY CASE role
			WHEN 'file'  THEN 1
			WHEN 'video' THEN 2
			WHEN 'thumb' THEN 3
			WHEN 'voice' THEN 4
			WHEN 'image' THEN 5
			ELSE 6 END, role`, sourceID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []MediaRoleSummary
	for rows.Next() {
		var r MediaRoleSummary
		if err := rows.Scan(&r.Role, &r.Stored, &r.Pending, &r.Missing, &r.Bytes); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var uniqueBytes int64
	err = v.DB.QueryRowContext(ctx, `
		SELECT coalesce(sum(size), 0) FROM (
			SELECT sha256, max(size) AS size
			FROM attachments
			WHERE status = 'stored' AND sha256 IS NOT NULL AND (?1 = 0 OR source_id = ?1)
			GROUP BY sha256
		)`, sourceID).Scan(&uniqueBytes)
	return out, uniqueBytes, err
}

// MissingMediaByChat lists chats with the most missing attachments (optionally
// filtered to one role).
func (v *Vault) MissingMediaByChat(ctx context.Context, role string, limit int) ([]MediaChatSummary, error) {
	return v.MissingMediaByChatOf(ctx, 0, role, limit)
}

// MissingMediaByChatOf is MissingMediaByChat for one source; 0 is every
// source.
func (v *Vault) MissingMediaByChatOf(ctx context.Context, sourceID int64, role string, limit int) ([]MediaChatSummary, error) {
	var args []any
	where := "1=1"
	if role != "" {
		where = "a.role = ?"
		args = append(args, role)
	}
	if sourceID != 0 {
		where += " AND a.source_id = ?"
		args = append(args, sourceID)
	}
	limitSQL := ""
	if limit > 0 {
		limitSQL = " LIMIT ?"
		args = append(args, limit)
	}
	q := `
		SELECT m.source_id, m.chat,
		       coalesce(nullif(p.alias, ''), nullif(ct.name, ''), m.chat) AS name,
		       coalesce(c.kind, '') AS kind,
		       sum(CASE WHEN a.status = 'missing' THEN 1 ELSE 0 END) AS missing,
		       sum(CASE WHEN a.status = 'pending' THEN 1 ELSE 0 END) AS pending,
		       sum(CASE WHEN a.status = 'stored'  THEN 1 ELSE 0 END) AS stored
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
		LEFT JOIN contacts ct ON ct.source_id = m.source_id AND ct.username = m.chat
		LEFT JOIN chat_prefs p ON p.source_id = m.source_id AND p.chat = m.chat
		WHERE ` + where + `
		GROUP BY m.source_id, m.chat
		HAVING missing > 0
		ORDER BY missing DESC, pending DESC, m.chat` + limitSQL
	rows, err := v.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaChatSummary
	for rows.Next() {
		var r MediaChatSummary
		if err := rows.Scan(&r.SourceID, &r.Chat, &r.Name, &r.Kind, &r.Missing, &r.Pending, &r.Stored); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MissingFilter says which attachments MissingAttachments lists.
type MissingFilter struct {
	Role           string // file, video, thumb, voice, image; empty for all
	Chat           string // substring of the chat's username, alias or contact name
	Kind           string // the chat's kind: direct, group, ...; empty for all
	IncludePending bool   // pending attachments too, not only missing ones
	Since, Until   int64  // message time, Since <= time < Until (Unix seconds); 0 for no bound
	Sort           string // "time" (newest first, the default) or "chat" (by chat name, then newest first)
	Limit          int    // 0 for all
	SourceID       int64  // one source (account); 0 for all
}

// MissingTotals counts what a MissingFilter matches, whatever its Limit.
type MissingTotals struct {
	Items int
	Chats int
}

const missingFrom = `
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
		LEFT JOIN contacts ct ON ct.source_id = m.source_id AND ct.username = m.chat
		LEFT JOIN chat_prefs p ON p.source_id = m.source_id AND p.chat = m.chat`

// where is the filter as SQL conditions over missingFrom.
func (f MissingFilter) where() (string, []any) {
	var conds []string
	var args []any
	if f.IncludePending {
		conds = append(conds, "a.status IN ('missing', 'pending')")
	} else {
		conds = append(conds, "a.status = 'missing'")
	}
	if f.Role != "" {
		conds = append(conds, "a.role = ?")
		args = append(args, f.Role)
	}
	if f.Chat != "" {
		like := "%" + strings.ToLower(f.Chat) + "%"
		conds = append(conds, "(lower(m.chat) LIKE ? OR lower(coalesce(p.alias, '')) LIKE ? OR lower(coalesce(ct.name, '')) LIKE ?)")
		args = append(args, like, like, like)
	}
	if f.Kind != "" {
		conds = append(conds, "c.kind = ?")
		args = append(args, f.Kind)
	}
	if f.SourceID != 0 {
		conds = append(conds, "a.source_id = ?")
		args = append(args, f.SourceID)
	}
	if f.Since != 0 {
		conds = append(conds, "m.time >= ?")
		args = append(args, f.Since)
	}
	if f.Until != 0 {
		conds = append(conds, "m.time < ?")
		args = append(args, f.Until)
	}
	return strings.Join(conds, " AND "), args
}

// MissingAttachments lists individual missing (and, with IncludePending,
// pending) attachments.
func (v *Vault) MissingAttachments(ctx context.Context, f MissingFilter) ([]MissingAttachment, error) {
	where, args := f.where()
	var order string
	switch f.Sort {
	case "", "time":
		order = "m.time DESC, m.id DESC"
	case "chat":
		order = "lower(chat_name), m.source_id, m.chat, m.time DESC, m.id DESC"
	default:
		return nil, fmt.Errorf("unknown sort %q (want time or chat)", f.Sort)
	}
	limitSQL := ""
	if f.Limit > 0 {
		limitSQL = " LIMIT ?"
		args = append(args, f.Limit)
	}
	q := `
		SELECT m.source_id, m.chat,
		       coalesce(nullif(p.alias, ''), nullif(ct.name, ''), m.chat) AS chat_name,
		       m.id, m.time, a.role, a.status,
		       coalesce(a.filename, ''), coalesce(pa.text, ''), coalesce(a.source_path, '')` + missingFrom + `
		LEFT JOIN parsed pa ON pa.message_id = m.id
		WHERE ` + where + `
		ORDER BY ` + order + limitSQL
	rows, err := v.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissingAttachment
	for rows.Next() {
		var r MissingAttachment
		if err := rows.Scan(&r.SourceID, &r.Chat, &r.ChatName, &r.MessageID, &r.Time,
			&r.Role, &r.Status, &r.Filename, &r.Text, &r.SourcePath); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CountMissing counts the attachments, and the chats they are in, that
// MissingAttachments would list without a limit.
func (v *Vault) CountMissing(ctx context.Context, f MissingFilter) (MissingTotals, error) {
	where, args := f.where()
	var t MissingTotals
	err := v.DB.QueryRowContext(ctx, `
		SELECT count(*), count(DISTINCT m.source_id || ':' || m.chat)`+missingFrom+`
		WHERE `+where, args...).Scan(&t.Items, &t.Chats)
	return t, err
}

// storedAttachmentsForRange loads all stored attachments for a chat time range,
// keyed by message_id.
func (v *Vault) storedAttachmentsForRange(ctx context.Context, sourceID int64, chat string, from, to int64) (map[int64][]Attachment, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.source_id, a.role, a.variant, a.status,
		       coalesce(a.sha256, ''), coalesce(a.ext, ''), coalesce(a.filename, ''),
		       a.size, coalesce(a.rel_path, ''), coalesce(a.source_path, ''), a.updated_at
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		WHERE m.source_id = ? AND m.chat = ? AND m.time >= ? AND m.time < ?
		  AND a.status = 'stored'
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
	var out map[int64][]Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &a.Role, &a.Variant, &a.Status,
			&a.SHA256, &a.Ext, &a.Filename, &a.Size, &a.RelPath, &a.SourcePath, &a.UpdatedAt); err != nil {
			return nil, err
		}
		if out == nil {
			out = map[int64][]Attachment{}
		}
		out[a.MessageID] = append(out[a.MessageID], a)
	}
	return out, rows.Err()
}
