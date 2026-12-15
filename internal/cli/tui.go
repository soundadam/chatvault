package cli

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/soundadam/appkit/go/tuiv2"
	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newUICommand() *cobra.Command {
	return &cobra.Command{
		Use:     "ui",
		Short:   "Browse, organise and sync in an interactive screen (the default on a terminal)",
		GroupID: groupBrowse,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runUI(cmd.Context())
		},
	}
}

// runUI runs the workspace on the vault. The language is --lang, else
// $CHATVAULT_LANG, else the one saved with L, else the system locale. The
// hints are $CHATVAULT_UI_HINTS, else the ones saved with I, else quiet. d
// on onboarding ends the workspace program and runs the demo in one of its
// own; q there comes back to a fresh workspace (see tui_demo.go).
func (app *App) runUI(ctx context.Context) error {
	v, err := app.open(true)
	if err != nil {
		return err
	}
	defer v.Close()
	saved, has, _ := v.UIPref(ctx, vault.UILang)
	lang, _ := resolveUILang(app.Lang, app.getenv, saved, has)
	savedHints, hasHints, _ := v.UIPref(ctx, vault.UIHints)
	detailed := resolveUIHints(app.getenv, savedHints, hasHints)
	for {
		m := newUIModel(ctx, app, v)
		m.setLoc(newLoc(lang))
		m.detailed = detailed
		if err := app.runProgram(ctx, m); err != nil || m.next != nextDemo || ctx.Err() != nil {
			return err
		}
		detailed = m.detailed
		got, back, err := app.runDemo(ctx, demoOptions{lang: m.loc.code(), back: true})
		if got != m.loc.code() {
			// L in the demo: the choice is the user's, so keep it.
			_ = v.SetUIPref(ctx, vault.UILang, got)
		}
		if err != nil || !back {
			return err
		}
		lang = got
	}
}

func newUIModel(ctx context.Context, app *App, v *vault.Vault) *uiModel {
	m := &uiModel{app: app, ctx: ctx, v: v, updater: tuiv2.New(app.Identity), theme: tui.NewTheme(true)}
	m.filter = newInput("/ ", "")
	m.view.kindFilter = newChatsFilter()
	m.input = newInput("", "")
	m.screens = []screen{chatsScreen{}, newContactsScreen(), &mediaScreen{}, newSearchScreen(), &scopeScreen{}, &sourcesScreen{}, &storageScreen{}}
	m.relabel()
	return m
}

// The workspace's screens, in tab order: browsing (1-4), then control (5-7).
const (
	scrChats = iota
	scrContacts
	scrMedia
	scrSearch
	scrScope
	scrSources
	scrStorage
)

type uiMode int

const (
	modeList uiMode = iota
	modeFilter
	modeChat // the reader has the keys
	modeEdit
)

type uiModel struct {
	app     *App
	ctx     context.Context
	v       *vault.Vault
	updater tuiv2.Updater
	theme   tui.Theme
	loc     loc // the screen's language; L switches it

	demo *demoState // browsing the made-up demo vault; see tui_demo.go
	next int        // what runUI does when the program ends (nextDemo, ...)
	tour *tour      // the guided tour, while it runs; see tui_tour.go

	tourOnStart bool // Init opens the tour (the demo, unless --no-tour)

	width, height int
	screens       []screen
	active        int  // the shown screen
	guide         bool // the keyboard guide is open
	detailed      bool // I: show prose, legends and key hints; false is the quiet view
	acct          accountSel

	// First-run onboarding: shown instead of the workspace on a new vault
	// while no account is set up; see tui_onboarding.go.
	onboard          *onboarding
	onboardDismissed bool // never offer onboarding again this session
	onboardProbed    bool // the first load looked at the local apps

	// Chats: the list
	mode     uiMode
	chats    []vault.Chat
	shown    []int // indexes into chats after filtering
	cursor   int
	view     chatView // the filter pills and what / searches
	filter   textinput.Model
	stats    vault.Stats
	setup    setup // with no chats, what to do first
	loadErr  error
	selectID string

	// Chats: the reader (or, on a wide screen, the preview)
	chat    *vault.Chat
	months  []vault.MonthCount
	month   int
	lines   []string // one per message or day heading
	rows    []string // lines wrapped to rowsW cells; scroll counts these
	rowsW   int
	lineRow []int // the row each line starts at
	scroll  int
	files   []export.File // what the export targets wrote for the chat
	marks   []attMark     // messages with attachments, in order
	attCur  int           // index into marks; -1: none selected
	hit     int           // 1 + the line of a search hit jumped to; 0: none

	// edit prompt
	input   textinput.Model
	editFor string // "alias" or "folder"

	syncing   bool
	syncLine  string
	syncErrs  int
	status    string
	statusErr bool
}

