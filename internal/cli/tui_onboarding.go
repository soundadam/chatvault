package cli

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// onboarding is the first-run screen: shown in place of the workspace when
// a brand-new vault opens on a machine with a messaging app but no account
// set up yet. It lists the platforms found, walks through one's checks and
// setup, starts that setup in the terminal, and then offers the next step:
// curated mode (C, recommended: one-to-one chats in, the rest picked, after
// a chat-list-only sync), sync everything now (s) or open the workspace
// (enter, esc). d opens the demo instead, a sample vault that touches
// nothing on this Mac.
type onboarding struct {
	platforms []PlatformOverview
	sel       int            // the platform shown
	acct      int            // the account picked within it
	ready     *AccountStatus // the account set up, offering the next steps
	scroll    int            // the setup pane's first line
	seq       int            // drops platform checks overtaken by another
	loading   bool

	// pendingCuratedRef is the "<platform>:<account>" C chose curated mode
	// for while the vault had no source row for it yet (a first sync has
	// not run): the preset is applied once the catalog sync C starts has
	// made the row; see applyCuratedPreset.
	pendingCuratedRef string
	// nextRows maps lines of the setup pane to the next-step key they
	// offer ("C", "s", "enter"), so a click on one runs it.
	nextRows map[int]string
}

// pendingCurated is the account ref C left curated mode pending for, or "".
func (o *onboarding) pendingCurated() string {
	if o == nil {
		return ""
	}
	return o.pendingCuratedRef
}

// scopeUntouched reports whether a source's sync scope was never set: the
// default, ScopeAll with no kind modes and no per-chat marks.
func scopeUntouched(s *vault.SyncScope) bool {
	return s == nil || (s.Mode == vault.ScopeAll && len(s.KindModes) == 0 && len(s.Include) == 0 && len(s.Exclude) == 0)
}

// applyCuratedPreset puts the source ref names ("<platform>:<account>", as
// AccountStatus.Ref and vault.Source.Ref give it) on vault.ScopePresetCurated
// when its scope was never set (scopeUntouched): one-to-one chats in, the
// other kinds waiting to be picked. A scope set already is kept as it is.
// found reports whether the vault has the source; applied whether the
// preset was set now. It is safe to call again: once applied, the scope is
// no longer untouched.
func applyCuratedPreset(ctx context.Context, v *vault.Vault, ref string) (applied, found bool, err error) {
	srcs, err := v.Sources(ctx)
	if err != nil {
		return false, false, err
	}
	for _, src := range srcs {
		if src.Ref() != ref {
			continue
		}
		sc, err := v.SyncScope(ctx, src.ID)
		if err != nil {
			return false, true, err
		}
		if !scopeUntouched(sc) {
			return false, true, nil
		}
		return true, true, v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated)
	}
	return false, false, nil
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

