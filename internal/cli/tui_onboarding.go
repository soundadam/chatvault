package cli

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// onboarding is the first-run screen: shown in place of the workspace when
// a brand-new vault opens on a machine with a messaging app but no account
// set up yet. It lists the platforms found, walks through one's checks and
// setup, starts that setup in the terminal, and then offers the next step:
// choose chats (C), sync now (s) or open the workspace (enter, esc).
type onboarding struct {
	platforms []PlatformOverview
	sel       int            // the platform shown
	acct      int            // the account picked within it
	ready     *AccountStatus // the account set up, offering the next steps
	scroll    int            // the setup pane's first line
	seq       int            // drops platform checks overtaken by another
	loading   bool
}

// onboardPlatformsMsg is a platform recheck for the onboarding screen.
type onboardPlatformsMsg struct {
	seq       int
	platforms []PlatformOverview
}

// onboardWanted reports whether a new vault should open on onboarding: at
// least one supported app or local account was found, and no account is
// set up yet.
func onboardWanted(ps []PlatformOverview) bool {
	anyFound := false
	for _, p := range ps {
		if p.Installed || len(p.Accounts) > 0 {
			anyFound = true
		}
		for _, a := range p.Accounts {
			if a.Configured {
				return false
			}
		}
	}
	return anyFound
}

// onboardSplit is the onboarding body's panes.
func onboardSplit(w int) split { return splitBody(w, 32, 46) }

func (o *onboarding) platform() *PlatformOverview {
	if o.sel < 0 || o.sel >= len(o.platforms) {
		return nil
	}
	return &o.platforms[o.sel]
}

func (o *onboarding) account() *AccountStatus {
	p := o.platform()
	if p == nil || o.acct < 0 || o.acct >= len(p.Accounts) {
		return nil
	}
	return &p.Accounts[o.acct]
}

// configured is the account the next steps act on: the one just set up,
// else the picked one if it is set up already.
func (o *onboarding) configured() *AccountStatus {
	if o.ready != nil {
		return o.ready
	}
	if a := o.account(); a != nil && a.Configured {
		return a
	}
	return nil
}

// setPlatforms takes fresh checks, keeping the platform and account shown.
func (o *onboarding) setPlatforms(ps []PlatformOverview) {
	keepP, keepA := "", ""
	if p := o.platform(); p != nil {
		keepP = p.Platform
	}
	if a := o.account(); a != nil {
		keepA = a.ID
	}
	o.platforms, o.sel, o.acct = ps, 0, 0
	if keepP == "" {
		// On initial load, prefer the first platform with a local account,
		// else the first installed platform, so single-app Macs land on
		// the app they actually have.
		firstInstalled := -1
		for i, p := range ps {
			if p.Installed && firstInstalled < 0 {
				firstInstalled = i
			}
			hasLocal := false
			for _, a := range p.Accounts {
				if a.OnDisk {
					hasLocal = true
					break
				}
			}
			if hasLocal {
				o.sel = i
				firstInstalled = -2
				break
			}
		}
		if firstInstalled >= 0 {
			o.sel = firstInstalled
		}
	} else {
		for i, p := range ps {
			if p.Platform != keepP {
				continue
			}
			o.sel = i
			for j, a := range p.Accounts {
				if a.ID == keepA {
					o.acct = j
				}
			}
		}
	}
	// The account set up now has its real figures; or one set up outside
	// the screen offers the next steps too.
	for _, p := range ps {
		for _, a := range p.Accounts {
			if !a.Configured {
				continue
			}
			if o.ready == nil || o.ready.Ref() == a.Ref() {
				a := a
				o.ready = &a
				return
			}
		}
	}
}

// reload checks the platforms again off the UI loop.
func (o *onboarding) reload(m *uiModel) tea.Cmd {
	o.seq++
	o.loading = true
	seq, ctx, v := o.seq, m.ctx, m.v
	return func() tea.Msg { return onboardPlatformsMsg{seq: seq, platforms: inspectPlatforms(ctx, v)} }
}

