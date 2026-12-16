package cli

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// The list pane's lines above the chats: the funnel, the summary and the
// slice (or the filter / edit input); in detailed mode a glyph legend too.
func (s *curateScreen) headerLines(m *uiModel) int {
	if m.detailed {
		return 4
	}
	return 3
}

// trackGlyph is a track's mode at a glance: ● takes every chat, ◐ takes
// only the picked ones and has some, ○ takes only picked ones and has none.
func trackGlyph(t track) string {
	switch {
	case t.mode != vault.ScopeSelected:
		return "●"
	case t.in > 0:
		return "◐"
	}
	return "○"
}

// funnel is the row of track pills, [All 42/487] [direct ● 38/186] …, in
// w cells, and where each pill is for a click (Tab is the trackAt it shows).
// It drops the counts of the pills not shown, then shortens the names,
// before it cuts the row.
func (s *curateScreen) funnel(m *uiModel, w int) (string, []tui.Hit) {
	th, l := m.theme, m.loc
	type pill struct {
		name, short, glyph string
		in, total          int
	}
	pills := []pill{{name: l.T("All"), short: l.T("All"), in: s.curated(), total: len(s.chats)}}
	for _, t := range s.tracks {
		pills = append(pills, pill{kindName(l, t.kind), kindShortName(l, t.kind), trackGlyph(t), t.in, t.total})
	}
	text := func(i int, short, counts bool) string {
		p := pills[i]
		t := p.name
		if short {
			t = p.short
		}
		if p.glyph != "" {
			t += " " + p.glyph
		}
		if counts || i == s.trackAt {
			t += fmt.Sprintf(" %d/%d", p.in, p.total)
		}
		return "[" + t + "]"
	}
	var texts []string
	for _, level := range [][2]bool{{false, true}, {false, false}, {true, false}} {
		texts = texts[:0]
		width := 0
		for i := range pills {
			t := text(i, level[0], level[1])
			texts = append(texts, t)
			width += ansi.StringWidth(t) + 1
		}
		if width-1 <= w {
			break
		}
	}
	var b strings.Builder
	var hits []tui.Hit
	x := 0
	for i, t := range texts {
		tw := ansi.StringWidth(t)
		if x >= w {
			break
		}
		if x > 0 {
			b.WriteString(" ")
			x++
		}
		end := min(w, x+tw)
		hits = append(hits, tui.Hit{X0: x, X1: end, Tab: i})
		style := th.MutedStyle()
		switch {
		case i == s.trackAt:
			style = th.Selected().Bold(true)
		case i > 0 && pills[i].glyph == "●":
			style = tui.Fg(th.Text)
		case i > 0 && pills[i].glyph == "◐":
			style = tui.Fg(th.Brand)
		}
		b.WriteString(style.Render(ansi.Truncate(t, end-x, "…")))
		x = end
	}
	return b.String(), hits
}

// presetName is which preset the account's scope looks like: curated
// (only picked chats unless a track takes all), full (every chat), or
// custom.
func (s *curateScreen) presetName(l loc) string {
	if s.ss == nil {
		return ""
	}
	if s.ss.Mode == vault.ScopeSelected {
		return l.T("curated")
	}
	for _, mode := range s.ss.KindModes {
		if mode == vault.ScopeSelected {
			return l.T("custom")
		}
	}
	return l.T("full")
}

// summary is the line under the funnel: how many chats are curated and
// who follows them, the preset, the backfill to come and the cold
// archives.
func (s *curateScreen) summary(m *uiModel, w int) string {
	th, l := m.theme, m.loc
	cold := 0
	for i := range s.chats {
		if s.chats[i].Kept() {
			cold++
		}
	}
	head := tui.Fg(th.Brand).Bold(true).Render(l.Tf("Curated %d / %d", s.curated(), len(s.chats)))
	slogan := th.MutedStyle().Render(l.T(" active → Sync · TUI · MCP"))
	var extra []string
	if p := s.presetName(l); p != "" {
		extra = append(extra, l.Tf("preset %s", p))
	}
	if s.backfill > 0 {
		extra = append(extra, th.WarnStyle().Render(l.Tf("backfill %d", s.backfill)))
	}
	if cold > 0 {
		extra = append(extra, l.Tn(cold, "%d cold archive", "%d cold archives", cold))
	}
	tail := ""
	if len(extra) > 0 {
		tail = th.MutedStyle().Render(" · ") + strings.Join(extra, th.MutedStyle().Render(" · "))
	}
	line := head + slogan + tail
	if ansi.StringWidth(line) > w {
		line = head + tail
	}
	return ansi.Truncate(line, w, "…")
}

