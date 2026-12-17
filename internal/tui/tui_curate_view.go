package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// The list pane's lines above the chats: the account pills when the vault
// has more than one account, the category pills, the summary and the
// slice (or the filter / edit input).
func (s *curateScreen) headerLines(m *uiModel) int {
	if s.multi() {
		return 4
	}
	return 3
}

// multi reports whether the screen shows the account pills.
func (s *curateScreen) multi() bool { return len(s.sources) > 1 }

// curateAccountName is an account as its pill names it: the platform, and the
// account when another one shares the platform.
func curateAccountName(l loc, sources []vault.Source, src vault.Source) string {
	name := src.Platform
	switch view.Or(src.Platform, "wechat") {
	case "wechat":
		name = l.T("WeChat")
	case "qq":
		name = "QQ"
	}
	for _, o := range sources {
		if o.ID != src.ID && o.Platform == src.Platform {
			return name + " " + view.Or(src.Account, src.Self)
		}
	}
	return name
}

// pills lays out pill texts in w cells: the first level of texts that
// fits, else the last cut to w. Hit.Tab is the pill's index; cur is drawn
// selected, and style colours the others.
func pills(th kit.Theme, w, cur int, levels [][]string, style func(i int) lipgloss.Style) (string, []kit.Hit) {
	texts := levels[len(levels)-1]
	for _, lv := range levels {
		width := 0
		for _, t := range lv {
			width += ansi.StringWidth(t) + 1
		}
		if width-1 <= w {
			texts = lv
			break
		}
	}
	var b strings.Builder
	var hits []kit.Hit
	x := 0
	for i, t := range texts {
		if x >= w {
			break
		}
		if x > 0 {
			b.WriteString(" ")
			x++
		}
		end := min(w, x+ansi.StringWidth(t))
		hits = append(hits, kit.Hit{X0: x, X1: end, Tab: i})
		st := style(i)
		if i == cur {
			st = th.Selected().Bold(true)
		}
		b.WriteString(st.Render(ansi.Truncate(t, end-x, "…")))
		x = end
	}
	return b.String(), hits
}

// accountPills is the row of account pills, [WeChat 1/487 · 1 to sync]
// [QQ 1/210], in w cells, and where each is for a click (Tab indexes
// s.sources). It drops the pending badges, then the counts, before it cuts.
func (s *curateScreen) accountPills(m *uiModel, w int) (string, []kit.Hit) {
	th, l := m.theme, m.loc
	cur := slices.IndexFunc(s.sources, func(x vault.Source) bool { return x.ID == s.src.ID })
	var full, counts, names []string
	for i, src := range s.sources {
		name := curateAccountName(l, s.sources, src)
		st := curateStat{}
		if i < len(s.stats) {
			st = s.stats[i]
		}
		c := fmt.Sprintf("%s %d/%d", name, st.in, st.total)
		f := c
		if st.pending > 0 {
			f += l.Tf(" · %d to sync", st.pending)
		}
		full, counts, names = append(full, "["+f+"]"), append(counts, "["+c+"]"), append(names, "["+name+"]")
	}
	return pills(th, w, cur, [][]string{full, counts, names}, func(i int) lipgloss.Style {
		if i < len(s.stats) && s.stats[i].pending > 0 {
			return th.WarnStyle()
		}
		return th.MutedStyle()
	})
}

// kindTitle is a chat kind as a pill names it: capitalised in English.
func kindTitle(l loc, k string) string {
	if l.zh() || k == "" {
		return kindName(l, k)
	}
	return strings.ToUpper(k[:1]) + k[1:]
}

// funnel is the row of category pills, [All 42/487] [Direct · all 38/186]
// [Group 0/84] …, in w cells, and where each pill is for a click (Tab is
// the trackAt it shows). It drops the counts of the pills not shown, then
// shortens the names, before it cuts the row.
func (s *curateScreen) funnel(m *uiModel, w int) (string, []kit.Hit) {
	th, l := m.theme, m.loc
	text := func(i int, short, counts bool) string {
		name, in, total := l.T("All"), s.curated(), len(s.chats)
		if i > 0 {
			t := s.tracks[i-1]
			name, in, total = kindTitle(l, t.Kind), t.In, t.Total
			if short {
				name = kindShortName(l, t.Kind)
			}
			if t.Mode == vault.ScopeAll {
				name = l.Tf("%s · all", name)
			}
		}
		if counts || i == s.trackAt {
			name += fmt.Sprintf(" %d/%d", in, total)
		}
		return "[" + name + "]"
	}
	var levels [][]string
	for _, lv := range [][2]bool{{false, true}, {false, false}, {true, false}} {
		var texts []string
		for i := 0; i <= len(s.tracks); i++ {
			texts = append(texts, text(i, lv[0], lv[1]))
		}
		levels = append(levels, texts)
	}
	return pills(th, w, s.trackAt, levels, func(i int) lipgloss.Style {
		switch {
		case i > 0 && s.tracks[i-1].Mode == vault.ScopeAll:
			return kit.Fg(th.Text)
		case i > 0 && s.tracks[i-1].In > 0:
			return kit.Fg(th.Brand)
		}
		return th.MutedStyle()
	})
}

