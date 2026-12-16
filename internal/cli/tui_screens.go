package cli

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
)

// screen is one tab of the workspace. The shell draws the navigation bar
// and the footer, handles the global keys (1-7, ctrl+k, ?, L, T, s, M, A, ctrl+c) and gives
// a screen the rest: its keys, clicks within its body, and the messages its
// own commands produce.
type screen interface {
	name(l loc) string
	// open is called each time the screen is shown and returns the
	// command that loads it; loading must not block the UI loop.
	open(m *uiModel) tea.Cmd
	// update takes a message if it is the screen's own, reporting whether
	// it was.
	update(m *uiModel, msg tea.Msg) (tea.Cmd, bool)
	key(m *uiModel, k tea.KeyPressMsg) tea.Cmd
	mouse(m *uiModel, e mouseEvent) tea.Cmd
	// view draws the body, exactly w cells by h rows.
	view(m *uiModel, w, h int) string
	help(m *uiModel) []tui.Hint
	guide(l loc) tui.Section
	// typing reports whether a text input has the keys, so the global
	// keys are left to it.
	typing(m *uiModel) bool
}

// split is a wide body's two panes, or one pane on a narrow screen.
type split struct {
	wide         bool
	leftW, right int
}

// splitWide is the width from which screens show two panes side by side.
const splitWide = 96

// splitBody divides a body w cells wide: on a wide screen the left pane
// gets two fifths, within [minL, maxL].
func splitBody(w, minL, maxL int) split {
	if w < splitWide {
		return split{leftW: w, right: w}
	}
	l := min(maxL, max(minL, w*2/5))
	return split{wide: true, leftW: l, right: w - l}
}

// chatsScreen is the chat list and reader; their state is on uiModel.
type chatsScreen struct{}

func (chatsScreen) name(l loc) string                { return l.T("Chats") }
func (chatsScreen) open(m *uiModel) tea.Cmd          { return m.load() }
func (chatsScreen) typing(m *uiModel) bool           { return m.mode == modeFilter || m.mode == modeEdit }
func (chatsScreen) view(m *uiModel, w, h int) string { return m.viewChats(w, h) }
func (chatsScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	return m.chatsMouse(e)
}

func (chatsScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case loadedMsg:
		return m.loaded(msg), true
	case monthMsg:
		m.monthLoaded(msg)
		return nil, true
	case revealMsg:
		m.revealed(msg)
		return nil, true
	}
	return nil, false
}

func (chatsScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch m.mode {
	case modeFilter:
		return m.updateFilter(k)
	case modeEdit:
		return m.updateEdit(k)
	case modeChat:
		if k.String() == "E" && m.chat != nil {
			return m.exportReader()
		}
		return m.updateChat(k)
	}
	if m.view.focus {
		return m.filterKey(k)
	}
	if k.String() == "E" {
		picked, filtered, n := m.chatsExportTargets()
		req := exportDrawerOpen{Title: m.loc.T("Chats"), Picked: picked, Filtered: filtered, CuratedCount: n}
		if src, ok := m.acct.selected(); ok && m.acct.multi() {
			req.Platform, req.Account = src.Platform, src.Account
		}
		return m.openExport(req)
	}
	return m.updateList(k)
}

// exportReader is the reader's E: the drawer locked to the chat shown, the
// month shown preselected.
func (m *uiModel) exportReader() tea.Cmd {
	req := exportDrawerOpen{Title: m.chat.Name(), FixedChat: &export.ChatRef{SourceID: m.chat.SourceID, Chat: m.chat.Chat}}
	if len(m.months) > 0 {
		req.DefaultMonth = m.months[m.month].Month.Format("2006-01")
	}
	return m.openExport(req)
}

func (chatsScreen) help(m *uiModel) []tui.Hint {
	l := m.loc
	switch m.mode {
	case modeEdit:
		return []tui.Hint{{Text: l.T("enter save"), Rank: 0}, {Text: l.T("esc cancel"), Rank: 0}, {Text: l.T("empty clears"), Rank: 1}}
	case modeFilter:
		return []tui.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}, {Text: l.T("words AND"), Rank: 1}}
	case modeChat:
		// With an attachment selected, its keys matter more.
		scroll, tab, open, reveal := 1, 2, 3, 5
		if m.selecting() {
			scroll, tab, open, reveal = 4, 3, 1, 2
		}
		return []tui.Hint{{Text: l.T("↑↓ scroll"), Rank: scroll}, {Text: l.T("[ ] month"), Rank: 4}, {Text: l.T("tab media"), Rank: tab},
			{Text: l.T("enter open"), Rank: open}, {Text: l.T("O reveal"), Rank: reveal}, {Text: l.T("o export"), Rank: 6},
			readerCopyHint(l), {Text: l.T("E export"), Rank: 6},
			{Text: l.T("M rescan media"), Rank: 7}, {Text: l.T("esc back"), Rank: 0}}
	}
	if m.view.focus {
		return m.view.help(l)
	}
	hs := []tui.Hint{{Text: l.T("↑↓ move"), Rank: 0}, {Text: l.T("enter open"), Rank: 0}, {Text: l.T("o files"), Rank: 3},
		{Text: l.T("/ filter"), Rank: 4}, {Text: l.T("F kinds"), Rank: 4}, {Text: l.T("a alias"), Rank: 5}, {Text: l.T("f folder"), Rank: 6}, {Text: l.T("h hide"), Rank: 7},
		{Text: l.T("H hidden"), Rank: 8}, {Text: m.acct.syncHint(l), Rank: 2}, {Text: l.T("M media rescan"), Rank: 9}, {Text: m.quitHint(), Rank: 0}, {Text: l.T("E export"), Rank: 3}}
	return append(hs, chatsCurateHints(l)...)
}

func (chatsScreen) guide(l loc) tui.Section {
	fg := filterGuide(l)
	return tui.Section{Title: l.T("Chats"), Keys: append([]tui.Key{
		{Keys: "↑↓ j k", What: l.T("move in the list, scroll in the reader")},
		{Keys: "enter / tab", What: l.T("open the chat (focus the reader)")},
		{Keys: "esc", What: l.T("back to the list (clears a selected attachment first)")},
		{Keys: "/", What: l.T("filter: every word must match a name, old name, username or folder")},
		fg[0], fg[1],
		{Keys: "a / f", What: l.T("set the alias (starts from the upstream name) / folder")},
		{Keys: "h / H", What: l.T("hide the chat / show hidden chats")},
		{Keys: "o", What: l.T("reveal the export file")},
		{Keys: "[ ]", What: l.T("previous / next month")},
		{Keys: "tab shift+tab", What: l.T("in the reader: step through attachments")},
		{Keys: "enter / O", What: l.T("open the attachment / reveal it in Finder")},
		{Keys: "E", What: l.T("export: the ticked or listed chats; in the reader, this chat")},
	}, chatsCurateGuide(l)...)}
}

// joinPanes puts two panels of the same height side by side.
func joinPanes(left, right string) string {
	l, r := strings.Split(left, "\n"), strings.Split(right, "\n")
	for i := range l {
		if i < len(r) {
			l[i] += r[i]
		}
	}
	return strings.Join(l, "\n")
}

// or is s, else def when s is empty.
func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// oneLine is s with its line breaks and runs of spaces made single spaces.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// newInput is a text input with a steady cursor: no blink ticks while
// typing.
func newInput(prompt, placeholder string) textinput.Model {
	ti := textinput.New()
	st := ti.Styles()
	st.Cursor.Blink = false
	ti.SetStyles(st)
	ti.Prompt, ti.Placeholder = prompt, placeholder
	return ti
}
