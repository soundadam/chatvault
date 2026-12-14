package cli

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// The Media screen's filters, cycled with f and t; "" is all.
var (
	mediaStatuses = []string{"", vault.MediaStored, vault.MediaMissing, vault.MediaPending}
	mediaRoles    = []string{"", "image", "video", "file", "voice"}
)

// mediaLimit caps how many attachments the Media screen lists.
const mediaLimit = 2000

// mediaScreen lists the vault's attachments, newest first, with the
// selected one's details beside the list (or, on a narrow screen, instead
// of it).
type mediaScreen struct {
	status, role int // indexes into mediaStatuses, mediaRoles
	items        []vault.MediaItem
	cursor       int
	detail       bool // the detail pane has the keys
	loaded       bool
	err          error
	seq          int             // drops results of a load overtaken by another
	query        textinput.Model // / searches file names, messages and chats
	searching    bool            // the query has the keys
}

type mediaLoadedMsg struct {
	seq   int
	items []vault.MediaItem
	err   error
}

func (s *mediaScreen) name() string            { return "Media" }
func (s *mediaScreen) typing(*uiModel) bool    { return s.searching }
func (s *mediaScreen) open(m *uiModel) tea.Cmd { return s.reload(m) }

func (s *mediaScreen) reload(m *uiModel) tea.Cmd {
	s.seq++
	seq, v, ctx := s.seq, m.v, m.ctx
	q := vault.MediaQuery{Status: mediaStatuses[s.status], Role: mediaRoles[s.role], Query: strings.TrimSpace(s.query.Value()), Limit: mediaLimit, SourceID: m.acct.only}
	return func() tea.Msg {
		items, err := v.MediaItems(ctx, q)
		return mediaLoadedMsg{seq: seq, items: items, err: err}
	}
}

func (s *mediaScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	r, ok := msg.(mediaLoadedMsg)
	if !ok {
		return nil, false
	}
	if r.seq != s.seq {
		return nil, true
	}
	var keep int64
	if it := s.selected(); it != nil {
		keep = it.ID
	}
	s.items, s.err, s.loaded, s.cursor = r.items, r.err, true, 0
	for i := range s.items {
		if s.items[i].ID == keep {
			s.cursor = i
		}
	}
	return nil, true
}

func (s *mediaScreen) selected() *vault.MediaItem {
	if s.cursor < 0 || s.cursor >= len(s.items) {
		return nil
	}
	return &s.items[s.cursor]
}

func (s *mediaScreen) split(m *uiModel) split {
	w, _ := m.size()
	return splitBody(w, 40, 64)
}

func (s *mediaScreen) rows(m *uiModel) int { return max(1, tui.InnerRows(m.bodyHeight())-1) }

func (s *mediaScreen) off(m *uiModel) int { return max(0, s.cursor-s.rows(m)+1) }

// searchKey edits the / query, reloading as it changes.
func (s *mediaScreen) searchKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "enter", "up", "down", "tab":
		s.searching = false
		s.query.Blur()
		return nil
	case "esc":
		s.searching = false
		s.query.Blur()
		s.query.SetValue("")
		return s.reload(m)
	}
	before := s.query.Value()
	var cmd tea.Cmd
	s.query, cmd = s.query.Update(k)
	if s.query.Value() != before {
		return tea.Batch(cmd, s.reload(m))
	}
	return cmd
}

