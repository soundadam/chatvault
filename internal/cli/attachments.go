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
func attachmentBadges(atts []vault.Attachment, text string, style badgeStyle) string {
	var out []string
	for _, a := range atts {
		b := "[" + attachmentLabel(a, text) + " · " + attachmentState(a) + "]"
		if style != nil {
			b = style(b, a.Status == vault.MediaStored)
		}
		out = append(out, b)
	}
	return strings.Join(out, " ")
}

// attachmentLabel says what an attachment is: the variant of an image (HD,
// std, thumb), the name of a file unless text has it, else the format.
func attachmentLabel(a vault.Attachment, text string) string {
	switch a.Role {
	case "image":
		switch a.Variant {
		case "hd":
			return "HD"
		case "std", "thumb":
			return a.Variant
		}
		return "image"
	case "thumb":
		return "thumb"
	case "file":
		if a.Filename != "" && !strings.Contains(text, a.Filename) {
			return shortName(a.Filename, 32)
		}
	}
	if a.Ext != "" {
		return a.Ext
	}
	return a.Role
}

// attachmentState is a stored attachment's size, else its status.
func attachmentState(a vault.Attachment) string {
	switch {
	case a.Status == vault.MediaStored && a.Size > 0:
		return humanSize(a.Size)
	case a.Status == "":
		return "unknown"
	}
	return a.Status
}

// attachmentName names an attachment in a sentence: its file name, else its
// role and variant, as "image (HD)".
func attachmentName(a vault.Attachment) string {
	if a.Filename != "" {
		return shortName(a.Filename, 40)
	}
	if l := attachmentLabel(a, ""); l != a.Role && a.Role != "file" {
		return a.Role + " (" + l + ")"
	}
	return a.Role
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
