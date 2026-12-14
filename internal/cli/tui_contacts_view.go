package cli

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

func (s *contactsScreen) view(m *uiModel, w, h int) string {
	sp := contactsSplit(w)
	if !sp.wide {
		if s.inspect && s.selected() != nil {
			return s.inspector(m, w, h, true)
		}
		return s.listPanel(m, w, h, true)
	}
	return joinPanes(s.listPanel(m, sp.leftW, h, !s.inspect), s.inspector(m, sp.right, h, s.inspect))
}

// viewTabs is the row of views, the shown one highlighted, with how many
// contacts each holds; it returns where each one is, from x 0 of the row.
// When the row does not fit in w cells only the shown view keeps its count,
// and if that is still too wide only the shown view is named.
func (s *contactsScreen) viewTabs(m *uiModel, w int) (string, []tui.Hit) {
	th := m.theme
	terms := queryTerms(s.search.Value())
	labels := func(counts, others bool) []string {
		out := make([]string, len(contactViews))
		for i, v := range contactViews {
			if i != s.viewAt && !others {
				continue
			}
			out[i] = v
			if counts || i == s.viewAt {
				n := 0
				for j := range s.all {
					if s.keep(j, v, terms) {
						n++
					}
				}
				out[i] += fmt.Sprintf(" %d", n)
			}
		}
		return out
	}
	var ls []string
	for _, try := range [][2]bool{{true, true}, {false, true}, {false, false}} {
		ls = labels(try[0], try[1])
		n := 1
		for _, l := range ls {
			if l != "" {
				n += ansi.StringWidth(l) + 2
			}
		}
		if n <= w {
			break
		}
	}
	var b strings.Builder
	var hits []tui.Hit
	x := 1
	b.WriteString(" ")
	for i, l := range ls {
		if l == "" {
			continue
		}
		st := th.MutedStyle()
		if i == s.viewAt {
			st = tui.Fg(th.Accent(scrContacts)).Bold(true).Underline(true)
		}
		hits = append(hits, tui.Hit{X0: x, X1: x + ansi.StringWidth(l), Tab: i})
		b.WriteString(st.Render(l) + "  ")
		x += ansi.StringWidth(l) + 2
	}
	return b.String(), hits
}

// contactBadges are the markers after a contact's name: no alias yet,
// drifted, colliding, its folder and tags.
func contactBadges(th tui.Theme, c *vault.Contact) string {
	var out []string
	if c.Drifted {
		out = append(out, tui.Fg(th.Warn).Render("drift"))
	}
	if c.Collides {
		out = append(out, tui.Fg(th.Err).Render("same name"))
	}
	if c.Folder != "" {
		out = append(out, th.MutedStyle().Render(c.Folder+"/"))
	}
	for _, t := range c.Tags {
		out = append(out, tui.Fg(th.Pending).Render("#"+t))
	}
	return strings.Join(out, " ")
}

func (s *contactsScreen) listPanel(m *uiModel, w, h int, focused bool) string {
	th := m.theme
	in := tui.Inner(w)
	tabs, _ := s.viewTabs(m, in)
	pills, _ := s.kf.render(th, in, th.Accent(scrContacts))
	lines := []string{tabs, pills}
	switch {
	case s.editFor != "":
		lines = append(lines, " "+s.input.View())
	case s.searching || s.search.Value() != "":
		lines = append(lines, " "+s.search.View())
	default:
		lines = append(lines, " "+th.MutedStyle().Render(s.breakdown()+" · ● alias set  ○ none · [ ] view · n/p next to triage"))
	}
	switch {
	case s.err != nil:
		lines = append(lines, " "+th.ErrStyle().Render(s.err.Error()))
	case !s.loaded:
		lines = append(lines, " "+th.MutedStyle().Render("loading…"))
	case len(s.shown) == 0:
		lines = append(lines, " "+th.MutedStyle().Render("Nobody here. [ and ] change the view, F the scope."))
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.shown) && i < end; i++ {
		c := &s.all[s.shown[i]]
		mark := tui.Fg(th.OK).Render("●")
		if c.Alias == "" {
			mark = th.MutedStyle().Render("○")
		}
		name := c.Name
		if c.Hidden {
			name += " (hidden)"
		}
		if i == s.cursor {
			mark = ansi.Strip(mark)
		}
		left := mark + " " + name
		if b := contactBadges(th, c); b != "" && i != s.cursor {
			left += " " + b
		} else if b != "" {
			left += " " + ansi.Strip(b)
		}
		right := fmt.Sprintf("%-6s %6d ", c.Kind, c.Messages())
		if in < 44 {
			right = fmt.Sprintf("%6d ", c.Messages())
		}
		lines = append(lines, tui.Row(th, left, m.acct.tag(c.SourceID)+right, in, i == s.cursor, th.MutedStyle()))
	}
	info := ""
	if len(s.shown) > s.rows(m) {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.shown))
	}
	title := "Contacts" + m.acct.title()
	if s.kf.active() {
		title = fmt.Sprintf("%s · %s · %d/%d", title, s.kf.summary(), len(s.shown), len(s.all))
	}
	return tui.Panel{Title: title, Info: info, Lines: lines, Focused: focused, Accent: th.Accent(scrContacts)}.Render(th, w, h)
}