func (s *mediaScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	if s.searching {
		return s.searchKey(m, k)
	}
	page := max(1, s.rows(m)-1)
	wide := s.split(m).wide
	switch k.String() {
	case "q":
		return tea.Quit
	case "/":
		if s.query.Prompt == "" {
			s.query = newInput("/ ", "file name, message or chat")
		}
		s.searching, s.detail = true, false
		return s.query.Focus()
	case "esc":
		if !s.detail && s.query.Value() != "" {
			s.query.SetValue("")
			return s.reload(m)
		}
		s.detail = false
	case "tab", "shift+tab":
		s.detail = !s.detail && s.selected() != nil
	case "up", "k":
		s.cursor = max(0, s.cursor-1)
	case "down", "j":
		s.cursor = min(len(s.items)-1, s.cursor+1)
	case "pgup", "ctrl+b":
		s.cursor = max(0, s.cursor-page)
	case "pgdown", "ctrl+f", "space":
		s.cursor = max(0, min(len(s.items)-1, s.cursor+page))
	case "home", "g":
		s.cursor = 0
	case "end", "G":
		s.cursor = max(0, len(s.items)-1)
	case "f":
		s.status = (s.status + 1) % len(mediaStatuses)
		return s.reload(m)
	case "t":
		s.role = (s.role + 1) % len(mediaRoles)
		return s.reload(m)
	case "r":
		return s.reload(m)
	case "enter":
		if !wide && !s.detail {
			s.detail = s.selected() != nil
			return nil
		}
		return s.openSelected(m, false)
	case "O":
		return s.openSelected(m, true)
	}
	return nil
}

// openSelected opens the selected attachment, or reveals it, as openStored.
func (s *mediaScreen) openSelected(m *uiModel, reveal bool) tea.Cmd {
	it := s.selected()
	if it == nil {
		return nil
	}
	if it.Status != vault.MediaStored || it.RelPath == "" {
		m.setStatus(notStoredHint(it.Attachment), true)
		return nil
	}
	return openStored(m, it.Attachment, reveal)
}

func (s *mediaScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	sp := s.split(m)
	if (sp.wide && e.x >= sp.leftW) || (!sp.wide && s.detail) {
		if e.click {
			s.detail = s.selected() != nil
		}
		return nil
	}
	if e.wheel != 0 {
		s.cursor = max(0, min(len(s.items)-1, s.cursor+e.wheel*3))
		return nil
	}
	s.detail = false
	row := e.y - 2 // the border and the filter line
	if i := s.off(m) + row; row >= 0 && i < len(s.items) {
		if i == s.cursor {
			return s.key(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		s.cursor = i
	}
	return nil
}

func (s *mediaScreen) view(m *uiModel, w, h int) string {
	sp := splitBody(w, 40, 64)
	if !sp.wide {
		if s.detail && s.selected() != nil {
			return s.detailPanel(m, w, h, true)
		}
		return s.listPanel(m, w, h, true)
	}
	return joinPanes(s.listPanel(m, sp.leftW, h, !s.detail), s.detailPanel(m, sp.right, h, s.detail))
}

func (s *mediaScreen) listPanel(m *uiModel, w, h int, focused bool) string {
	th := m.theme
	in := tui.Inner(w)
	filter := fmt.Sprintf("f %s · t %s", or(mediaStatuses[s.status], "all"), or(mediaRoles[s.role], "all kinds"))
	if s.loaded {
		filter += fmt.Sprintf(" · %d shown", len(s.items))
		if len(s.items) == mediaLimit {
			filter += " (newest)"
		}
	}
	lines := []string{" " + th.MutedStyle().Render(filter)}
	if s.searching || s.query.Value() != "" {
		lines[0] = " " + s.query.View() + "  " + th.MutedStyle().Render(filter)
	}
	switch {
	case s.err != nil:
		lines = append(lines, " "+th.ErrStyle().Render(s.err.Error()))
	case !s.loaded:
		lines = append(lines, " "+th.MutedStyle().Render("loading…"))
	case len(s.items) == 0:
		lines = append(lines, " "+th.MutedStyle().Render("No attachments match. f and t change the filters, / searches; M rescans."))
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.items) && i < end; i++ {
		it := &s.items[i]
		date := time.Unix(it.Time, 0).Format("2006-01-02")
		if in < 50 {
			date = time.Unix(it.Time, 0).Format("01-02")
		}
		left := date + "  " + attachmentLabel(it.Attachment, "") + "  " + it.ChatName
		lines = append(lines, tui.Row(th, left, m.acct.tag(it.SourceID)+attachmentState(it.Attachment)+" ", in, i == s.cursor, th.Status(it.Status)))
	}
	info := ""
	if len(s.items) > s.rows(m) {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.items))
	}
	return tui.Panel{Title: "Media" + m.acct.title(), Info: info, Lines: lines, Focused: focused, Accent: th.Accent(scrMedia)}.Render(th, w, h)
}

