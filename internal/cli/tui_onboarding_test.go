package cli

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

func TestUIOnboardingTriggersOnANewVault(t *testing.T) {
	stubPlatforms(t, freshPlatforms())
	m := emptyModel(t, 140, 50)
	if m.onboard == nil {
		t.Fatalf("a new vault with an app and nothing set up did not open on onboarding:\n%s", plain(m))
	}
	got := folded(plain(m))
	for _, want := range []string{
		"first-run setup", "Welcome · Platforms", "Welcome to chatvault",
		"WeChat v4.1.15 (270135)", "2 accounts to set up", "QQ (NTQQ) v6.9.80",
		"WeChat setup", "/Applications/WeChat.app",
		"Environment & version checks", "✓ App version", "WeChat 4.1.15 is a version chatvault reads",
		"! Process", "× Compatibility", "· Helper",
		"How setup works", "1. Quit WeChat when asked.", "2. chatvault starts WeChat again", "3. Come back here",
		"Accounts on this Mac", "wxid_first_1111 (wxid_first)", "wxid_second_2222", "not set up",
		"enter Connect WeChat wxid_first_1111",
		"enter set up", "esc skip",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("onboarding lacks %q", want)
		}
	}
	if strings.Contains(got, "The vault is empty") || strings.Contains(got, "1 Chats") {
		t.Errorf("onboarding shows the workspace")
	}
	if t.Failed() {
		t.Fatalf("onboarding:\n%s", plain(m))
	}
	checkFits(t, m)

	// A step wider than the pane wraps under its number.
	resize(m, 100, 60)
	for _, l := range strings.Split(plain(m), "\n") {
		if strings.Contains(l, "while you log in") && !strings.Contains(l, "│    ") {
			t.Fatalf("a wrapped step is not indented under its number: %q\n%s", l, plain(m))
		}
	}

	// The guide is onboarding's own.
	press(m, "?")
	if !m.guide || !strings.Contains(plain(m), "first-run setup") || !strings.Contains(plain(m), "skip to the workspace") {
		t.Fatalf("onboarding guide:\n%s", plain(m))
	}
	press(m, "esc")
	if m.guide || m.onboard == nil {
		t.Fatal("esc closed more than the guide")
	}
}

func TestUIOnboardingSkipped(t *testing.T) {
	// No app found: the usual empty Chats (inspectPlatforms finds nothing
	// unless a test says otherwise).
	if m := emptyModel(t, 100, 30); m.onboard != nil {
		t.Fatal("onboarding with no app found")
	}

	// Neither platform installed and no local accounts: skip onboarding.
	stubPlatforms(t, []PlatformOverview{
		{Platform: "wechat", DisplayName: "WeChat", Installed: false},
		{Platform: "qq", DisplayName: "QQ (NTQQ)", Installed: false},
	})
	if m := emptyModel(t, 100, 30); m.onboard != nil || m.active != scrChats {
		t.Fatal("onboarding when neither app is installed")
	}

	// An account set up already.
	stubPlatforms(t, configure(freshPlatforms(), "10001"))
	if m := emptyModel(t, 100, 30); m.onboard != nil || m.active != scrChats {
		t.Fatal("onboarding with an account set up")
	}

	// A vault with messages, and one with only a source: no onboarding,
	// and the apps are not even looked at.
	st := stubPlatforms(t, freshPlatforms())
	m := testModel(t)
	if m.onboard != nil || st.count() != 0 {
		t.Fatalf("onboarding on a vault with chats (%d checks)", st.count())
	}
	m2 := emptyModel(t, 100, 30)
	if _, err := m2.v.EnsureSource(context.Background(), "wechat", "acct", "me"); err != nil {
		t.Fatal(err)
	}
	m2.onboard, m2.onboardProbed = nil, false
	drive(m2, m2.load())
	if m2.onboard != nil {
		t.Fatal("onboarding on a vault with a source")
	}

	// Dismissed: later loads never bring it back.
	m3 := emptyModel(t, 100, 30)
	if m3.onboard == nil {
		t.Fatal("no onboarding")
	}
	press(m3, "esc")
	if m3.onboard != nil || !m3.onboardDismissed || m3.active != scrChats {
		t.Fatalf("esc: onboard %v dismissed %v screen %d", m3.onboard, m3.onboardDismissed, m3.active)
	}
	m3.onboardProbed = false
	drive(m3, m3.load())
	if m3.onboard != nil {
		t.Fatal("onboarding came back after it was dismissed")
	}
	if got := plain(m3); !strings.Contains(got, "1 Chats") || !strings.Contains(got, "7 Storage") {
		t.Fatalf("workspace after esc:\n%s", got)
	}
}

