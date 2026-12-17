package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

type loadedMsg struct {
	chats   []vault.Chat
	sources []vault.Source
	stats   vault.Stats
	setup   view.Setup
	history map[vault.PrefID][]string // earlier names, for /
	view    vault.ViewFilter          // the saved filter pills
	hasView bool
	// curated is the active curated set (in_scope = 1); nil if the scope
	// view could not be read, so nothing is taken for cold.
	curated map[vault.PrefID]bool
	tags    map[vault.PrefID][]string // chat_prefs.tags, for / #tag
	// probed: the load looked for local apps to offer onboarding, finding
	// platforms on a new vault (none on a vault with anything in it).
	probed    bool
	platforms []PlatformOverview
	err       error
}

func (m *uiModel) load() tea.Cmd {
	v, ctx, lang := m.v, m.ctx, m.loc.code()
	// A demo never looks at this machine's apps: it has its own sources.
	probe := !m.onboardDismissed && !m.onboardProbed && m.demo == nil
	return func() tea.Msg {
		chats, err := v.Chats(ctx)
		if err != nil {
			return loadedMsg{err: err}
		}
		srcs, err := v.Sources(ctx)
		if err != nil {
			return loadedMsg{err: err}
		}
		st, err := v.Stats(ctx)
		var su view.Setup
		if len(chats) == 0 {
			su = view.Diagnose(ctx, v)
		}
		msg := loadedMsg{chats: chats, sources: srcs, stats: st, setup: su, err: err, probed: probe && err == nil}
		if msg.probed && len(chats) == 0 && st.Runs == 0 && len(srcs) == 0 {
			msg.platforms = inspectPlatforms(withUILang(ctx, lang), v)
		}
		if err == nil {
			msg.history, msg.err = v.NameHistory(ctx)
		}
		if msg.err == nil {
			msg.view, msg.hasView, msg.err = v.ViewFilter(ctx, vault.ViewChats)
		}
		if msg.err == nil {
			// A vault whose scope cannot be read shows every chat as
			// before rather than none.
			if cur, err := v.CuratedChatKeys(ctx); err == nil {
				msg.curated = cur
			}
			var prefs map[vault.PrefID]vault.PrefRow
			prefs, msg.err = v.Prefs(ctx)
			for id, p := range prefs {
				if t := vault.SplitTags(p.Tags); len(t) > 0 {
					if msg.tags == nil {
						msg.tags = map[vault.PrefID][]string{}
					}
					msg.tags[id] = t
				}
			}
		}
		return msg
	}
}

func (m *uiModel) loaded(msg loadedMsg) tea.Cmd {
	m.loadErr = msg.err
	if msg.err != nil {
		return nil
	}
	m.chats, m.stats, m.setup = msg.chats, msg.stats, msg.setup
	m.acct.set(msg.sources)
	m.view.loadedPref(msg.view, msg.hasView)
	m.view.curated, m.view.tags = msg.curated, msg.tags
	m.view.hay = make([]string, len(m.chats))
	known := map[vault.PrefID]bool{}
	for i := range m.chats {
		c := &m.chats[i]
		id := chatKey(c)
		known[id] = true
		m.view.hay[i] = view.ChatHaystack(c, msg.history[id], msg.tags[id]...)
	}
	for id := range m.view.picked {
		if !known[id] {
			delete(m.view.picked, id)
		}
	}
	m.applyFilter()
	if msg.probed && !m.onboardProbed {
		m.onboardProbed = true
		if !m.onboardDismissed && m.onboard == nil && len(m.chats) == 0 && m.stats.Runs == 0 &&
			len(msg.sources) == 0 && onboardWanted(msg.platforms) {
			m.onboard = &onboarding{}
			m.onboard.setPlatforms(msg.platforms)
		}
	}
	return m.preview()
}

