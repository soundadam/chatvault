package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/demo"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
)

// trapHost fails the test if anything reaches this machine's apps, helper
// tools or sync pipeline.
func trapHost(t *testing.T) {
	t.Helper()
	oi, os_, op, oc, ot := inspectPlatforms, startPlatformSetup, probeHelperTools, cleanHelperTool, tuiSync
	inspectPlatforms = func(context.Context, *vault.Vault) []PlatformOverview {
		t.Error("demo called inspectPlatforms")
		return nil
	}
	startPlatformSetup = func(context.Context, Config, string, string) tea.Cmd {
		t.Error("demo called startPlatformSetup")
		return nil
	}
	probeHelperTools = func(context.Context) []StorageEntry {
		t.Error("demo called probeHelperTools")
		return nil
	}
	cleanHelperTool = func(context.Context, string) CleanResult {
		t.Error("demo called cleanHelperTool")
		return CleanResult{}
	}
	tuiSync = func(context.Context, *vault.Vault, pipeline.Options, func(pipeline.Event)) (*pipeline.Report, error) {
		t.Error("demo started a sync")
		return &pipeline.Report{}, nil
	}
	t.Cleanup(func() {
		inspectPlatforms, startPlatformSetup, probeHelperTools, cleanHelperTool, tuiSync = oi, os_, op, oc, ot
	})
}

// demoModel is the demo in lang on a w by h screen, loaded, without the
// tour.
func demoModel(t *testing.T, lang string, w, h int) *uiModel {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	if _, err := demo.Build(context.Background(), dir, lang); err != nil {
		t.Fatal(err)
	}
	v := openVault(t, dir)
	m := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	m.demo = &demoState{dir: v.Dir, dataLang: demo.Lang(v.Dir)}
	m.setLoc(newLoc(lang))
	m.active = scrChats // most demo tests look at Chats; TestDemoOpensOnCurate checks the first screen
	resize(m, w, h)
	settle(m, m.load())
	return m
}

var demoSizes = [][2]int{{140, 40}, {100, 30}, {80, 24}, {60, 16}, {44, 12}, {20, 8}}

func TestDemoNeverTouchesHost(t *testing.T) {
	trapHost(t)
	m := demoModel(t, "en", 120, 32)
	if m.onboard != nil {
		t.Fatal("the demo offered onboarding")
	}
	press(m, "s")
	if m.syncing || !strings.Contains(m.status, "demo: sync is off") {
		t.Fatalf("s in the demo: syncing %v, status %q", m.syncing, m.status)
	}
	press(m, "M")
	if m.syncing || !strings.Contains(m.status, "media rescan") {
		t.Fatalf("M in the demo: status %q", m.status)
	}
	press(m, "6")
	src := m.screens[scrSources].(*sourcesScreen)
	if len(src.platforms) != 2 || len(src.platforms[0].Accounts) != 1 || len(src.platforms[1].Accounts) != 1 {
		t.Fatalf("demo sources = %+v", src.platforms)
	}
	if got := plain(m); !strings.Contains(got, "demo · made-up data") || !strings.Contains(got, demo.WeChatAccount) {
		t.Fatalf("demo Sources:\n%s", got)
	}
	for _, k := range []string{"K", "C", "s", "r", "enter"} {
		press(m, k)
	}
	press(m, "7")
	st := storageOf(m)
	if st.d == nil || st.d.rep.SafeBytes == 0 {
		t.Fatalf("demo storage has nothing to reclaim: %+v", st.d)
	}
	press(m, "e")
	if !strings.Contains(m.status, "demo: export is off") {
		t.Fatalf("e in the demo: %q", m.status)
	}
	pressDrive(m, "X")
	if b, _, _ := tuiCacheSize(m.v.Dir); b != 0 {
		t.Fatalf("X left %d bytes of cache", b)
	}
	if !strings.Contains(m.status, "freed") {
		t.Fatalf("X in the demo: %q", m.status)
	}
	for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
		press(m, scr)
		if m.typing() {
			press(m, "esc")
		}
		press(m, "s")
		press(m, "L")
	}
}