func TestUIOnboardingPlatformsAndAccounts(t *testing.T) {
	stubPlatforms(t, freshPlatforms())
	calls := stubSetup(t, nil, nil)
	m := emptyModel(t, 120, 40)
	o := m.onboard

	press(m, "tab")
	if o.acct != 1 || !strings.Contains(plain(m), "logged out") {
		t.Fatalf("tab: account %d\n%s", o.acct, plain(m))
	}
	press(m, "]")
	press(m, "[")
	press(m, "[")
	if o.acct != 0 {
		t.Fatalf("] [ [: account %d", o.acct)
	}

	press(m, "j")
	if o.sel != 1 || o.acct != 0 {
		t.Fatalf("j: platform %d account %d", o.sel, o.acct)
	}
	got := folded(plain(m))
	for _, want := range []string{"QQ (NTQQ) setup", "QQ (NTQQ) · v6.9.80", "10001", "QQ (NTQQ) setup cannot run in this screen",
		"chatvault keys import --platform qq --account 10001"} {
		if !strings.Contains(got, want) {
			t.Fatalf("QQ setup lacks %q:\n%s", want, plain(m))
		}
	}
	// enter cannot set QQ up here: it says what to run instead.
	press(m, "enter")
	if len(*calls) != 0 || !m.statusErr || !strings.Contains(m.status, "keys import --platform qq") {
		t.Fatalf("enter on QQ: calls %v status %q", *calls, m.status)
	}
	press(m, "j") // past the last: stays
	press(m, "k")
	if o.sel != 0 {
		t.Fatalf("k: platform %d", o.sel)
	}

	// Clicks pick a platform and an account.
	sp := onboardSplit(120)
	_, head := m.onboardLeft(tui.Inner(sp.leftW))
	click(m, 3, tui.NavHeight+1+head+2) // QQ's first line
	if o.sel != 1 {
		t.Fatalf("click on QQ: platform %d", o.sel)
	}
	click(m, 3, tui.NavHeight+1+head)
	if o.sel != 0 {
		t.Fatalf("click on WeChat: platform %d", o.sel)
	}
	_, start := m.onboardRight(tui.Inner(sp.right))
	click(m, sp.leftW+5, tui.NavHeight+1+start+1-o.scroll)
	if o.acct != 1 {
		t.Fatalf("click on the second account: %d", o.acct)
	}
	// Setup refused while a sync runs.
	m.syncing = true
	press(m, "enter")
	if len(*calls) != 0 || !strings.Contains(m.status, "wait for the sync") {
		t.Fatalf("enter during a sync: %v %q", *calls, m.status)
	}
	m.syncing = false
	pressDrive(m, "enter")
	if len(*calls) != 1 || (*calls)[0] != (setupCall{"wechat", "wxid_second_2222"}) {
		t.Fatalf("enter set up %v", *calls)
	}
}

func TestUIOnboardingSetupSuccessThenCatalog(t *testing.T) {
	st := stubPlatforms(t, freshPlatforms())
	calls := stubSetup(t, nil, func(c setupCall) { st.set(configure(freshPlatforms(), c.account)) })
	syncs := stubSyncs(t)
	m := emptyModel(t, 120, 40)

	pressDrive(m, "enter")
	if len(*calls) != 1 || (*calls)[0].account != "wxid_first_1111" {
		t.Fatalf("setup calls %v", *calls)
	}
	o := m.onboard
	if o == nil || o.ready == nil || o.ready.ID != "wxid_first_1111" || !m.onboardDismissed {
		t.Fatalf("after setup: onboard %+v dismissed %v", o, m.onboardDismissed)
	}
	if m.statusErr || !strings.Contains(m.status, "WeChat wxid_first_1111 is set up") {
		t.Fatalf("status %q", m.status)
	}
	got := folded(plain(m))
	for _, want := range []string{"✓ wxid_first_1111 is set up", "C choose which chats to archive", "s sync everything now",
		"enter open the workspace", "ready (3/3 DBs)", "C choose chats", "s sync now"} {
		if !strings.Contains(got, want) {
			t.Fatalf("after setup lacks %q:\n%s", want, plain(m))
		}
	}
	if st.count() < 2 {
		t.Fatalf("the platforms were not checked again: %d", st.count())
	}
	checkFits(t, m)

	// C: the chat list only, then 5 Scope.
	pressDrive(m, "C")
	if m.onboard != nil || m.active != scrScope {
		t.Fatalf("C: onboard %v screen %d", m.onboard, m.active)
	}
	if len(*syncs) != 1 || !(*syncs)[0].Catalog || (*syncs)[0].Platform != "wechat" || (*syncs)[0].Account != "wxid_first_1111" {
		t.Fatalf("C ran %+v", *syncs)
	}
	if got := plain(m); !strings.Contains(got, "5 Scope") && !strings.Contains(got, "Scope") {
		t.Fatalf("not on Scope:\n%s", got)
	}
}