// reload checks the platforms again off the UI loop, in the screen's
// language: the platform layer words its checks, steps and states from the
// language withUILang carries. The current checks stay on screen until the
// new ones come, so a language switch does not blank the panes, and seq
// drops any check overtaken by a later one.
func (o *onboarding) reload(m *uiModel) tea.Cmd {
	o.seq++
	o.loading = true
	seq, ctx, v := o.seq, withUILang(m.ctx, m.loc.code()), m.v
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
	l := m.loc
	what := platformName(ps, msg.Platform) + " " + msg.AccountID
	cmds := []tea.Cmd{m.load()}
	switch {
	case msg.Err != nil:
		m.setStatus(l.Tf("setup %s: %s", what, oneLine(msg.Err.Error())), true)
	case m.onboard != nil:
		m.setStatus(l.Tf("%s is set up · C choose chats · s sync now · enter workspace", what), false)
	default:
		m.setStatus(l.Tf("%s is set up · C syncs its chat list for 5 Scope · s syncs it · T takes the tour", what), false)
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
	l := m.loc
	p, a := o.platform(), o.account()
	switch {
	case p == nil:
		return nil
	case m.syncing:
		m.setStatus(l.T("setup: wait for the sync to finish"), true)
		return nil
	case a == nil:
		m.setStatus(l.Tf("%s: no account on this Mac yet; open %s, log in once, then press r", p.DisplayName, p.DisplayName), true)
		return nil
	case !a.OnDisk:
		m.setStatus(l.Tf("%s is not on this Mac; pick an account found here", accountName(*a)), true)
		return nil
	case !p.CanSetup:
		m.setStatus(setupRefusal(l, *p, *a), true)
		return nil
	}
	cmd := startPlatformSetup(withUILang(m.ctx, l.code()), m.app, p.Platform, a.ID)
	if cmd == nil {
		m.setStatus(setupRefusal(l, *p, *a), true)
		return nil
	}
	m.setStatus(l.Tf("setting up %s %s…", p.DisplayName, a.ID), false)
	return cmd
}

// setupRefusal says that setup cannot run inside the screen, and what to
// run instead.
func setupRefusal(l loc, p PlatformOverview, a AccountStatus) string {
	s := l.Tf("%s setup cannot run in this screen", p.DisplayName)
	if p.Summary != "" {
		s += l.Tf(" (%s)", oneLine(p.Summary))
	}
	if a.SetupHint != "" {
		s += l.Tf("; run: %s", a.SetupHint)
	}
	return s
}

// onboardNext runs the next step after setup: the chat list for Scope
// (catalog, in curated mode) or a full sync, leaving for the screen that
// shows it.
func (m *uiModel) onboardNext(catalog bool) tea.Cmd {
	o := m.onboard
	a := o.configured()
	switch {
	case a == nil:
		m.setStatus(m.loc.T("set up an account first: press enter"), true)
		return nil
	case m.syncing:
		m.setStatus(m.loc.T("wait for the sync to finish"), true)
		return nil
	}
	if !catalog {
		return tea.Batch(m.startSyncFor(a.Platform, a.ID, false), m.leaveOnboarding(scrChats))
	}
	// Curated mode: put a source the vault has on the preset now, before
	// its chat list syncs; a source the first sync has yet to create gets
	// it as soon as that sync made the row.
	ref, name := a.Ref(), a.ID
	applied, found, err := applyCuratedPreset(m.ctx, m.v, ref)
	if err != nil {
		m.setStatus(m.loc.Tf("curated mode for %s: %s", name, oneLine(err.Error())), true)
		return nil
	}
	if !found {
		o.pendingCuratedRef = ref
	}
	sync := m.onboardCatalog(a.Platform, a.ID, o.pendingCurated())
	leave := m.leaveOnboarding(scrScope)
	switch {
	case !found || applied:
		m.setStatus(m.loc.Tf("curated mode for %s: one-to-one chats in, the rest waits for you to pick · syncing the chat list", name), false)
	default:
		m.setStatus(m.loc.Tf("%s keeps its own sync scope · syncing the chat list", name), false)
	}
	return tea.Batch(sync, leave)
}

// onboardCatalog syncs an account's chat list only, as startSyncFor does;
// with pending set (an account ref the vault had no source for), it then
// applies the curated preset to the source the sync made, so the chats
// open in Scope already sorted into in and waiting.
func (m *uiModel) onboardCatalog(platform, account, pending string) tea.Cmd {
	if pending == "" {
		return m.startSyncFor(platform, account, true)
	}
	opt := m.syncOptions()
	opt.Platform, opt.Account, opt.Catalog = or(platform, "wechat"), account, true
	cmd := m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		rep, err := tuiSync(ctx, v, opt, progress)
		// Even a sync that failed part way may have made the source: the
		// choice of curated mode stands either way.
		if _, _, perr := applyCuratedPreset(ctx, v, pending); perr != nil && err == nil {
			err = perr
		}
		return rep, err
	})
	m.syncLine = m.loc.Tf("starting · %s · chat list only", account)
	return cmd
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
	case "L":
		return m.toggleLang()
	case "I":
		return m.toggleHints()
	case "d":
		return m.enterDemo()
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
	if click && mo.Button != tea.MouseLeft {
		return nil
	}
	if mo.Y < tui.NavHeight {
		if _, x0, x1 := m.onboardHeader(w); click && mo.X >= x0 && mo.X < x1 {
			return m.toggleLang()
		}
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
		left, head := m.onboardLeft(tui.Inner(w))
		// The platform rows lead the single pane, the setup pane follows
		// after a blank line.
		if i := (y - 1 + o.scroll - head) / 2; y-1+o.scroll >= head && i < len(o.platforms) && i != o.sel {
			o.sel, o.acct = i, 0
			return nil
		}
		m.onboardRight(tui.Inner(w))
		return m.onboardNextKey(y - 1 + o.scroll - len(left) - 1)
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
			return nil
		}
	}
	return m.onboardNextKey(y - 1 + o.scroll)
}