func (m *uiModel) Init() tea.Cmd {
	cmds := []tea.Cmd{m.load(), m.updater.Init(), tea.RequestBackgroundColor, m.indexSearch()}
	if m.demo != nil && m.app != nil {
		// A demo has no saved hints of its own: $CHATVAULT_UI_HINTS, else
		// quiet (runUI sets the real vault's before its program starts).
		m.detailed = resolveUIHints(m.app.getenv, "", false)
	}
	if m.tourOnStart {
		cmds = append(cmds, m.startTour())
	}
	return tea.Batch(cmds...)
}

func (m *uiModel) setStatus(s string, isErr bool) { m.status, m.statusErr = s, isErr }

// typing reports whether a text input has the keys.
func (m *uiModel) typing() bool { return m.screens[m.active].typing(m) }

// switchTo shows screen i, loading it afresh.
func (m *uiModel) switchTo(i int) tea.Cmd {
	if i < 0 || i >= len(m.screens) {
		return nil
	}
	m.active = i
	return m.screens[i].open(m)
}

func (m *uiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if !m.typing() {
		m.updater, cmd = m.updater.Update(msg)
	}
	var next tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		next = m.preview()
	case tea.BackgroundColorMsg:
		m.theme = tui.NewTheme(msg.IsDark())
	case tea.KeyPressMsg:
		next = m.handleKey(msg)
	case tea.MouseClickMsg:
		next = m.handleMouse(msg.Mouse(), 0, true)
	case tea.MouseWheelMsg:
		d := 0
		switch msg.Button {
		case tea.MouseWheelUp:
			d = -1
		case tea.MouseWheelDown:
			d = 1
		}
		next = m.handleMouse(msg.Mouse(), d, false)
	case syncEventMsg, syncDoneMsg:
		next = m.updateSync(msg)
	case setupFinishedMsg:
		next = m.setupFinished(msg)
	case onboardPlatformsMsg:
		next = m.onboardPlatforms(msg)
	default:
		for _, s := range m.screens {
			if c, ok := s.update(m, msg); ok {
				next = c
				break
			}
		}
	}
	return m, tea.Batch(cmd, next)
}

// handleKey takes the keys every screen shares, then gives the rest to the
// shown screen.
func (m *uiModel) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.guide {
		switch k {
		case "esc", "enter", "?", "f1", "q":
			m.guide = false
		case "L":
			return m.toggleLang()
		case "I":
			return m.toggleHints()
		case "T":
			m.guide = false
			return m.startTour()
		}
		return nil
	}
	if m.onboard != nil {
		return m.onboardKey(msg)
	}
	if len(k) == 5 && strings.HasPrefix(k, "alt+") && k[4] >= '1' && k[4] <= '9' {
		return m.switchTo(int(k[4] - '1'))
	}
	if !m.typing() {
		if len(k) == 1 && k[0] >= '1' && int(k[0]-'1') < len(m.screens) {
			return m.switchTo(int(k[0] - '1'))
		}
		if cmd, ok := m.tourKey(k); ok {
			return cmd
		}
		switch k {
		case "L":
			return m.toggleLang()
		case "I":
			return m.toggleHints()
		case "T":
			if m.tour != nil {
				return m.endTour()
			}
			return m.startTour()
		case "ctrl+k":
			return m.openSearch()
		case "?", "f1":
			m.guide = true
			return nil
		case "s":
			if m.syncing {
				return nil
			}
			if m.active == scrSources {
				if cmd := m.screens[scrSources].(*sourcesScreen).sync(m); cmd != nil {
					return cmd
				}
			}
			return m.startSync()
		case "M":
			if !m.syncing {
				return m.startRescan()
			}
			return nil
		case "A":
			if m.acct.multi() {
				return m.cycleAccount()
			}
		}
	}
	return m.screens[m.active].key(m, msg)
}