// presetName is which preset the account's scope matches: manual, direct
// all, all chats, or custom.
func (s *curateScreen) presetName(l loc) string {
	if s.ss == nil {
		return ""
	}
	switch s.preset() {
	case vault.ScopePresetPick:
		return l.T("manual")
	case vault.ScopePresetCurated:
		return l.T("direct all")
	case vault.ScopePresetFull:
		// "all chats" is also Search's kind filter, translated apart.
		if !l.zh() {
			return "all chats"
		}
		return l.T("all chats preset")
	}
	return l.T("custom")
}

// summary is the line under the pills: how many chats sync, the preset,
// and, when any account has chats waiting, the prompt to press s.
func (s *curateScreen) summary(m *uiModel, w int) string {
	th, l := m.theme, m.loc
	sep := th.MutedStyle().Render(" · ")
	line := kit.Fg(th.Brand).Bold(true).Render(l.Tf("Syncing %d / %d", s.curated(), len(s.chats)))
	if p := s.presetName(l); p != "" {
		line += sep + th.MutedStyle().Render(p)
	}
	if n, accounts := s.pendingTotal(); n > 0 {
		prompt := l.Tf("%d to sync (press s)", n)
		if accounts > 1 {
			prompt = l.Tf("%d to sync across %d accounts (press s)", n, accounts)
		}
		line += sep + th.WarnStyle().Bold(true).Render(prompt)
	}
	return ansi.Truncate(line, w, "…")
}

// sliceName is the slice u shows.
func sliceName(l loc, n int) string {
	if n == sliceActive {
		return l.T("selected")
	}
	return l.T("all")
}

// sliceLine is the third header line: the input being typed in, else the
// slice and what the list holds.
func (s *curateScreen) sliceLine(m *uiModel, w int) string {
	th, l := m.theme, m.loc
	if s.editFor != "" {
		s.input.SetWidth(max(4, w-ansi.StringWidth(s.input.Prompt)-1))
		return s.input.View()
	}
	counts := l.Tf("u %s · %d listed", sliceName(l, s.slice), len(s.shown))
	if len(s.picked) > 0 {
		counts += l.Tf(" · %d picked", len(s.picked))
	}
	if s.typingQ || s.query.Value() != "" {
		return s.query.View() + "  " + th.MutedStyle().Render(counts)
	}
	return th.MutedStyle().Render(counts)
}

// chatGlyph is whether a chat syncs: ● it does, ○ it stopped and the vault
// keeps its messages, · it never did.
func chatGlyph(th kit.Theme, c *vault.ScopeChat) string {
	switch {
	case c.InScope && c.Mark == vault.MarkInclude:
		return kit.Fg(th.Brand).Bold(true).Render("●")
	case c.InScope:
		return kit.Fg(th.Text).Render("●")
	case c.Kept():
		return th.MutedStyle().Render("○")
	}
	return kit.Fg(th.Faint).Render("·")
}

// stateStyle colours a chat's right column.
func curateStateStyle(th kit.Theme, c *vault.ScopeChat) lipgloss.Style {
	switch {
	case view.ScopeState(c) == "backfill":
		return th.WarnStyle()
	case c.InScope:
		return kit.Fg(th.Text)
	case c.Kept():
		return th.MutedStyle()
	}
	return kit.Fg(th.Faint)
}