// sliceName is the slice u shows.
func sliceName(l loc, n int) string {
	switch n {
	case sliceActive:
		return l.T("active")
	case sliceOut:
		return l.T("out")
	case sliceMarked:
		return l.T("marked")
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

// chatGlyph is how a chat stands in the curated scope: ◆ included by hand,
// ● in through its track, ◌ out but kept (a cold archive), · out and only
// in the chat list.
func chatGlyph(th tui.Theme, c *vault.ScopeChat) string {
	switch {
	case c.InScope && c.Mark == vault.MarkInclude:
		return tui.Fg(th.Brand).Bold(true).Render("◆")
	case c.InScope:
		return tui.Fg(th.Text).Render("●")
	case c.Kept():
		return th.MutedStyle().Render("◌")
	}
	return tui.Fg(th.Faint).Render("·")
}

// stateStyle colours a chat's right column.
func curateStateStyle(th tui.Theme, c *vault.ScopeChat) lipgloss.Style {
	switch {
	case scopeState(c) == "backfill":
		return th.WarnStyle()
	case c.InScope:
		return tui.Fg(th.Text)
	case c.Kept():
		return th.MutedStyle()
	}
	return tui.Fg(th.Faint)
}

// row is one chat in the list, in w cells.
func (s *curateScreen) row(m *uiModel, c *vault.ScopeChat, w int, cur bool) string {
	th, l := m.theme, m.loc
	box := " "
	if s.picked[c.Chat.Chat] {
		box = tui.Fg(th.OK).Render("✓")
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
		amount = l.Tf("seen %d", c.Seen)
	}
	state := scopeStateName(l, scopeState(c))
	stateW, amtW := 8, 8
	if l.zh() {
		stateW, amtW = 11, 7
	}
	padAmt := strings.Repeat(" ", max(0, amtW-ansi.StringWidth(amount))) + amount
	right := tui.Fit(kindShortName(l, c.Kind), 4) + " " + tui.Fit(state, stateW) + " " + padAmt + " "
	switch {
	case w < 44:
		right = state + " "
	case w < 56:
		right = state + " " + amount + " "
	}
	if cur {
		left = ansi.Strip(left)
	}
	return tui.Row(th, left, right, w, cur, curateStateStyle(th, c))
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

// title is the desk's panel title: the account shown when the vault has
// more than one.
func (s *curateScreen) title(l loc) string {
	t := l.T("Curate")
	if s.has() && len(s.sources) > 1 {
		t += " · " + sourceLabel(s.sources, s.src.ID)
	}
	return t
}

func (s *curateScreen) listView(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	in := tui.Inner(w)
	p := tui.Panel{Title: s.title(l), Focused: focused, Accent: th.Brand}
	muted := func(t string) string { return " " + th.MutedStyle().Render(t) }
	wrapped := func(t string) []string {
		var out []string
		for _, x := range tui.Wrap(t, max(10, in-2)) {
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
	funnel, _ := s.funnel(m, in-1)
	p.Lines = append(p.Lines, " "+funnel, " "+s.summary(m, in-1), " "+s.sliceLine(m, in-1))
	if m.detailed {
		p.Lines = append(p.Lines, muted(l.T("◆ curated by hand · ● in with its track · ◌ cold archive · · chat list only")))
	}
	switch {
	case len(s.chats) == 0:
		p.Lines = append(p.Lines, wrapped(l.T("No chat known yet: C stores the chat list, no messages."))...)
	case len(s.shown) == 0:
		p.Lines = append(p.Lines, muted(l.T("No chat here: ← → switch tracks, u the slice, esc clears the filter.")))
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.shown) && i < end; i++ {
		p.Lines = append(p.Lines, s.row(m, &s.chats[s.shown[i]], in, i == s.cursor))
	}
	if len(s.shown) > s.rows(m) {
		p.Info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.shown))
	}
	return p.Render(th, w, h)
}

// why is the card's headline, optional muted suffix, explanation line and
// headline style, from the account's scope.
func (s *curateScreen) why(m *uiModel, c *vault.ScopeChat) (head, sub, why string, style lipgloss.Style) {
	th, l := m.theme, m.loc
	kind := kindName(l, c.Kind)
	reason := ""
	if s.ss != nil {
		_, reason = s.ss.Reason(c.Chat.Chat, c.Kind)
	}
	trackSelected := s.ss != nil && s.ss.EffectiveKindMode(c.Kind) == vault.ScopeSelected
	switch {
	case c.InScope && reason == vault.ScopeReasonChatInclude:
		head, style = l.T("◆ Curated by hand"), tui.Fg(th.Brand).Bold(true)
		if trackSelected {
			sub = l.Tf(" · overrides the %s track's default (off)", kind)
		}
		why = l.T("i put it in; c clears the mark")
	case c.InScope:
		head, style = l.Tf("● In with the %s track", kind), tui.Fg(th.Text).Bold(true)
		why = l.Tf("the %s track takes every chat; x leaves this one out", kind)
		if reason == vault.ScopeReasonSourceAll {
			why = l.T("the account takes every chat; x leaves this one out")
		}
	case c.Count > 0:
		head, style = l.Tn(c.Count,
			"◌ Cold archive · the vault keeps %d message, out of sync and MCP's default view",
			"◌ Cold archive · the vault keeps %d messages, out of sync and MCP's default view", c.Count), th.MutedStyle().Bold(true)
	case c.Seen > 0:
		head, style = l.Tn(c.Seen,
			"· Chat list only · about %d message upstream, not synced",
			"· Chat list only · about %d messages upstream, not synced", c.Seen), tui.Fg(th.Faint).Bold(true)
	default:
		head, style = l.T("· Chat list only · not synced"), tui.Fg(th.Faint).Bold(true)
	}
	if !c.InScope {
		why = l.Tf("the %s track takes only picked chats; i puts this one in", kind)
		if reason == vault.ScopeReasonChatExclude {
			why = l.T("x left it out; c clears the mark")
		}
	}
	return head, sub, why, style
}

// cardView is the curator card: why the chat is in or out, who it is, and
// its latest messages.
func (s *curateScreen) cardView(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	p := tui.Panel{Title: l.T("Curator card"), Focused: focused, Accent: th.Brand}
	c := s.selected()
	if c == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render(l.T("Select a chat to see why it is in or out."))}
		return p.Render(th, w, h)
	}
	in := tui.Inner(w)
	muted := th.MutedStyle()
	add := func(s string) { p.Lines = append(p.Lines, s) }
	wrap := func(t string, style lipgloss.Style) {
		for _, x := range tui.Wrap(t, max(10, in-2)) {
			add(" " + style.Render(x))
		}
	}
	field := func(k, v string) {
		if v != "" {
			add(" " + muted.Render(tui.Fit(k, 9)) + " " + ansi.Truncate(v, max(1, in-11), "…"))
		}
	}
	day := func(t int64) string { return time.Unix(t, 0).Format("2006-01-02") }
	p.Title, p.Info = c.Name(), kindName(l, c.Kind)

	head, sub, why, headStyle := s.why(m, c)
	if sub != "" && ansi.StringWidth(head+sub) <= max(10, in-2) {
		add(" " + headStyle.Render(head) + muted.Render(sub))
	} else {
		wrap(head+sub, headStyle)
	}
	if why != "" {
		wrap(why, muted)
	}
	if scopeState(c) == "backfill" {
		wrap(l.T("the next sync reads the account again to backfill it"), th.WarnStyle())
	} else if c.Skipped && !c.InScope {
		wrap(l.T("a sync left messages of it out; putting it in backfills them"), muted)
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
	if m.detailed {
		add(" " + muted.Render(ansi.Truncate(l.T("a alias · f folder · t tags · N note"), max(1, in-1), "…")))
	}

	head2 := tui.Fg(th.Brand).Bold(true)
	add("")
	if c.Count == 0 {
		wrap(l.T("The vault has no message of it: i puts it in and the next sync fetches them."), muted)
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
			who := or(r.SenderName, r.Sender)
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
	switch e.y {
	case 1: // the funnel
		_, hits := s.funnel(m, tui.Inner(sp.leftW)-1)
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
			s.togglePick(s.chats[s.shown[i]].Chat.Chat)
			return nil
		}
		return s.move(m, i)
	}
	return nil
}

func (s *curateScreen) help(m *uiModel) []tui.Hint {
	l := m.loc
	if s.editFor != "" {
		hs := []tui.Hint{{Text: l.T("enter save"), Rank: 0}, {Text: l.T("esc cancel"), Rank: 0}, {Text: l.T("empty clears"), Rank: 2}}
		if s.editFor == "folder" {
			hs = append(hs, tui.Hint{Text: l.T("tab existing folders"), Rank: 1})
		}
		if s.editFor == "tags" {
			hs = append(hs, tui.Hint{Text: l.T("comma separates"), Rank: 1})
		}
		return hs
	}
	if s.typingQ {
		return []tui.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}, {Text: l.T("words AND"), Rank: 1}, {Text: l.T("#tag"), Rank: 2}}
	}
	hs := []tui.Hint{{Text: l.T("← → track"), Rank: 0}, {Text: l.T("↑↓ move"), Rank: 0}, {Text: l.T("space pick"), Rank: 0},
		{Text: l.T("i include"), Rank: 0}, {Text: l.T("x exclude"), Rank: 0}, {Text: l.T("c clear"), Rank: 1},
		{Text: l.T("m track mode"), Rank: 1}, {Text: l.T("P preset"), Rank: 2}, {Text: l.T("u slice"), Rank: 2},
		{Text: l.T("tab card"), Rank: 3}, {Text: l.T("/ filter"), Rank: 2}, {Text: l.T("a alias"), Rank: 4},
		{Text: l.T("f folder"), Rank: 5}, {Text: l.T("t tags"), Rank: 5}, {Text: l.T("N note"), Rank: 6},
		{Text: l.T("C chat list"), Rank: 3}}
	if s.onExport != nil {
		hs = append(hs, tui.Hint{Text: l.T("E export"), Rank: 3})
	}
	return append(hs, tui.Hint{Text: m.quitHint(), Rank: 0})
}

