package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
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
func (s *contactsScreen) viewTabs(m *uiModel, w int) (string, []kit.Hit) {
	th := m.theme
	terms := view.QueryTerms(s.search.Value())
	labels := func(counts, others bool) []string {
		out := make([]string, len(contactViews))
		for i, v := range contactViews {
			if i != s.viewAt && !others {
				continue
			}
			out[i] = contactViewName(m.loc, v)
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
	var hits []kit.Hit
	x := 1
	b.WriteString(" ")
	for i, l := range ls {
		if l == "" {
			continue
		}
		st := th.MutedStyle()
		if i == s.viewAt {
			st = kit.Fg(th.Accent(scrContacts)).Bold(true).Underline(true)
		}
		hits = append(hits, kit.Hit{X0: x, X1: x + ansi.StringWidth(l), Tab: i})
		b.WriteString(st.Render(l) + "  ")
		x += ansi.StringWidth(l) + 2
	}
	return b.String(), hits
}

// contactViewName is a Contacts view as the row of views names it.
func contactViewName(l loc, v string) string {
	switch v {
	case "all":
		return l.T("all")
	case "unaliased":
		return l.T("unaliased")
	case "drifted":
		return l.T("drifted")
	case "collisions":
		return l.T("collisions")
	case "group-only":
		return l.T("group-only")
	}
	return v
}

// contactBadges are the markers after a contact's name: no alias yet,
// drifted, colliding, its folder and tags.
func contactBadges(l loc, th kit.Theme, c *vault.Contact) string {
	var out []string
	if c.Drifted {
		out = append(out, kit.Fg(th.Warn).Render(l.T("drift")))
	}
	if c.Collides {
		out = append(out, kit.Fg(th.Err).Render(l.T("same name")))
	}
	if c.Folder != "" {
		out = append(out, th.MutedStyle().Render(c.Folder+"/"))
	}
	for _, t := range c.Tags {
		out = append(out, kit.Fg(th.Pending).Render("#"+t))
	}
	return strings.Join(out, " ")
}

func (s *contactsScreen) listPanel(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	in := kit.Inner(w)
	tabs, _ := s.viewTabs(m, in)
	pills, _ := s.kf.render(l, th, in, th.Accent(scrContacts))
	lines := []string{tabs, pills}
	switch {
	case s.editFor != "":
		lines = append(lines, " "+s.input.View())
	case s.searching || s.search.Value() != "":
		lines = append(lines, " "+s.search.View())
	case m.detailed:
		// The legend fills the line, so the cold toggle shows here only when
		// it is on; the help bar always names it.
		b := s.breakdown(l)
		if s.showCold {
			b += " · " + coldToggle(l, true)
		}
		lines = append(lines, " "+th.MutedStyle().Render(b+l.T(" · ● alias set  ○ none · [ ] view · n/p next to triage")))
	default:
		lines = append(lines, " "+th.MutedStyle().Render(s.breakdown(l)+" · "+coldToggle(l, s.showCold)))
	}
	switch {
	case s.err != nil:
		lines = append(lines, " "+th.ErrStyle().Render(s.err.Error()))
	case !s.loaded:
		lines = append(lines, " "+th.MutedStyle().Render(l.T("loading…")))
	case len(s.shown) == 0 && !s.showCold:
		lines = append(lines, " "+th.MutedStyle().Render(l.T("Nobody here. [ ] view, F scope, V paused chats.")))
	case len(s.shown) == 0:
		lines = append(lines, " "+th.MutedStyle().Render(l.T("Nobody here. [ and ] change the view, F the scope.")))
	}
	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.shown) && i < end; i++ {
		c := &s.all[s.shown[i]]
		mark := kit.Fg(th.OK).Render("●")
		if c.Alias == "" {
			mark = th.MutedStyle().Render("○")
		}
		cold := s.cold(c)
		if cold {
			mark = th.MutedStyle().Render("◌")
		}
		if s.isPicked(c) {
			mark = kit.Fg(th.Accent(scrContacts)).Bold(true).Render("✓")
		}
		name := c.Name
		if c.Hidden {
			name += l.T(" (hidden)")
		}
		if cold && i != s.cursor {
			name = th.MutedStyle().Render(name)
		}
		if i == s.cursor {
			mark = ansi.Strip(mark)
		}
		left := mark + " " + name
		if b := contactBadges(l, th, c); b != "" && i != s.cursor {
			left += " " + b
		} else if b != "" {
			left += " " + ansi.Strip(b)
		}
		kindW := 6
		if l.zh() {
			kindW = 8 // "仅在群里", "企业微信" are 8 cells
		}
		right := fmt.Sprintf("%s %6d ", kit.Fit(kindName(l, c.Kind), kindW), c.Messages())
		if in < 44 {
			right = fmt.Sprintf("%6d ", c.Messages())
		}
		lines = append(lines, kit.Row(th, left, m.acct.tag(c.SourceID)+right, in, i == s.cursor, th.MutedStyle()))
	}
	info := ""
	if len(s.shown) > s.rows(m) {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.shown))
	}
	title := l.T("Contacts") + m.acct.title(l)
	if s.kf.active() {
		title = fmt.Sprintf("%s · %s · %d/%d", title, s.kf.summary(l), len(s.shown), len(s.all))
	}
	return kit.Panel{Title: title, Info: info, Lines: lines, Focused: focused, Accent: th.Accent(scrContacts)}.Render(th, w, h)
}