// breakdown counts the contacts with a chat of their own, the group-only
// speakers, and those the scope pills leave out.
func (s *contactsScreen) breakdown() string {
	var chats, groupOnly, out int
	for i := range s.all {
		switch {
		case !s.inScope(i):
			out++
		case s.all[i].GroupOnly:
			groupOnly++
		default:
			chats++
		}
	}
	b := fmt.Sprintf("%d with chats · %d group-only", chats, groupOnly)
	if out > 0 {
		b += fmt.Sprintf(" · %d filtered out", out)
	}
	return b
}

// inspector is the selected contact's identity card.
func (s *contactsScreen) inspector(m *uiModel, w, h int, focused bool) string {
	th := m.theme
	p := tui.Panel{Title: "Who is this?", Focused: focused, Accent: th.Accent(scrContacts)}
	c := s.selected()
	if c == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render("Select a contact to see who it is.")}
		return p.Render(th, w, h)
	}
	in := tui.Inner(w)
	muted := th.MutedStyle()
	add := func(l string) { p.Lines = append(p.Lines, l) }
	field := func(k, v string) {
		if v != "" {
			add(" " + muted.Render(tui.Fit(k, 9)) + " " + ansi.Truncate(v, max(1, in-11), "…"))
		}
	}
	day := func(t int64) string { return time.Unix(t, 0).Format("2006-01-02") }
	p.Title = c.Name
	p.Info = c.Kind
	field("username", c.Username)
	field("remark", c.Remark)
	field("nickname", c.Nickname)
	field("wechat id", c.PlatformID)
	field("alias", or(c.Alias, muted.Render("none: press a")))
	field("folder", c.Folder)
	field("tags", strings.Join(c.Tags, ", "))
	field("note", c.Note)
	if c.Hidden {
		field("hidden", "yes")
	}
	switch {
	case c.Drifted:
		add(" " + muted.Render(tui.Fit("reviewed", 9)) + " " + tui.Fg(th.Warn).Render(
			fmt.Sprintf("as %q, now %q: v marks it reviewed", c.ReviewedName, c.UpstreamName)))
	case c.ReviewedAt > 0:
		field("reviewed", day(c.ReviewedAt)+" as "+fmt.Sprintf("%q", c.ReviewedName))
	}
	act := fmt.Sprintf("%d direct · %d in groups", c.DirectMessages, c.GroupMessages)
	if c.First > 0 {
		act += " · " + day(c.First) + " → " + day(c.Last)
	}
	field("activity", act)

	d := s.detail
	if d == nil || d.SourceID != c.SourceID || d.Username != c.Username {
		add("")
		add(" " + muted.Render("loading…"))
		return p.Render(th, w, h)
	}
	head := th.Title(scrContacts)
	if len(d.History) > 0 {
		add("")
		add(" " + head.Render("Earlier names"))
		add("   " + ansi.Truncate(strings.Join(d.History, " · "), max(1, in-4), "…"))
	}
	if len(d.Groups) > 0 {
		add("")
		add(" " + head.Render("Shared groups"))
		for _, g := range d.Groups[:min(len(d.Groups), 5)] {
			add("   " + ansi.Truncate(fmt.Sprintf("%s (%d)", g.Name, g.Messages), max(1, in-4), "…"))
		}
		if n := len(d.Groups) - 5; n > 0 {
			add("   " + muted.Render(fmt.Sprintf("and %d more", n)))
		}
	}
	if len(d.Recent) > 0 {
		add("")
		add(" " + head.Render("Recent messages"))
		for _, r := range d.Recent {
			where := ""
			if r.Chat != c.Username {
				where = r.ChatName + ": "
			}
			add("   " + muted.Render(time.Unix(r.Time, 0).Format("01-02 15:04")) + " " +
				ansi.Truncate(where+r.Text, max(1, in-16), "…"))
		}
	}
	return p.Render(th, w, h)
}