func TestUIOnboardingSetupErrorAndSync(t *testing.T) {
	st := stubPlatforms(t, freshPlatforms())
	stubSetup(t, errors.New("key read\nfailed"), nil)
	syncs := stubSyncs(t)
	m := emptyModel(t, 120, 40)

	pressDrive(m, "enter")
	if m.onboard == nil || m.onboard.ready != nil || m.onboardDismissed {
		t.Fatalf("a failed setup left onboarding: %+v", m.onboard)
	}
	if !m.statusErr || m.status != "setup WeChat wxid_first_1111: key read failed" {
		t.Fatalf("status %q", m.status)
	}
	// C and s need an account set up.
	pressDrive(m, "C")
	pressDrive(m, "s")
	if len(*syncs) != 0 || m.onboard == nil || !m.statusErr {
		t.Fatalf("C/s before setup: %v %q", *syncs, m.status)
	}

	// Set up outside the screen: r finds it, and s syncs it.
	st.set(configure(freshPlatforms(), "wxid_second_2222"))
	pressDrive(m, "r")
	if m.onboard.ready == nil || m.onboard.ready.ID != "wxid_second_2222" || !m.onboardDismissed {
		t.Fatalf("r after setup elsewhere: %+v", m.onboard.ready)
	}
	pressDrive(m, "s")
	if m.onboard != nil || m.active != scrChats {
		t.Fatalf("s: onboard %v screen %d", m.onboard, m.active)
	}
	if len(*syncs) != 1 || (*syncs)[0].Catalog || (*syncs)[0].Account != "wxid_second_2222" {
		t.Fatalf("s ran %+v", *syncs)
	}
}

func TestUIOnboardingEnterWhenReadyAndDigits(t *testing.T) {
	stubPlatforms(t, freshPlatforms())
	stubSetup(t, nil, nil)
	m := emptyModel(t, 120, 40)
	pressDrive(m, "enter") // set up
	pressDrive(m, "enter") // then into the workspace
	if m.onboard != nil || m.active != scrChats {
		t.Fatalf("enter when ready: onboard %v screen %d", m.onboard, m.active)
	}

	m2 := emptyModel(t, 120, 40)
	pressDrive(m2, "6")
	if m2.onboard != nil || m2.active != scrSources || !m2.onboardDismissed {
		t.Fatalf("6 from onboarding: onboard %v screen %d", m2.onboard, m2.active)
	}
	if got := folded(plain(m2)); !strings.Contains(got, "wxid_first_1111") {
		t.Fatalf("Sources after onboarding:\n%s", plain(m2))
	}
	m3 := emptyModel(t, 120, 40)
	_, cmd := m3.Update(key("q"))
	if cmd == nil {
		t.Fatal("q did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q did not quit")
	}

	// QQ-only machine: initial selection lands on QQ, not uninstalled WeChat.
	qqOnly := freshPlatforms()
	qqOnly[0].Installed = false
	qqOnly[0].Accounts = nil
	stubPlatforms(t, qqOnly)
	m4 := emptyModel(t, 120, 40)
	if m4.onboard == nil || m4.onboard.sel != 1 || m4.onboard.platform().Platform != "qq" {
		t.Fatalf("qq-only initial selection: %+v", m4.onboard)
	}
}

