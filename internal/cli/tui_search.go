package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// searchKinds are the Search screen's chat-kind filter, cycled with c;
// "" is all.
var searchKinds = append([]string{""}, chatKinds...)

// searchLimit caps how many hits the Search screen lists.
const searchLimit = 200

// searchDelay is how long typing pauses before the search runs; a variable
// so tests need not wait.
var searchDelay = 150 * time.Millisecond

// searchHead is how many lines the hit list shows above the hits: the
// input and the filters.
const searchHead = 2

// searchScreen finds messages by their text and attachment filenames,
// across every chat, newest first. On a wide screen the selected hit's day
// is shown beside the list; enter opens it in Chats.
type searchScreen struct {
	input      textinput.Model
	focus      bool // the input has the keys
	kind, role int  // indexes into searchKinds, mediaRoles
	hidden     bool // also search hidden chats
	// showCold also searches the cold archive: chats out of scope, history
	// kept. V toggles it.
	showCold bool

	hits      []vault.SearchHit
	cursor    int
	ran       string // the request the hits are for
	searching bool
	err       error
	seq       int // drops results overtaken by a newer request
	// coldHas is set when nothing in the curated set matched but the cold
	// archive has matches: the empty list says V shows them.
	coldHas bool

	pv searchPreview

	indexing        bool
	idxDone, idxAll int
	idxErr          error
}

// searchPreview is the selected hit's day, as reader lines.
type searchPreview struct {
	id    int64
	lines []string
	hit   int // 1 + the hit's line; 0: not in lines
	err   error
}

type (
	searchTickMsg   struct{ seq int }
	searchResultMsg struct {
		seq     int
		hits    []vault.SearchHit
		coldHas bool // no hits in scope, some in the cold archive
		err     error
	}
	searchPreviewMsg struct {
		pv searchPreview
	}
	searchIndexMsg struct {
		done, total int
		ch          chan tea.Msg
	}
	searchIndexDoneMsg struct{ err error }
)

func newSearchScreen() *searchScreen {
	return &searchScreen{input: newInput("› ", "")}
}

func (s *searchScreen) name(l loc) string      { return l.T("Search") }
func (s *searchScreen) typing(*uiModel) bool   { return s.focus }
func (s *searchScreen) focusInput() tea.Cmd    { s.focus = true; return s.input.Focus() }
func (s *searchScreen) blurInput()             { s.focus = false; s.input.Blur() }
func (s *searchScreen) terms() []string        { return vault.SearchTerms(s.input.Value()) }
func (s *searchScreen) split(m *uiModel) split { w, _ := m.size(); return splitBody(w, 44, 72) }

// open runs the search again, as a sync may have added messages; with no
// query yet, the input takes the keys.
func (s *searchScreen) open(m *uiModel) tea.Cmd {
	if strings.TrimSpace(s.input.Value()) == "" && s.role == 0 {
		return s.focusInput()
	}
	return s.run(m)
}

// openSearch shows the Search screen with the input taking the keys.
func (m *uiModel) openSearch() tea.Cmd {
	s := m.screens[scrSearch].(*searchScreen)
	return tea.Batch(m.switchTo(scrSearch), s.focusInput())
}

// request names what the hits are for: the query, filters and account.
func (s *searchScreen) request(m *uiModel) string {
	return fmt.Sprintf("%s|%d|%d|%v|%v|%d", strings.Join(s.terms(), " "), s.kind, s.role, s.hidden, s.showCold, m.acct.only)
}

// run starts the search now.
func (s *searchScreen) run(m *uiModel) tea.Cmd {
	s.seq++
	s.ran = s.request(m)
	q := vault.SearchQuery{Query: s.input.Value(), SourceID: m.acct.only, Role: mediaRoles[s.role], IncludeHidden: s.hidden, InScopeOnly: !s.showCold, Limit: searchLimit}
	if k := searchKinds[s.kind]; k != "" {
		q.ChatKinds = []string{k}
	}
	if len(s.terms()) == 0 && q.Role == "" {
		s.hits, s.err, s.searching, s.cursor, s.coldHas = nil, nil, false, 0, false
		s.pv = searchPreview{}
		return nil
	}
	s.searching = true
	seq, v, ctx := s.seq, m.v, m.ctx
	return func() tea.Msg {
		hits, err := v.Search(ctx, q)
		msg := searchResultMsg{seq: seq, hits: hits, err: err}
		if err == nil && len(hits) == 0 && q.InScopeOnly {
			// Nothing in the curated set: say if the cold archive has it.
			q.InScopeOnly, q.Limit = false, 1
			cold, err := v.Search(ctx, q)
			msg.coldHas = err == nil && len(cold) > 0
		}
		return msg
	}
}

