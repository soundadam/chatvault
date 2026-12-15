package cli

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

func TestResolveUIHints(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "CHATVAULT_UI_HINTS" {
				return v
			}
			return ""
		}
	}
	for _, c := range []struct {
		env, saved string
		has, want  bool
	}{
		{"", "", false, false},               // nothing: quiet
		{"", "detailed", true, true},         // the saved choice
		{"", "quiet", true, false},           //
		{"", "detailed", false, false},       // not saved: ignored
		{"", "verbose", true, false},         // unknown saved: quiet
		{"", "", true, false},                // saved but empty
		{"", " Detailed\n", true, true},      // any case, spaces trimmed
		{"detailed", "quiet", true, true},    // the env beats the saved choice
		{"quiet", "detailed", true, false},   //
		{" QUIET ", "detailed", true, false}, //
		{"loud", "detailed", true, true},     // an unknown env falls through
		{"details", "quiet", true, false},    // "details" is not a value
		{"  ", "detailed", true, true},       // a blank env is unset
	} {
		if got := resolveUIHints(env(c.env), c.saved, c.has); got != c.want {
			t.Errorf("resolveUIHints(env %q, saved %q, has %v) = %v, want %v", c.env, c.saved, c.has, got, c.want)
		}
	}
	if hintsName(true) != "detailed" || hintsName(false) != "quiet" {
		t.Fatalf("hintsName: %q %q", hintsName(true), hintsName(false))
	}
}

// show opens screen scr and leaves its input, as 4 Search focuses its
// query (keys there type, and the footer is the input's own).
func show(m *uiModel, scr string) {
	press(m, scr)
	if m.typing() {
		press(m, "esc")
	}
}

func uiHintsPref(t *testing.T, m *uiModel) (string, bool) {
	t.Helper()
	v, has, err := m.v.UIPref(context.Background(), vault.UIHints)
	if err != nil {
		t.Fatal(err)
	}
	return v, has
}

func TestUIHintsToggleSavesAndToasts(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 30)
	if m.detailed {
		t.Fatal("a new model starts detailed")
	}
	if _, has := uiHintsPref(t, m); has {
		t.Fatal("ui.hints saved before I")
	}
	if got := plain(m); !strings.Contains(got, "I details") || strings.Contains(got, "I quiet") {
		t.Fatalf("quiet footer:\n%s", got)
	}

	press(m, "I")
	if !m.detailed || m.statusErr || m.status != "details shown · I hides" {
		t.Fatalf("I: detailed %v, status %q (err %v)", m.detailed, m.status, m.statusErr)
	}
	if v, _ := uiHintsPref(t, m); v != "detailed" {
		t.Fatalf("ui.hints after I = %q", v)
	}
	if got := plain(m); !strings.Contains(got, "I quiet") || strings.Contains(got, "I details") {
		t.Fatalf("detailed footer:\n%s", got)
	}
	checkFits(t, m)

	press(m, "I")
	if m.detailed || m.status != "quiet view · I shows details" {
		t.Fatalf("I again: detailed %v, status %q", m.detailed, m.status)
	}
	if v, _ := uiHintsPref(t, m); v != "quiet" {
		t.Fatalf("ui.hints after I I = %q", v)
	}

	// The next program on this vault starts with what was saved, as runUI
	// loads it.
	press(m, "I")
	saved, has := uiHintsPref(t, m)
	if !resolveUIHints(func(string) string { return "" }, saved, has) {
		t.Fatalf("saved %q did not load as detailed", saved)
	}
	if resolveUIHints(func(string) string { return "quiet" }, saved, has) {
		t.Fatal("$CHATVAULT_UI_HINTS=quiet did not override the saved choice")
	}

	// In Chinese.
	press(m, "L")
	press(m, "I")
	if m.detailed || m.status != "已切至简洁视图 · 按 I 显示说明" {
		t.Fatalf("zh I: detailed %v, status %q", m.detailed, m.status)
	}
	if got := plain(m); !strings.Contains(got, "I 说明") {
		t.Fatalf("zh quiet footer:\n%s", got)
	}
	press(m, "I")
	if !m.detailed || m.status != "已显示详细说明 · 按 I 切回简洁" {
		t.Fatalf("zh I again: detailed %v, status %q", m.detailed, m.status)
	}
	if got := plain(m); !strings.Contains(got, "I 简洁") {
		t.Fatalf("zh detailed footer:\n%s", got)
	}
	checkFits(t, m)
}

