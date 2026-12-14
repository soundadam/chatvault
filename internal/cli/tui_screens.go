package cli

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// screen is one tab of the workspace. The shell draws the navigation bar
// and the footer, handles the global keys (1-6, ctrl+k, ?, s, M, A, ctrl+c) and gives
// a screen the rest: its keys, clicks within its body, and the messages its
// own commands produce.
type screen interface {
	name() string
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
	guide() tui.Section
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

func (chatsScreen) name() string                     { return "Chats" }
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
		return m.updateChat(k)
	}
	if m.view.focus {
		return m.filterKey(k)
	}
	return m.updateList(k)
}

func (chatsScreen) help(m *uiModel) []tui.Hint {
	switch m.mode {
	case modeEdit:
		return []tui.Hint{{Text: "enter save", Rank: 0}, {Text: "esc cancel", Rank: 0}, {Text: "empty clears", Rank: 1}}
	case modeFilter:
		return []tui.Hint{{Text: "enter keep", Rank: 0}, {Text: "esc clear", Rank: 0}, {Text: "words AND", Rank: 1}}
	case modeChat:
		// With an attachment selected, its keys matter more.
		scroll, tab, open, reveal := 1, 2, 3, 5
		if m.selecting() {
			scroll, tab, open, reveal = 4, 3, 1, 2
		}
		return []tui.Hint{{Text: "↑↓ scroll", Rank: scroll}, {Text: "[ ] month", Rank: 4}, {Text: "tab media", Rank: tab},
			{Text: "enter open", Rank: open}, {Text: "O reveal", Rank: reveal}, {Text: "o export", Rank: 6},
			{Text: "M rescan media", Rank: 7}, {Text: "esc back", Rank: 0}}
	}
	if m.view.focus {
		return m.view.help()
	}
	return []tui.Hint{{Text: "↑↓ move", Rank: 0}, {Text: "enter open", Rank: 0}, {Text: "o files", Rank: 3},
		{Text: "/ filter", Rank: 4}, {Text: "F kinds", Rank: 4}, {Text: "a alias", Rank: 5}, {Text: "f folder", Rank: 6}, {Text: "h hide", Rank: 7},
		{Text: "H hidden", Rank: 8}, {Text: m.acct.syncHint(), Rank: 2}, {Text: "M media rescan", Rank: 9}, {Text: "q quit", Rank: 0}}
}

func (chatsScreen) guide() tui.Section {
	return tui.Section{Title: "Chats", Keys: []tui.Key{
		{Keys: "↑↓ j k", What: "move in the list, scroll in the reader"},
		{Keys: "enter / tab", What: "open the chat (focus the reader)"},
		{Keys: "esc", What: "back to the list (clears a selected attachment first)"},
		{Keys: "/", What: "filter: every word must match a name, old name, username or folder"},
		filterGuide[0], filterGuide[1],
		{Keys: "a / f", What: "set the alias (starts from the upstream name) / folder"},
		{Keys: "h / H", What: "hide the chat / show hidden chats"},
		{Keys: "o", What: "reveal the export file"},
		{Keys: "[ ]", What: "previous / next month"},
		{Keys: "tab shift+tab", What: "in the reader: step through attachments"},
		{Keys: "enter / O", What: "open the attachment / reveal it in Finder"},
	}}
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