// later runs the search once typing pauses.
func (s *searchScreen) later() tea.Cmd {
	s.seq++
	s.searching = true
	seq := s.seq
	return tea.Tick(searchDelay, func(time.Time) tea.Msg { return searchTickMsg{seq: seq} })
}

func (s *searchScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case searchTickMsg:
		if msg.seq != s.seq {
			return nil, true
		}
		return s.run(m), true
	case searchResultMsg:
		if msg.seq != s.seq {
			return nil, true
		}
		var keep int64
		if h := s.selected(); h != nil {
			keep = h.MessageID
		}
		s.hits, s.err, s.searching, s.cursor, s.coldHas = msg.hits, msg.err, false, 0, msg.coldHas
		for i := range s.hits {
			if s.hits[i].MessageID == keep {
				s.cursor = i
			}
		}
		return s.loadPreview(m), true
	case searchPreviewMsg:
		if h := s.selected(); h != nil && h.MessageID == msg.pv.id {
			s.pv = msg.pv
		}
		return nil, true
	case searchIndexMsg:
		s.idxDone, s.idxAll = msg.done, msg.total
		return waitSync(msg.ch), true
	case searchIndexDoneMsg:
		s.indexing = false
		if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
			s.idxErr = msg.err
		}
		return nil, true
	}
	return nil, false
}

// indexSearch fills the search index of a vault from before it had one,
// in the background; searches work meanwhile, only slower.
func (m *uiModel) indexSearch() tea.Cmd {
	s := m.screens[scrSearch].(*searchScreen)
	if s.indexing {
		return nil
	}
	s.indexing = true
	ch := make(chan tea.Msg, 16)
	v, ctx := m.v, m.ctx
	go func() {
		_, err := v.EnsureSearchIndex(ctx, func(done, total int) {
			select {
			case ch <- searchIndexMsg{done: done, total: total, ch: ch}:
			default:
			}
		})
		select {
		case ch <- searchIndexDoneMsg{err: err}:
		case <-ctx.Done():
		}
		close(ch)
	}()
	return waitSync(ch)
}

func (s *searchScreen) selected() *vault.SearchHit {
	if s.cursor < 0 || s.cursor >= len(s.hits) {
		return nil
	}
	return &s.hits[s.cursor]
}

// loadPreview reads the selected hit's day, unless it is already shown.
func (s *searchScreen) loadPreview(m *uiModel) tea.Cmd {
	h := s.selected()
	if h == nil {
		s.pv = searchPreview{}
		return nil
	}
	if s.pv.id == h.MessageID {
		return nil
	}
	s.pv = searchPreview{id: h.MessageID}
	hit, v, ctx, th, l := *h, m.v, m.ctx, m.theme, m.loc
	return func() tea.Msg {
		pv := searchPreview{id: hit.MessageID}
		fail := func(err error) tea.Msg { pv.err = err; return searchPreviewMsg{pv: pv} }
		names, err := v.Names(ctx, hit.SourceID)
		if err != nil {
			return fail(err)
		}
		src, err := v.Source(ctx, hit.SourceID)
		if err != nil {
			return fail(err)
		}
		c := vault.Chat{SourceID: hit.SourceID, Chat: hit.Chat, Kind: hit.ChatKind, ContactName: hit.ChatName}
		t := time.Unix(hit.Time, 0)
		from := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
		badge := func(b string, _ bool) string { return th.MutedStyle().Render(b) }
		err = v.Entries(ctx, hit.SourceID, hit.Chat, from.Unix(), from.AddDate(0, 0, 1).Unix(), func(e *vault.Entry) error {
			if e.ID == hit.MessageID {
				pv.hit = len(pv.lines) + 1
			}
			pv.lines = append(pv.lines, formatEntryIn(&l, e, &c, names, src.Self, badge)[6:])
			return nil
		})
		if err != nil {
			return fail(err)
		}
		return searchPreviewMsg{pv: pv}
	}
}