func (m *uiModel) applyFilter() {
	keep, keepSrc := "", int64(0)
	if c := m.selected(); c != nil {
		keep, keepSrc = c.Chat, c.SourceID
	}
	if m.selectID != "" {
		// A chat named by id alone (a search jump, Curate open, the tour) may
		// be on another account than the one selected before, or in the cold
		// archive: show that too, so the chat is listed.
		keep, keepSrc, m.selectID = m.selectID, 0, ""
		for i := range m.chats {
			if c := &m.chats[i]; c.Chat == keep && m.acct.has(c.SourceID) && m.view.cold(c) && !m.view.showCold {
				m.view.showCold = true
				m.setStatus(m.loc.T("showing all chats (including paused)"), false)
			}
		}
	}
	terms := view.QueryTerms(m.filter.Value())
	m.shown = m.shown[:0]
	m.cursor = 0
	m.view.coldOut = 0
	for i := range m.chats {
		c := &m.chats[i]
		if !m.acct.has(c.SourceID) || !m.view.allows(c.Kind, c.Hidden, c.Count) || (i < len(m.view.hay) && !view.TermsMatch(m.view.hay[i], terms)) {
			continue
		}
		if !m.view.showCold && m.view.cold(c) {
			m.view.coldOut++
			continue
		}
		if c.Chat == keep && (keepSrc == 0 || c.SourceID == keepSrc) {
			m.cursor = len(m.shown)
		}
		m.shown = append(m.shown, i)
	}
}

