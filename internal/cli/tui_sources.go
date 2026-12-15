package cli

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// sourcesScreen is where the vault's sources come from: each supported
// messaging app with its version and environment checks, and under it every
// account on this machine or in the vault with its readiness and figures.
// It sets up an account for the first time or again (K), syncs one (s, C)
// and shows the setup walkthrough (i). It is always there, so a platform
// can join a vault that already holds another.
type sourcesScreen struct {
	platforms []PlatformOverview
	rows      []sourceRow // the selectable rows, in order
	cursor    int         // index into rows
	loaded    bool
	loading   bool
	seq       int  // drops checks overtaken by another
	detail    bool // narrow: the detail pane is shown instead of the list
	showGuide bool // i: the walkthrough is shown for a set-up account too
	scroll    int  // the detail pane's first line
}

// sourceRow is one selectable row: an account, or a platform with none.
type sourceRow struct {
	p, a int // a is -1 for the platform's own row
}

// sourcesSplit is the Sources body's panes.
func sourcesSplit(m *uiModel) split {
	w, _ := m.size()
	return splitBody(w, 36, 58)
}

type sourcesLoadedMsg struct {
	seq       int
	platforms []PlatformOverview
}

func (s *sourcesScreen) name() string            { return "Sources" }
func (s *sourcesScreen) typing(*uiModel) bool    { return false }
func (s *sourcesScreen) open(m *uiModel) tea.Cmd { return s.reload(m) }

// reload checks the platforms and accounts off the UI loop.
func (s *sourcesScreen) reload(m *uiModel) tea.Cmd {
	s.seq++
	s.loading = true
	seq, ctx, v := s.seq, m.ctx, m.v
	return func() tea.Msg { return sourcesLoadedMsg{seq: seq, platforms: inspectPlatforms(ctx, v)} }
}

func (s *sourcesScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	r, ok := msg.(sourcesLoadedMsg)
	if !ok {
		return nil, false
	}
	if r.seq != s.seq {
		return nil, true
	}
	keep := ""
	if p, a := s.selected(); a != nil {
		keep = a.Ref()
	} else if p != nil {
		keep = p.Platform
	}
	s.platforms, s.loaded, s.loading = r.platforms, true, false
	s.rows, s.cursor = s.rows[:0], 0
	for i, p := range s.platforms {
		if len(p.Accounts) == 0 {
			if p.Platform == keep {
				s.cursor = len(s.rows)
			}
			s.rows = append(s.rows, sourceRow{p: i, a: -1})
			continue
		}
		for j, a := range p.Accounts {
			if a.Ref() == keep {
				s.cursor = len(s.rows)
			}
			s.rows = append(s.rows, sourceRow{p: i, a: j})
		}
	}
	if len(s.rows) == 0 {
		s.detail = false
	}
	return nil, true
}

// selected is the platform and account (nil for a platform row) under the
// cursor.
func (s *sourcesScreen) selected() (*PlatformOverview, *AccountStatus) {
	if s.cursor < 0 || s.cursor >= len(s.rows) {
		return nil, nil
	}
	r := s.rows[s.cursor]
	p := &s.platforms[r.p]
	if r.a < 0 {
		return p, nil
	}
	return p, &p.Accounts[r.a]
}

// setup starts the selected account's setup, first time or again, or says
// why it cannot.
func (s *sourcesScreen) setup(m *uiModel) tea.Cmd {
	p, a := s.selected()
	switch {
	case p == nil:
		return nil
	case m.syncing:
		m.setStatus("setup: wait for the sync to finish", true)
		return nil
	case a == nil:
		m.setStatus(fmt.Sprintf("%s: no account on this Mac; open %s, log in once, then press r", p.DisplayName, p.DisplayName), true)
		return nil
	case !a.OnDisk:
		m.setStatus(accountName(*a)+" is not on this Mac: setup needs the app's data here", true)
		return nil
	case !p.CanSetup:
		m.setStatus(setupRefusal(*p, *a), true)
		return nil
	}
	cmd := startPlatformSetup(m.ctx, m.app, a.Platform, a.ID)
	if cmd == nil {
		m.setStatus(setupRefusal(*p, *a), true)
		return nil
	}
	verb := "setting up "
	if a.Configured {
		verb = "re-running setup for "
	}
	m.setStatus(verb+p.DisplayName+" "+a.ID+"…", false)
	return cmd
}

// syncable is the selected account if s and C can sync it: set up and on
// this machine.
func (s *sourcesScreen) syncable() *AccountStatus {
	if _, a := s.selected(); a != nil && a.Configured && a.OnDisk {
		return a
	}
	return nil
}

