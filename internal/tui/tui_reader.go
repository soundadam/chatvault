package tui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

type (
	monthMsg struct {
		source int64
		chat   string
		months []vault.MonthCount
		month  int
		lines  []string
		files  []export.File
		marks  []attMark
		at     monthAt
		hit    int // 1 + the line of the message jumped to; 0: none
		err    error
	}
	revealMsg struct {
		path   string
		opened bool // opened in its app, not shown in the file browser
		err    error
		// copied, when set, reports a month copied with y instead of a
		// file shown; it rides on revealMsg so the Chats screen, which
		// already takes revealMsg, shows it.
		copied *copiedMsg
	}
	// copiedMsg is a month of a chat put on the clipboard as plain text.
	copiedMsg struct {
		chat  string // its name, as shown
		month string // 2006-01
		n     int    // messages copied; 0: the month had none
	}
)

// monthAt is where a loaded month is shown from.
type monthAt int

const (
	atEnd  monthAt = iota
	atTop          // the start, as when scrolling on into it
	atSame         // where it was, as when reloading it
)

// loadMonth reads month i of chat c (i < 0: the latest) as display lines,
// to be shown from where at says.
func (m *uiModel) loadMonth(c vault.Chat, i int, at monthAt) tea.Cmd {
	return m.loadMonthHit(c, i, at, nil)
}

// loadMonthHit is loadMonth; given a search hit, it loads the hit's month
// instead and shows it from the hit's message.
func (m *uiModel) loadMonthHit(c vault.Chat, i int, at monthAt, hit *vault.SearchHit) tea.Cmd {
	v, ctx, th, l := m.v, m.ctx, m.theme, m.loc
	badge := func(b string, stored bool) string {
		b = strings.ReplaceAll(b, " ", " ") // so a badge wraps whole
		if stored {
			return kit.Fg(th.Brand).Render(b)
		}
		return th.MutedStyle().Render(b)
	}
	return func() tea.Msg {
		fail := func(err error) tea.Msg { return monthMsg{source: c.SourceID, chat: c.Chat, err: err} }
		months, err := v.Months(ctx, c.SourceID, c.Chat)
		if err != nil || len(months) == 0 {
			return fail(err)
		}
		if hit != nil {
			i = -1
			for j := range months {
				if months[j].Month.Equal(vault.Month(hit.Time)) {
					i = j
				}
			}
		}
		if i < 0 || i >= len(months) {
			i = len(months) - 1
		}
		names, err := v.Names(ctx, c.SourceID)
		if err != nil {
			return fail(err)
		}
		src, err := v.Source(ctx, c.SourceID)
		if err != nil {
			return fail(err)
		}
		files, err := export.ChatFiles(ctx, v, c.SourceID, c.Chat)
		if err != nil {
			return fail(err)
		}
		from := months[i].Month
		var lines []string
		var marks []attMark
		day, hitLine := "", 0
		err = v.EntriesWithMedia(ctx, c.SourceID, c.Chat, from.Unix(), from.AddDate(0, 1, 0).Unix(), func(e *vault.Entry) error {
			if d := dayHeading(l, time.Unix(e.Time, 0)); d != day {
				day = d
				lines = append(lines, "", th.MutedStyle().Render("── "+d+" ──"))
			}
			if len(e.Attachments) > 0 {
				marks = append(marks, attMark{line: len(lines), id: e.ID, text: e.Text, atts: e.Attachments})
			}
			if hit != nil && e.ID == hit.MessageID {
				hitLine = len(lines) + 1
			}
			lines = append(lines, view.FormatEntry(l.T, e, &c, names, src.Self, badge)[6:])
			return nil
		})
		return monthMsg{source: c.SourceID, chat: c.Chat, months: months, month: i, lines: lines, files: files, marks: marks, at: at, hit: hitLine, err: err}
	}
}

