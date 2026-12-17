package view

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/vault"
)

// BadgeStyle draws one attachment badge; stored says whether its file is in
// the vault.
type BadgeStyle func(badge string, stored bool) string

// AttachmentBadges are a message's attachments as short bracketed labels,
// what each is and its size when stored, else its status: "[HD · 1.2 MB]",
// "[report.pdf · missing]". text is the message's own text, so a file name
// it already shows is not repeated. A nil style leaves them plain.
func AttachmentBadges(tr func(string) string, atts []vault.Attachment, text string, style BadgeStyle) string {
	var out []string
	for _, a := range atts {
		b := "[" + AttachmentLabel(tr, a, text) + " · " + AttachmentState(tr, a) + "]"
		if style != nil {
			b = style(b, a.Status == vault.MediaStored)
		}
		out = append(out, b)
	}
	return strings.Join(out, " ")
}

// AttachmentLabel says what an attachment is: the variant of an image (HD,
// std, thumb), the name of a file unless text has it, else the format.
func AttachmentLabel(tr func(string) string, a vault.Attachment, text string) string {
	tr = orEnglish(tr)
	switch a.Role {
	case "image":
		switch a.Variant {
		case "hd":
			return tr("HD")
		case "std":
			return tr("std")
		case "thumb":
			return tr("thumb")
		}
		return tr("image")
	case "thumb":
		return tr("thumb")
	case "file":
		if a.Filename != "" && !strings.Contains(text, a.Filename) {
			return shortName(a.Filename, 32)
		}
	}
	if a.Ext != "" {
		return a.Ext
	}
	return RoleName(tr, a.Role)
}

// RoleName is an attachment role as the screen names it: the role itself
// in English.
func RoleName(tr func(string) string, role string) string {
	tr = orEnglish(tr)
	switch role {
	case "image":
		return tr("image")
	case "video":
		return tr("video")
	case "file":
		return tr("file")
	case "voice":
		return tr("voice")
	case "thumb":
		return tr("thumb")
	}
	return role
}

// MediaStatusName is a media status as the screen names it.
func MediaStatusName(tr func(string) string, status string) string {
	tr = orEnglish(tr)
	switch status {
	case vault.MediaStored:
		return tr("stored")
	case vault.MediaMissing:
		return tr("missing")
	case vault.MediaPending:
		return tr("pending")
	case "":
		return tr("unknown")
	}
	return status
}

// AttachmentState is a stored attachment's size, else its status.
func AttachmentState(tr func(string) string, a vault.Attachment) string {
	if a.Status == vault.MediaStored && a.Size > 0 {
		return HumanSize(a.Size)
	}
	return MediaStatusName(tr, a.Status)
}

// AttachmentName names an attachment in a sentence: its file name, else its
// role and variant, as "image (HD)".
func AttachmentName(tr func(string) string, a vault.Attachment) string {
	tr = orEnglish(tr)
	if a.Filename != "" {
		return shortName(a.Filename, 40)
	}
	role := RoleName(tr, a.Role)
	if lb := AttachmentLabel(tr, a, ""); lb != role && a.Role != "file" {
		return fmt.Sprintf(tr("%s (%s)"), role, lb)
	}
	return role
}

// shortName fits a file name into w cells, keeping its extension.
func shortName(name string, w int) string {
	if ansi.StringWidth(name) <= w {
		return name
	}
	ext := filepath.Ext(name)
	if ew := ansi.StringWidth(ext); ew > 0 && ew < w/2 {
		return ansi.Truncate(strings.TrimSuffix(name, ext), w-ew, "…") + ext
	}
	return ansi.Truncate(name, w, "…")
}

// FormatEntry is one message on one line, as "01-02 15:04  who: text",
// followed by a badge per attachment drawn with style (nil: plain text). tr
// gives the interactive screen's words; nil keeps the command line's ("我",
// "[已撤回]"), which scripts read.
func FormatEntry(tr func(string) string, e *vault.Entry, c *vault.Chat, names map[string]string, self string, style BadgeStyle) string {
	me, recalled := "我", " [已撤回]"
	if tr != nil {
		me, recalled = tr("me"), tr(" [recalled]")
	}
	who := e.Sender
	switch {
	case e.Sender == "":
		who = "?"
	case e.Sender == self:
		who = me
	case e.Sender == c.Chat:
		who = c.Name()
	case names[e.Sender] != "":
		who = names[e.Sender]
	}
	t := time.Unix(e.Time, 0).Format("01-02 15:04")
	text := strings.ReplaceAll(e.Text, "\n", " ⏎ ")
	if e.Kind == "system" || e.Kind == "recall" {
		return fmt.Sprintf("%s  · %s", t, text)
	}
	if b := AttachmentBadges(tr, e.Attachments, e.Text, style); b != "" {
		text += " " + b
	}
	if e.Recalled {
		text += recalled
	}
	return fmt.Sprintf("%s  %s: %s", t, who, text)
}