func TestUIOnboardingFits(t *testing.T) {
	stubPlatforms(t, freshPlatforms())
	m := emptyModel(t, 140, 40)
	m.setStatus("a very long status line that must be cut to the width of the screen whatever happens to it", false)
	for _, size := range [][2]int{{140, 40}, {120, 30}, {96, 24}, {95, 24}, {80, 20}, {60, 16}, {44, 12}, {30, 10}, {20, 8}} {
		resize(m, size[0], size[1])
		for _, k := range []string{"g", "j", "tab", "pgdown", "pgdown", "pgup", "k"} {
			press(m, k)
			checkFits(t, m)
			if got := plain(m); !strings.Contains(got, "╭") {
				t.Fatalf("%dx%d: no panels:\n%s", size[0], size[1], got)
			}
		}
		wheel(m, 2, tui.NavHeight+2, true)
		click(m, 2, tui.NavHeight+3)
		checkFits(t, m)
		press(m, "?")
		checkFits(t, m)
		press(m, "esc")
	}
	if m.onboard == nil {
		t.Fatal("onboarding left while resizing")
	}
}

// readyOnboarding is onboarding right after wxid_first_1111 was set up,
// with its next steps shown.
func readyOnboarding(t *testing.T, w, h int) *uiModel {
	t.Helper()
	st := stubPlatforms(t, freshPlatforms())
	stubSetup(t, nil, func(c setupCall) { st.set(configure(freshPlatforms(), c.account)) })
	m := emptyModel(t, w, h)
	pressDrive(m, "enter")
	if m.onboard == nil || m.onboard.ready == nil {
		t.Fatalf("setup did not finish:\n%s", plain(m))
	}
	return m
}

// stubCatalogSyncs records syncs and, like the pipeline, makes the
// account's source row as the sync starts.
func stubCatalogSyncs(t *testing.T) *[]pipeline.Options {
	t.Helper()
	var mu sync.Mutex
	var got []pipeline.Options
	old := tuiSync
	tuiSync = func(ctx context.Context, v *vault.Vault, opt pipeline.Options, _ func(pipeline.Event)) (*pipeline.Report, error) {
		mu.Lock()
		got = append(got, opt)
		mu.Unlock()
		if _, err := v.EnsureSource(ctx, opt.Platform, opt.Account, ""); err != nil {
			return nil, err
		}
		return &pipeline.Report{}, nil
	}
	t.Cleanup(func() { tuiSync = old })
	return &got
}

func sourceScope(t *testing.T, v *vault.Vault, ref string) *vault.SyncScope {
	t.Helper()
	srcs, err := v.Sources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range srcs {
		if s.Ref() == ref {
			sc, err := v.SyncScope(context.Background(), s.ID)
			if err != nil {
				t.Fatal(err)
			}
			return sc
		}
	}
	t.Fatalf("no source %s in %+v", ref, srcs)
	return nil
}

func isCurated(sc *vault.SyncScope) bool {
	return sc.Mode == vault.ScopeSelected && sc.KindModes["direct"] == vault.ScopeAll
}

// screenAt is the column and row of the first line of the screen that
// holds s.
func screenAt(t *testing.T, m *uiModel, s string) (x, y int) {
	t.Helper()
	for i, l := range strings.Split(plain(m), "\n") {
		if j := strings.Index(l, s); j >= 0 {
			return len([]rune(l[:j])), i
		}
	}
	t.Fatalf("%q is not on screen:\n%s", s, plain(m))
	return 0, 0
}