// jumpTo shows hit's chat in Chats, at the hit's month, scrolled to the
// hit and marked.
func (m *uiModel) jumpTo(h vault.SearchHit) tea.Cmd {
	c := vault.Chat{SourceID: h.SourceID, Chat: h.Chat, Kind: h.ChatKind, ContactName: h.ChatName, Hidden: h.Hidden}
	for i := range m.chats {
		if m.chats[i].SourceID == h.SourceID && m.chats[i].Chat == h.Chat {
			c = m.chats[i]
		}
	}
	if c.Hidden {
		m.view.hidden = true // so the list shows it
	}
	if !m.view.allows(c.Kind, c.Hidden, c.Count) {
		k := c.Kind
		if !slices.Contains(m.view.kinds, k) {
			k = "other"
		}
		delete(m.view.off, k)
		if m.view.min > c.Count {
			m.view.min = 0
		}
	}
	if !m.acct.has(c.SourceID) {
		m.acct.only = 0
	}
	m.filter.Blur()
	m.input.Blur()
	m.filter.SetValue("")
	m.active, m.mode, m.selectID = scrChats, modeChat, c.Chat
	m.chat, m.lines, m.rows, m.months, m.files = &c, nil, nil, nil, nil
	m.marks, m.attCur, m.scroll, m.hit = nil, -1, 0, 0
	m.setStatus("", false)
	return tea.Batch(m.load(), m.loadMonthHit(c, -1, atEnd, &h))
}

// hitRows are the rows [start, end) of the reader that the search hit
// jumped to takes; -1, -1 with none.
func (m *uiModel) hitRows() (start, end int) {
	if m.hit <= 0 {
		return -1, -1
	}
	rows := m.chatRows()
	l := m.hit - 1
	start, end = len(rows), len(rows)
	if l < len(m.lineRow) {
		start = m.lineRow[l]
	}
	if l+1 < len(m.lineRow) {
		end = m.lineRow[l+1]
	}
	return start, end
}

// scrollToHit puts the hit a third of the way down the reader.
func (m *uiModel) scrollToHit() {
	from, _ := m.hitRows()
	m.scroll = max(0, min(m.maxScroll(), from-m.bodyRows()/3))
}

func (s *searchScreen) rows(m *uiModel) int {
	return max(1, tui.InnerRows(m.bodyHeight())-searchHead)
}

func (s *searchScreen) off(m *uiModel) int { return max(0, s.cursor-s.rows(m)+1) }

func (s *searchScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	if s.focus {
		switch k.String() {
		case "enter", "esc", "tab", "down":
			s.blurInput()
			if s.ran != s.request(m) {
				return s.run(m)
			}
			return nil
		}
		before := s.input.Value()
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(k)
		if s.input.Value() != before {
			return tea.Batch(cmd, s.later())
		}
		return cmd
	}
	page := max(1, s.rows(m)-1)
	move := func(to int) tea.Cmd {
		s.cursor = max(0, min(len(s.hits)-1, to))
		return s.loadPreview(m)
	}
	switch k.String() {
	case "q":
		return m.quit()
	case "/", "i", "tab", "esc":
		return s.focusInput()
	case "up", "k":
		return move(s.cursor - 1)
	case "down", "j":
		return move(s.cursor + 1)
	case "pgup", "ctrl+b":
		return move(s.cursor - page)
	case "pgdown", "ctrl+f", "space":
		return move(s.cursor + page)
	case "home", "g":
		return move(0)
	case "end", "G":
		return move(len(s.hits) - 1)
	case "c":
		s.kind = (s.kind + 1) % len(searchKinds)
		return s.run(m)
	case "t":
		s.role = (s.role + 1) % len(mediaRoles)
		return s.run(m)
	case "H":
		s.hidden = !s.hidden
		return s.run(m)
	case "V":
		s.showCold = !s.showCold
		return s.run(m)
	case "r":
		return s.run(m)
	case "enter", "right", "l":
		if h := s.selected(); h != nil {
			return m.jumpTo(*h)
		}
	}
	return nil
}