// onboardLeft is the platform list: a welcome, then two lines a platform.
// start is the line of the first platform row.
func (m *uiModel) onboardLeft(w int) (lines []string, start int) {
	th, o, l := m.theme, m.onboard, m.loc
	lines = []string{" " + tui.Fg(th.Brand).Bold(true).Render(l.T("Welcome to chatvault"))}
	lines = append(lines, wrapLines(l.T("Connect a messaging app on this Mac to start your vault."), w, " ", " ", th.MutedStyle())...)
	lines = append(lines, "")
	start = len(lines)
	for i, p := range o.platforms {
		lines = append(lines, tui.Row(th, p.DisplayName, versionLabel(l, p)+" ", w, i == o.sel, th.MutedStyle()))
		badge := p.Summary
		if badge == "" {
			switch platformStatus(p) {
			case "ok":
				badge = l.T("set up")
			case "warn":
				badge = l.T("ready to set up")
			default:
				badge = l.T("not found")
			}
		}
		lines = append(lines, "   "+th.Status(platformStatus(p)).Render(tui.Fit(oneLine(badge), max(1, w-4))))
	}
	lines = append(lines, "", " "+th.Title(scrSources).Render(l.T("Just looking?")))
	lines = append(lines, wrapLines(l.T("explore a sample vault with a short tour; nothing on this Mac is read or changed"), w,
		" "+th.OKStyle().Bold(true).Render("d")+" ", "   ", lineStyle(th))...)
	return lines, start
}

// onboardRight is the selected platform's setup: header, the next steps
// once set up, checks, walkthrough, accounts and what enter does. start is
// the line of its first account row.
func (m *uiModel) onboardRight(w int) (lines []string, start int) {
	th, o, l := m.theme, m.onboard, m.loc
	p := o.platform()
	if p == nil {
		return []string{" " + th.MutedStyle().Render(l.T("no messaging app found"))}, -1
	}
	acc := scrSources
	muted := th.MutedStyle()
	lines = platformHeader(l, th, acc, *p, w)
	o.nextRows = nil
	if r := o.ready; r != nil {
		o.nextRows = map[int]string{}
		next := func(key string, ls []string) {
			for _, ln := range ls {
				o.nextRows[len(lines)] = key
				lines = append(lines, ln)
			}
		}
		lines = append(lines, "", " "+th.OKStyle().Bold(true).Render(tui.Fit(l.Tf("✓ %s is set up", r.ID), max(1, w-1))))
		lines = append(lines, " "+th.Title(acc).Render(tui.Fit(l.T("Start in curated mode (recommended)"), max(1, w-1))))
		key := th.OKStyle().Bold(true)
		next("C", append(
			wrapLines(l.T("choose which chats to archive (syncs the chat list only, then opens 5 Scope)"), w,
				" "+key.Render("C")+"      ", "        ", lineStyle(th)),
			wrapLines(curatedTracks(l, r.Platform), w, "        ", "        ", muted)...))
		if m.detailed {
			next("C", wrapLines(l.T("only the chat list is read now, in seconds; messages sync once chats are picked. Back to everything any time: chatvault scope preset full"),
				w, "        ", "        ", muted))
		}
		next("s", wrapLines(l.T("sync everything now and open 1 Chats"), w, " s      ", "        ", lineStyle(th)))
		next("enter", wrapLines(l.T("open the workspace"), w, " enter  ", "        ", lineStyle(th)))
	}
	lines = append(lines, "")
	lines = append(lines, checkLines(l, th, acc, *p, w)...)
	lines = append(lines, "")
	lines = append(lines, stepLines(l, th, acc, *p, w)...)
	lines = append(lines, "", " "+th.Title(acc).Render(l.T("Accounts on this Mac")))
	start = len(lines)
	if len(p.Accounts) == 0 {
		lines = append(lines, wrapLines(l.Tf("None found. Open %s, log in once, then press r.", p.DisplayName), w, " ", " ", muted)...)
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
		lines = append(lines, wrapLines(l.Tf("%s is not on this Mac.", accountName(*a)), w, " ", " ", muted)...)
	case !p.CanSetup:
		lines = append(lines, wrapLines(setupRefusal(l, *p, *a), w, " ", " ", th.WarnStyle())...)
	case a.Configured:
		lines = append(lines, " "+th.OKStyle().Render("enter")+" "+l.T("open the workspace"))
	default:
		label := or(p.SetupLabel, l.Tf("Set up %s", p.DisplayName))
		lines = append(lines, wrapLines(l.Tf("%s %s (setup runs in this terminal, then comes back here)", label, a.ID), w,
			" "+th.OKStyle().Bold(true).Render("enter")+" ", "       ", lineStyle(th))...)
	}
	if m.detailed { // the footer names these keys too
		lines = append(lines, wrapLines(l.T("r recheck · d try the demo · esc skip to the workspace · q quit"), w, " ", " ", muted)...)
	}
	return lines, start
}

