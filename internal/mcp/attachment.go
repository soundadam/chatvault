package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

type getAttachmentIn struct {
	AttachmentID  int64  `json:"attachment_id,omitempty" jsonschema:"the attachment's id (from a message's attachments)"`
	MessageID     int64  `json:"message_id,omitempty" jsonschema:"the message's id: lists its attachments"`
	Role          string `json:"role,omitempty" jsonschema:"with message_id: only this role (image, video, file, voice, thumb)"`
	IncludeHidden bool   `json:"include_hidden,omitempty" jsonschema:"allow attachments in chats the user hid"`
	// IncludeContent returns small files themselves, not only their path.
	IncludeContent bool `json:"include_content,omitempty" jsonschema:"also return the content of up to 3 archived files: images (png, jpeg, gif, webp; up to 2 MiB) as image content, small UTF-8 text files (.txt, .md, .csv, .json, .log, .yml, .yaml; up to 64 KiB) as text_preview. Default false: paths only"`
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
	// With include_content.
	ContentType string `json:"content_type,omitempty" jsonschema:"with include_content: the MIME type of the content returned"`
	TextPreview string `json:"text_preview,omitempty" jsonschema:"with include_content: the text file's content"`
	ContentNote string `json:"content_note,omitempty" jsonschema:"with include_content: how the content was returned, or why it was not"`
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
	var images []sdk.Content
	budget := contentBudget{bytes: maxEmbedTotal, files: maxEmbedFiles}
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
		if in.IncludeContent {
			if img := embedContent(&a, &budget); img != nil {
				images = append(images, img)
			}
		}
		out.Attachments = append(out.Attachments, a)
	}
	if len(out.Attachments) == 0 {
		if hidden > 0 {
			return nil, out, fmt.Errorf("that attachment is in a chat the user hid; pass include_hidden: true only if the user asked about it")
		}
		return nil, out, fmt.Errorf("no such attachment")
	}
	if len(images) == 0 {
		return nil, out, nil
	}
	// With Content set the SDK adds no JSON text block itself: lead with
	// one, so clients without structured content still get the fields.
	body, err := json.Marshal(out)
	if err != nil {
		return nil, out, err
	}
	return &sdk.CallToolResult{Content: append([]sdk.Content{&sdk.TextContent{Text: string(body)}}, images...)}, out, nil
}

// Limits on file content get_attachment returns with include_content.
const (
	maxEmbedImage = 2 << 20  // bytes of one image
	maxEmbedText  = 64 << 10 // bytes of one text file
	maxEmbedTotal = 4 << 20  // bytes of all content in one call
	maxEmbedFiles = 3        // files whose content one call returns
)

// Content get_attachment may return: images by their magic bytes, text by
// extension (and then only valid UTF-8 without NUL bytes).
var (
	embedImageExts = map[string]bool{"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true}
	embedImageMIME = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}
	embedTextExts  = map[string]bool{"txt": true, "md": true, "csv": true, "json": true, "log": true, "yml": true, "yaml": true}
)

type contentBudget struct {
	bytes int64
	files int
}

// embedContent reads a's file, once localPath vetted it, when it is an
// image or small text file within budget: it sets a's TextPreview, or
// returns the image as content, and notes why otherwise. Files of other
// kinds or too large are never read.
func embedContent(a *attachmentOut, budget *contentBudget) sdk.Content {
	if a.LocalPath == "" {
		a.ContentNote = "content not included: the file is not available (see path_note)"
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(a.Ext, "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(a.Filename), "."))
	}
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(a.LocalPath), "."))
	}
	image := embedImageExts[ext] || a.Role == "image" || a.Role == "thumb"
	text := !image && embedTextExts[ext]
	if !image && !text {
		a.ContentNote = "content not included: only images (png, jpeg, gif, webp) and small UTF-8 text files are returned; open local_path instead"
		return nil
	}
	if budget.files <= 0 {
		a.ContentNote = fmt.Sprintf("content not included: at most %d files' content per call; ask for this attachment on its own", maxEmbedFiles)
		return nil
	}
	f, err := os.Open(a.LocalPath)
	if err != nil {
		a.ContentNote = "content not included: the file cannot be read"
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		a.ContentNote = "content not included: not a regular file"
		return nil
	}
	size, limit := fi.Size(), int64(maxEmbedText)
	if image {
		limit = maxEmbedImage
	}
	if size > limit {
		a.ContentNote = fmt.Sprintf("content not included: the file is %d bytes, over the %d KiB limit; open local_path instead", size, limit>>10)
		return nil
	}
	if size > budget.bytes {
		a.ContentNote = fmt.Sprintf("content not included: this call already returns close to %d MiB of content; ask for this attachment on its own", maxEmbedTotal>>20)
		return nil
	}
	if image {
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		mime := http.DetectContentType(head[:n])
		if !embedImageMIME[mime] {
			a.ContentNote = "content not included: the file is not a png, jpeg, gif or webp image"
			return nil
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			a.ContentNote = "content not included: the file cannot be read"
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		if err != nil || int64(len(data)) > limit || int64(len(data)) > budget.bytes {
			a.ContentNote = "content not included: the file cannot be read within the limits"
			return nil
		}
		budget.bytes -= int64(len(data))
		budget.files--
		a.ContentType = mime
		a.ContentNote = "image returned as image content in this result"
		return &sdk.ImageContent{Data: data, MIMEType: mime}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit || int64(len(data)) > budget.bytes {
		a.ContentNote = "content not included: the file cannot be read within the limits"
		return nil
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		a.ContentNote = "content not included: the file is not plain UTF-8 text"
		return nil
	}
	budget.bytes -= int64(len(data))
	budget.files--
	a.ContentType = "text/plain; charset=utf-8"
	a.TextPreview = string(data)
	return nil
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