func TestUIHintsToggleSaveError(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 30)
	m.v.Close()
	press(m, "I")
	if !m.detailed || !m.statusErr || !strings.Contains(m.status, "details shown · I hides (not saved:") {
		t.Fatalf("I on a closed vault: detailed %v, status %q (err %v)", m.detailed, m.status, m.statusErr)
	}
}

func TestUIHintsQuietFooterKeepsRankZero(t *testing.T) {
	hs := []tui.Hint{{Text: "a", Rank: 0}, {Text: "b", Rank: 1}, {Text: "c", Rank: 0}, {Text: "d", Rank: 3}}
	got := quietHelp(hs)
	if len(got) != 2 || got[0].Text != "a" || got[1].Text != "c" {
		t.Fatalf("quietHelp = %+v", got)
	}
	m, _, _ := twoAccountModel(t, 140, 30)
	quiet := plain(m)
	m.detailed = true
	detailed := plain(m)
	footer := func(s string) string {
		lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
		return lines[len(lines)-1]
	}
	for _, want := range []string{"? keys", "I details"} {
		if !strings.Contains(footer(quiet), want) {
			t.Errorf("quiet footer lacks %q: %q", want, footer(quiet))
		}
	}
	for _, no := range []string{"A account"} {
		if strings.Contains(footer(quiet), no) {
			t.Errorf("quiet footer shows %q: %q", no, footer(quiet))
		}
		if !strings.Contains(footer(detailed), no) {
			t.Errorf("detailed footer lacks %q: %q", no, footer(detailed))
		}
	}
}

func TestUIHintsKeyInGuideAndOnboarding(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 40)
	press(m, "?")
	got := folded(plain(m))
	if !strings.Contains(got, "toggle quiet view / detailed hints (saved)") || !strings.Contains(got, "I hints") {
		t.Fatalf("guide lacks I:\n%s", plain(m))
	}
	press(m, "I")
	if !m.guide || !m.detailed {
		t.Fatalf("I in the guide: guide %v, detailed %v", m.guide, m.detailed)
	}
	press(m, "L")
	if got := folded(plain(m)); !strings.Contains(got, "切换简洁视图与详细说明（自动保存）") || !strings.Contains(got, "I 说明") {
		t.Fatalf("zh guide lacks I:\n%s", plain(m))
	}

	stubPlatforms(t, freshPlatforms())
	o := emptyModel(t, 140, 50)
	if o.onboard == nil {
		t.Fatal("no onboarding")
	}
	const keys = "r recheck · d try the demo · esc skip to the workspace · q quit"
	got = folded(plain(o))
	if strings.Contains(got, keys) || !strings.Contains(got, "I details") {
		t.Fatalf("quiet onboarding:\n%s", plain(o))
	}
	// Quiet onboarding keeps the checks and the walkthrough.
	for _, want := range []string{"WeChat 4.1.15 is a version chatvault reads", "× Compatibility", "1. Quit WeChat when asked.", "enter set up"} {
		if !strings.Contains(got, want) {
			t.Errorf("quiet onboarding lacks %q", want)
		}
	}
	checkFits(t, o)
	press(o, "I")
	if o.onboard == nil || !o.detailed || o.status != "details shown · I hides" {
		t.Fatalf("I on onboarding: onboard %v, detailed %v, status %q", o.onboard != nil, o.detailed, o.status)
	}
	if got := folded(plain(o)); !strings.Contains(got, keys) || !strings.Contains(got, "I quiet") {
		t.Fatalf("detailed onboarding:\n%s", plain(o))
	}
	checkFits(t, o)
	press(o, "?")
	if got := folded(plain(o)); !strings.Contains(got, "toggle quiet view / detailed hints (saved)") {
		t.Fatalf("onboarding guide lacks I:\n%s", plain(o))
	}
}