func TestDemoFitsEverySizeInBothLanguages(t *testing.T) {
	trapHost(t)
	for _, lang := range []string{"en", "zh"} {
		m := demoModel(t, lang, 140, 40)
		badge := map[string]string{"en": "DEMO", "zh": "演示"}[lang]
		for _, size := range demoSizes {
			resize(m, size[0], size[1])
			for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
				press(m, scr)
				if m.typing() {
					press(m, "esc")
				}
				checkFits(t, m)
				if size[0] >= 60 && !strings.Contains(plain(m), badge) {
					t.Errorf("%s %dx%d screen %s: no %s badge:\n%s", lang, size[0], size[1], scr, badge, plain(m))
				}
				press(m, "?")
				checkFits(t, m)
				press(m, "esc")
			}
			press(m, "2")
			press(m, "enter")
			checkFits(t, m)
			press(m, "esc")
		}
	}
}

func TestDemoTourEveryStop(t *testing.T) {
	trapHost(t)
	for _, lang := range []string{"en", "zh"} {
		for _, size := range demoSizes {
			m := demoModel(t, lang, size[0], size[1])
			settle(m, m.startTour())
			for i, st := range tourStops {
				if m.tour == nil || m.tour.step != i || m.active != st.screen {
					t.Fatalf("%s %v: stop %d: tour %+v on screen %d, want %d", lang, size, i, m.tour, m.active, st.screen)
				}
				if m.typing() {
					t.Fatalf("%s %v: stop %d left a text input with the keys", lang, size, i)
				}
				checkFits(t, m)
				got := plain(m)
				if !strings.Contains(got, newLoc(lang).Tf("Tour %d/%d", i+1, len(tourStops))) {
					t.Fatalf("%s %v: stop %d has no tour bar:\n%s", lang, size, i, got)
				}
				switch st.screen {
				case scrChats:
					if c := m.selected(); c == nil || c.Chat != demo.ChatLinXia {
						t.Errorf("%s %v: the Chats stop shows %+v, want Lin Xia", lang, size, c)
					}
					if m.acct.only != 0 {
						t.Errorf("%s %v: the account the Curate stop picked is still shown", lang, size)
					}
				case scrCurate:
					if !strings.Contains(plain(m), map[string]string{"en": "Old office banter", "zh": "旧公司闲聊"}[lang]) && size[1] >= 24 {
						t.Errorf("%s %v: the Curate stop does not show the archived group:\n%s", lang, size, plain(m))
					}
				case scrSearch:
					if s := m.screens[scrSearch].(*searchScreen); len(s.hits) < 2 {
						t.Errorf("%s %v: the Search stop found %d hits", lang, size, len(s.hits))
					}
				}
				press(m, ".")
			}
			if m.tour != nil {
				t.Fatalf("%s %v: . on the last stop left the tour open", lang, size)
			}
		}
	}
}

func TestDemoTourCurateStopSwitchesToWeChatAndRestores(t *testing.T) {
	trapHost(t)
	m := demoModel(t, "en", 120, 32)
	// Open 1 Curate and switch it to QQ before starting the tour.
	show(m, "1")
	press(m, "A")
	qqID := m.curate().srcID
	if m.curate().src.Platform != "qq" || m.acct.only != 0 {
		t.Fatalf("after A on Curate: src=%+v, acct.only=%d", m.curate().src, m.acct.only)
	}
	// Stop 1 shows WeChat on Curate without mutating m.acct.only.
	settle(m, m.startTour())
	if m.curate().src.Platform != "wechat" || m.acct.only != 0 {
		t.Fatalf("tour stop 1: src=%+v, acct.only=%d", m.curate().src, m.acct.only)
	}
	if !strings.Contains(plain(m), "Old office banter") {
		t.Fatalf("tour stop 1 does not show WeChat's paused group:\n%s", plain(m))
	}
	// Moving to Stop 2 restores Curate's saved QQ account.
	press(m, ".")
	if m.curate().srcID != qqID || m.acct.only != 0 {
		t.Fatalf("after leaving stop 1: srcID=%d (want %d), acct.only=%d", m.curate().srcID, qqID, m.acct.only)
	}
}