func (s *searchScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	sp := s.split(m)
	if sp.wide && e.x >= sp.leftW {
		return nil
	}
	if e.wheel != 0 {
		s.cursor = max(0, min(len(s.hits)-1, s.cursor+e.wheel*3))
		return s.loadPreview(m)
	}
	if !e.click {
		return nil
	}
	row := e.y - 1 // below the border
	if row == 0 {
		return s.focusInput()
	}
	s.blurInput()
	if i := s.off(m) + row - searchHead; row >= searchHead && i < len(s.hits) {
		if i == s.cursor {
			return m.jumpTo(s.hits[i])
		}
		s.cursor = i
		return s.loadPreview(m)
	}
	return nil
}

func (s *searchScreen) view(m *uiModel, w, h int) string {
	sp := s.split(m)
	if !sp.wide {
		return s.listPanel(m, w, h)
	}
	return joinPanes(s.listPanel(m, sp.leftW, h), s.previewPanel(m, sp.right, h))
}

// status is what the search found or is doing, in what, then the filters.
func (s *searchScreen) status(l loc) string {
	var st []string
	switch {
	case s.searching:
		st = append(st, l.T("searching…"))
	case s.ran != "" && s.err == nil && (len(s.terms()) > 0 || s.role != 0):
		if len(s.hits) == searchLimit {
			st = append(st, l.Tf("%d+ found (newest)", len(s.hits)))
		} else {
			st = append(st, l.Tf("%d found", len(s.hits)))
		}
	}
	hidden := l.T("H hidden off")
	if s.hidden {
		hidden = l.T("H hidden on")
	}
	kind, role := l.T("all chats"), l.T("any media")
	if k := searchKinds[s.kind]; k != "" {
		kind = kindName(l, k)
	}
	if r := mediaRoles[s.role]; r != "" {
		role = roleName(l, r)
	}
	// The cold toggle says what the count covers, so it comes before the
	// filters a narrow line cuts off.
	st = append(st, coldToggle(l, s.showCold), "c "+kind, "t "+role, hidden)
	if s.indexing && s.idxAll > 0 {
		st = append(st, l.Tf("indexing %d%%", s.idxDone*100/s.idxAll))
	}
	return strings.Join(st, " · ")
}

func (s *searchScreen) listPanel(m *uiModel, w, h int) string {
	th, l := m.theme, m.loc
	in := tui.Inner(w)
	lines := []string{" " + s.input.View(), " " + th.MutedStyle().Render(s.status(l))}
	switch {
	case s.err != nil:
		lines = append(lines, " "+th.ErrStyle().Render(s.err.Error()))
	case s.idxErr != nil:
		lines = append(lines, " "+th.ErrStyle().Render(l.Tf("search index: %s", s.idxErr.Error())))
	}
	if len(s.hits) == 0 && s.err == nil {
		hint := l.T("Type to search messages and filenames.")
		if m.detailed {
			hint = l.T("Type to search every chat's messages and file names; all words must match.")
		}
		if s.ran != "" && !s.searching && (len(s.terms()) > 0 || s.role != 0) {
			hint = l.T("No messages match.")
			if m.detailed {
				hint = l.T("No messages match. c, t and H change the filters.")
			}
			if s.coldHas {
				hint = l.T("No messages match in the curated set, but the cold archive has some: V shows them.")
			}
		}
		for _, t := range tui.Wrap(hint, max(10, in-2)) {
			lines = append(lines, " "+th.MutedStyle().Render(t))
		}
	}
	terms := s.terms()
	mark := tui.Fg(th.Accent(scrSearch)).Bold(true)
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.hits) && i < end; i++ {
		hit := &s.hits[i]
		sel := i == s.cursor
		text := or(hit.Snippet, "["+hit.MsgKind+"]")
		if len(hit.AttachmentFilenames) > 0 {
			text += " [" + strings.Join(hit.AttachmentFilenames, ", ") + "]"
		}
		if !sel {
			text = highlight(text, terms, mark)
		}
		who := hitSender(hit)
		if hit.Self {
			who = l.T("me")
		}
		left := hit.ChatName + " · " + who + ": " + text
		date := time.Unix(hit.Time, 0).Format("2006-01-02 ")
		if in < 60 {
			date = time.Unix(hit.Time, 0).Format("01-02 ")
		}
		lines = append(lines, tui.Row(th, left, m.acct.tag(hit.SourceID)+date, in, sel, th.MutedStyle()))
	}
	info := ""
	if len(s.hits) > s.rows(m) {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.hits))
	}
	return tui.Panel{Title: l.T("Search") + m.acct.title(l), Info: info, Lines: lines, Focused: true, Accent: th.Accent(scrSearch)}.Render(th, w, h)
}

