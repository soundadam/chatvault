package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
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
	// showCold also lists the cold archive's attachments: chats out of
	// scope, history kept. V toggles it.
	showCold bool
}

type mediaLoadedMsg struct {
	seq   int
	items []vault.MediaItem
	err   error
}

func (s *mediaScreen) name(l loc) string       { return l.T("Media") }
func (s *mediaScreen) typing(*uiModel) bool    { return s.searching }
func (s *mediaScreen) open(m *uiModel) tea.Cmd { return s.reload(m) }

func (s *mediaScreen) reload(m *uiModel) tea.Cmd {
	s.seq++
	seq, v, ctx := s.seq, m.v, m.ctx
	q := vault.MediaQuery{Status: mediaStatuses[s.status], Role: mediaRoles[s.role], Query: strings.TrimSpace(s.query.Value()), Limit: mediaLimit, SourceID: m.acct.only, InScopeOnly: !s.showCold}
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

func (s *mediaScreen) rows(m *uiModel) int { return max(1, kit.InnerRows(m.bodyHeight())-1) }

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
		return m.quit()
	case "/":
		if s.query.Prompt == "" {
			s.query = newInput("/ ", m.loc.T("file name, message or chat"))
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
	case "V":
		s.showCold = !s.showCold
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
		m.setStatus(notStoredHint(m.loc, it.Attachment), true)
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
	th, l := m.theme, m.loc
	in := kit.Inner(w)
	status, role := l.T("all"), l.T("all kinds")
	if st := mediaStatuses[s.status]; st != "" {
		status = view.MediaStatusName(l.T, st)
	}
	if r := mediaRoles[s.role]; r != "" {
		role = view.RoleName(l.T, r)
	}
	filter := fmt.Sprintf("f %s · t %s · %s", status, role, coldToggle(l, s.showCold))
	if s.loaded {
		filter += " · " + l.Tf("%d shown", len(s.items))
		if len(s.items) == mediaLimit {
			filter += l.T(" (newest)")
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
		lines = append(lines, " "+th.MutedStyle().Render(l.T("loading…")))
	case len(s.items) == 0:
		empty := l.T("No matching attachments.")
		if m.detailed {
			empty = l.T("No attachments match. f and t change the filters, / searches; M rescans.")
			if !s.showCold {
				empty = l.T("No attachments match. f and t change the filters, / searches; V adds paused chats, M rescans.")
			}
		}
		for _, t := range kit.Wrap(empty, max(10, in-2)) {
			lines = append(lines, " "+th.MutedStyle().Render(t))
		}
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.items) && i < end; i++ {
		it := &s.items[i]
		date := time.Unix(it.Time, 0).Format("2006-01-02")
		if in < 50 {
			date = time.Unix(it.Time, 0).Format("01-02")
		}
		left := date + "  " + view.AttachmentLabel(l.T, it.Attachment, "") + "  " + it.ChatName
		lines = append(lines, kit.Row(th, left, m.acct.tag(it.SourceID)+view.AttachmentState(l.T, it.Attachment)+" ", in, i == s.cursor, th.Status(it.Status)))
	}
	info := ""
	if len(s.items) > s.rows(m) {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.items))
	}
	return kit.Panel{Title: l.T("Media") + m.acct.title(l), Info: info, Lines: lines, Focused: focused, Accent: th.Accent(scrMedia)}.Render(th, w, h)
}

func (s *mediaScreen) detailPanel(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	p := kit.Panel{Title: l.T("Attachment"), Focused: focused, Accent: th.Accent(scrMedia)}
	it := s.selected()
	if it == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render(l.T("Select an attachment to see where it is."))}
		return p.Render(th, w, h)
	}
	in := kit.Inner(w)
	a := it.Attachment
	field := func(k, v string) {
		p.Lines = append(p.Lines, " "+th.MutedStyle().Render(kit.Fit(k, 9))+" "+ansi.Truncate(v, max(1, in-11), "…"))
	}
	chat := it.ChatName
	if chat != it.Chat {
		chat += " (" + it.Chat + ")"
	}
	field(l.T("chat"), chat+" · "+view.Or(kindName(l, it.Kind), "?"))
	field(l.T("date"), time.Unix(it.Time, 0).Format("2006-01-02 15:04"))
	kind := view.RoleName(l.T, a.Role)
	if a.Variant != "" {
		kind += " · " + view.AttachmentLabel(l.T, a, "")
	}
	field(l.T("kind"), kind)
	if a.Filename != "" {
		field(l.T("file"), a.Filename)
	}
	if a.Size > 0 {
		field(l.T("size"), view.HumanSize(a.Size))
	}
	p.Lines = append(p.Lines, " "+th.MutedStyle().Render(kit.Fit(l.T("status"), 9))+" "+th.Status(a.Status).Render(view.MediaStatusName(l.T, a.Status)))
	if a.RelPath != "" {
		field(l.T("vault"), a.RelPath)
	}
	if a.SourcePath != "" {
		field(l.T("upstream"), a.SourcePath)
	}
	if it.Text != "" {
		field(l.T("message"), oneLine(it.Text))
	}
	switch {
	case a.Status == vault.MediaStored && a.RelPath != "":
		if m.detailed { // the footer names enter; O is in the guide
			p.Lines = append(p.Lines, "", " "+th.MutedStyle().Render(l.T("enter open · O reveal in Finder")))
		}
	default:
		p.Lines = append(p.Lines, "")
		for _, t := range kit.Wrap(notStoredHint(l, a), max(10, in-2)) {
			p.Lines = append(p.Lines, " "+th.WarnStyle().Render(t))
		}
	}
	return p.Render(th, w, h)
}

func (s *mediaScreen) help(m *uiModel) []kit.Hint {
	l := m.loc
	if s.searching {
		return []kit.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}}
	}
	return []kit.Hint{{Text: l.T("enter open"), Rank: 0}, {Text: l.T("f status"), Rank: 0}, {Text: l.T("t kind"), Rank: 0},
		{Text: l.T("/ search"), Rank: 1}, {Text: l.T("O reveal"), Rank: 2}, {Text: coldToggle(l, s.showCold), Rank: 2},
		{Text: l.T("M rescan"), Rank: 3}, {Text: l.T("tab pane"), Rank: 4}, {Text: m.quitHint(), Rank: 0}}
}

func (s *mediaScreen) guide(l loc) kit.Section {
	return kit.Section{Title: l.T("Media"), Keys: []kit.Key{
		{Keys: "↑↓ j k", What: l.T("move through attachments, newest first")},
		{Keys: "f", What: l.T("filter by status: all, stored, missing, pending")},
		{Keys: "t", What: l.T("filter by kind: all, image, video, file, voice")},
		{Keys: "/", What: l.T("search file names, message text and chat names (esc clears)")},
		{Keys: "V", What: l.T("attachments of the chats being synced, or also of paused chats")},
		{Keys: "enter", What: l.T("open in its app (narrow: show details first)")},
		{Keys: "O", What: l.T("reveal in Finder")},
		{Keys: "tab / esc", What: l.T("switch to / leave the detail pane")},
		{Keys: "r", What: l.T("reload")},
	}}
}