// mouseEvent is a click or a wheel turn in the body, at x, y within it.
type mouseEvent struct {
	x, y  int
	wheel int // -1 up, 1 down, 0 for a click
	click bool
}

func (m *uiModel) handleMouse(mo tea.Mouse, wheel int, click bool) tea.Cmd {
	if click && mo.Button != tea.MouseLeft {
		return nil
	}
	if m.guide {
		if click {
			m.guide = false
		}
		return nil
	}
	if m.onboard != nil {
		return m.onboardMouse(mo, wheel, click)
	}
	if mo.Y < tui.NavHeight {
		if !click {
			return nil
		}
		_, hits := m.nav()
		for _, h := range hits {
			if mo.X >= h.X0 && mo.X < h.X1 {
				switch h.Tab {
				case tui.HitLang:
					return m.toggleLang()
				case tui.HitBadge:
					m.guide = true
					return nil
				}
				return m.switchTo(h.Tab)
			}
		}
		return nil
	}
	if th := m.tourHeight(); th > 0 && mo.Y < tui.NavHeight+th {
		return m.tourMouse(mo, click)
	}
	y := mo.Y - tui.NavHeight - m.tourHeight()
	if y >= m.bodyHeight() {
		return nil
	}
	return m.screens[m.active].mouse(m, mouseEvent{x: mo.X, y: y, wheel: wheel, click: click})
}

// size is the screen's size, with a floor so nothing goes negative before
// the terminal says how big it is.
func (m *uiModel) size() (w, h int) {
	w, h = m.width, m.height
	if h <= 0 {
		h = 24
	}
	return max(20, w), max(8, h)
}

// bodyHeight is the rows between the navigation bar (and the tour bar,
// when the tour runs) and the footer.
func (m *uiModel) bodyHeight() int {
	_, h := m.size()
	return max(3, h-tui.NavHeight-m.tourHeight()-len(m.footer("")))
}

func (m *uiModel) nav() (string, []tui.Hit) {
	w, _ := m.size()
	tabs := make([]tui.Tab, len(m.screens))
	for i, s := range m.screens {
		tabs[i] = tui.Tab{Key: fmt.Sprint(i + 1), Name: s.name(m.loc)}
	}
	bar := tui.NavBar{Brand: "chatvault", Version: m.app.Identity.Version, Lang: m.langChip()}
	if m.demo != nil {
		bar.Badge = m.loc.T("DEMO")
	}
	return tui.NavWith(m.theme, bar, tabs, m.active, w)
}

// langChip is the language chip and hint: the other language, named in its
// own script so a user who cannot read this one still finds it.
func (m *uiModel) langChip() string { return "L " + m.loc.other().native() }

// quitHint is the key help for q: in a demo opened from onboarding, q
// leaves the demo instead of quitting.
func (m *uiModel) quitHint() string {
	if m.demo != nil && m.demo.back {
		return m.loc.T("q leave demo")
	}
	return m.loc.T("q quit")
}