func TestUIHintsTogglePreservesPlace(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 30)

	// Chats: the cursor, and the open reader with its scroll.
	press(m, "j")
	press(m, "enter")
	cursor, mode, scroll, chat := m.cursor, m.mode, m.scroll, m.chat
	press(m, "I")
	if m.active != scrChats || m.cursor != cursor || m.mode != mode || m.scroll != scroll || m.chat != chat {
		t.Fatalf("I moved the reader: cursor %d→%d, mode %v→%v, scroll %d→%d", cursor, m.cursor, mode, m.mode, scroll, m.scroll)
	}
	press(m, "esc")

	// Contacts, Scope and Sources keep their cursors.
	press(m, "2")
	c := m.screens[scrContacts].(*contactsScreen)
	press(m, "j")
	cc := c.cursor
	press(m, "I")
	if m.active != scrContacts || c.cursor != cc {
		t.Fatalf("I on contacts: active %d, cursor %d→%d", m.active, cc, c.cursor)
	}
	press(m, "5")
	s := scopeScr(m)
	press(m, "j")
	sc, off := s.cursor, s.off(m)
	press(m, "I")
	if m.active != scrScope || s.cursor != sc || s.off(m) != off {
		t.Fatalf("I on scope: active %d, cursor %d→%d, off %d→%d", m.active, sc, s.cursor, off, s.off(m))
	}
	for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		show(m, scr)
		active := m.active
		press(m, "I")
		if m.active != active || m.guide {
			t.Fatalf("I on screen %s: active %d→%d, guide %v", scr, active, m.active, m.guide)
		}
	}
}

// TestUIHintsScopeMouse clicks a scope row in both modes: the quiet header
// is a line shorter, and the click lands on the row drawn there.
func TestUIHintsScopeMouse(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 24)
	press(m, "5")
	s := scopeScr(m)
	for _, detailed := range []bool{false, true} {
		m.detailed = detailed
		s.cursor = 0
		head := s.headerLines(m)
		if want := map[bool]int{false: 2, true: 3}[detailed]; head != want {
			t.Fatalf("detailed %v: header %d lines, want %d", detailed, head, want)
		}
		y := tui.NavHeight + 1 + head + 1 // the second row
		lines := strings.Split(plain(m), "\n")
		if !strings.Contains(lines[y], "bob") {
			t.Fatalf("detailed %v: line %d is %q, not bob's row:\n%s", detailed, y, lines[y], plain(m))
		}
		click(m, 5, y)
		if s.cursor != 1 || s.selected().Chat.Chat != "bob" {
			t.Fatalf("detailed %v: click on bob's row selected %d", detailed, s.cursor)
		}
		if s.rows(m) != tui.InnerRows(m.bodyHeight())-head {
			t.Fatalf("detailed %v: rows %d", detailed, s.rows(m))
		}
	}
	// A note (here: nothing included) keeps the third line in quiet too.
	m.detailed = false
	press(m, "m")
	if s.mode() != vault.ScopeSelected || s.headerLines(m) != 3 || !strings.Contains(plain(m), "nothing included: no messages sync") {
		t.Fatalf("quiet scope with nothing included: header %d\n%s", s.headerLines(m), plain(m))
	}
	s.cursor = 0
	click(m, 5, tui.NavHeight+1+3+1)
	if s.cursor != 1 {
		t.Fatalf("click under a note selected %d", s.cursor)
	}
}