// previewPanel is the selected hit's day, the hit marked.
func (s *searchScreen) previewPanel(m *uiModel, w, h int) string {
	th, l := m.theme, m.loc
	p := tui.Panel{Title: l.T("Context"), Accent: th.Accent(scrSearch)}
	hit := s.selected()
	if hit == nil {
		p.Lines = []string{""}
		if !m.detailed { // quiet: the empty frame says enough
			return p.Render(th, w, h)
		}
		for _, t := range tui.Wrap(l.T("The selected message's day shows here; enter opens it in Chats."), max(10, tui.Inner(w)-2)) {
			p.Lines = append(p.Lines, " "+th.MutedStyle().Render(t))
		}
		return p.Render(th, w, h)
	}
	p.Title = hit.ChatName
	if hit.ChatName != hit.Chat {
		p.Title += " · " + hit.Chat
	}
	p.Info = dayHeading(l, time.Unix(hit.Time, 0))
	in := tui.Inner(w)
	switch {
	case s.pv.err != nil:
		p.Lines = []string{" " + th.ErrStyle().Render(s.pv.err.Error())}
		return p.Render(th, w, h)
	case s.pv.id != hit.MessageID || s.pv.lines == nil:
		p.Lines = []string{" " + th.MutedStyle().Render(l.T("loading…"))}
		return p.Render(th, w, h)
	}
	var rows []string
	from, to := -1, -1
	for i, l := range s.pv.lines {
		if i == s.pv.hit-1 {
			from = len(rows)
		}
		rows = append(rows, wrapRows(l, max(10, in-1))...)
		if i == s.pv.hit-1 {
			to = len(rows)
		}
	}
	show := tui.InnerRows(h)
	top := max(0, min(len(rows)-show, from-show/3))
	for i := top; i < len(rows) && i < top+show; i++ {
		row := " " + ansi.Truncate(rows[i], in-1, "…")
		if i >= from && i < to {
			row = th.Selected().Foreground(th.Accent(scrSearch)).Render(tui.Fit(ansi.Strip(row), in))
		}
		p.Lines = append(p.Lines, row)
	}
	return p.Render(th, w, h)
}

// highlight draws where terms occur in s with st.
func highlight(s string, terms []string, st lipgloss.Style) string {
	spans := vault.MatchSpans(s, terms)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	at := 0
	for _, sp := range spans {
		b.WriteString(s[at:sp[0]])
		b.WriteString(st.Render(s[sp[0]:sp[1]]))
		at = sp[1]
	}
	b.WriteString(s[at:])
	return b.String()
}

func (s *searchScreen) help(m *uiModel) []tui.Hint {
	l := m.loc
	if s.focus {
		return []tui.Hint{{Text: l.T("enter results"), Rank: 0}, {Text: l.T("esc results"), Rank: 1}, {Text: l.T("alt+1-7 screens"), Rank: 2}}
	}
	return []tui.Hint{{Text: l.T("↑↓ move"), Rank: 0}, {Text: l.T("enter open in chat"), Rank: 0}, {Text: l.T("/ edit"), Rank: 1},
		{Text: l.T("c chat kind"), Rank: 2}, {Text: l.T("t media"), Rank: 3}, {Text: l.T("H hidden"), Rank: 4},
		{Text: coldToggle(l, s.showCold), Rank: 2}, {Text: m.quitHint(), Rank: 0}}
}

func (s *searchScreen) guide(l loc) tui.Section {
	return tui.Section{Title: l.T("Search"), Keys: []tui.Key{
		{Keys: l.T("type"), What: l.T("words to find in messages and file names, all of them; any length")},
		{Keys: "enter / esc", What: l.T("from the input: to the results")},
		{Keys: "↑↓ j k", What: l.T("move through the results, newest first")},
		{Keys: "enter", What: l.T("open the message in Chats, at its month")},
		{Keys: l.T("/ or tab"), What: l.T("back to the input")},
		{Keys: "c / t / H", What: l.T("chat kind, media kind, include hidden chats")},
		{Keys: "V", What: l.T("search the active curated set, or also the cold archive (chats out of scope, history kept)")},
		{Keys: "r", What: l.T("search again")},
	}}
}