func (m *uiModel) monthLoaded(msg monthMsg) {
	if m.chat == nil || m.chat.Chat != msg.chat || m.chat.SourceID != msg.source {
		return // a chat no longer shown
	}
	if msg.err != nil {
		m.setStatus(msg.err.Error(), true)
		return
	}
	var sel int64
	if m.selecting() {
		sel = m.marks[m.attCur].id
	}
	m.months, m.month, m.lines, m.files, m.rows = msg.months, msg.month, msg.lines, msg.files, nil
	m.marks, m.attCur, m.hit = msg.marks, -1, msg.hit
	if m.hit > 0 {
		m.scrollToHit()
		return
	}
	switch msg.at {
	case atTop:
		m.scroll = 0
	case atEnd:
		m.scroll = m.maxScroll()
	case atSame:
		m.scroll = min(m.scroll, m.maxScroll())
		for i, mk := range m.marks {
			if mk.id == sel {
				m.attCur = i
			}
		}
	}
}

func (m *uiModel) revealed(msg revealMsg) {
	switch {
	case msg.err == nil && msg.copied != nil && msg.copied.n == 0:
		m.setStatus(m.loc.Tf("nothing to copy: %s has no messages in %s", msg.copied.chat, msg.copied.month), false)
	case msg.err == nil && msg.copied != nil:
		c := msg.copied
		m.setStatus(m.loc.Tn(c.n, "copied %d message (%s) to clipboard", "copied %d messages (%s) to clipboard", c.n, c.month), false)
	case msg.err != nil && msg.path != "":
		m.setStatus(m.loc.Tf("could not open %s: %s", tilde(msg.path), msg.err.Error()), true)
	case msg.err != nil:
		m.setStatus(msg.err.Error(), true)
	case msg.opened:
		m.setStatus(m.loc.Tf("opened: %s", tilde(msg.path)), false)
	default:
		m.setStatus(m.loc.Tf("shown: %s", tilde(msg.path)), false)
	}
}

// exportFile picks the file to point at for month (empty: the latest one):
// the md target's if there is one, and names the other formats it is in.
func exportFile(files []export.File, month string) (f export.File, others []string, ok bool) {
	if month == "" {
		for _, x := range files {
			month = max(month, x.Month)
		}
	}
	for _, x := range files {
		if x.Month != month {
			continue
		}
		if !ok || (x.Format == "md" && f.Format != "md") {
			if ok {
				others = append(others, f.Format)
			}
			f, ok = x, true
			continue
		}
		others = append(others, x.Format)
	}
	return f, others, ok
}

// revealPath shows a file in the system's file browser; a variable so tests
// do not open windows.
var revealPath = func(p string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", "-R", p).Run()
	}
	return exec.Command("xdg-open", filepath.Dir(p)).Run()
}

// reveal shows c's export file for month (empty: the latest) in the file
// browser.
func (m *uiModel) reveal(c vault.Chat, month string) tea.Cmd {
	v, ctx, l := m.v, m.ctx, m.loc
	return func() tea.Msg {
		files, err := export.ChatFiles(ctx, v, c.SourceID, c.Chat)
		if err != nil {
			return revealMsg{err: err}
		}
		f, _, ok := exportFile(files, month)
		if !ok {
			if m.demo != nil {
				return revealMsg{err: errors.New(l.T("the demo has no export targets, so no export files: set up exports on your own vault"))}
			}
			return revealMsg{err: errors.New(l.Tf("no export file for %s yet: press s to sync, which writes the exports", c.Name()))}
		}
		return revealMsg{path: f.Path, err: revealPath(f.Path)}
	}
}

// copyMonth puts month of c on the clipboard as plain text, read off the
// UI loop: the command returns the clipboard write and the status together.
func (m *uiModel) copyMonth(c vault.Chat, month time.Time) tea.Cmd {
	v, ctx := m.v, m.ctx
	return func() tea.Msg {
		text, n, err := export.FormatMonthPlain(ctx, v, c, month)
		if err != nil {
			return revealMsg{err: err}
		}
		done := revealMsg{copied: &copiedMsg{chat: c.Name(), month: month.Format("2006-01"), n: n}}
		if n == 0 {
			return done
		}
		return tea.BatchMsg{tea.SetClipboard(text), func() tea.Msg { return done }}
	}
}