func TestTourKeysAndBodyHeight(t *testing.T) {
	m := testModel(t)
	resize(m, 100, 30)
	h := m.bodyHeight()
	press(m, "T")
	if m.tour == nil || m.tour.step != 0 {
		t.Fatal("T did not start the tour")
	}
	if got := m.bodyHeight(); got != h-m.tourHeight() || m.tourHeight() < 2 {
		t.Fatalf("body %d with a %d-row tour bar, want %d", got, m.tourHeight(), h-m.tourHeight())
	}
	press(m, ".")
	press(m, ">")
	if m.tour.step != 2 || m.active != scrContacts {
		t.Fatalf("after two steps: step %d on screen %d", m.tour.step, m.active)
	}
	press(m, ",")
	press(m, "<")
	if m.tour.step != 0 || m.active != scrCurate {
		t.Fatalf("after two steps back: step %d on screen %d", m.tour.step, m.active)
	}
	press(m, ",") // no stop before the first
	if m.tour == nil || m.tour.step != 0 {
		t.Fatal(", on the first stop moved or ended the tour")
	}
	click(m, 90, kit.NavHeight) // the bar's right half goes on
	if m.tour.step != 1 {
		t.Fatalf("click on the bar: step %d", m.tour.step)
	}
	press(m, "T")
	m.setStatus("", false) // "tour ended" takes a footer row
	if m.tour != nil || m.tourHeight() != 0 || m.bodyHeight() != h {
		t.Fatalf("T did not end the tour: %+v, body %d", m.tour, m.bodyHeight())
	}
	// ? then T replays it.
	press(m, "?")
	press(m, "T")
	if m.tour == nil || m.guide {
		t.Fatal("T in the guide did not start the tour")
	}
	// A real vault does not open it by itself.
	if testModel(t).tour != nil {
		t.Fatal("tour open on a real vault")
	}
}

func TestDemoTourSearchAfterLangToggle(t *testing.T) {
	trapHost(t)
	for _, startLang := range []string{"en", "zh"} {
		m := demoModel(t, startLang, 116, 32)
		settle(m, m.startTour())
		press(m, "L") // flip UI language away from demo data language
		// Step from Curate (0) -> Chats (1) -> Contacts (2) -> Media (3) -> Search (4).
		press(m, ".")
		press(m, ".")
		press(m, ".")
		press(m, ".")
		if m.active != scrSearch {
			t.Fatalf("%s: expected Search screen, got %d", startLang, m.active)
		}
		s := m.screens[scrSearch].(*searchScreen)
		if len(s.hits) < 2 {
			t.Fatalf("%s -> toggled L: Search tour stop found %d hits (query=%q), want >= 2", startLang, len(s.hits), s.input.Value())
		}
	}
}

func TestDemoQuit(t *testing.T) {
	m := demoModel(t, "en", 80, 24)
	_, cmd := m.Update(key("q"))
	if m.next != nextNone || cmd == nil {
		t.Fatalf("q in a standalone demo: next %d", m.next)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q in a standalone demo did not quit")
	}
	m = demoModel(t, "en", 80, 24)
	m.demo.back = true
	if !strings.Contains(plain(m), "q leave demo") {
		t.Fatalf("no q leave demo hint:\n%s", plain(m))
	}
	m.Update(key("q"))
	if m.next != nextBack {
		t.Fatalf("q in a demo from onboarding: next %d", m.next)
	}
}

func TestOnboardingOpensDemoWithoutSettingUp(t *testing.T) {
	stubPlatforms(t, freshPlatforms())
	m := emptyModel(t, 100, 30)
	if m.onboard == nil {
		t.Fatal("no onboarding")
	}
	if !strings.Contains(plain(m), "d demo") {
		t.Fatalf("onboarding does not offer the demo:\n%s", plain(m))
	}
	_, cmd := m.Update(key("d"))
	if m.next != nextDemo || cmd == nil {
		t.Fatalf("d: next %d", m.next)
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("d did not end the workspace program")
	}
	if m.onboardDismissed {
		t.Fatal("d dismissed onboarding")
	}
	if _, has, _ := m.v.UIPref(context.Background(), "onboarding.dismissed"); has {
		t.Fatal("d saved a dismissal")
	}
	srcs, _ := m.v.Sources(context.Background())
	if len(srcs) != 0 {
		t.Fatalf("d added sources to the real vault: %+v", srcs)
	}
}

func TestLangToggleKeepsPlaceAndSaves(t *testing.T) {
	m := testModel(t)
	resize(m, 100, 30)
	selectChat(t, m, "bob")
	press(m, "enter")
	before := m.chat.Chat
	press(m, "L")
	if !m.loc.zh() || m.active != scrChats || m.mode != modeChat || m.chat == nil || m.chat.Chat != before {
		t.Fatalf("after L: zh %v, screen %d, mode %d, chat %+v", m.loc.zh(), m.active, m.mode, m.chat)
	}
	got := plain(m)
	if !strings.Contains(got, "会话") || !strings.Contains(got, "L English") {
		t.Fatalf("Chinese screen:\n%s", got)
	}
	if s, ok, err := m.v.UIPref(context.Background(), vault.UILang); err != nil || !ok || s != UILangZH {
		t.Fatalf("saved language %q %v %v", s, ok, err)
	}
	checkFits(t, m)
	press(m, "esc")
	press(m, "L")
	if m.loc.zh() || !strings.Contains(plain(m), "L 中文") {
		t.Fatalf("L back to English:\n%s", plain(m))
	}
	if s, _, _ := m.v.UIPref(context.Background(), vault.UILang); s != UILangEN {
		t.Fatalf("saved language %q", s)
	}
}