func (m *uiModel) onboardPlatforms(msg onboardPlatformsMsg) tea.Cmd {
	o := m.onboard
	if o == nil || msg.seq != o.seq {
		return nil
	}
	o.loading = false
	o.setPlatforms(msg.platforms)
	if o.ready != nil {
		m.onboardDismissed = true // set up: never offered again
	}
	return nil
}

// leaveOnboarding opens the workspace on screen i.
func (m *uiModel) leaveOnboarding(i int) tea.Cmd {
	m.onboard = nil
	m.onboardDismissed = true
	return m.switchTo(i)
}

// setupFinished takes the outcome of a terminal setup, from onboarding or
// Sources: it says how it went, reloads the lists and checks the
// platforms again.
func (m *uiModel) setupFinished(msg setupFinishedMsg) tea.Cmd {
	var ps []PlatformOverview
	if m.onboard != nil {
		ps = m.onboard.platforms
	} else {
		ps = m.screens[scrSources].(*sourcesScreen).platforms
	}
	what := platformName(ps, msg.Platform) + " " + msg.AccountID
	cmds := []tea.Cmd{m.load()}
	switch {
	case msg.Err != nil:
		m.setStatus("setup "+what+": "+oneLine(msg.Err.Error()), true)
	case m.onboard != nil:
		m.setStatus(what+" is set up · C choose chats · s sync now · enter workspace", false)
	default:
		m.setStatus(what+" is set up · C syncs its chat list for 5 Scope · s syncs it", false)
	}
	if o := m.onboard; o != nil {
		if msg.Err == nil {
			o.ready = &AccountStatus{Platform: msg.Platform, ID: msg.AccountID, Configured: true}
			o.scroll = 0
			m.onboardDismissed = true
		}
		return tea.Batch(append(cmds, o.reload(m))...)
	}
	if m.active == scrSources {
		cmds = append(cmds, m.screens[scrSources].(*sourcesScreen).reload(m))
	}
	return tea.Batch(cmds...)
}

// onboardSetup starts the picked account's setup in the terminal, or says
// why it cannot.
func (m *uiModel) onboardSetup() tea.Cmd {
	o := m.onboard
	p, a := o.platform(), o.account()
	switch {
	case p == nil:
		return nil
	case m.syncing:
		m.setStatus("setup: wait for the sync to finish", true)
		return nil
	case a == nil:
		m.setStatus(fmt.Sprintf("%s: no account on this Mac yet; open %s, log in once, then press r", p.DisplayName, p.DisplayName), true)
		return nil
	case !a.OnDisk:
		m.setStatus(fmt.Sprintf("%s is not on this Mac; pick an account found here", accountName(*a)), true)
		return nil
	case !p.CanSetup:
		m.setStatus(setupRefusal(*p, *a), true)
		return nil
	}
	cmd := startPlatformSetup(m.ctx, m.app, p.Platform, a.ID)
	if cmd == nil {
		m.setStatus(setupRefusal(*p, *a), true)
		return nil
	}
	m.setStatus("setting up "+p.DisplayName+" "+a.ID+"…", false)
	return cmd
}

// setupRefusal says that setup cannot run inside the screen, and what to
// run instead.
func setupRefusal(p PlatformOverview, a AccountStatus) string {
	s := p.DisplayName + " setup cannot run in this screen"
	if p.Summary != "" {
		s += " (" + oneLine(p.Summary) + ")"
	}
	if a.SetupHint != "" {
		s += "; run: " + a.SetupHint
	}
	return s
}