// breakdown counts the contacts with a chat of their own, the group-only
// speakers, and those the scope pills leave out.
func (s *contactsScreen) breakdown(l loc) string {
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
	b := l.Tf("%d with chats · %d group-only", chats, groupOnly)
	if out > 0 {
		b += l.Tf(" · %d filtered out", out)
	}
	if n := len(s.picked); n > 0 {
		b += " · " + l.Tf("%d picked", n)
	}
	return b
}

// coldToggle names what V does: show paused chats (out of sync, history
// kept) too, or hide them again.
func coldToggle(l loc, showCold bool) string {
	if showCold {
		return l.T("V hide paused")
	}
	return l.T("V paused")
}

// curationLine says where c stands in the curated set: active (and how),
// cold archive, or, for a group-only speaker, that their groups decide.
func (s *contactsScreen) curationLine(l loc, th kit.Theme, c *vault.Contact) string {
	sc, ok := s.chatScope(c)
	switch {
	case !ok:
		return th.MutedStyle().Render(l.T("follows the groups they speak in"))
	case !sc.InScope:
		return th.MutedStyle().Render("○ " + l.T("paused: history kept, not synced (i turns it back on)"))
	case sc.Mark == vault.MarkInclude:
		return kit.Fg(th.Accent(scrContacts)).Render("◆ " + l.T("syncing, picked by hand (c clears)"))
	}
	return kit.Fg(th.OK).Render("● " + l.T("syncing (x pauses)"))
}