func TestDemoLangIsNotSavedInDemoVault(t *testing.T) {
	m := demoModel(t, "en", 80, 24)
	press(m, "L")
	if !m.loc.zh() {
		t.Fatal("L did not switch")
	}
	if _, has, _ := m.v.UIPref(context.Background(), vault.UILang); has {
		t.Fatal("the demo saved the language in its own vault")
	}
}

func TestUIScreensFitInChinese(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	m.setLoc(newLoc(UILangZH))
	settle(m, m.load())
	for _, size := range demoSizes {
		resize(m, size[0], size[1])
		for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
			press(m, scr)
			if m.typing() {
				press(m, "esc")
			}
			checkFits(t, m)
			press(m, "?")
			checkFits(t, m)
			press(m, "esc")
		}
		press(m, "T")
		for range tourStops {
			checkFits(t, m)
			press(m, ".")
		}
		press(m, "2")
		press(m, "enter")
		checkFits(t, m)
		press(m, "esc")
	}
}

func TestRemoveAndSweepDemos(t *testing.T) {
	tmp := t.TempDir()
	mk := func(name string, marker bool, age time.Duration) string {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o700); err != nil {
			t.Fatal(err)
		}
		if marker {
			if err := os.WriteFile(filepath.Join(dir, demo.Marker), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		old := time.Now().Add(-age)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	stale := mk(demoTempPrefix+"old", true, 48*time.Hour)
	fresh := mk(demoTempPrefix+"new", true, time.Minute)
	foreign := mk(demoTempPrefix+"foreign", false, 48*time.Hour)
	other := mk("something-else", true, 48*time.Hour)
	sweepStaleDemos(tmp, time.Now())
	for dir, want := range map[string]bool{stale: false, fresh: true, foreign: true, other: true} {
		if _, err := os.Stat(dir); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", filepath.Base(dir), err == nil, want)
		}
	}
	if err := removeDemo(foreign); err == nil {
		t.Fatal("removeDemo removed a folder without the marker")
	}
	if err := removeDemo(fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(fresh); err == nil {
		t.Fatal("removeDemo left the demo folder")
	}
}

func TestRunDemoCleansUp(t *testing.T) {
	trapHost(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}, In: strings.NewReader("Lq"), Out: &strings.Builder{}, Err: &strings.Builder{}}
	lang, back, err := runDemo(ctx, cfg, DemoOptions{lang: UILangEN, back: true, NoTour: true})
	if err != nil {
		t.Fatal(err)
	}
	if lang != UILangZH || !back {
		t.Fatalf("runDemo = %q, %v; want zh (L was pressed), back (q)", lang, back)
	}
	ents, _ := os.ReadDir(tmp)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), demoTempPrefix) {
			t.Fatalf("the demo left %s behind", e.Name())
		}
	}
}

// TestDemoOpensOnCurate: the demo's first screen is 1 Curate, filled in
// (the WeChat account's chats, the archived office group among them).
func TestDemoOpensOnCurate(t *testing.T) {
	for _, lang := range []string{"en", "zh"} {
		dir := filepath.Join(t.TempDir(), "demo")
		if _, err := demo.Build(context.Background(), dir, lang); err != nil {
			t.Fatal(err)
		}
		v := openVault(t, dir)
		m := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
		m.demo = &demoState{dir: v.Dir, dataLang: demo.Lang(v.Dir)}
		m.setLoc(newLoc(lang))
		resize(m, 120, 32)
		settle(m, m.Init())
		got := plain(m)
		l := newLoc(lang)
		if m.active != scrCurate || !m.curate().has() || len(m.curate().chats) == 0 {
			t.Fatalf("%s: first screen %d, desk has %v:\n%s", lang, m.active, m.curate().has(), got)
		}
		for _, want := range []string{"1 " + l.T("Curate"), "2 " + l.T("Chats"), map[string]string{"en": "Old office banter", "zh": "旧公司闲聊"}[lang]} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: first screen lacks %q:\n%s", lang, want, got)
			}
		}
	}
}