func TestOnboardCuratedStartPath(t *testing.T) {
	m := readyOnboarding(t, 140, 50)
	got := folded(plain(m))
	for _, want := range []string{
		"✓ wxid_first_1111 is set up", "Start in curated mode (recommended)",
		"C choose which chats to archive",
		"curated mode: one-to-one chats are in; groups, WeCom and official accounts wait for",
		"s sync everything now", "enter open the workspace",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("next steps lack %q", want)
		}
	}
	if strings.Contains(got, "only the chat list is read now") {
		t.Errorf("quiet mode shows the detailed line")
	}
	if t.Failed() {
		t.Fatalf("next steps:\n%s", plain(m))
	}
	checkFits(t, m)
	// C leads the steps: it comes before s and enter.
	_, yc := screenAt(t, m, "choose which chats to archive")
	_, ys := screenAt(t, m, "sync everything now")
	if yc >= ys {
		t.Fatalf("C (row %d) is not above s (row %d)", yc, ys)
	}

	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, "only the chat list is read now, in seconds") ||
		!strings.Contains(got, "chatvault scope preset full") {
		t.Fatalf("detailed mode lacks the catalog note:\n%s", plain(m))
	}
	checkFits(t, m)

	// Narrow: one pane, the same steps.
	resize(m, 70, 50)
	if got := folded(plain(m)); !strings.Contains(got, "Start in curated mode") || !strings.Contains(got, "only the chat list is read now") {
		t.Fatalf("narrow next steps:\n%s", plain(m))
	}
	checkFits(t, m)

	press(m, "?")
	if !strings.Contains(folded(plain(m)), "recommended: curated mode") {
		t.Fatalf("guide lacks the recommendation:\n%s", plain(m))
	}
}

func TestOnboardCuratedPendingSource(t *testing.T) {
	m := readyOnboarding(t, 140, 50)
	syncs := stubCatalogSyncs(t)
	o := m.onboard
	if srcs, _ := m.v.Sources(context.Background()); len(srcs) != 0 {
		t.Fatalf("a fresh vault has sources %+v", srcs)
	}
	pressDrive(m, "C")
	if o.pendingCurated() != "wechat:wxid_first_1111" {
		t.Fatalf("pending curated ref %q", o.pendingCurated())
	}
	if m.onboard != nil || m.active != scrScope {
		t.Fatalf("C: onboard %v screen %d", m.onboard, m.active)
	}
	if len(*syncs) != 1 || !(*syncs)[0].Catalog || (*syncs)[0].Account != "wxid_first_1111" || (*syncs)[0].Platform != "wechat" {
		t.Fatalf("C ran %+v", *syncs)
	}
	if sc := sourceScope(t, m.v, "wechat:wxid_first_1111"); !isCurated(sc) {
		t.Fatalf("the source the catalog sync made is not curated: %+v", sc)
	}
	if (*onboarding)(nil).pendingCurated() != "" {
		t.Fatal("no onboarding has a pending ref")
	}
}

func TestOnboardCuratedExistingSource(t *testing.T) {
	m := readyOnboarding(t, 140, 50)
	syncs := stubSyncs(t)
	ctx := context.Background()
	src, err := m.v.EnsureSource(ctx, "wechat", "wxid_first_1111", "wxid_first")
	if err != nil {
		t.Fatal(err)
	}
	o := m.onboard
	_, cmd := m.Update(key("C"))
	if !strings.Contains(m.status, "curated mode for wxid_first_1111") || m.statusErr {
		t.Fatalf("status %q", m.status)
	}
	drive(m, cmd)
	if o.pendingCurated() != "" {
		t.Fatalf("a source the vault has is pending: %q", o.pendingCurated())
	}
	if sc := sourceScope(t, m.v, src.Ref()); !isCurated(sc) {
		t.Fatalf("not curated: %+v", sc)
	}
	if len(*syncs) != 1 || !(*syncs)[0].Catalog {
		t.Fatalf("C ran %+v", *syncs)
	}

	// Applying again changes nothing: the scope is set now.
	if applied, found, err := applyCuratedPreset(ctx, m.v, src.Ref()); err != nil || applied || !found {
		t.Fatalf("again: applied %v found %v err %v", applied, found, err)
	}
	if applied, found, err := applyCuratedPreset(ctx, m.v, "wechat:nobody"); err != nil || applied || found {
		t.Fatalf("unknown ref: applied %v found %v err %v", applied, found, err)
	}
}

