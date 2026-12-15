package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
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