func (s *contactsScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	if s.typing(m) {
		return nil
	}
	sp := s.split(m)
	if (sp.wide && e.x >= sp.leftW) || (!sp.wide && s.inspect) {
		if e.click {
			s.inspect = s.selected() != nil
		}
		return nil
	}
	if e.wheel != 0 {
		return s.move(m, s.cursor+e.wheel*3)
	}
	s.inspect = false
	if e.y == 1 { // the row of views
		_, hits := s.viewTabs(m, tui.Inner(sp.leftW))
		for _, h := range hits {
			if e.x-1 >= h.X0 && e.x-1 < h.X1 {
				return s.setView(m, h.Tab)
			}
		}
		return nil
	}
	if e.y == 2 { // the scope pills
		if s.kf.click(m.theme, tui.Inner(sp.leftW), e.x-1) {
			s.applyFilter()
			return s.loadDetail(m)
		}
		return nil
	}
	row := e.y - 1 - contactsHead
	if i := s.off(m) + row; row >= 0 && i < len(s.shown) {
		if i == s.cursor {
			s.inspect = !sp.wide
			return nil
		}
		return s.move(m, i)
	}
	return nil
}

func (s *contactsScreen) help(m *uiModel) []tui.Hint {
	if s.editFor != "" {
		hs := []tui.Hint{{Text: "enter save", Rank: 0}, {Text: "esc cancel", Rank: 0}, {Text: "empty clears", Rank: 2}}
		if s.editFor == "folder" {
			hs = append(hs, tui.Hint{Text: "tab existing folders", Rank: 1})
		}
		if s.editFor == "tags" {
			hs = append(hs, tui.Hint{Text: "comma separates", Rank: 1})
		}
		return hs
	}
	if s.searching {
		return []tui.Hint{{Text: "enter keep", Rank: 0}, {Text: "esc clear", Rank: 0}, {Text: "words AND", Rank: 1}}
	}
	if s.kf.focus {
		return s.kf.help()
	}
	return []tui.Hint{{Text: "↑↓ move", Rank: 0}, {Text: "[ ] view", Rank: 1}, {Text: "F scope", Rank: 3}, {Text: "a alias", Rank: 0},
		{Text: "f folder", Rank: 3}, {Text: "t tags", Rank: 4}, {Text: "N note", Rank: 5}, {Text: "h hide", Rank: 6},
		{Text: "v reviewed", Rank: 2}, {Text: "n/p next", Rank: 2}, {Text: "/ search", Rank: 3}, {Text: "q quit", Rank: 0}}
}

func (s *contactsScreen) guide() tui.Section {
	return tui.Section{Title: "Contacts", Keys: []tui.Key{
		{Keys: "[ ]", What: "view: all, unaliased, drifted, collisions, group-only"},
		{Keys: "/", What: "search: every word must match a name, old name, alias, username, folder, tag or note"},
		{Keys: "F", What: "scope pills: kinds, group-only, hidden, size; space toggles"},
		filterGuide[1],
		{Keys: "n / p", What: "next / previous unaliased or drifted contact"},
		{Keys: "a", What: "alias (starts from the upstream name); locks the name in exports"},
		{Keys: "f", What: "folder (tab cycles the vault's folders)"},
		{Keys: "t / N", What: "tags (comma separated) / note"},
		{Keys: "h", What: "hide or show"},
		{Keys: "v", What: "mark reviewed: accept the current upstream name"},
		{Keys: "enter / tab", What: "inspect (narrow: show the card); esc back"},
	}}
}