// TestUIHintsEveryScreen renders the seven screens in both modes and both
// languages: quiet never shows more than detailed, and both fit.
func TestUIHintsEveryScreen(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	seedMedia(t, m.v)
	m.Update(m.load()())
	resize(m, 140, 40)
	for _, lang := range []string{"en", "zh"} {
		if m.loc.code() != lang {
			press(m, "L")
		}
		for i, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
			show(m, scr)
			m.detailed = false
			quiet := plain(m)
			checkFits(t, m)
			m.detailed = true
			detailed := plain(m)
			checkFits(t, m)
			if n, d := len(strings.Fields(quiet)), len(strings.Fields(detailed)); n > d {
				t.Errorf("%s screen %d: quiet has %d words, detailed %d", lang, i+1, n, d)
			}
			chip := map[string][2]string{"en": {"I details", "I quiet"}, "zh": {"I 说明", "I 简洁"}}[lang]
			if !strings.Contains(quiet, chip[0]) || !strings.Contains(detailed, chip[1]) {
				t.Errorf("%s screen %d lacks the I chip", lang, i+1)
			}
		}
	}
	m.detailed = false

	// What quiet hides on each screen, and what it keeps.
	press(m, "L") // back to English
	for _, c := range []struct {
		scr        string
		keep, hide []string
	}{
		{"2", []string{"alias"}, []string{"none: press a"}},
		{"4", []string{"Type to search messages and filenames."}, nil},
		{"5", []string{"mode all", "2 known · 2 in scope · 0 marked"}, []string{"m switches"}},
		{"6", []string{"× Compatibility", "an unusually long detail that has to wrap"}, []string{"K re-run setup"}},
		{"7", []string{"protected · never deleted", "Vault overview"}, []string{"Append-only plaintext SQLite vault", "s sync now · M rescan media"}},
	} {
		show(m, c.scr)
		got := folded(plain(m))
		for _, want := range c.keep {
			if !strings.Contains(got, want) {
				t.Errorf("quiet screen %s lacks %q", c.scr, want)
			}
		}
		for _, no := range c.hide {
			if strings.Contains(got, no) {
				t.Errorf("quiet screen %s shows %q", c.scr, no)
			}
		}
	}
	if t.Failed() {
		t.Fatalf("last screen:\n%s", plain(m))
	}
}

// TestUIHintsSizes draws every screen and the guide in both modes from a
// big screen down to a tiny one: no panic, and everything fits.
func TestUIHintsSizes(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	for _, sz := range [][2]int{{140, 40}, {100, 30}, {80, 24}, {60, 20}, {40, 12}, {20, 8}} {
		resize(m, sz[0], sz[1])
		for _, detailed := range []bool{false, true} {
			m.detailed = detailed
			for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
				show(m, scr)
				t.Run(fmt.Sprintf("%dx%d/%v/%s", sz[0], sz[1], detailed, scr), func(t *testing.T) { checkFits(t, m) })
			}
			m.guide = true
			checkFits(t, m)
			m.guide = false
		}
	}

	stubPlatforms(t, freshPlatforms())
	o := emptyModel(t, 140, 40)
	for _, sz := range [][2]int{{140, 40}, {80, 24}, {40, 12}, {20, 8}} {
		resize(o, sz[0], sz[1])
		for _, detailed := range []bool{false, true} {
			o.detailed = detailed
			checkFits(t, o)
		}
	}
}

// TestUIHintsDemo: I works in the demo in both languages and saves nothing
// to the demo's vault.
func TestUIHintsDemo(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		m := demoModel(t, lang, 120, 32)
		for _, sz := range demoSizes {
			resize(m, sz[0], sz[1])
			for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
				show(m, scr)
				checkFits(t, m)
				press(m, "I")
				checkFits(t, m)
				press(m, "I")
			}
		}
		resize(m, 120, 32)
		press(m, "I")
		if !m.detailed || m.statusErr {
			t.Fatalf("%s demo I: detailed %v, status %q", lang, m.detailed, m.status)
		}
		if _, has := uiHintsPref(t, m); has {
			t.Fatalf("%s demo saved ui.hints", lang)
		}
	}
}

