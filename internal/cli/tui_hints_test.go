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

// show opens screen scr and leaves its input, as 5 Search focuses its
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
	if got := footerLine(m); strings.Contains(got, "I details") || strings.Contains(got, "I quiet") {
		t.Fatalf("quiet footer names I:\n%s", got)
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
	if got := footerLine(m); strings.Contains(got, "I 说明") || strings.Contains(got, "I 简洁") || !strings.Contains(got, "? 按键") {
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
	if !strings.Contains(footer(quiet), "? keys") {
		t.Errorf("quiet footer lacks %q: %q", "? keys", footer(quiet))
	}
	for _, no := range []string{"I details", "I quiet", "L 中文"} {
		if strings.Contains(footer(quiet), no) {
			t.Errorf("quiet footer shows %q: %q", no, footer(quiet))
		}
	}
	if !strings.Contains(footer(detailed), "I quiet") || strings.Contains(footer(detailed), "L 中文") {
		t.Errorf("detailed footer: %q", footer(detailed))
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
	if strings.Contains(got, keys) || footerLine(o) != "enter set up · d demo · esc skip · ? keys · q quit" {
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

	// Contacts, Curate and Sources keep their cursors.
	press(m, "3")
	c := m.screens[scrContacts].(*contactsScreen)
	press(m, "j")
	cc := c.cursor
	press(m, "I")
	if m.active != scrContacts || c.cursor != cc {
		t.Fatalf("I on contacts: active %d, cursor %d→%d", m.active, cc, c.cursor)
	}
	press(m, "1")
	s := m.curate()
	press(m, "j")
	sc, off := s.cursor, s.off(m)
	press(m, "I")
	if m.active != scrCurate || s.cursor != sc || s.off(m) != off {
		t.Fatalf("I on curate: active %d, cursor %d→%d, off %d→%d", m.active, sc, s.cursor, off, s.off(m))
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

// TestUIHintsEveryScreen renders the seven screens in both modes and both
// languages: quiet never shows more than detailed, and both fit.
func TestUIHintsEveryScreen(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	seedMedia(t, m.v)
	m.Update(m.load()())
	resize(m, 140, 40)
	chipL := map[string]string{"en": "L 中文", "zh": "L English"}
	for _, lang := range []string{"en", "zh"} {
		if m.loc.code() != lang {
			press(m, "L")
		}
		for i, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
			show(m, scr)
			m.detailed = false
			quiet := plain(m)
			quietFoot := footerLine(m)
			checkFits(t, m)
			m.detailed = true
			detailed := plain(m)
			detailedFoot := footerLine(m)
			checkFits(t, m)
			// Movement keys and the language chip stay out of every footer
			// (the ? guide and the NavBar have them).
			for _, foot := range []string{quietFoot, detailedFoot} {
				for _, no := range []string{"↑↓", "← →", "←→", chipL[lang]} {
					if strings.Contains(foot, no) {
						t.Errorf("%s screen %d footer shows %q: %s", lang, i+1, no, foot)
					}
				}
			}
			if n, d := len(strings.Fields(quiet)), len(strings.Fields(detailed)); n > d {
				t.Errorf("%s screen %d: quiet has %d words, detailed %d", lang, i+1, n, d)
			}
			// I shows in the footer only to turn details off; L only at the
			// top right.
			chip := map[string][2]string{"en": {"I quiet", "L 中文"}, "zh": {"I 简洁", "L English"}}[lang]
			if strings.Contains(quiet, chip[0]) || !strings.Contains(detailed, chip[0]) {
				t.Errorf("%s screen %d: I quiet shows in the wrong mode", lang, i+1)
			}
			for _, page := range []string{quiet, detailed} {
				if n := strings.Count(page, chip[1]); n != 1 {
					t.Errorf("%s screen %d shows the L chip %d times", lang, i+1, n)
				}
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
		{"1", []string{"space toggle", "s sync", "/ search", "m category", "P preset"}, []string{"◆ curated by hand", "a alias · f folder", "i include", "space pick"}},
		{"3", []string{"alias"}, []string{"none: press a"}},
		{"5", []string{"Type to search messages and filenames."}, nil},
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

// footerLine is the bottom line of m's screen.
func footerLine(m *uiModel) string {
	lines := strings.Split(strings.TrimRight(plain(m), "\n"), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// TestUIFooterDeclutter pins the quiet footers of screens 2-7 and the
// reader: a few action keys, ? for the rest, and none of the keys the
// screen shows on its own (↑↓, the screen numbers, L, I).
func TestUIFooterDeclutter(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	seedMedia(t, m.v)
	m.Update(m.load()())
	resize(m, 160, 40)
	for _, c := range []struct{ scr, want string }{
		{"2", "enter open · / filter · E export · s sync · ? keys · q quit"},
		{"3", "a alias · / search · space pick · ? keys · q quit"},
		{"4", "enter open · f status · t kind · ? keys · q quit"},
		{"5", "enter open · / edit · c kind · ? keys · q quit"},
		{"6", "s sync this · C chat list · ? keys · q quit"},
		{"7", "X clean safe · s sync · ? keys · q quit"},
	} {
		show(m, c.scr)
		if got := footerLine(m); got != c.want {
			t.Errorf("screen %s footer %q, want %q", c.scr, got, c.want)
		}
	}
	show(m, "2")
	press(m, "enter")
	if got, want := footerLine(m), "esc back · [ ] month · y copy · E export · ? keys"; got != want {
		t.Errorf("reader footer %q, want %q", got, want)
	}
	press(m, "esc")

	for _, lang := range []string{"en", "zh"} {
		if m.loc.code() != lang {
			press(m, "L")
		}
		for _, scr := range []string{"2", "3", "4", "5", "6", "7"} {
			show(m, scr)
			for _, detailed := range []bool{false, true} {
				m.detailed = detailed
				got := footerLine(m)
				for _, no := range []string{"↑↓", "1-7", "L 中文", "L English", "I details", "I 说明"} {
					if strings.Contains(got, no) {
						t.Errorf("%s screen %s (detailed %v) footer shows %q: %q", lang, scr, detailed, no, got)
					}
				}
			}
			m.detailed = false
		}
	}

	// Too narrow for the chip at the top right: the footer names L instead,
	// still once.
	press(m, "L") // back to English, whose tabs need more room
	resize(m, 100, 30)
	show(m, "2")
	if got := plain(m); strings.Count(got, "L 中文") != 1 || !strings.Contains(footerLine(m), "L 中文") {
		t.Errorf("narrow screen shows L %d times, footer %q", strings.Count(got, "L 中文"), footerLine(m))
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
	show(m, "4")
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
	show(m, "5")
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
		press(m, "5")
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