// inspector is the selected contact's identity card.
func (s *contactsScreen) inspector(m *uiModel, w, h int, focused bool) string {
	th, l := m.theme, m.loc
	p := kit.Panel{Title: l.T("Who is this?"), Focused: focused, Accent: th.Accent(scrContacts)}
	c := s.selected()
	if c == nil {
		p.Lines = []string{"", " " + th.MutedStyle().Render(l.T("Select a contact to see who it is."))}
		return p.Render(th, w, h)
	}
	in := kit.Inner(w)
	muted := th.MutedStyle()
	add := func(s string) { p.Lines = append(p.Lines, s) }
	field := func(k, v string) {
		if v != "" {
			add(" " + muted.Render(kit.Fit(k, 9)) + " " + ansi.Truncate(v, max(1, in-11), "…"))
		}
	}
	day := func(t int64) string { return time.Unix(t, 0).Format("2006-01-02") }
	p.Title = c.Name
	p.Info = kindName(l, c.Kind)
	field(l.T("username"), c.Username)
	field(l.T("remark"), c.Remark)
	field(l.T("nickname"), c.Nickname)
	field(l.T("wechat id"), c.PlatformID)
	noAlias := muted.Render("-")
	if m.detailed {
		noAlias = muted.Render(l.T("none: press a"))
	}
	field(l.T("alias"), view.Or(c.Alias, noAlias))
	field(l.T("folder"), c.Folder)
	field(l.T("tags"), strings.Join(c.Tags, ", "))
	field(l.T("note"), c.Note)
	if c.Hidden {
		field(l.T("hidden"), l.T("yes"))
	}
	field(l.T("curation"), s.curationLine(l, th, c))
	switch {
	case c.Drifted:
		drift := l.Tf("as %q → %q (v)", c.ReviewedName, c.UpstreamName)
		if m.detailed {
			drift = l.Tf("as %q, now %q: v marks it reviewed", c.ReviewedName, c.UpstreamName)
		}
		add(" " + muted.Render(kit.Fit(l.T("reviewed"), 9)) + " " + kit.Fg(th.Warn).Render(drift))
	case c.ReviewedAt > 0:
		field(l.T("reviewed"), l.Tf("%s as %q", day(c.ReviewedAt), c.ReviewedName))
	}
	act := l.Tf("%d direct · %d in groups", c.DirectMessages, c.GroupMessages)
	if c.First > 0 {
		act += " · " + day(c.First) + " → " + day(c.Last)
	}
	field(l.T("activity"), act)

	d := s.detail
	if d == nil || d.SourceID != c.SourceID || d.Username != c.Username {
		add("")
		add(" " + muted.Render(l.T("loading…")))
		return p.Render(th, w, h)
	}
	head := th.Title(scrContacts)
	if len(d.History) > 0 {
		add("")
		add(" " + head.Render(l.T("Earlier names")))
		add("   " + ansi.Truncate(strings.Join(d.History, " · "), max(1, in-4), "…"))
	}
	if len(d.Groups) > 0 {
		add("")
		add(" " + head.Render(l.T("Shared groups")))
		for _, g := range d.Groups[:min(len(d.Groups), 5)] {
			add("   " + ansi.Truncate(fmt.Sprintf("%s (%d)", g.Name, g.Messages), max(1, in-4), "…"))
		}
		if n := len(d.Groups) - 5; n > 0 {
			add("   " + muted.Render(l.Tf("and %d more", n)))
		}
	}
	if len(d.Recent) > 0 {
		add("")
		add(" " + head.Render(l.T("Recent messages")))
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
		_, hits := s.viewTabs(m, kit.Inner(sp.leftW))
		for _, h := range hits {
			if e.x-1 >= h.X0 && e.x-1 < h.X1 {
				return s.setView(m, h.Tab)
			}
		}
		return nil
	}
	if e.y == 2 { // the scope pills
		if s.kf.click(m.loc, m.theme, kit.Inner(sp.leftW), e.x-1) {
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

func (s *contactsScreen) help(m *uiModel) []kit.Hint {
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
	if s.searching {
		return []kit.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}, {Text: l.T("words AND"), Rank: 1}}
	}
	if s.kf.focus {
		return s.kf.help(l)
	}
	hs := []kit.Hint{{Text: l.T("a alias"), Rank: 0}, {Text: l.T("/ search"), Rank: 0}, {Text: l.T("space pick"), Rank: 0},
		{Text: l.T("[ ] view"), Rank: 1}, {Text: l.T("i/x curate"), Rank: 2}, {Text: l.T("v reviewed"), Rank: 2}, {Text: l.T("n/p next"), Rank: 2},
		{Text: coldToggle(l, s.showCold), Rank: 2}, {Text: l.T("F scope"), Rank: 3}, {Text: l.T("f folder"), Rank: 3},
		{Text: l.T("t tags"), Rank: 4}, {Text: l.T("N note"), Rank: 5}, {Text: l.T("h hide"), Rank: 6}}
	if len(s.picked) > 0 {
		hs = append(hs, kit.Hint{Text: l.T("esc drop picks"), Rank: 1})
	}
	return append(hs, kit.Hint{Text: m.quitHint(), Rank: 0})
}

func (s *contactsScreen) guide(l loc) kit.Section {
	return kit.Section{Title: l.T("Contacts"), Keys: []kit.Key{
		{Keys: "[ ]", What: l.T("view: all, unaliased, drifted, collisions, group-only")},
		{Keys: "/", What: l.T("search: every word must match a name, old name, alias, username, folder, tag or note")},
		{Keys: "F", What: l.T("scope pills: kinds, group-only, hidden, size; space toggles")},
		filterGuide(l)[1],
		{Keys: "n / p", What: l.T("next / previous unaliased or drifted contact")},
		{Keys: "a", What: l.T("alias (starts from the upstream name); locks the name in exports")},
		{Keys: "f", What: l.T("folder (tab cycles the vault's folders)")},
		{Keys: "t / N", What: l.T("tags (comma separated) / note")},
		{Keys: "h", What: l.T("hide or show")},
		{Keys: "v", What: l.T("mark reviewed: accept the current upstream name")},
		{Keys: "V", What: l.T("the chats being synced, or also paused chats (out of sync, history kept)")},
		{Keys: "space / ctrl+a", What: l.T("pick the contact / every listed one (again: drop them); esc drops the picks")},
		{Keys: "i / x / c", What: l.T("include, exclude or clear the picked contacts' chats (or the one under the cursor); group-only speakers are skipped")},
		{Keys: "enter / tab", What: l.T("inspect (narrow: show the card); esc back")},
	}}
}