// row is one chat in the list, in w cells.
func (s *curateScreen) row(m *uiModel, c *vault.ScopeChat, w int, cur bool) string {
	th, l := m.theme, m.loc
	box := " "
	if s.picked[c.Chat.Chat] {
		box = kit.Fg(th.OK).Render("✓")
	}
	left := box + chatGlyph(th, c) + " " + c.Name()
	if w >= 56 {
		var tag []string
		if c.Folder != "" {
			tag = append(tag, c.Folder+"/")
		}
		if len(c.Tags) > 0 {
			tag = append(tag, "#"+c.Tags[0])
		}
		if len(tag) > 0 {
			left += " " + th.MutedStyle().Render(strings.Join(tag, " "))
		}
	}
	amount := l.Tf("%d msgs", c.Count)
	if c.Count == 0 {
		amount = l.Tf("~%d", c.Seen)
	}
	state := scopeStateName(l, view.ScopeState(c))
	stateW, amtW := 8, 8
	if l.zh() {
		stateW, amtW = 7, 10
	}
	padAmt := strings.Repeat(" ", max(0, amtW-ansi.StringWidth(amount))) + amount
	right := kit.Fit(kindShortName(l, c.Kind), 4) + " " + kit.Fit(state, stateW) + " " + padAmt + " "
	switch {
	case w < 44:
		right = state + " "
	case w < 56:
		right = state + " " + amount + " "
	}
	if cur {
		left = ansi.Strip(left)
	}
	return kit.Row(th, left, right, w, cur, curateStateStyle(th, c))
}

func (s *curateScreen) view(m *uiModel, w, h int) string {
	sp := curateSplit(w)
	if !sp.wide {
		if s.card && s.selected() != nil {
			return s.cardView(m, w, h, true)
		}
		return s.listView(m, w, h, true)
	}
	return joinPanes(s.listView(m, sp.leftW, h, !s.card), s.cardView(m, sp.right, h, s.card))
}

// title is the screen's panel title.
func (s *curateScreen) title(l loc) string { return l.T("Curate") }

func (s *curateScreen) listView(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	in := kit.Inner(w)
	p := kit.Panel{Title: s.title(l), Focused: focused, Accent: th.Brand}
	muted := func(t string) string { return " " + th.MutedStyle().Render(t) }
	wrapped := func(t string) []string {
		var out []string
		for _, x := range kit.Wrap(t, max(10, in-2)) {
			out = append(out, muted(x))
		}
		return out
	}
	switch {
	case s.err != nil && !s.has():
		p.Lines = []string{" " + th.ErrStyle().Render(s.err.Error())}
		return p.Render(th, w, h)
	case !s.loaded:
		p.Lines = []string{muted(l.T("loading…"))}
		return p.Render(th, w, h)
	case !s.has():
		p.Lines = append(append(wrapped(l.T("The vault has no account yet.")), ""),
			wrapped(l.T("C stores the contacts and chat list of every configured account, no messages, so you can choose the chats to sync before the first sync."))...)
		return p.Render(th, w, h)
	}
	if s.multi() {
		accts, _ := s.accountPills(m, in-1)
		p.Lines = append(p.Lines, " "+accts)
	}
	funnel, _ := s.funnel(m, in-1)
	p.Lines = append(p.Lines, " "+funnel, " "+s.summary(m, in-1), " "+s.sliceLine(m, in-1))
	switch {
	case len(s.chats) == 0:
		p.Lines = append(p.Lines, wrapped(l.T("No chat known yet: C stores the chat list, no messages."))...)
	case len(s.shown) == 0:
		p.Lines = append(p.Lines, muted(l.T("No chat here: click another category, u lists every chat, esc clears the search.")))
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.shown) && i < end; i++ {
		p.Lines = append(p.Lines, s.row(m, &s.chats[s.shown[i]], in, i == s.cursor))
	}
	if len(s.shown) > s.rows(m) {
		p.Info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.shown))
	}
	return p.Render(th, w, h)
}

// why is the card's headline, its action line and the headline's style.
func (s *curateScreen) why(m *uiModel, c *vault.ScopeChat) (head, why string, style lipgloss.Style) {
	th, l := m.theme, m.loc
	reason := ""
	if s.ss != nil {
		_, reason = s.ss.Reason(c.Chat.Chat, c.Kind)
	}
	switch {
	case view.ScopeState(c) == "backfill":
		head, style = l.T("● Waiting to sync · press s"), th.WarnStyle().Bold(true)
	case c.InScope && (reason == vault.ScopeReasonKindAll || reason == vault.ScopeReasonSourceAll):
		head, style = l.Tf("● Syncing (all %s)", kindName(l, c.Kind)), kit.Fg(th.Text).Bold(true)
	case c.InScope:
		head, style = l.T("● Syncing"), kit.Fg(th.Brand).Bold(true)
	case c.Count > 0:
		head, style = l.Tn(c.Count, "○ Paused · %d local message kept", "○ Paused · %d local messages kept", c.Count), th.MutedStyle().Bold(true)
	default:
		head, style = l.Tf("· Not syncing · ~%d messages in app", c.Seen), kit.Fg(th.Faint).Bold(true)
	}
	why = l.T("space turns on")
	if c.InScope {
		why = l.T("space turns off")
	}
	return head, why, style
}