// TestUIHintsQuietForms checks the short quiet forms the other tests leave
// out, and that quiet keeps what it must: the warning on an attachment not
// stored, a not-set-up account's summary and steps.
func TestUIHintsQuietForms(t *testing.T) {
	// Sources: a set-up account drops the platform summary; one still to
	// set up keeps it and its walkthrough.
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	resize(m, 140, 40)
	show(m, "6")
	if got := folded(plain(m)); strings.Contains(got, "4 accounts · 2 ready") || !strings.Contains(got, "state ready (3/3 DBs)") {
		t.Fatalf("quiet set-up account:\n%s", plain(m))
	}
	press(m, "j")
	press(m, "j") // not set up
	if got := folded(plain(m)); !strings.Contains(got, "4 accounts · 2 ready") || !strings.Contains(got, "How setup works") || !strings.Contains(got, "K set up") {
		t.Fatalf("quiet account to set up:\n%s", plain(m))
	}

	// Storage: no backups is a bare "none" when quiet.
	show(m, "7")
	if got := folded(plain(m)); strings.Contains(got, "none: chatvault backup add") || strings.Contains(got, "chatvault mcp config") {
		t.Fatalf("quiet storage backups:\n%s", plain(m))
	}
	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, "none: chatvault backup add") || !strings.Contains(got, "chatvault mcp config") {
		t.Fatalf("detailed storage backups:\n%s", plain(m))
	}
	m.detailed = false

	// Media: a stored attachment has no key line when quiet; one not
	// stored keeps its warning; no match is one short line.
	seedMedia(t, m.v)
	show(m, "3")
	s := m.screens[scrMedia].(*mediaScreen)
	if len(s.items) == 0 {
		t.Fatal("no media")
	}
	const keys = "enter open · O reveal in Finder"
	if got := plain(m); strings.Contains(got, keys) {
		t.Fatalf("quiet media detail shows the keys:\n%s", got)
	}
	m.detailed = true
	if got := plain(m); !strings.Contains(got, keys) {
		t.Fatalf("detailed media detail lacks the keys:\n%s", got)
	}
	m.detailed = false
	press(m, "f")
	press(m, "f") // missing
	if got := folded(plain(m)); len(s.items) != 1 || !strings.Contains(got, "download it in WeChat") {
		t.Fatalf("quiet media hides the missing warning:\n%s", plain(m))
	}
	press(m, "f")
	press(m, "f") // all again
	press(m, "/")
	typeIn(m, "zzzqqq")
	press(m, "enter")
	if len(s.items) != 0 {
		t.Fatalf("zzzqqq matched %d", len(s.items))
	}
	if got := folded(plain(m)); !strings.Contains(got, "No matching attachments.") || strings.Contains(got, "f and t change the filters") {
		t.Fatalf("quiet media without matches:\n%s", plain(m))
	}
	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, "f and t change the filters") {
		t.Fatalf("detailed media without matches:\n%s", plain(m))
	}
	m.detailed = false

	// Search: an empty preview is a bare frame when quiet; no match is
	// one short line.
	const preview = "The selected message's day shows here"
	show(m, "4")
	if got := folded(plain(m)); strings.Contains(got, preview) || !strings.Contains(got, "Type to search messages and filenames.") {
		t.Fatalf("quiet empty search:\n%s", plain(m))
	}
	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, preview) || !strings.Contains(got, "all words must match") {
		t.Fatalf("detailed empty search:\n%s", plain(m))
	}
	m.detailed = false
	fastSearch(t)
	press(m, "/")
	if !m.typing() {
		press(m, "4")
	}
	typeIn(m, "zzzqqq")
	press(m, "esc")
	if got := folded(plain(m)); !strings.Contains(got, "No messages match.") || strings.Contains(got, "c, t and H") {
		t.Fatalf("quiet search without matches:\n%s", plain(m))
	}
	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, "c, t and H change the filters") {
		t.Fatalf("detailed search without matches:\n%s", plain(m))
	}
	checkFits(t, m)
}