func (m *uiModel) View() tea.View {
	w, h := m.size()
	var out string
	if m.onboard != nil {
		out = m.onboardView(w)
	} else {
		s := m.screens[m.active]
		nav, _ := m.nav()
		var help []tui.Hint
		switch {
		case m.typing():
			help = s.help(m)
		case !m.detailed:
			// Quiet: the screen's first keys, then how to learn the rest
			// (the panel titles still name the account A shows).
			help = append(quietHelp(s.help(m)), tui.Hint{Text: m.loc.T("? keys"), Rank: 0},
				tui.Hint{Text: m.hintsChip(), Rank: 0}, tui.Hint{Text: m.langChip(), Rank: 1})
		default:
			help = append(s.help(m), tui.Hint{Text: m.loc.T("? keys"), Rank: 1}, tui.Hint{Text: m.hintsChip(), Rank: 1},
				tui.Hint{Text: m.langChip(), Rank: 1}, tui.Hint{Text: m.loc.Tf("1-%d screens", len(m.screens)), Rank: 6})
			// A picks what the lists show and what s syncs, so every screen names it.
			help = append(help, m.acct.hint(m.loc)...)
		}
		out = nav + "\n"
		if t := m.tourView(w); t != "" {
			out += t + "\n"
		}
		out += s.view(m, w, m.bodyHeight()) + "\n" + strings.Join(m.footer(tui.FitHelp(w, help...)), "\n")
	}
	if m.guide {
		out = tui.Modal(m.theme, m.loc.T("Keyboard guide"), m.guideSections(), m.loc.T("esc, enter or ? closes · I hints · L 中文/English"), out, w, h)
	}
	v := tea.NewView(out)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// guideSections are the global keys and then the shown screen's.
func (m *uiModel) guideSections() []tui.Section {
	l := m.loc
	if m.onboard != nil {
		return []tui.Section{onboardGuide(l)}
	}
	global := tui.Section{Title: l.T("Everywhere"), Keys: []tui.Key{
		{Keys: "1 2 3 4", What: l.T("browse: Chats, Contacts, Media, Search")},
		{Keys: "5 6 7", What: l.T("control: Scope (what sync stores), Sources (apps, accounts, setup), Storage (disk use, cleanup, exports)")},
		{Keys: "alt+1-7", What: l.T("switch screens while typing")},
		{Keys: "ctrl+k", What: l.T("search messages")},
		{Keys: "click", What: l.T("a tab, a row or a pane; the wheel scrolls")},
		{Keys: "s", What: l.T("sync now (every configured source, or the one A shows)")},
		{Keys: "M", What: l.T("rescan missing and pending media")},
	}}
	global.Keys = append(global.Keys, m.acct.guideKey(l)...)
	global.Keys = append(global.Keys, []tui.Key{
		{Keys: "L", What: l.T("中文 / English: switch the screen's language (saved)")},
		{Keys: "I", What: l.T("toggle quiet view / detailed hints (saved)")},
		{Keys: "T", What: l.T("take the guided tour of the seven screens (T again ends it)")},
		{Keys: "? / F1", What: l.T("this guide")},
	}...)
	if m.demo != nil && m.demo.back {
		global.Keys = append(global.Keys, tui.Key{Keys: "q", What: l.T("leave the demo (ctrl+c quits)")})
	} else {
		global.Keys = append(global.Keys, tui.Key{Keys: "q / ctrl+c", What: l.T("quit")})
	}
	return []tui.Section{global, m.screens[m.active].guide(l)}
}

// footer is the sync, status and update lines plus key help, each cut to
// the screen width.
func (m *uiModel) footer(help string) []string {
	w, _ := m.size()
	th := m.theme
	var out []string
	if m.syncing {
		line := m.syncLine
		if m.syncErrs > 0 {
			line += m.loc.Tf(" · %d unreadable", m.syncErrs)
		}
		head := m.loc.T("syncing ")
		out = append(out, th.OKStyle().Bold(true).Render(head)+ansi.Truncate(line, w-ansi.StringWidth(head), "…"))
	}
	if m.status != "" {
		st := th.OKStyle()
		if m.statusErr {
			st = th.ErrStyle()
		}
		out = append(out, st.Render(ansi.Truncate(m.status, w, "…")))
	}
	if u := m.updater.View(); u != "" {
		out = append(out, th.WarnStyle().Render(ansi.Truncate(ansi.Strip(u), w, "…")))
	}
	return append(out, th.MutedStyle().Render(ansi.Truncate(help, w, "…")))
}