// sync is s on this screen: the selected account alone, or nil to sync
// what s syncs elsewhere.
func (s *sourcesScreen) sync(m *uiModel) tea.Cmd {
	a := s.syncable()
	if a == nil {
		return nil
	}
	return m.startSyncFor(a.Platform, a.ID, false)
}

// catalog is C: the selected account's contacts and chat list, no
// messages, so 5 Scope can choose what to sync.
func (s *sourcesScreen) catalog(m *uiModel) tea.Cmd {
	_, sel := s.selected()
	a := s.syncable()
	switch {
	case m.syncing:
		m.setStatus("chat list: wait for the sync to finish", true)
		return nil
	case sel == nil:
		m.setStatus("chat list: pick an account", true)
		return nil
	case a == nil && !sel.OnDisk:
		m.setStatus("chat list: "+accountName(*sel)+" is not on this Mac", true)
		return nil
	case a == nil:
		m.setStatus("chat list: set up "+accountName(*sel)+" first (K)", true)
		return nil
	}
	m.setStatus("", false)
	return m.startSyncFor(a.Platform, a.ID, true)
}

func (s *sourcesScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	last := len(s.rows) - 1
	page := max(1, tui.InnerRows(m.bodyHeight())-1)
	wide := sourcesSplit(m).wide
	if s.detail && !wide {
		switch k.String() {
		case "esc", "left", "h":
			s.detail = false
			return nil
		case "up", "k", "j", "down", "pgup", "pgdown", "ctrl+b", "ctrl+f", "home", "g":
			switch k.String() {
			case "up", "k":
				s.scroll = max(0, s.scroll-1)
			case "down", "j":
				s.scroll++
			case "pgup", "ctrl+b":
				s.scroll = max(0, s.scroll-page)
			case "pgdown", "ctrl+f":
				s.scroll += page
			default:
				s.scroll = 0
			}
			return nil
		}
	}
	switch k.String() {
	case "q", "esc":
		return tea.Quit
	case "up", "k":
		s.move(s.cursor - 1)
	case "down", "j":
		s.move(s.cursor + 1)
	case "home", "g":
		s.move(0)
	case "end", "G":
		s.move(last)
	case "pgup", "ctrl+b":
		s.scroll = max(0, s.scroll-page)
	case "pgdown", "ctrl+f":
		s.scroll += page
	case "enter", "right", "l":
		if !wide && !s.detail {
			s.detail, s.scroll = len(s.rows) > 0, 0
			return nil
		}
		if k.String() != "enter" {
			return nil
		}
		if _, a := s.selected(); a != nil && !a.Configured && a.OnDisk {
			return s.setup(m)
		}
	case "K":
		return s.setup(m)
	case "C":
		return s.catalog(m)
	case "i":
		s.showGuide = !s.showGuide
	case "r":
		return s.reload(m)
	}
	return nil
}

// move puts the cursor on row i, the detail pane back at its top.
func (s *sourcesScreen) move(i int) {
	i = max(0, min(len(s.rows)-1, i))
	if i != s.cursor {
		s.cursor, s.scroll = i, 0
	}
}

func (s *sourcesScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	sp := sourcesSplit(m)
	inList := !s.detail || sp.wide
	if sp.wide && e.x >= sp.leftW {
		inList = false
	}
	if !inList {
		if e.wheel != 0 {
			s.scroll = max(0, s.scroll+e.wheel*3)
		}
		return nil
	}
	if e.wheel != 0 {
		s.move(s.cursor + e.wheel)
		return nil
	}
	_, rowAt, off := s.listLines(m, tui.Inner(sp.leftW), tui.InnerRows(m.bodyHeight()))
	if i := e.y - 1 + off; i >= 0 && i < len(rowAt) && rowAt[i] >= 0 {
		if rowAt[i] == s.cursor && !sp.wide {
			s.detail, s.scroll = true, 0
			return nil
		}
		s.move(rowAt[i])
	}
	return nil
}