// ensureChatVisible adjusts the Chats list's account and filter pills so an
// explicit jump (from Curate or Search) lands on a listed chat.
func (m *uiModel) ensureChatVisible(c vault.Chat) {
	if c.Hidden {
		m.view.hidden = true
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
}

func (m *uiModel) selected() *vault.Chat {
	if m.cursor < 0 || m.cursor >= len(m.shown) {
		return nil
	}
	return &m.chats[m.shown[m.cursor]]
}

// chatsSplit is the Chats body's panes: the list and the reader.
func (m *uiModel) chatsSplit() split {
	w, _ := m.size()
	return splitBody(w, 34, 56)
}

// preview shows the selected chat's latest month beside the list on a
// wide screen, loading it if it is not the one shown.
func (m *uiModel) preview() tea.Cmd {
	if !m.chatsSplit().wide || m.mode == modeChat {
		return nil
	}
	c := m.selected()
	if c == nil || (m.chat != nil && m.chat.SourceID == c.SourceID && m.chat.Chat == c.Chat) {
		return nil
	}
	return m.openChat(*c)
}

// openChat starts showing c in the reader from its latest month.
func (m *uiModel) openChat(c vault.Chat) tea.Cmd {
	m.chat, m.lines, m.rows, m.months, m.files = &c, nil, nil, nil, nil
	m.marks, m.attCur, m.scroll = nil, -1, 0
	return m.loadMonth(c, -1, atEnd)
}

// backToList gives the keys back to the list; a narrow screen stops
// showing the chat.
func (m *uiModel) backToList() {
	m.mode = modeList
	if !m.chatsSplit().wide {
		m.chat = nil
	}
}

func (m *uiModel) updateList(msg tea.KeyPressMsg) tea.Cmd {
	page := max(1, m.listRows()-1)
	switch msg.String() {
	case "q", "esc":
		if msg.String() == "esc" && len(m.pickedChats()) > 0 {
			m.view.picked = nil
			m.setStatus(m.loc.T("ticks cleared"), false)
			return nil
		}
		if m.filter.Value() != "" && msg.String() == "esc" {
			m.filter.SetValue("")
			m.applyFilter()
			return m.preview()
		}
		return m.quit()
	case "up", "k":
		m.cursor = max(0, m.cursor-1)
	case "down", "j":
		m.cursor = min(len(m.shown)-1, m.cursor+1)
	case "pgup", "ctrl+b":
		m.cursor = max(0, m.cursor-page)
	case "pgdown", "ctrl+f":
		m.cursor = max(0, min(len(m.shown)-1, m.cursor+page))
	case "space":
		// Tick the chat and move on, so a run of chats is a run of spaces.
		if c := m.selected(); c != nil {
			m.view.pick(c, !m.view.isPicked(c))
			m.cursor = min(len(m.shown)-1, m.cursor+1)
		}
	case "ctrl+a":
		m.pickShown()
	case "V":
		m.view.showCold = !m.view.showCold
		m.applyFilter()
		if m.view.showCold {
			m.setStatus(m.loc.T("showing all chats (including paused)"), false)
		} else {
			m.setStatus(m.loc.T("hiding paused chats"), false)
		}
	case "i":
		return m.markChats(vault.MarkInclude)
	case "x":
		return m.markChats(vault.MarkExclude)
	case "c":
		return m.markChats("")
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = max(0, len(m.shown)-1)
	case "/":
		m.mode = modeFilter
		return m.filter.Focus()
	case "H":
		m.view.hidden = !m.view.hidden
		m.applyFilter()
	case "F":
		m.view.focus = true
	case "tab":
		if !m.chatsSplit().wide {
			return nil
		}
		fallthrough
	case "enter", "right", "l":
		c := m.selected()
		if c == nil {
			return nil
		}
		m.mode = modeChat
		if m.chat != nil && m.chat.SourceID == c.SourceID && m.chat.Chat == c.Chat && m.lines != nil {
			return nil // already shown beside the list
		}
		return m.openChat(*c)
	case "o":
		if c := m.selected(); c != nil {
			return m.reveal(*c, "")
		}
	case "a", "f":
		if c := m.selected(); c != nil {
			m.editFor = map[string]string{"a": "alias", "f": "folder"}[msg.String()]
			m.input.Prompt = editLabel(m.loc, m.editFor) + ": "
			// An empty alias starts from the upstream name, as in Contacts.
			m.input.SetValue(map[string]string{"alias": view.Or(c.Alias, c.ContactName), "folder": c.Folder}[m.editFor])
			m.input.CursorEnd()
			m.mode = modeEdit
			return m.input.Focus()
		}
	case "h":
		if c := m.selected(); c != nil {
			hide := !c.Hidden
			if err := m.v.SetPref(m.ctx, c.SourceID, c.Chat, vault.Pref{Hidden: &hide}); err != nil {
				m.setStatus(err.Error(), true)
			} else if hide {
				m.setStatus(m.loc.Tf("hidden: %s", c.Name()), false)
			} else {
				m.setStatus(m.loc.Tf("shown: %s", c.Name()), false)
			}
			return m.load()
		}
	case "r":
		return m.load()
	}
	return m.preview()
}

// pickedChats are the ticked chats of the accounts shown, in list order.
func (m *uiModel) pickedChats() []*vault.Chat {
	if len(m.view.picked) == 0 {
		return nil
	}
	var out []*vault.Chat
	for i := range m.chats {
		if c := &m.chats[i]; m.acct.has(c.SourceID) && m.view.isPicked(c) {
			out = append(out, c)
		}
	}
	return out
}

// pickShown ticks every chat listed; when all are ticked already, it
// unticks them.
func (m *uiModel) pickShown() {
	all := len(m.shown) > 0
	for _, i := range m.shown {
		if !m.view.isPicked(&m.chats[i]) {
			all = false
			break
		}
	}
	for _, i := range m.shown {
		m.view.pick(&m.chats[i], !all)
	}
	if all {
		m.setStatus(m.loc.Tn(len(m.shown), "unticked %d chat", "unticked %d chats", len(m.shown)), false)
	} else {
		m.setStatus(m.loc.Tn(len(m.shown), "ticked %d chat", "ticked %d chats", len(m.shown)), false)
	}
}

// markChats marks the ticked chats, or the one under the cursor when none
// is ticked, for later syncs: vault.MarkInclude puts them in the active
// curated set, vault.MarkExclude moves them to the cold archive (their
// history stays) and "" clears the mark so they follow their kind again.
func (m *uiModel) markChats(mark string) tea.Cmd {
	l := m.loc
	targets := m.pickedChats()
	if len(targets) == 0 {
		if c := m.selected(); c != nil {
			targets = []*vault.Chat{c}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	bySource := map[int64][]string{}
	var order []int64
	for _, c := range targets {
		if _, ok := bySource[c.SourceID]; !ok {
			order = append(order, c.SourceID)
		}
		bySource[c.SourceID] = append(bySource[c.SourceID], c.Chat)
	}
	for _, src := range order {
		if err := m.v.MarkChats(m.ctx, src, mark, bySource[src]); err != nil {
			m.setStatus(err.Error(), true)
			return m.load()
		}
	}
	n := len(targets)
	switch mark {
	case vault.MarkInclude:
		m.setStatus(l.Tn(n, "now syncing %d chat: sync and MCP keep it current",
			"now syncing %d chats: sync and MCP keep them current", n), false)
	case vault.MarkExclude:
		if m.view.showCold {
			m.setStatus(l.Tn(n, "paused %d chat: its history stays",
				"paused %d chats: their history stays", n), false)
		} else {
			m.setStatus(l.Tn(n, "paused %d chat: its history stays, V shows it",
				"paused %d chats: their history stays, V shows them", n), false)
		}
	default:
		m.setStatus(l.Tn(n, "cleared the mark of %d chat: it follows its kind's default",
			"cleared the marks of %d chats: they follow their kind's default", n), false)
	}
	m.selectID = m.keepAfterMark(targets, mark)
	m.view.picked = nil
	return m.load()
}

// keepAfterMark is the chat the cursor should rest on once targets are
// excluded while the cold archive is hidden: the nearest listed chat that
// stays, or "" for include/clear (applyFilter keeps the selected chat if it
// stays in scope without forcing showCold on when clearing a mark drops it
// into the cold archive).
func (m *uiModel) keepAfterMark(targets []*vault.Chat, mark string) string {
	c := m.selected()
	if c == nil || mark != vault.MarkExclude || m.view.showCold {
		return ""
	}
	marked := map[vault.PrefID]bool{}
	for _, t := range targets {
		marked[chatKey(t)] = true
	}
	for d := 0; d < len(m.shown); d++ {
		for _, i := range []int{m.cursor + d, m.cursor - d} {
			if i >= 0 && i < len(m.shown) && !marked[chatKey(&m.chats[m.shown[i]])] {
				return m.chats[m.shown[i]].Chat
			}
		}
	}
	return ""
}

// chatsExportTargets is what an export from Chats can cover: the ticked
// chats, the chats the list shows (its filters, account and cold archive
// toggle applied) and how many chats of the accounts shown are in the
// active curated set.
func (m *uiModel) chatsExportTargets() (picked, filtered []export.ChatRef, curatedCount int) {
	ref := func(c *vault.Chat) export.ChatRef { return export.ChatRef{SourceID: c.SourceID, Chat: c.Chat} }
	for _, c := range m.pickedChats() {
		picked = append(picked, ref(c))
	}
	for _, i := range m.shown {
		filtered = append(filtered, ref(&m.chats[i]))
	}
	for i := range m.chats {
		if c := &m.chats[i]; m.acct.has(c.SourceID) && !m.view.cold(c) {
			curatedCount++
		}
	}
	return picked, filtered, curatedCount
}

// chatsCurateHints are the list's hints for ticking and curating, for the
// shell to add to the Chats screen's help.
func chatsCurateHints(l loc) []kit.Hint {
	return []kit.Hint{{Text: l.T("space tick"), Rank: 1}, {Text: l.T("i include"), Rank: 2}, {Text: l.T("x exclude"), Rank: 2},
		{Text: l.T("V paused"), Rank: 3}, {Text: l.T("ctrl+a tick all"), Rank: 8}, {Text: l.T("c clear mark"), Rank: 9}}
}

// readerCopyHint is the reader's hint for y: copy the month shown.
func readerCopyHint(l loc) kit.Hint { return kit.Hint{Text: l.T("y copy"), Rank: 0} }

// chatsCurateGuide is the keyboard guide's lines for ticking, curating and
// copying, for the shell to add to the Chats section.
func chatsCurateGuide(l loc) []kit.Key {
	return []kit.Key{
		{Keys: "space / ctrl+a", What: l.T("tick the chat and move on / tick every chat listed (again: untick)")},
		{Keys: "esc", What: l.T("clear the ticks, then the filter")},
		{Keys: "i / x / c", What: l.T("sync it / pause it (history kept) / clear the mark")},
		{Keys: "V", What: l.T("show paused chats too: out of sync, history kept")},
		{Keys: "/ #tag", What: l.T("filter by tag")},
		{Keys: "y", What: l.T("in the reader: copy the month as plain text")},
		{Keys: "pgdown ctrl+f", What: l.T("page down (space ticks)")},
	}
}

func (m *uiModel) updateFilter(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter", "esc", "down", "up":
		if msg.String() == "esc" {
			m.filter.SetValue("")
			m.applyFilter()
		}
		m.filter.Blur()
		m.mode = modeList
		return m.preview()
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	m.applyFilter()
	return tea.Batch(cmd, m.preview())
}

func (m *uiModel) updateEdit(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.input.Blur()
		m.mode = modeList
		return nil
	case "enter":
		m.input.Blur()
		m.mode = modeList
		c := m.selected()
		if c == nil {
			return nil
		}
		val := strings.TrimSpace(m.input.Value())
		var p vault.Pref
		if m.editFor == "alias" {
			p.Alias = &val
		} else {
			val = strings.Trim(val, "/")
			p.Folder = &val
		}
		if err := m.v.SetPref(m.ctx, c.SourceID, c.Chat, p); err != nil {
			m.setStatus(err.Error(), true)
		} else {
			m.setStatus(m.loc.Tf("%s saved for %s; exports follow on the next sync", editLabel(m.loc, m.editFor), c.Chat), false)
		}
		m.selectID = c.Chat
		return m.load()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

// listHead is how many lines the list pane shows above the chats: the
// stats, the filter pills and the search or count.
const listHead = 3

// filterKey handles a key while the filter pills have the keys.
func (m *uiModel) filterKey(k tea.KeyPressMsg) tea.Cmd {
	if m.view.handleKey(m, k.String()) {
		m.applyFilter()
	}
	return m.preview()
}

// listRows is how many chats the list pane shows.
func (m *uiModel) listRows() int {
	return max(1, kit.InnerRows(m.bodyHeight())-listHead)
}

// listOff is the first chat shown, keeping the cursor in view.
func (m *uiModel) listOff() int {
	return max(0, m.cursor-m.listRows()+1)
}

func (m *uiModel) chatsMouse(e mouseEvent) tea.Cmd {
	if m.typing() {
		return nil
	}
	sp := m.chatsSplit()
	inList := (sp.wide && e.x < sp.leftW) || (!sp.wide && m.mode != modeChat)
	if !inList {
		if e.wheel != 0 {
			return m.scrollBy(e.wheel * 3)
		}
		if m.chat != nil {
			m.mode = modeChat
		}
		return nil
	}
	if e.wheel != 0 {
		m.cursor = max(0, min(len(m.shown)-1, m.cursor+e.wheel*3))
		return m.preview()
	}
	m.mode = modeList
	if e.y == 2 { // the filter pills
		if m.view.click(m.loc, m.theme, kit.Inner(sp.leftW), e.x-1) {
			m.applyFilter()
		}
		return m.preview()
	}
	i := m.listOff() + e.y - 1 - listHead
	if e.y-1-listHead < 0 || i >= len(m.shown) {
		return m.preview()
	}
	if i == m.cursor && sp.wide {
		// A second click on the selected chat opens it.
		return m.updateList(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
	m.cursor = i
	return m.preview()
}

func (m *uiModel) viewChats(w, h int) string {
	sp := m.chatsSplit()
	if !sp.wide {
		if m.mode == modeChat && m.chat != nil {
			return m.readerPanel(w, h, true)
		}
		return m.listPanel(w, h, true)
	}
	return joinPanes(m.listPanel(sp.leftW, h, m.mode != modeChat), m.readerPanel(sp.right, h, m.mode == modeChat))
}

func (m *uiModel) listPanel(w, h int, focused bool) string {
	th, l := m.theme, m.loc
	in := kit.Inner(w)
	head := l.Tf("%d messages · %d chats", m.stats.Messages, m.stats.Chats)
	if m.stats.LastRun > 0 {
		head += l.Tf(" · synced %s", time.Unix(m.stats.LastRun, 0).Format("01-02 15:04"))
	}
	pills, _ := m.view.render(l, th, in, th.Accent(scrChats))
	lines := []string{" " + kit.Fg(th.Text).Render(head), pills}
	switch {
	case m.mode == modeEdit:
		lines = append(lines, " "+m.input.View())
	case m.mode == modeFilter || m.filter.Value() != "":
		lines = append(lines, " "+m.filter.View())
	default:
		line := l.Tf("%d shown", len(m.shown))
		if n := len(m.pickedChats()); n > 0 {
			line += " · " + l.Tf("%d ticked", n)
		}
		if m.view.coldOut > 0 {
			line += " · " + l.Tf("%d paused (V)", m.view.coldOut)
		}
		if ms := mediaSummary(l, m.stats); ms != "" {
			line += " · " + ms
		}
		lines = append(lines, " "+th.MutedStyle().Render(line))
	}

	rows := m.listRows()
	switch {
	case m.loadErr != nil:
		lines = append(lines, " "+th.ErrStyle().Render(m.loadErr.Error()))
	case len(m.chats) == 0 && !m.syncing:
		for _, l := range m.emptyLines(in - 2) {
			lines = append(lines, " "+l)
		}
	}
	kind := th.MutedStyle()
	// The mark column shows once there is a tick or a cold chat to mark:
	// ✓ ticked, ◌ paused.
	marks := m.view.showCold || len(m.pickedChats()) > 0
	for i, end := m.listOff(), m.listOff()+rows; i < len(m.shown) && i < end; i++ {
		c := &m.chats[m.shown[i]]
		name := c.Name()
		if c.Folder != "" {
			name = c.Folder + "/" + name
		}
		if c.Hidden {
			name += l.T(" (hidden)")
		}
		if t := m.view.tags[chatKey(c)]; len(t) > 0 && in >= 46 {
			name += " #" + strings.Join(t, " #")
		}
		cold := m.view.cold(c)
		if marks {
			switch {
			case m.view.isPicked(c):
				name = "✓ " + name
			case cold:
				name = "◌ " + name
			default:
				name = "  " + name
			}
		}
		if cold && i != m.cursor {
			name = th.MutedStyle().Render(name)
		}
		right := fmt.Sprintf("%s %7d  %s ", kit.Fit(kindName(l, c.Kind), 8), c.Count, time.Unix(c.Last, 0).Format("2006-01-02"))
		if in < 46 { // narrow: leave out the kind, then the date
			right = fmt.Sprintf("%7d  %s ", c.Count, time.Unix(c.Last, 0).Format("2006-01-02"))
			if in < 34 {
				right = fmt.Sprintf("%7d ", c.Count)
			}
		}
		lines = append(lines, kit.Row(th, name, m.acct.tag(c.SourceID)+right, in, i == m.cursor, kind))
	}
	info := ""
	if n := len(m.shown); n > rows {
		info = fmt.Sprintf("%d/%d", m.cursor+1, n)
	}
	title := l.T("Chats") + m.acct.title(l)
	if m.view.showCold {
		title += " · " + l.T("+paused")
	}
	if m.view.active() || m.filter.Value() != "" {
		total := 0
		for i := range m.chats {
			if c := &m.chats[i]; m.acct.has(c.SourceID) && (m.view.showCold || !m.view.cold(c)) {
				total++
			}
		}
		// Say why rows are missing: Chats · direct,group · 312/907
		title = fmt.Sprintf("%s · %s · %d/%d", title, m.view.summary(l), len(m.shown), total)
	}
	return kit.Panel{Title: title, Info: info, Lines: lines, Focused: focused, Accent: th.Accent(scrChats)}.Render(th, w, h)
}

// emptyLines say what to do when the vault has no chats yet, wrapped to w;
// the quiet view says it in one line.
func (m *uiModel) emptyLines(w int) []string {
	text := m.loc.T("The vault is empty.") + " " + uiHint(m.loc, m.setup)
	if !m.detailed {
		text = m.loc.T("No chats yet — open 6 Sources or press s.")
	}
	if m.stats.Runs > 0 {
		text = m.loc.T("No chats yet: the last sync found no messages. Press s to sync again, or run `chatvault check`.")
	}
	return kit.Wrap(text, max(10, w))
}

// editLabel names what an edit prompt sets: "alias" or "folder".
func editLabel(l loc, what string) string {
	switch what {
	case "alias":
		return l.T("alias")
	case "folder":
		return l.T("folder")
	case "tags":
		return l.T("tags")
	case "note":
		return l.T("note")
	}
	return what
}

// uiHint is the next step of the first-sync setup as the interactive screen
// puts it, in its language; the commands it names stay as typed.
func uiHint(l loc, s view.Setup) string {
	switch s.Step {
	case view.StepSync:
		return l.T("Keys are in. Press s to sync.")
	case view.StepKeys:
		return l.T("Next: press 6 to open Sources and set up an account (or read the database keys with `chatvault keys extract` (or `chatvault keys import <keyfile>`), then `chatvault sync`).")
	case view.StepSource:
		return l.Tf("Next: %v; then run `chatvault check`. Press 6 for Sources to check the apps and set one up.", s.Why)
	}
	return l.T("Press s to sync.")
}