// dayHeading is a day in the reader, as "2026-03-02 Mon" or
// "2026-03-02 周一".
func dayHeading(l loc, t time.Time) string {
	if l.zh() {
		return t.Format("2006-01-02") + " " + []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}[t.Weekday()]
	}
	return t.Format("2006-01-02 Mon")
}

// tilde shortens a path under the home directory to ~/...
func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rel, err := filepath.Rel(home, p); err == nil && filepath.IsLocal(rel) {
			return filepath.Join("~", rel)
		}
	}
	return p
}

// scrollBy scrolls the reader by d rows; past either end of a month it
// carries on into the next one.
func (m *uiModel) scrollBy(d int) tea.Cmd {
	if m.chat == nil {
		return nil
	}
	switch {
	case d < 0 && m.scroll == 0 && m.month > 0 && m.lines != nil:
		return m.loadMonth(*m.chat, m.month-1, atEnd)
	case d > 0 && m.scroll >= m.maxScroll() && m.month < len(m.months)-1 && m.lines != nil:
		return m.loadMonth(*m.chat, m.month+1, atTop)
	}
	m.scroll = max(0, min(m.maxScroll(), m.scroll+d))
	return nil
}

func (m *uiModel) updateChat(msg tea.KeyPressMsg) tea.Cmd {
	rows := m.bodyRows()
	switch msg.String() {
	case "esc":
		if m.selecting() {
			m.attCur = -1
			m.setStatus("", false)
			return nil
		}
		m.backToList()
	case "q", "left", "backspace":
		m.backToList()
	case "tab":
		m.moveAtt(1)
	case "shift+tab":
		m.moveAtt(-1)
	case "enter":
		return m.openAtt(false)
	case "O":
		return m.openAtt(true)
	case "up", "k":
		return m.scrollBy(-1)
	case "down", "j":
		return m.scrollBy(1)
	case "pgup", "ctrl+b":
		return m.scrollBy(-(rows - 1))
	case "pgdown", "ctrl+f", "space":
		return m.scrollBy(rows - 1)
	case "home", "g":
		m.scroll = 0
	case "end", "G":
		m.scroll = m.maxScroll()
	case "[", "p":
		if m.month > 0 {
			return m.loadMonth(*m.chat, m.month-1, atEnd)
		}
	case "]", "n":
		if m.month < len(m.months)-1 {
			return m.loadMonth(*m.chat, m.month+1, atTop)
		}
	case "o":
		if len(m.months) > 0 {
			return m.reveal(*m.chat, m.months[m.month].Month.Format("2006-01"))
		}
	case "y":
		if m.chat != nil && len(m.months) > 0 {
			return m.copyMonth(*m.chat, m.months[m.month].Month)
		}
	}
	return nil
}

// readerWidth is the width the reader wraps messages to.
func (m *uiModel) readerWidth() int { return max(10, kit.Inner(m.chatsSplit().right)-1) }

// bodyRows are the reader's message rows, below the export path.
func (m *uiModel) bodyRows() int { return max(1, kit.InnerRows(m.bodyHeight())-1) }

// chatRows are the month's lines wrapped to the reader's width.
func (m *uiModel) chatRows() []string {
	w := m.readerWidth()
	if m.rows == nil || m.rowsW != w {
		m.rows, m.rowsW, m.lineRow = m.rows[:0], w, m.lineRow[:0]
		for _, l := range m.lines {
			m.lineRow = append(m.lineRow, len(m.rows))
			m.rows = append(m.rows, wrapRows(l, w)...)
		}
	}
	return m.rows
}

func (m *uiModel) maxScroll() int { return max(0, len(m.chatRows())-m.bodyRows()) }