// onboardNext runs the next step after setup: the chat list for Scope
// (catalog) or a full sync, leaving for the screen that shows it.
func (m *uiModel) onboardNext(catalog bool) tea.Cmd {
	a := m.onboard.configured()
	switch {
	case a == nil:
		m.setStatus("set up an account first: press enter", true)
		return nil
	case m.syncing:
		m.setStatus("wait for the sync to finish", true)
		return nil
	}
	sync := m.startSyncFor(a.Platform, a.ID, catalog)
	to := scrChats
	if catalog {
		to = scrScope
	}
	return tea.Batch(sync, m.leaveOnboarding(to))
}

func (m *uiModel) onboardKey(k tea.KeyPressMsg) tea.Cmd {
	o := m.onboard
	nAcct := 0
	if p := o.platform(); p != nil {
		nAcct = len(p.Accounts)
	}
	switch s := k.String(); s {
	case "q":
		return tea.Quit
	case "?", "f1":
		m.guide = true
	case "esc":
		return m.leaveOnboarding(scrChats)
	case "1", "2", "3", "4", "5", "6", "7":
		return m.leaveOnboarding(int(s[0] - '1'))
	case "up", "k":
		if o.sel > 0 {
			o.sel, o.acct, o.scroll = o.sel-1, 0, 0
		}
	case "down", "j":
		if o.sel < len(o.platforms)-1 {
			o.sel, o.acct, o.scroll = o.sel+1, 0, 0
		}
	case "tab", "]":
		if nAcct > 0 {
			o.acct = (o.acct + 1) % nAcct
		}
	case "shift+tab", "[":
		if nAcct > 0 {
			o.acct = (o.acct + nAcct - 1) % nAcct
		}
	case "pgdown", "ctrl+f", "space":
		o.scroll += max(1, tui.InnerRows(m.bodyHeight())-1)
	case "pgup", "ctrl+b":
		o.scroll = max(0, o.scroll-max(1, tui.InnerRows(m.bodyHeight())-1))
	case "r":
		return o.reload(m)
	case "enter":
		if o.configured() != nil {
			return m.leaveOnboarding(scrChats)
		}
		return m.onboardSetup()
	case "C":
		return m.onboardNext(true)
	case "s":
		return m.onboardNext(false)
	}
	return nil
}

func (m *uiModel) onboardMouse(mo tea.Mouse, wheel int, click bool) tea.Cmd {
	o := m.onboard
	w, _ := m.size()
	if click && mo.Button != tea.MouseLeft || mo.Y < tui.NavHeight {
		return nil
	}
	y := mo.Y - tui.NavHeight
	if y >= m.bodyHeight() {
		return nil
	}
	sp := onboardSplit(w)
	if !sp.wide {
		if wheel != 0 {
			o.scroll = max(0, o.scroll+wheel*3)
			return nil
		}
		_, head := m.onboardLeft(tui.Inner(w))
		// The platform rows lead the single pane.
		if i := (y - 1 + o.scroll - head) / 2; y-1+o.scroll >= head && i < len(o.platforms) && i != o.sel {
			o.sel, o.acct = i, 0
		}
		return nil
	}
	if mo.X < sp.leftW {
		if wheel != 0 {
			o.sel = max(0, min(len(o.platforms)-1, o.sel+wheel))
			o.acct, o.scroll = 0, 0
			return nil
		}
		_, head := m.onboardLeft(tui.Inner(sp.leftW))
		if row := y - 1 - head; row >= 0 && row/2 < len(o.platforms) && row/2 != o.sel {
			o.sel, o.acct, o.scroll = row/2, 0, 0
		}
		return nil
	}
	if wheel != 0 {
		o.scroll = max(0, o.scroll+wheel*3)
		return nil
	}
	_, start := m.onboardRight(tui.Inner(sp.right))
	if p := o.platform(); p != nil {
		if i := y - 1 + o.scroll - start; i >= 0 && i < len(p.Accounts) {
			o.acct = i
		}
	}
	return nil
}