func (s *mediaScreen) detailPanel(m *uiModel, w, h int, focused bool) string {
	th := m.theme
	p := tui.Panel{Title: "Attachment", Focused: focused, Accent: th.Accent(scrMedia)}
	it := s.selected()
	if it == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render("Select an attachment to see where it is.")}
		return p.Render(th, w, h)
	}
	in := tui.Inner(w)
	a := it.Attachment
	field := func(k, v string) {
		p.Lines = append(p.Lines, " "+th.MutedStyle().Render(tui.Fit(k, 9))+" "+ansi.Truncate(v, max(1, in-11), "…"))
	}
	chat := it.ChatName
	if chat != it.Chat {
		chat += " (" + it.Chat + ")"
	}
	field("chat", chat+" · "+or(it.Kind, "?"))
	field("date", time.Unix(it.Time, 0).Format("2006-01-02 15:04"))
	kind := a.Role
	if a.Variant != "" {
		kind += " · " + attachmentLabel(a, "")
	}
	field("kind", kind)
	if a.Filename != "" {
		field("file", a.Filename)
	}
	if a.Size > 0 {
		field("size", humanSize(a.Size))
	}
	p.Lines = append(p.Lines, " "+th.MutedStyle().Render(tui.Fit("status", 9))+" "+th.Status(a.Status).Render(a.Status))
	if a.RelPath != "" {
		field("vault", a.RelPath)
	}
	if a.SourcePath != "" {
		field("wechat", a.SourcePath)
	}
	if it.Text != "" {
		field("message", oneLine(it.Text))
	}
	p.Lines = append(p.Lines, "")
	if a.Status == vault.MediaStored && a.RelPath != "" {
		p.Lines = append(p.Lines, " "+th.MutedStyle().Render("enter open · O reveal in Finder"))
	} else {
		for _, l := range strings.Split(ansi.Wrap(notStoredHint(a), max(10, in-2), ""), "\n") {
			p.Lines = append(p.Lines, " "+th.WarnStyle().Render(l))
		}
	}
	return p.Render(th, w, h)
}

func (s *mediaScreen) help(m *uiModel) []tui.Hint {
	if s.searching {
		return []tui.Hint{{Text: "enter keep", Rank: 0}, {Text: "esc clear", Rank: 0}}
	}
	return []tui.Hint{{Text: "↑↓ move", Rank: 0}, {Text: "enter open", Rank: 0}, {Text: "O reveal", Rank: 2},
		{Text: "f status", Rank: 1}, {Text: "t kind", Rank: 1}, {Text: "/ search", Rank: 2}, {Text: "tab pane", Rank: 4},
		{Text: "M rescan", Rank: 3}, {Text: "q quit", Rank: 0}}
}

func (s *mediaScreen) guide() tui.Section {
	return tui.Section{Title: "Media", Keys: []tui.Key{
		{Keys: "↑↓ j k", What: "move through attachments, newest first"},
		{Keys: "f", What: "filter by status: all, stored, missing, pending"},
		{Keys: "t", What: "filter by kind: all, image, video, file, voice"},
		{Keys: "/", What: "search file names, message text and chat names (esc clears)"},
		{Keys: "enter", What: "open in its app (narrow: show details first)"},
		{Keys: "O", What: "reveal in Finder"},
		{Keys: "tab / esc", What: "switch to / leave the detail pane"},
		{Keys: "r", What: "reload"},
	}}
}
