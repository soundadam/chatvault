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
	switch {
	case in.AttachmentID != 0 && in.MessageID != 0:
		return nil, out, fmt.Errorf("get_attachment: give attachment_id or message_id, not both")
	case in.AttachmentID == 0 && in.MessageID == 0:
		return nil, out, fmt.Errorf("get_attachment: give attachment_id, or message_id (and optionally role)")
	}
	f := vault.AttachmentFilter{ID: in.AttachmentID, Limit: maxLimit}
	if in.MessageID != 0 {
		f.MessageID, f.Role = in.MessageID, in.Role
	}
	ds, err := s.v.AttachmentDetails(ctx, f)
	if err != nil {
		return nil, out, err
	}
	hidden := 0
	out.Attachments = []attachmentOut{}
	for _, d := range ds {
		if d.ChatHidden && !in.IncludeHidden {
			hidden++
			continue
		}
		a := attachmentOut{
			ID: d.ID, MessageID: d.MessageID, SourceID: d.SourceID, Platform: d.Platform, Chat: d.Chat,
			ChatName: d.ChatName, Time: iso(d.Time), Sender: d.Sender, Role: d.Role, Variant: d.Variant,
			Status: d.Status, Filename: d.Filename, Ext: d.Ext, Size: d.Size, SHA256: d.SHA256,
		}
		a.LocalPath, a.PathNote = s.localPath(d.Status, d.RelPath)
		out.Attachments = append(out.Attachments, a)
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