// onboardLeft is the platform list: a welcome, then two lines a platform.
// start is the line of the first platform row.
func (m *uiModel) onboardLeft(w int) (lines []string, start int) {
	th, o := m.theme, m.onboard
	lines = []string{" " + tui.Fg(th.Brand).Bold(true).Render("Welcome to chatvault")}
	lines = append(lines, wrapLines("Connect a messaging app on this Mac to start your vault.", w, " ", " ", th.MutedStyle())...)
	lines = append(lines, "")
	start = len(lines)
	for i, p := range o.platforms {
		lines = append(lines, tui.Row(th, p.DisplayName, p.VersionLabel()+" ", w, i == o.sel, th.MutedStyle()))
		badge := or(p.Summary, map[string]string{"ok": "set up", "warn": "ready to set up"}[platformStatus(p)])
		lines = append(lines, "   "+th.Status(platformStatus(p)).Render(tui.Fit(oneLine(or(badge, "not found")), max(1, w-4))))
	}
	return lines, start
}

// onboardRight is the selected platform's setup: header, the next steps
// once set up, checks, walkthrough, accounts and what enter does. start is
// the line of its first account row.
func (m *uiModel) onboardRight(w int) (lines []string, start int) {
	th, o := m.theme, m.onboard
	p := o.platform()
	if p == nil {
		return []string{" " + th.MutedStyle().Render("no messaging app found")}, -1
	}
	acc := scrSources
	muted := th.MutedStyle()
	lines = platformHeader(th, acc, *p, w)
	if r := o.ready; r != nil {
		lines = append(lines, "", " "+th.OKStyle().Bold(true).Render(tui.Fit("✓ "+r.ID+" is set up", max(1, w-1))))
		lines = append(lines,
			wrapLines("choose which chats to archive (syncs the chat list only, then opens 5 Scope)", w, " C      ", "        ", lineStyle(th))...)
		lines = append(lines, wrapLines("sync everything now and open 1 Chats", w, " s      ", "        ", lineStyle(th))...)
		lines = append(lines, wrapLines("open the workspace", w, " enter  ", "        ", lineStyle(th))...)
	}
	lines = append(lines, "")
	lines = append(lines, checkLines(th, acc, *p, w)...)
	lines = append(lines, "")
	lines = append(lines, stepLines(th, acc, *p, w)...)
	lines = append(lines, "", " "+th.Title(acc).Render("Accounts on this Mac"))
	start = len(lines)
	if len(p.Accounts) == 0 {
		lines = append(lines, wrapLines(fmt.Sprintf("None found. Open %s, log in once, then press r.", p.DisplayName), w, " ", " ", muted)...)
		start = -1
	}
	for i, a := range p.Accounts {
		lines = append(lines, tui.Row(th, accountName(a), a.StateLabel+" ", w, i == o.acct, th.Status(a.Status)))
	}
	if a := o.account(); a != nil && a.Issue != "" {
		lines = append(lines, wrapLines(a.Issue, w, " ", " ", th.WarnStyle())...)
	}
	lines = append(lines, "")
	switch a := o.account(); {
	case o.ready != nil:
	case a == nil:
	case !a.OnDisk:
		lines = append(lines, wrapLines(accountName(*a)+" is not on this Mac.", w, " ", " ", muted)...)
	case !p.CanSetup:
		lines = append(lines, wrapLines(setupRefusal(*p, *a), w, " ", " ", th.WarnStyle())...)
	case a.Configured:
		lines = append(lines, " "+th.OKStyle().Render("enter")+" open the workspace")
	default:
		label := or(p.SetupLabel, "Set up "+p.DisplayName)
		lines = append(lines, wrapLines(label+" "+a.ID+" (setup runs in this terminal, then comes back here)", w,
			" "+th.OKStyle().Bold(true).Render("enter")+" ", "       ", lineStyle(th))...)
	}
	lines = append(lines, " "+muted.Render(tui.Fit("r recheck · esc skip to the workspace · q quit", max(1, w-1))))
	return lines, start
}

