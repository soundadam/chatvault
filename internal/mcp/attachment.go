package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

type getAttachmentIn struct {
	AttachmentID  int64  `json:"attachment_id,omitempty" jsonschema:"the attachment's id (from a message's attachments)"`
	MessageID     int64  `json:"message_id,omitempty" jsonschema:"the message's id: lists its attachments"`
	Role          string `json:"role,omitempty" jsonschema:"with message_id: only this role (image, video, file, voice, thumb)"`
	IncludeHidden bool   `json:"include_hidden,omitempty" jsonschema:"allow attachments in chats the user hid"`
}

type attachmentOut struct {
	ID        int64  `json:"id"`
	MessageID int64  `json:"message_id"`
	SourceID  int64  `json:"source_id"`
	Platform  string `json:"platform"`
	Chat      string `json:"chat"`
	ChatName  string `json:"chat_name"`
	Time      string `json:"time" jsonschema:"when the message was sent"`
	Sender    string `json:"sender,omitempty"`
	Role      string `json:"role"`
	Variant   string `json:"variant,omitempty"`
	Status    string `json:"status" jsonschema:"stored (archived in the vault), pending (not archived yet) or missing (gone from the source)"`
	Filename  string `json:"filename,omitempty"`
	Ext       string `json:"ext,omitempty"`
	Size      int64  `json:"size,omitempty" jsonschema:"bytes"`
	SHA256    string `json:"sha256,omitempty"`
	LocalPath string `json:"local_path,omitempty" jsonschema:"absolute path of the archived file inside the vault's media directory"`
	PathNote  string `json:"path_note,omitempty" jsonschema:"why there is no local_path"`
}

type getAttachmentOut struct {
	Attachments []attachmentOut `json:"attachments"`
}

func (s *Server) getAttachment(ctx context.Context, _ *sdk.CallToolRequest, in getAttachmentIn) (*sdk.CallToolResult, getAttachmentOut, error) {
	var out getAttachmentOut
	var cond string
	var args []any
	switch {
	case in.AttachmentID != 0 && in.MessageID != 0:
		return nil, out, fmt.Errorf("get_attachment: give attachment_id or message_id, not both")
	case in.AttachmentID != 0:
		cond, args = "a.id = ?", []any{in.AttachmentID}
	case in.MessageID != 0:
		cond, args = "a.message_id = ?", []any{in.MessageID}
		if in.Role != "" {
			cond += " AND a.role = ?"
			args = append(args, in.Role)
		}
	default:
		return nil, out, fmt.Errorf("get_attachment: give attachment_id, or message_id (and optionally role)")
	}
	rows, err := s.v.DB.QueryContext(ctx, `
		SELECT a.id, a.message_id, a.source_id, a.platform, a.chat, coalesce(c.display_name, a.chat), coalesce(c.hidden, 0),
		       m.time, m.sender, a.role, a.variant, a.status, a.filename, a.ext, a.size, a.sha256, a.rel_path
		FROM v_attachments a
		JOIN v_messages m ON m.id = a.message_id
		LEFT JOIN v_chats c ON c.source_id = a.source_id AND c.chat = a.chat
		WHERE `+cond+` ORDER BY a.id LIMIT ?`, append(args, maxLimit)...)
	if err != nil {
		return nil, out, err
	}
	defer rows.Close()
	hidden := 0
	out.Attachments = []attachmentOut{}
	for rows.Next() {
		var a attachmentOut
		var ts int64
		var isHidden bool
		var rel string
		if err := rows.Scan(&a.ID, &a.MessageID, &a.SourceID, &a.Platform, &a.Chat, &a.ChatName, &isHidden,
			&ts, &a.Sender, &a.Role, &a.Variant, &a.Status, &a.Filename, &a.Ext, &a.Size, &a.SHA256, &rel); err != nil {
			return nil, out, err
		}
		if isHidden && !in.IncludeHidden {
			hidden++
			continue
		}
		a.Time = iso(ts)
		a.LocalPath, a.PathNote = s.localPath(a.Status, rel)
		out.Attachments = append(out.Attachments, a)
	}
	if err := rows.Err(); err != nil {
		return nil, out, err
	}
	if len(out.Attachments) == 0 {
		if hidden > 0 {
			return nil, out, fmt.Errorf("that attachment is in a chat the user hid; pass include_hidden: true only if the user asked about it")
		}
		return nil, out, fmt.Errorf("no such attachment")
	}
	return nil, out, nil
}

// localPath is the absolute path of an archived file, when it is stored and
// lies inside <vault>/media both as written and with symlinks resolved, and
// otherwise "" and the reason. It never looks outside the vault.
func (s *Server) localPath(status, rel string) (string, string) {
	if status != vault.MediaStored {
		return "", "the file is not archived in the vault (status " + status + ")"
	}
	if rel == "" || filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) || filepath.VolumeName(rel) != "" {
		return "", "the vault records no usable path for this file"
	}
	p := filepath.Join(s.v.Dir, filepath.FromSlash(rel))
	if !within(s.mediaDir, p) {
		return "", "the recorded path is outside the vault's media directory"
	}
	root, err := filepath.EvalSymlinks(s.mediaDir)
	if err != nil {
		return "", "the vault's media directory is missing"
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", "the archived file is missing from the vault's media directory"
	}
	if !within(root, real) {
		return "", "the archived file resolves outside the vault's media directory"
	}
	fi, err := os.Stat(real)
	if err != nil || !fi.Mode().IsRegular() {
		return "", "the archived file is not a regular file"
	}
	return real, ""
}

// within reports whether p lies strictly inside dir (both clean, absolute
// paths, compared as written).
func within(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	if err != nil {
		return false
	}
	return r != "." && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}