// cardView is the Details panel: whether the chat syncs, who it is, and
// its latest messages.
func (s *curateScreen) cardView(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	p := kit.Panel{Title: l.T("Details"), Focused: focused, Accent: th.Brand}
	c := s.selected()
	if c == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render(l.T("Select a chat to see whether it syncs."))}
		return p.Render(th, w, h)
	}
	in := kit.Inner(w)
	muted := th.MutedStyle()
	add := func(s string) { p.Lines = append(p.Lines, s) }
	wrap := func(t string, style lipgloss.Style) {
		for _, x := range kit.Wrap(t, max(10, in-2)) {
			add(" " + style.Render(x))
		}
	}
	field := func(k, v string) {
		if v != "" {
			add(" " + muted.Render(kit.Fit(k, 9)) + " " + ansi.Truncate(v, max(1, in-11), "…"))
		}
	}
	day := func(t int64) string { return time.Unix(t, 0).Format("2006-01-02") }
	p.Title, p.Info = c.Name(), kindName(l, c.Kind)

	head, why, headStyle := s.why(m, c)
	wrap(head, headStyle)
	wrap(why, muted)
	if view.ScopeState(c) == "backfill" {
		wrap(l.T("Press s to pull its messages now."), th.WarnStyle())
	}
	add("")
	field(l.T("id"), c.Chat.Chat)
	field(l.T("remark"), c.Remark)
	field(l.T("nickname"), c.Nickname)
	field(l.T("alias"), c.Alias)
	field(l.T("folder"), c.Folder)
	field(l.T("tags"), strings.Join(c.Tags, ", "))
	field(l.T("note"), c.Note)
	if c.Count > 0 {
		act := l.Tn(c.Count, "%d message", "%d messages", c.Count)
		if c.First > 0 {
			act += " · " + day(c.First) + " → " + day(c.Last)
		}
		field(l.T("activity"), act)
	}
	if names := s.history[vault.PrefID{SourceID: or64(c.SourceID, s.src.ID), Chat: c.Chat.Chat}]; len(names) > 0 {
		field(l.T("Earlier names"), strings.Join(names, " · "))
	}

	head2 := kit.Fg(th.Brand).Bold(true)
	add("")
	if c.Count == 0 {
		if c.InScope {
			wrap(l.T("No local messages yet."), muted)
		} else {
			wrap(l.T("No local messages yet: space turns it on, then s pulls them."), muted)
		}
		return p.Render(th, w, h)
	}
	add(" " + head2.Render(l.T("Recent messages")))
	switch {
	case s.pv.chat != c.Chat.Chat || !s.pv.done:
		add("   " + muted.Render(l.T("loading…")))
	case s.pv.err != nil:
		add("   " + th.ErrStyle().Render(ansi.Truncate(s.pv.err.Error(), max(1, in-4), "…")))
	default:
		for _, r := range s.pv.msgs {
			text := oneLine(r.Text)
			if r.Recalled {
				text = l.T("(recalled)") + " " + text
			}
			who := view.Or(r.SenderName, r.Sender)
			if s.src.Self != "" && r.Sender == s.src.Self {
				who = l.T("me")
			}
			if who != "" {
				text = who + ": " + text
			}
			add("   " + muted.Render(time.Unix(r.Time, 0).Format("01-02 15:04")) + " " + ansi.Truncate(text, max(1, in-16), "…"))
		}
	}
	if s.onOpenChat != nil {
		add(" " + muted.Render(l.T("enter opens the chat")))
	}
	return p.Render(th, w, h)
}

