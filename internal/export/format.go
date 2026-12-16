package export

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

type writer struct {
	w      *bufio.Writer
	format string
	chat   *vault.Chat
	outDir string
	assets *assets
	day    string
	n      int
}

func newWriter(w io.Writer, format string, c *vault.Chat, a *assets, outPath string) *writer {
	return &writer{
		w:      bufio.NewWriterSize(w, 64<<10),
		format: format,
		chat:   c,
		outDir: filepath.Dir(outPath),
		assets: a,
	}
}

type exportAttachment struct {
	Role      string `json:"role"`
	Variant   string `json:"variant,omitempty"`
	Filename  string `json:"filename,omitempty"`
	Ext       string `json:"ext,omitempty"`
	Size      int64  `json:"size,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Path      string `json:"path"`
	VaultPath string `json:"vault_path,omitempty"`
	// PlayablePath links a playable copy of a voice note, when the target
	// asks for one (Config.Voice) and it could be made.
	PlayablePath string `json:"playable_path,omitempty"`
}

// link is what a person-facing file points at: the playable copy if any.
func (a exportAttachment) link() string {
	if a.PlayablePath != "" {
		return a.PlayablePath
	}
	return a.Path
}

// line is one message in a jsonl or json file.
type line struct {
	ID          int64              `json:"id"`
	Time        string             `json:"time"`
	TS          int64              `json:"ts"`
	Sender      string             `json:"sender,omitempty"`
	SenderName  string             `json:"sender_name,omitempty"`
	FromMe      bool               `json:"from_me,omitempty"`
	Kind        string             `json:"kind"`
	Text        string             `json:"text"`
	Data        json.RawMessage    `json:"data,omitempty"`
	Recalled    bool               `json:"recalled,omitempty"`
	Attachments []exportAttachment `json:"attachments,omitempty"`
}

func (w *writer) entry(e *vault.Entry, name string, fromMe bool) error {
	t := time.Unix(e.Time, 0)
	w.n++
	switch w.format {
	case "jsonl", "json":
		return w.jsonEntry(e, name, fromMe, t)
	default:
		return w.textEntry(e, name, t)
	}
}

// linkTo is how the file being written links the file at abs: relative to
// its own folder.
func (w *writer) linkTo(abs string) string {
	if w.outDir != "" {
		if rel, err := filepath.Rel(w.outDir, abs); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

func (w *writer) exportAttachments(atts []vault.Attachment) []exportAttachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]exportAttachment, 0, len(atts))
	for _, a := range atts {
		if a.RelPath == "" {
			continue
		}
		abs, ok := w.assets.place(a.RelPath, cloneRel(a))
		if !ok {
			continue
		}
		ea := exportAttachment{
			Role:      a.Role,
			Variant:   a.Variant,
			Filename:  a.Filename,
			Ext:       a.Ext,
			Size:      a.Size,
			SHA256:    a.SHA256,
			Path:      w.linkTo(abs),
			VaultPath: a.RelPath,
		}
		if p := w.assets.playableVoice(a); p != "" {
			if abs, ok := w.assets.place(p, playableRel(a.SHA256, w.assets.voice)); ok {
				ea.PlayablePath = w.linkTo(abs)
			}
		}
		out = append(out, ea)
	}
	return out
}

// jsonEntry writes one message as JSON: a bare object per line for jsonl, or
// an element of one array for json.
func (w *writer) jsonEntry(e *vault.Entry, name string, fromMe bool, t time.Time) error {
	b, err := json.Marshal(line{
		ID: e.ID, Time: t.Format(time.RFC3339), TS: e.Time, Sender: e.Sender, SenderName: name,
		FromMe: fromMe, Kind: e.Kind, Text: e.Text, Data: e.Data, Recalled: e.Recalled,
		Attachments: w.exportAttachments(e.Attachments),
	})
	if err != nil {
		return err
	}
	if w.format == "jsonl" {
		w.w.Write(b)
		return w.w.WriteByte('\n')
	}
	if w.n == 1 {
		w.w.WriteString("[\n  ")
	} else {
		w.w.WriteString(",\n  ")
	}
	_, err = w.w.Write(b)
	return err
}

// textEntry writes one message for a person to read: Markdown (md) or plain
// text (txt). The two share a layout and differ only in markup.
func (w *writer) textEntry(e *vault.Entry, name string, t time.Time) error {
	md := w.format == "md"
	if w.n == 1 {
		if md {
			fmt.Fprintf(w.w, "# %s · %s\n", w.chat.Name(), t.Format("2006-01"))
		} else {
			fmt.Fprintf(w.w, "%s · %s\n", w.chat.Name(), t.Format("2006-01"))
		}
	}
	if day := t.Format("2006-01-02 Mon"); day != w.day {
		w.day = day
		if md {
			fmt.Fprintf(w.w, "\n## %s\n\n", day)
		} else {
			fmt.Fprintf(w.w, "\n%s\n\n", day)
		}
	}
	who := name
	if who == "" {
		who = "?"
	}
	if e.Kind == "system" || e.Kind == "recall" || e.Kind == "pat" {
		if md {
			fmt.Fprintf(w.w, "- %s _%s_\n", t.Format("15:04"), inline(e.Text))
		} else {
			fmt.Fprintf(w.w, "%s %s\n", t.Format("15:04"), inline(e.Text))
		}
		return nil
	}
	text := w.formatTextWithAttachments(e, md)
	if e.Kind == "quote" {
		var d struct {
			Refer struct {
				Name string `json:"name"`
				Text string `json:"text"`
			} `json:"refer"`
		}
		if json.Unmarshal(e.Data, &d) == nil && d.Refer.Text != "" {
			text += "\n> " + d.Refer.Name + ": " + d.Refer.Text
		}
	}
	mark := ""
	if e.Recalled {
		if md {
			mark = " ~~(已撤回)~~"
		} else {
			mark = " (已撤回)"
		}
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if md {
		fmt.Fprintf(w.w, "- %s **%s**%s: %s\n", t.Format("15:04"), inline(who), mark, lines[0])
	} else {
		fmt.Fprintf(w.w, "%s %s%s: %s\n", t.Format("15:04"), who, mark, lines[0])
	}
	for _, l := range lines[1:] {
		fmt.Fprintf(w.w, "  %s\n", l)
	}
	return nil
}

func (w *writer) formatTextWithAttachments(e *vault.Entry, md bool) string {
	atts := w.exportAttachments(e.Attachments)
	if len(atts) == 0 {
		return e.Text
	}
	if !md {
		var paths []string
		for _, a := range atts {
			paths = append(paths, a.link())
		}
		return e.Text + " (" + strings.Join(paths, ", ") + ")"
	}

	byRole := map[string]exportAttachment{}
	for _, a := range atts {
		if _, ok := byRole[a.Role]; !ok {
			byRole[a.Role] = a
		}
	}

	switch e.Kind {
	case "image":
		if a, ok := byRole["image"]; ok {
			return fmt.Sprintf("![图片](<%s>)", a.Path)
		}
	case "file":
		if a, ok := byRole["file"]; ok {
			label := a.Filename
			if label == "" {
				label = strings.TrimSpace(strings.TrimPrefix(e.Text, "[文件]"))
			}
			if label == "" {
				label = "附件"
			}
			return fmt.Sprintf("[文件] [%s](<%s>)", escapeMDLabel(label), a.Path)
		}
	case "video":
		vid, hasVid := byRole["video"]
		thumb, hasThumb := byRole["thumb"]
		switch {
		case hasVid && hasThumb:
			return fmt.Sprintf("[视频] ([播放](<%s>))\n![视频缩略图](<%s>)", vid.Path, thumb.Path)
		case hasVid:
			return fmt.Sprintf("[视频] ([播放](<%s>))", vid.Path)
		case hasThumb:
			return fmt.Sprintf("[视频]\n![视频缩略图](<%s>)", thumb.Path)
		}
	case "voice":
		if a, ok := byRole["voice"]; ok {
			return fmt.Sprintf("%s ([音频](<%s>))", e.Text, a.link())
		}
	}

	// Anything else, "mixed" included: every attachment, images inline.
	var links []string
	for _, a := range atts {
		if a.Role == "image" {
			links = append(links, fmt.Sprintf("![图片](<%s>)", a.Path))
			continue
		}
		label := a.Filename
		if label == "" {
			label = a.Role
		}
		links = append(links, fmt.Sprintf("[%s](<%s>)", escapeMDLabel(label), a.Path))
	}
	return e.Text + " " + strings.Join(links, " ")
}

func escapeMDLabel(s string) string {
	r := strings.NewReplacer("[", `\[`, "]", `\]`, "\n", " ")
	return r.Replace(s)
}

func inline(s string) string { return strings.ReplaceAll(s, "\n", " ") }

func (w *writer) close() error {
	if w.format == "json" {
		if w.n == 0 {
			w.w.WriteString("[]\n")
		} else {
			w.w.WriteString("\n]\n")
		}
	}
	return w.w.Flush()
}

// FormatMonthPlain renders one month of a chat as plain text, laid out as
// a txt export but linking no attachments and free of terminal escapes and
// other control characters, ready for a clipboard. month may be any instant
// in the month. It returns "" and 0 for a month with no messages.
func FormatMonthPlain(ctx context.Context, v *vault.Vault, c vault.Chat, month time.Time) (text string, msgCount int, err error) {
	month = vault.Month(month.Unix())
	names, err := v.Names(ctx, c.SourceID)
	if err != nil {
		return "", 0, err
	}
	src, err := v.Source(ctx, c.SourceID)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	w := newWriter(&b, "txt", &c, &assets{ctx: ctx, vaultDir: v.Dir, mode: MediaNone}, "")
	err = v.Entries(ctx, c.SourceID, c.Chat, month.Unix(), month.AddDate(0, 1, 0).Unix(), func(e *vault.Entry) error {
		msgCount++
		return w.entry(e, senderName(e.Sender, names, src.Self, &c), e.Sender != "" && e.Sender == src.Self)
	})
	if err == nil {
		err = w.close()
	}
	if err != nil {
		return "", 0, err
	}
	return plain(b.String()), msgCount, nil
}

var ansiEscape = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)

// plain drops ANSI escape sequences and control characters other than
// line breaks and tabs.
func plain(s string) string {
	s = ansiEscape.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}