// lineStyle is plain text in the theme's color.
func lineStyle(th tui.Theme) lipgloss.Style { return tui.Fg(th.Text) }

// onboardView draws the onboarding screen: a header in place of the
// navigation bar, the two panes (one when narrow) and the footer.
func (m *uiModel) onboardView(w int) string {
	th, o := m.theme, m.onboard
	acc := th.Accent(scrSources)
	head := " " + tui.Fg(th.Brand).Bold(true).Render("chatvault") + th.MutedStyle().Render(" · first-run setup")
	if v := m.app.Identity.Version; v != "" && w >= 60 {
		head = " " + tui.Fg(th.Brand).Bold(true).Render("chatvault "+v) + th.MutedStyle().Render(" · first-run setup")
	}
	nav := tui.Panel{Lines: []string{head}}.Render(th, w, tui.NavHeight)

	h := m.bodyHeight()
	rows := tui.InnerRows(h)
	sp := onboardSplit(w)
	title := "Setup"
	if p := o.platform(); p != nil {
		title = p.DisplayName + " setup"
	}
	if o.loading {
		title += " · checking…"
	}
	var body string
	if sp.wide {
		left, _ := m.onboardLeft(tui.Inner(sp.leftW))
		right, _ := m.onboardRight(tui.Inner(sp.right))
		o.scroll = min(o.scroll, max(0, len(right)-rows))
		body = joinPanes(
			tui.Panel{Title: "Welcome · Platforms", Lines: left, Focused: true, Accent: acc}.Render(th, sp.leftW, h),
			tui.Panel{Title: title, Lines: right[o.scroll:], Accent: acc}.Render(th, sp.right, h))
	} else {
		in := tui.Inner(w)
		lines, _ := m.onboardLeft(in)
		right, _ := m.onboardRight(in)
		lines = append(append(lines, ""), right...)
		o.scroll = min(o.scroll, max(0, len(lines)-rows))
		body = tui.Panel{Title: title, Lines: lines[o.scroll:], Focused: true, Accent: acc}.Render(th, w, h)
	}

	help := []tui.Hint{{Text: "↑↓ platform", Rank: 1}}
	if p := o.platform(); p != nil && len(p.Accounts) > 1 {
		help = append(help, tui.Hint{Text: "tab account", Rank: 2})
	}
	if o.configured() != nil {
		help = append(help, tui.Hint{Text: "C choose chats", Rank: 0}, tui.Hint{Text: "s sync now", Rank: 0}, tui.Hint{Text: "enter workspace", Rank: 1})
	} else {
		help = append(help, tui.Hint{Text: "enter set up", Rank: 0})
	}
	help = append(help, tui.Hint{Text: "r recheck", Rank: 3}, tui.Hint{Text: "esc skip", Rank: 0}, tui.Hint{Text: "? keys", Rank: 4}, tui.Hint{Text: "q quit", Rank: 1})
	return nav + "\n" + body + "\n" + strings.Join(m.footer(tui.FitHelp(w, help...)), "\n")
}

func onboardGuide() tui.Section {
	return tui.Section{Title: "Welcome (first-run setup)", Keys: []tui.Key{
		{Keys: "↑↓ j k", What: "pick a messaging app (or click it)"},
		{Keys: "tab [ ]", What: "pick an account on this Mac (or click it)"},
		{Keys: "enter", What: "set up the account: setup runs in this terminal, then the screen comes back"},
		{Keys: "C", What: "once set up: sync the chat list only and choose chats in 5 Scope"},
		{Keys: "s", What: "once set up: sync now and open 1 Chats"},
		{Keys: "pgup pgdn", What: "scroll the setup pane (the wheel scrolls too)"},
		{Keys: "r", What: "check the apps and accounts again"},
		{Keys: "esc / 1-7", What: "skip to the workspace (6 Sources sets up accounts any time)"},
		{Keys: "q / ctrl+c", What: "quit"},
	}}
}