// curatedTracks says what curated mode does with a platform's chat kinds.
func curatedTracks(l loc, platform string) string {
	switch platform {
	case "wechat", "":
		return l.T("curated mode: one-to-one chats are in; groups, WeCom and official accounts wait for you to pick")
	case "qq":
		return l.T("curated mode: one-to-one chats are in; groups wait for you to pick")
	}
	return l.T("curated mode: one-to-one chats are in; groups and the rest wait for you to pick")
}

// onboardNextKey runs the next step a click on the setup pane's line i
// offers, if any.
func (m *uiModel) onboardNextKey(i int) tea.Cmd {
	switch m.onboard.nextRows[i] {
	case "C":
		return m.onboardNext(true)
	case "s":
		return m.onboardNext(false)
	case "enter":
		return m.leaveOnboarding(scrChats)
	}
	return nil
}

// lineStyle is plain text in the theme's color.
func lineStyle(th tui.Theme) lipgloss.Style { return tui.Fg(th.Text) }

// onboardHeader is the line in place of the navigation bar: the brand,
// "first-run setup" and, at the right, the language chip, with the cells
// [x0, x1) the chip takes (both 0 when it does not fit).
func (m *uiModel) onboardHeader(w int) (head string, x0, x1 int) {
	th, l := m.theme, m.loc
	brand := "chatvault"
	if v := m.app.Identity.Version; v != "" && w >= 60 {
		brand += " " + v
	}
	sub := l.T(" · first-run setup")
	head = " " + tui.Fg(th.Brand).Bold(true).Render(brand) + th.MutedStyle().Render(sub)
	chip := " " + m.langChip() + " "
	used := 1 + ansi.StringWidth(brand) + ansi.StringWidth(sub)
	if pad := tui.Inner(w) - used - ansi.StringWidth(chip); pad >= 1 {
		x0 = 1 + used + pad
		head += strings.Repeat(" ", pad) + th.MutedStyle().Underline(true).Render(chip)
		x1 = x0 + ansi.StringWidth(chip)
	}
	return head, x0, x1
}