func TestOnboardCuratedKeepsACustomScope(t *testing.T) {
	m := readyOnboarding(t, 140, 50)
	stubSyncs(t)
	ctx := context.Background()
	src, err := m.v.EnsureSource(ctx, "wechat", "wxid_first_1111", "wxid_first")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.v.SetScopeKindMode(ctx, src.ID, "group", vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	_, cmd := m.Update(key("C"))
	if !strings.Contains(m.status, "wxid_first_1111 keeps its own sync scope") {
		t.Fatalf("status %q", m.status)
	}
	drive(m, cmd)
	sc := sourceScope(t, m.v, src.Ref())
	if sc.Mode != vault.ScopeAll || sc.KindModes["group"] != vault.ScopeSelected || sc.KindModes["direct"] != "" {
		t.Fatalf("a custom scope was changed: %+v", sc)
	}
	if scopeUntouched(sc) || !scopeUntouched(nil) || !scopeUntouched(&vault.SyncScope{Mode: vault.ScopeAll}) {
		t.Fatal("scopeUntouched")
	}
}

func TestOnboardNextStepsByMouse(t *testing.T) {
	for _, tc := range []struct {
		name string
		w    int
	}{{"wide", 140}, {"narrow", 70}} {
		t.Run(tc.name+"/C", func(t *testing.T) {
			m := readyOnboarding(t, tc.w, 60)
			syncs := stubCatalogSyncs(t)
			x, y := screenAt(t, m, "choose which chats to archive")
			_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			drive(m, cmd)
			if m.onboard != nil || m.active != scrScope || len(*syncs) != 1 || !(*syncs)[0].Catalog {
				t.Fatalf("click C: onboard %v screen %d syncs %+v", m.onboard, m.active, *syncs)
			}
			if sc := sourceScope(t, m.v, "wechat:wxid_first_1111"); !isCurated(sc) {
				t.Fatalf("not curated: %+v", sc)
			}
		})
		t.Run(tc.name+"/tracks", func(t *testing.T) {
			m := readyOnboarding(t, tc.w, 60)
			syncs := stubSyncs(t)
			x, y := screenAt(t, m, "one-to-one chats are in")
			_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			drive(m, cmd)
			if m.active != scrScope || len(*syncs) != 1 || !(*syncs)[0].Catalog {
				t.Fatalf("click the C note: screen %d syncs %+v", m.active, *syncs)
			}
		})
		t.Run(tc.name+"/s", func(t *testing.T) {
			m := readyOnboarding(t, tc.w, 60)
			syncs := stubSyncs(t)
			x, y := screenAt(t, m, "sync everything now")
			_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			drive(m, cmd)
			if m.onboard != nil || m.active != scrChats || len(*syncs) != 1 || (*syncs)[0].Catalog {
				t.Fatalf("click s: onboard %v screen %d syncs %+v", m.onboard, m.active, *syncs)
			}
		})
		t.Run(tc.name+"/enter", func(t *testing.T) {
			m := readyOnboarding(t, tc.w, 60)
			syncs := stubSyncs(t)
			x, y := screenAt(t, m, "open the workspace")
			click(m, x, y)
			if m.onboard != nil || m.active != scrChats || len(*syncs) != 0 {
				t.Fatalf("click enter: onboard %v screen %d syncs %+v", m.onboard, m.active, *syncs)
			}
		})
	}
}

func TestOnboardCuratedChinese(t *testing.T) {
	m := readyOnboarding(t, 140, 50)
	m.loc = newLoc("zh_CN.UTF-8")
	m.relabel()
	m.detailed = true
	got := folded(plain(m))
	for _, want := range []string{"从策展模式开始（推荐）", "策展模式：私聊纳入；群聊、企微和公众号待你挑选", "现在只读取会话列表"} {
		if !strings.Contains(got, want) {
			t.Errorf("Chinese next steps lack %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("Chinese:\n%s", plain(m))
	}
	checkFits(t, m)
	resize(m, 70, 50)
	checkFits(t, m)

	stubCatalogSyncs(t)
	_, cmd := m.Update(key("C"))
	if !strings.Contains(m.status, "已启用策展模式") {
		t.Fatalf("status %q", m.status)
	}
	drive(m, cmd)
}

func TestOnboardCuratedTracksByPlatform(t *testing.T) {
	en, zh := loc{}, newLoc("zh_CN.UTF-8")
	for platform, want := range map[string]string{
		"":       "groups, WeCom and official accounts",
		"wechat": "groups, WeCom and official accounts",
		"qq":     "one-to-one chats are in; groups wait",
		"other":  "groups and the rest",
	} {
		if got := curatedTracks(en, platform); !strings.Contains(got, want) {
			t.Errorf("%q: %q", platform, got)
		}
		if got := curatedTracks(zh, platform); !strings.Contains(got, "私聊纳入") {
			t.Errorf("zh %q: %q", platform, got)
		}
	}
}
