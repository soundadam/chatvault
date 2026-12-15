package cli

import (
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/vault"
)

// badgeStyle draws one attachment badge; stored says whether its file is in
// the vault.
type badgeStyle func(badge string, stored bool) string

// attachmentBadges are a message's attachments as short bracketed labels,
// what each is and its size when stored, else its status: "[HD · 1.2 MB]",
// "[report.pdf · missing]". text is the message's own text, so a file name
// it already shows is not repeated. A nil style leaves them plain.
func attachmentBadges(l loc, atts []vault.Attachment, text string, style badgeStyle) string {
	var out []string
	for _, a := range atts {
		b := "[" + attachmentLabel(l, a, text) + " · " + attachmentState(l, a) + "]"
		if style != nil {
			b = style(b, a.Status == vault.MediaStored)
		}
		out = append(out, b)
	}
	return strings.Join(out, " ")
}

// attachmentLabel says what an attachment is: the variant of an image (HD,
// std, thumb), the name of a file unless text has it, else the format.
func attachmentLabel(l loc, a vault.Attachment, text string) string {
	switch a.Role {
	case "image":
		switch a.Variant {
		case "hd":
			return l.T("HD")
		case "std":
			return l.T("std")
		case "thumb":
			return l.T("thumb")
		}
		return l.T("image")
	case "thumb":
		return l.T("thumb")
	case "file":
		if a.Filename != "" && !strings.Contains(text, a.Filename) {
			return shortName(a.Filename, 32)
		}
	}
	if a.Ext != "" {
		return a.Ext
	}
	return roleName(l, a.Role)
}

// roleName is an attachment role as the screen names it: the role itself
// in English.
func roleName(l loc, role string) string {
	switch role {
	case "image":
		return l.T("image")
	case "video":
		return l.T("video")
	case "file":
		return l.T("file")
	case "voice":
		return l.T("voice")
	case "thumb":
		return l.T("thumb")
	}
	return role
}

// mediaStatusName is a media status as the screen names it.
func mediaStatusName(l loc, status string) string {
	switch status {
	case vault.MediaStored:
		return l.T("stored")
	case vault.MediaMissing:
		return l.T("missing")
	case vault.MediaPending:
		return l.T("pending")
	case "":
		return l.T("unknown")
	}
	return status
}

// attachmentState is a stored attachment's size, else its status.
func attachmentState(l loc, a vault.Attachment) string {
	if a.Status == vault.MediaStored && a.Size > 0 {
		return humanSize(a.Size)
	}
	return mediaStatusName(l, a.Status)
}

// attachmentName names an attachment in a sentence: its file name, else its
// role and variant, as "image (HD)".
func attachmentName(l loc, a vault.Attachment) string {
	if a.Filename != "" {
		return shortName(a.Filename, 40)
	}
	role := roleName(l, a.Role)
	if lb := attachmentLabel(l, a, ""); lb != role && a.Role != "file" {
		return l.Tf("%s (%s)", role, lb)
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