func (s *curateScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	if s.typing(m) || !s.has() {
		return nil
	}
	w, _ := m.size()
	sp := curateSplit(w)
	if (sp.wide && e.x >= sp.leftW) || (!sp.wide && s.card) {
		if e.click {
			s.card = s.selected() != nil
		}
		return nil
	}
	if e.wheel != 0 {
		return s.move(m, s.cursor+e.wheel*3)
	}
	s.card = false
	y := e.y
	if s.multi() {
		if y == 1 { // the account pills
			_, hits := s.accountPills(m, kit.Inner(sp.leftW)-1)
			for _, h := range hits {
				if x := e.x - 2; x >= h.X0 && x < h.X1 {
					return s.setSource(m, s.sources[h.Tab].ID)
				}
			}
			return nil
		}
		y--
	}
	switch y {
	case 1: // the category pills
		_, hits := s.funnel(m, kit.Inner(sp.leftW)-1)
		for _, h := range hits {
			if x := e.x - 2; x >= h.X0 && x < h.X1 {
				return s.setTrack(m, h.Tab)
			}
		}
		return nil
	case 3: // the slice
		if s.query.Value() == "" {
			return s.key(m, tea.KeyPressMsg{Code: 'u', Text: "u"})
		}
		return nil
	}
	row := e.y - 1 - s.headerLines(m)
	if i := s.off(m) + row; row >= 0 && i < len(s.shown) {
		if i == s.cursor {
			return s.toggle(m)
		}
		return s.move(m, i)
	}
	return nil
}

func (s *curateScreen) help(m *uiModel) []kit.Hint {
	l := m.loc
	if s.editFor != "" {
		hs := []kit.Hint{{Text: l.T("enter save"), Rank: 0}, {Text: l.T("esc cancel"), Rank: 0}, {Text: l.T("empty clears"), Rank: 2}}
		if s.editFor == "folder" {
			hs = append(hs, kit.Hint{Text: l.T("tab existing folders"), Rank: 1})
		}
		if s.editFor == "tags" {
			hs = append(hs, kit.Hint{Text: l.T("comma separates"), Rank: 1})
		}
		return hs
	}
	if s.typingQ {
		return []kit.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}, {Text: l.T("words AND"), Rank: 1}, {Text: l.T("#tag"), Rank: 2}}
	}
	hs := []kit.Hint{{Text: l.T("space toggle"), Rank: 0}, {Text: l.T("s sync"), Rank: 0},
		{Text: l.T("/ search"), Rank: 0}, {Text: l.T("m category"), Rank: 0}, {Text: l.T("P preset"), Rank: 0},
		{Text: l.T("u selected"), Rank: 1}, {Text: l.T("ctrl+a pick all"), Rank: 2},
		{Text: l.T("i on"), Rank: 2}, {Text: l.T("x off"), Rank: 2}, {Text: l.T("c reset"), Rank: 3},
		{Text: l.T("tab details"), Rank: 3}, {Text: l.T("a alias"), Rank: 4},
		{Text: l.T("f folder"), Rank: 5}, {Text: l.T("t tags"), Rank: 5}, {Text: l.T("N note"), Rank: 6},
		{Text: l.T("C chat list"), Rank: 3}}
	if s.onExport != nil {
		hs = append(hs, kit.Hint{Text: l.T("E export"), Rank: 3})
	}
	return append(hs, kit.Hint{Text: m.quitHint(), Rank: 0})
}

func (s *curateScreen) guide(l loc) kit.Section {
	return kit.Section{Title: l.T("Curate (which chats sync)"), Keys: []kit.Key{
		{Keys: "space", What: l.T("turn the chat under the cursor on or off (or click it again)")},
		{Keys: "s", What: l.T("sync every account now: pulls the messages of the chats turned on")},
		{Keys: "A", What: l.T("show the next account here (or click its pill); other screens keep theirs")},
		{Keys: "← → [ ]", What: l.T("switch the category: all, direct, group, official, … (or click a pill)")},
		{Keys: "m", What: l.T("switch the category between every chat and only the ones turned on")},
		{Keys: "P", What: l.T("cycle the account's preset: manual, direct all, all chats")},
		{Keys: "u", What: l.T("list every chat, or only the ones that sync")},
		{Keys: "↑↓ j k g G", What: l.T("move through the chats, newest first")},
		{Keys: "ctrl+a", What: l.T("pick every listed chat, e.g. after a search")},
		{Keys: "i x c", What: l.T("turn on, turn off or reset to the category the picked chats (or the one under the cursor)")},
		{Keys: "/", What: l.T("search: every word must match a name, id or folder; #word matches a tag")},
		{Keys: "a f t N", What: l.T("edit the chat's alias, folder, tags or note")},
		{Keys: "tab / enter", What: l.T("show the details; enter opens a chat with messages")},
		{Keys: "esc", What: l.T("drop the picks, then the search, then the details")},
		{Keys: "C / r", What: l.T("sync the chat list only, no messages (sync --catalog) / reload")},
		{Keys: "", What: l.T("Chats turned on are what sync stores, the other screens show and MCP reads by default. Turning one off keeps the messages the vault has (paused); turning it back on pulls what it missed on the next sync.")},
	}}
}