func (s *curateScreen) guide(l loc) tui.Section {
	return tui.Section{Title: l.T("Curate (the curated scope)"), Keys: []tui.Key{
		{Keys: "← → [ ]", What: l.T("switch the track: all, direct, group, official, … (or click a pill)")},
		{Keys: "u", What: l.T("cycle the slice: all, active (curated), out, marked")},
		{Keys: "↑↓ j k g G", What: l.T("move through the chats, newest first")},
		{Keys: "space / ctrl+a", What: l.T("pick a chat (or click it twice); ctrl+a picks every listed chat")},
		{Keys: "i x c", What: l.T("include, exclude or clear the picked chats (or the one under the cursor)")},
		{Keys: "m", What: l.T("switch the track between all chats and only picked ones")},
		{Keys: "P", What: l.T("switch the account between the curated and the full preset")},
		{Keys: "/", What: l.T("filter: every word must match a name, id or folder; #word matches a tag")},
		{Keys: "a f t N", What: l.T("edit the chat's alias, folder, tags or note")},
		{Keys: "tab / enter", What: l.T("show the curator card; enter opens a chat with messages")},
		{Keys: "esc", What: l.T("drop the picks, then the filter, then the card")},
		{Keys: "C / r", What: l.T("sync the chat list only, no messages (sync --catalog) / reload")},
		{Keys: "", What: l.T("Curated chats are what sync stores, the TUI shows and MCP reads by default. Leaving one out keeps what the vault has (a cold archive); putting it back in backfills on the next sync.")},
	}}
}