// wrapRows breaks a line into rows of at most w cells, continuing under the
// text after the time, as in "15:04  who: text".
func wrapRows(l string, w int) []string {
	const indent = 7
	n := ansi.StringWidth(l)
	if n <= w {
		return []string{l}
	}
	if w < indent+10 {
		return []string{ansi.Truncate(l, w, "…")}
	}
	head, body := ansi.Cut(l, 0, indent), ansi.Cut(l, indent, n)
	var out []string
	if ansi.Strip(body) == body {
		// Plain text, as most messages are: kit.Wrap keeps English words
		// whole and never starts a row with "，" or "。".
		out = kit.Wrap(body, w-indent)
	} else if out = strings.Split(ansi.Wrap(body, w-indent, ""), "\n"); ansi.StringWidth(out[0]) < (w-indent)/2 {
		// A long run with no spaces, as Chinese text is, went whole onto
		// the next row: break it where the row ends instead.
		out = strings.Split(ansi.Hardwrap(body, w-indent, true), "\n")
	}
	for i := range out {
		if i == 0 {
			out[i] = head + out[i]
		} else {
			out[i] = strings.Repeat(" ", indent) + out[i]
		}
	}
	return out
}

// readerPanel is the chat's month, or a hint when no chat is shown.
func (m *uiModel) readerPanel(w, h int, focused bool) string {
	th, l := m.theme, m.loc
	p := kit.Panel{Title: l.T("Reader"), Focused: focused, Accent: th.Accent(scrChats)}
	c := m.chat
	if c == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render(l.T("Select a chat to read it here."))}
		return p.Render(th, w, h)
	}
	p.Title = c.Name()
	if c.Name() != c.Chat {
		p.Title += " · " + c.Chat
	}
	if len(m.months) > 0 {
		mc := m.months[m.month]
		p.Info = l.Tf("%s (%d) · month %d/%d", mc.Month.Format("2006-01"), mc.Count, m.month+1, len(m.months))
		if n := len(m.marks); n > 0 {
			p.Info += l.Tf(" · %d with media", n)
		}
	}
	in := kit.Inner(w)
	p.Lines = append(p.Lines, " "+th.MutedStyle().Render(m.fileLine(in-1)))
	all := m.chatRows()
	m.scroll = min(m.scroll, m.maxScroll())
	selFrom, selTo := -1, -1
	if m.selecting() {
		selFrom, selTo = m.markRows(m.attCur)
	}
	hitFrom, hitTo := m.hitRows()
	for i, end := m.scroll, m.scroll+m.bodyRows(); i < len(all) && i < end; i++ {
		row := " " + ansi.Truncate(all[i], in-1, "…")
		switch {
		case i >= selFrom && i < selTo:
			row = th.Selected().Render(kit.Fit(ansi.Strip(row), in))
		case i >= hitFrom && i < hitTo:
			row = th.Selected().Foreground(th.Accent(scrSearch)).Render(kit.Fit(ansi.Strip(row), in))
		}
		p.Lines = append(p.Lines, row)
	}
	if m.lines == nil {
		p.Lines = append(p.Lines, " "+th.MutedStyle().Render(l.T("loading…")))
	}
	return p.Render(th, w, h)
}

// fileLine says where the shown month is exported, keeping the end of the
// path when it is too long for w.
func (m *uiModel) fileLine(w int) string {
	if len(m.months) == 0 {
		return ""
	}
	f, others, ok := exportFile(m.files, m.months[m.month].Month.Format("2006-01"))
	if !ok {
		if m.demo != nil {
			return ansi.Truncate(m.loc.T("demo: no export targets"), w, "…")
		}
		return ansi.Truncate(m.loc.T("not exported yet: sync writes the exports"), w, "…")
	}
	tail := ""
	if len(others) > 0 {
		tail = m.loc.Tf(" (also %s)", strings.Join(others, ", "))
	}
	p := tilde(f.Path)
	if over := ansi.StringWidth(p) + ansi.StringWidth(tail) - w; over > 0 {
		p = ansi.TruncateLeft(p, over+1, "…")
	}
	return ansi.Truncate(p+tail, w, "…")
}