// listLines are the left pane: per platform a header and its rows. rowAt
// maps each line to its row (-1 for headers and gaps), and off is the
// first line shown so the cursor stays in view in rows lines.
func (s *sourcesScreen) listLines(m *uiModel, w, rows int) (lines []string, rowAt []int, off int) {
	th := m.theme
	muted := th.MutedStyle()
	cur := 0
	add := func(l string, row int) {
		lines = append(lines, l)
		rowAt = append(rowAt, row)
		if row == s.cursor {
			cur = len(lines) - 1
		}
	}
	ri := 0
	for i, p := range s.platforms {
		if i > 0 {
			add("", -1)
		}
		add(" "+th.Title(scrSources).Render(p.DisplayName)+muted.Render(" · "+p.VersionLabel()), -1)
		if len(p.Accounts) == 0 {
			what := "no local accounts"
			if !p.Installed {
				what = "not installed"
			}
			add(tui.Row(th, muted.Render(what), "", w, ri == s.cursor, muted), ri)
			ri++
			continue
		}
		for _, a := range p.Accounts {
			right := a.StateLabel
			if a.InVault {
				right += fmt.Sprintf(" · %d msgs", a.Messages)
			}
			if w < 40 {
				right = a.StateLabel
			}
			add(tui.Row(th, accountName(a), right+" ", w, ri == s.cursor, th.Status(a.Status)), ri)
			ri++
		}
	}
	off = max(0, cur-rows+1)
	if cur <= 1 {
		off = 0 // show the platform's header with its first row
	}
	return lines, rowAt, off
}

// detailLines are the right pane: the selected platform's header and
// checks, then the account's state, figures and setup guidance.
func (s *sourcesScreen) detailLines(m *uiModel, w int) []string {
	th := m.theme
	muted := th.MutedStyle()
	acc := scrSources
	p, a := s.selected()
	if p == nil {
		return []string{" " + muted.Render("no messaging app to show")}
	}
	lines := platformHeader(th, acc, *p, w)
	if p.Summary != "" {
		lines = append(lines, wrapLines(p.Summary, w, " ", " ", th.Status(platformStatus(*p)))...)
	}
	lines = append(lines, "")
	lines = append(lines, checkLines(th, acc, *p, w)...)
	lines = append(lines, "")
	if a == nil {
		what := "No account of " + p.DisplayName + " on this Mac yet: open it, log in once, then press r."
		if !p.Installed {
			what = p.DisplayName + " is not installed on this Mac. Install it, log in once, then press r."
		}
		lines = append(lines, wrapLines(what, w, " ", " ", muted)...)
		lines = append(lines, "")
		return append(lines, stepLines(th, acc, *p, w)...)
	}

	field := func(label, value string) string { return " " + muted.Render(tui.Fit(label, 10)) + value }
	lines = append(lines, " "+th.Title(acc).Render("Account "+a.ID))
	if a.Self != "" && a.Self != a.ID {
		lines = append(lines, field("self", a.Self))
	}
	lines = append(lines, field("state", th.Status(a.Status).Render(or(a.StateLabel, "unknown"))))
	if a.TotalDBs > 0 {
		dbs := fmt.Sprintf("%d/%d essential databases readable", a.ReadyDBs, a.TotalDBs)
		if a.OptionalSkipped > 0 {
			dbs += fmt.Sprintf(" · %d auxiliary skipped", a.OptionalSkipped)
		}
		lines = append(lines, field("databases", dbs))
	}
	if a.InVault {
		synced := "never synced"
		if a.LastRun > 0 {
			synced = "last sync " + time.Unix(a.LastRun, 0).Format("2006-01-02 15:04")
		}
		lines = append(lines, field("vault", fmt.Sprintf("%d chats · %d messages · ", a.Chats, a.Messages)+muted.Render(synced)))
	} else {
		lines = append(lines, field("vault", muted.Render("not in the vault yet")))
	}
	if !a.OnDisk {
		lines = append(lines, field("here", muted.Render("not on this Mac: the vault keeps what it has")))
	}
	if a.Issue != "" {
		lines = append(lines, wrapLines(a.Issue, w, " ", " ", th.WarnStyle())...)
	}
	lines = append(lines, "")
	if !a.Configured || s.showGuide {
		lines = append(lines, stepLines(th, acc, *p, w)...)
	} else {
		if p.ReconfigureNote != "" {
			lines = append(lines, wrapLines(p.ReconfigureNote, w, " ", " ", muted)...)
		}
		lines = append(lines, " "+muted.Render("i setup guide"))
	}
	if (!p.CanSetup || !a.OnDisk) && a.SetupHint != "" {
		lines = append(lines, "", " "+th.Title(acc).Render("From the command line"))
		lines = append(lines, wrapLines(a.SetupHint, w, " ", " ", lineStyle(th))...)
	}
	var keys []string
	if a.OnDisk && p.CanSetup {
		if a.Configured {
			keys = append(keys, "K re-run setup")
		} else {
			keys = append(keys, "K set up")
		}
	}
	if a.Configured && a.OnDisk {
		keys = append(keys, "s sync this account", "C chat list only (for 5 Scope)")
	}
	if len(keys) > 0 {
		lines = append(lines, "")
		for _, k := range keys {
			lines = append(lines, " "+th.OKStyle().Render(k))
		}
	}
	return lines
}