// onboardView draws the onboarding screen: a header in place of the
// navigation bar, the two panes (one when narrow) and the footer.
func (m *uiModel) onboardView(w int) string {
	th, o, l := m.theme, m.onboard, m.loc
	acc := th.Accent(scrSources)
	head, _, _ := m.onboardHeader(w)
	nav := tui.Panel{Lines: []string{head}}.Render(th, w, tui.NavHeight)

	h := m.bodyHeight()
	rows := tui.InnerRows(h)
	sp := onboardSplit(w)
	title := l.T("Setup")
	if p := o.platform(); p != nil {
		title = l.Tf("%s setup", p.DisplayName)
	}
	if o.loading {
		title += l.T(" · checking…")
	}
	var body string
	if sp.wide {
		left, _ := m.onboardLeft(tui.Inner(sp.leftW))
		right, _ := m.onboardRight(tui.Inner(sp.right))
		o.scroll = min(o.scroll, max(0, len(right)-rows))
		body = joinPanes(
			tui.Panel{Title: l.T("Welcome · Platforms"), Lines: left, Focused: true, Accent: acc}.Render(th, sp.leftW, h),
			tui.Panel{Title: title, Lines: right[o.scroll:], Accent: acc}.Render(th, sp.right, h))
	} else {
		in := tui.Inner(w)
		lines, _ := m.onboardLeft(in)
		right, _ := m.onboardRight(in)
		lines = append(append(lines, ""), right...)
		o.scroll = min(o.scroll, max(0, len(lines)-rows))
		body = tui.Panel{Title: title, Lines: lines[o.scroll:], Focused: true, Accent: acc}.Render(th, w, h)
	}

	help := []tui.Hint{{Text: l.T("↑↓ platform"), Rank: 1}}
	if p := o.platform(); p != nil && len(p.Accounts) > 1 {
		help = append(help, tui.Hint{Text: l.T("tab account"), Rank: 2})
	}
	if o.configured() != nil {
		help = append(help, tui.Hint{Text: l.T("C choose chats"), Rank: 0}, tui.Hint{Text: l.T("s sync now"), Rank: 0}, tui.Hint{Text: l.T("enter workspace"), Rank: 1})
	} else {
		help = append(help, tui.Hint{Text: l.T("enter set up"), Rank: 0})
	}
	help = append(help, tui.Hint{Text: l.T("d demo"), Rank: 1}, tui.Hint{Text: m.langChip(), Rank: 0}, tui.Hint{Text: l.T("r recheck"), Rank: 3},
		tui.Hint{Text: l.T("esc skip"), Rank: 0}, tui.Hint{Text: l.T("? keys"), Rank: 4}, tui.Hint{Text: m.hintsChip(), Rank: 4},
		tui.Hint{Text: l.T("q quit"), Rank: 1})
	return nav + "\n" + body + "\n" + strings.Join(m.footer(tui.FitHelp(w, help...)), "\n")
}

func onboardGuide(l loc) tui.Section {
	return tui.Section{Title: l.T("Welcome (first-run setup)"), Keys: []tui.Key{
		{Keys: "↑↓ j k", What: l.T("pick a messaging app (or click it)")},
		{Keys: "tab [ ]", What: l.T("pick an account on this Mac (or click it)")},
		{Keys: "enter", What: l.T("set up the account: setup runs in this terminal, then the screen comes back")},
		{Keys: "C", What: l.T("once set up: sync the chat list only and choose chats in 5 Scope")},
		{Keys: "", What: l.T("recommended: curated mode, one-to-one chats in and groups and the rest picked by you")},
		{Keys: "s", What: l.T("once set up: sync now and open 1 Chats")},
		{Keys: "d", What: l.T("try the demo: a sample vault in a temporary folder, with a guided tour; q comes back here")},
		{Keys: "L", What: l.T("中文 / English: switch the screen's language (saved)")},
		{Keys: "I", What: l.T("toggle quiet view / detailed hints (saved)")},
		{Keys: "pgup pgdn", What: l.T("scroll the setup pane (the wheel scrolls too)")},
		{Keys: "r", What: l.T("check the apps and accounts again")},
		{Keys: "esc / 1-7", What: l.T("skip to the workspace (6 Sources sets up accounts any time)")},
		{Keys: "q / ctrl+c", What: l.T("quit")},
	}}
}