func (s *sourcesScreen) view(m *uiModel, w, h int) string {
	th := m.theme
	acc := th.Accent(scrSources)
	rows := tui.InnerRows(h)
	if !s.loaded {
		return tui.Panel{Title: "Sources", Lines: []string{" " + th.MutedStyle().Render("checking apps and accounts…")}, Focused: true, Accent: acc}.Render(th, w, h)
	}
	if len(s.platforms) == 0 {
		lines := wrapLines("No supported messaging app was found on this machine. Install WeChat or QQ, log in once, then press r.", tui.Inner(w), " ", " ", th.MutedStyle())
		return tui.Panel{Title: "Sources", Lines: lines, Focused: true, Accent: acc}.Render(th, w, h)
	}
	title := "Sources"
	if s.loading {
		title += " · checking…"
	}
	sp := splitBody(w, 36, 58)
	detailTitle := "Details"
	if p, a := s.selected(); a != nil {
		detailTitle = p.DisplayName + " · " + a.ID
	} else if p != nil {
		detailTitle = p.DisplayName
	}
	if !sp.wide && s.detail {
		lines := s.detailLines(m, tui.Inner(w))
		s.scroll = min(s.scroll, max(0, len(lines)-rows))
		return tui.Panel{Title: detailTitle, Info: "esc back", Lines: lines[s.scroll:], Focused: true, Accent: acc}.Render(th, w, h)
	}
	list, _, off := s.listLines(m, tui.Inner(sp.leftW), rows)
	info := ""
	if len(s.rows) > 1 {
		info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.rows))
	}
	left := tui.Panel{Title: title, Info: info, Lines: list[off:], Focused: true, Accent: acc}.Render(th, sp.leftW, h)
	if !sp.wide {
		return left
	}
	lines := s.detailLines(m, tui.Inner(sp.right))
	s.scroll = min(s.scroll, max(0, len(lines)-rows))
	return joinPanes(left, tui.Panel{Title: detailTitle, Lines: lines[s.scroll:], Accent: acc}.Render(th, sp.right, h))
}

func (s *sourcesScreen) help(m *uiModel) []tui.Hint {
	h := []tui.Hint{{Text: "↑↓ move", Rank: 0}}
	if !sourcesSplit(m).wide {
		if s.detail {
			h = []tui.Hint{{Text: "↑↓ scroll", Rank: 0}, {Text: "esc back", Rank: 0}}
		} else {
			h = append(h, tui.Hint{Text: "enter details", Rank: 0})
		}
	}
	_, a := s.selected()
	if a != nil && a.OnDisk {
		if a.Configured {
			h = append(h, tui.Hint{Text: "K re-run setup", Rank: 2})
		} else {
			h = append(h, tui.Hint{Text: "K set up", Rank: 0})
		}
	}
	if s.syncable() != nil {
		h = append(h, tui.Hint{Text: "s sync this", Rank: 1}, tui.Hint{Text: "C chat list", Rank: 2})
	} else {
		h = append(h, tui.Hint{Text: m.acct.syncHint(), Rank: 3})
	}
	h = append(h, tui.Hint{Text: "i guide", Rank: 3}, tui.Hint{Text: "r recheck", Rank: 3})
	if !s.detail {
		h = append(h, tui.Hint{Text: "q quit", Rank: 0})
	}
	return h
}

func (s *sourcesScreen) guide() tui.Section {
	return tui.Section{Title: "Sources", Keys: []tui.Key{
		{Keys: "↑↓ j k g G", What: "move through the apps' accounts (or click one; the wheel moves too)"},
		{Keys: "enter", What: "narrow: show the details (esc back); on an account not set up: set it up"},
		{Keys: "K", What: "set up the account, or run its setup again (runs in this terminal)"},
		{Keys: "s", What: "sync the selected account (one set up and on this machine)"},
		{Keys: "C", What: "sync its contacts and chat list only, to choose chats in 5 Scope"},
		{Keys: "i", What: "show or hide the setup walkthrough"},
		{Keys: "pgup pgdn", What: "scroll the details"},
		{Keys: "r", What: "check the apps, versions and accounts again"},
	}}
}
