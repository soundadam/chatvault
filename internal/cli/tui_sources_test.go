package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

func sourcesOf(m *uiModel) *sourcesScreen { return m.screens[scrSources].(*sourcesScreen) }

// selectSource moves the Sources cursor onto the row of account id (or of
// a platform with none, by its platform name).
func selectSource(t *testing.T, m *uiModel, id string) {
	t.Helper()
	s := sourcesOf(m)
	s.move(0)
	for i := range s.rows {
		s.move(i)
		p, a := s.selected()
		if a != nil && a.ID == id || a == nil && p.Platform == id {
			return
		}
	}
	t.Fatalf("no Sources row %q", id)
}

func TestUISourcesRendersPlatformsAndAccounts(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	resize(m, 140, 60)
	press(m, "6")
	s := sourcesOf(m)
	if m.active != scrSources || !s.loaded || len(s.rows) != 5 {
		t.Fatalf("6: screen %d loaded %v rows %d", m.active, s.loaded, len(s.rows))
	}
	got := folded(plain(m))
	for _, want := range []string{
		"6 Sources", "WeChat · v4.1.15 (270135)", "QQ (NTQQ) · v6.9.80",
		"wxid_ready_1111", "ready (3/3 DBs) · 3400 msgs",
		"wxid_part_2222 incomplete (2/3 DBs)", "wxid_new_3333 (wxid_new) not set up",
		"wxid_gone_4444 not on this Mac · 50 msgs", "no local accounts",
		// The first account's details.
		"WeChat · wxid_ready_1111", "/Applications/WeChat.app",
		"Environment & version checks", "✓ App version", "× Compatibility",
		"Account wxid_ready_1111", "self wxid_ready", "state ready (3/3 DBs)",
		"databases 3/3 essential databases readable", "vault 12 chats · 3400 messages · last sync 2026-12-01 10:30",
		"i setup guide",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("sources lack %q", want)
		}
	}
	// Quiet (the default): a set-up account leaves out the platform's
	// summary, the reconfigure note and the key block; the failing check
	// keeps its detail.
	for _, no := range []string{"4 accounts · 2 ready", "How setup works", "Run setup again after a WeChat update", "K re-run setup", "s sync this account", "C chat list only"} {
		if strings.Contains(got, no) {
			t.Errorf("quiet sources show %q", no)
		}
	}
	if t.Failed() {
		t.Fatalf("sources:\n%s", plain(m))
	}
	checkFits(t, m)
	m.detailed = true
	got = folded(plain(m))
	for _, want := range []string{"4 accounts · 2 ready", "Run setup again after a WeChat update", "i setup guide", "K re-run setup", "s sync this account", "C chat list only"} {
		if !strings.Contains(got, want) {
			t.Errorf("detailed sources lack %q", want)
		}
	}
	if strings.Contains(got, "How setup works") {
		t.Errorf("a set-up account shows the walkthrough unasked")
	}
	if t.Failed() {
		t.Fatalf("detailed sources:\n%s", plain(m))
	}
	checkFits(t, m)
	m.detailed = false

	// Incomplete: auxiliary databases skipped and the issue.
	press(m, "j")
	got = folded(plain(m))
	for _, want := range []string{"2/3 essential databases readable · 4 auxiliary skipped", "message_1.db does not open with the saved key", "never synced"} {
		if want == "never synced" {
			want = "not in the vault yet"
		}
		if !strings.Contains(got, want) {
			t.Fatalf("incomplete account lacks %q:\n%s", want, plain(m))
		}
	}
	// Not set up: the walkthrough, K set up.
	press(m, "j")
	got = folded(plain(m))
	for _, want := range []string{"How setup works", "1. Quit WeChat when asked.", "K set up"} {
		if !strings.Contains(got, want) {
			t.Fatalf("unconfigured account lacks %q:\n%s", want, plain(m))
		}
	}
	if strings.Contains(got, "s sync this account") {
		t.Fatalf("s offered for an account not set up:\n%s", plain(m))
	}
	// In the vault only: what it has and how to set it up elsewhere.
	press(m, "j")
	got = folded(plain(m))
	for _, want := range []string{"not on this Mac: the vault keeps what it has", "3 chats · 50 messages · never synced",
		"From the command line", "set it up on the Mac that has it"} {
		if !strings.Contains(got, want) {
			t.Fatalf("vault-only account lacks %q:\n%s", want, plain(m))
		}
	}
	// QQ installed with no account: its version, checks and walkthrough.
	press(m, "G")
	got = folded(plain(m))
	for _, want := range []string{"No account of QQ (NTQQ) on this Mac yet", "QQ 6.9.80", "1. Run the key import from Terminal."} {
		if !strings.Contains(got, want) {
			t.Fatalf("QQ row lacks %q:\n%s", want, plain(m))
		}
	}
	press(m, "g")
	if s.cursor != 0 {
		t.Fatalf("g: cursor %d", s.cursor)
	}
	// j/k move cleanly through the list without triggering setup.
	press(m, "j")
	press(m, "j")
	press(m, "k")
	if s.cursor != 1 {
		t.Fatalf("j j k: cursor %d, want 1", s.cursor)
	}
}

func TestUISourcesSetupAndReconfigure(t *testing.T) {
	st := stubPlatforms(t, fixturePlatforms())
	calls := stubSetup(t, nil, func(c setupCall) { st.set(configure(fixturePlatforms(), c.account)) })
	m := testModel(t)
	resize(m, 140, 50)
	press(m, "6")
	s := sourcesOf(m)

	// K re-runs setup on a configured account.
	before := st.count()
	pressDrive(m, "K")
	if len(*calls) != 1 || (*calls)[0] != (setupCall{"wechat", "wxid_ready_1111"}) {
		t.Fatalf("K set up %v", *calls)
	}
	if m.statusErr || !strings.Contains(m.status, "WeChat wxid_ready_1111 is set up") {
		t.Fatalf("status after setup %q", m.status)
	}
	if st.count() <= before {
		t.Fatal("Sources not checked again after setup")
	}

	// enter on an unconfigured account sets it up; the screen then shows
	// it ready, the cursor still on it.
	selectSource(t, m, "wxid_new_3333")
	pressDrive(m, "enter")
	if len(*calls) != 2 || (*calls)[1].account != "wxid_new_3333" {
		t.Fatalf("enter set up %v", *calls)
	}
	if _, a := s.selected(); a == nil || a.ID != "wxid_new_3333" || !a.Configured {
		t.Fatalf("after setup the row is %+v", a)
	}
	// enter on a set-up account does nothing.
	pressDrive(m, "enter")
	if len(*calls) != 2 {
		t.Fatalf("enter on a set-up account: %v", *calls)
	}

	// Refusals: during a sync, off this Mac, setup not possible in here.
	m.syncing = true
	pressDrive(m, "K")
	if len(*calls) != 2 || !strings.Contains(m.status, "wait for the sync") {
		t.Fatalf("K during a sync: %v %q", *calls, m.status)
	}
	m.syncing = false
	selectSource(t, m, "wxid_gone_4444")
	pressDrive(m, "K")
	if len(*calls) != 2 || !m.statusErr || !strings.Contains(m.status, "not on this Mac") {
		t.Fatalf("K off this Mac: %v %q", *calls, m.status)
	}
	selectSource(t, m, "qq")
	pressDrive(m, "K")
	if len(*calls) != 2 || !m.statusErr || !strings.Contains(m.status, "no account on this Mac") {
		t.Fatalf("K on a platform without accounts: %v %q", *calls, m.status)
	}
	ps := fixturePlatforms()
	ps[0].CanSetup = false
	st.set(ps)
	pressDrive(m, "r")
	selectSource(t, m, "wxid_new_3333")
	pressDrive(m, "K")
	if len(*calls) != 2 || !m.statusErr || !strings.Contains(m.status, "cannot run in this screen") || !strings.Contains(m.status, "keys extract --account wxid_new_3333") {
		t.Fatalf("K without in-screen setup: %v %q", *calls, m.status)
	}
	if got := folded(plain(m)); !strings.Contains(got, "From the command line") {
		t.Fatalf("no command-line fallback:\n%s", plain(m))
	}
}

func TestUISourcesSetupError(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	stubSetup(t, errors.New("denied"), nil)
	m := testModel(t)
	resize(m, 120, 40)
	press(m, "6")
	pressDrive(m, "K")
	if !m.statusErr || m.status != "setup WeChat wxid_ready_1111: denied" {
		t.Fatalf("status %q", m.status)
	}
}

func TestUISourcesGuideToggle(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	resize(m, 140, 50)
	press(m, "6")
	press(m, "i")
	if got := folded(plain(m)); !strings.Contains(got, "How setup works") || strings.Contains(got, "i setup guide") {
		t.Fatalf("i did not show the walkthrough:\n%s", plain(m))
	}
	press(m, "i")
	if got := folded(plain(m)); strings.Contains(got, "How setup works") || !strings.Contains(got, "i setup guide") {
		t.Fatalf("i again did not hide it:\n%s", plain(m))
	}
}

func TestUISourcesSyncAndCatalog(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	syncs := stubSyncs(t)
	m := testModel(t)
	resize(m, 140, 50)
	press(m, "6")

	pressDrive(m, "C")
	if len(*syncs) != 1 || !(*syncs)[0].Catalog || (*syncs)[0].Platform != "wechat" || (*syncs)[0].Account != "wxid_ready_1111" {
		t.Fatalf("C ran %+v", *syncs)
	}
	pressDrive(m, "s")
	if len(*syncs) != 2 || (*syncs)[1].Catalog || (*syncs)[1].Account != "wxid_ready_1111" {
		t.Fatalf("s ran %+v", (*syncs)[1:])
	}
	// Not set up: C says so; s syncs what it syncs elsewhere.
	selectSource(t, m, "wxid_new_3333")
	pressDrive(m, "C")
	if len(*syncs) != 2 || !m.statusErr || !strings.Contains(m.status, "set up wxid_new_3333 (wxid_new) first (K)") {
		t.Fatalf("C on an account not set up: %v %q", *syncs, m.status)
	}
	selectSource(t, m, "wxid_gone_4444")
	pressDrive(m, "C")
	if len(*syncs) != 2 || !strings.Contains(m.status, "not on this Mac") {
		t.Fatalf("C off this Mac: %v %q", *syncs, m.status)
	}
	pressDrive(m, "s")
	if len(*syncs) != 3 || (*syncs)[2].Account != "" || (*syncs)[2].Catalog {
		t.Fatalf("s with no syncable account ran %+v", (*syncs)[2:])
	}
	// Not during another sync.
	m.syncing = true
	selectSource(t, m, "wxid_ready_1111")
	pressDrive(m, "C")
	if len(*syncs) != 3 || !strings.Contains(m.status, "wait for the sync") {
		t.Fatalf("C during a sync: %v %q", *syncs, m.status)
	}
}

func TestUISourcesNarrowDetailAndMouse(t *testing.T) {
	stubPlatforms(t, fixturePlatforms())
	m := testModel(t)
	resize(m, 80, 30)
	press(m, "6")
	s := sourcesOf(m)
	if got := plain(m); strings.Contains(got, "Environment & version checks") || !strings.Contains(got, "enter details") {
		t.Fatalf("narrow Sources shows the details beside the list:\n%s", got)
	}
	press(m, "enter")
	if !s.detail || !strings.Contains(plain(m), "Environment & version checks") || !strings.Contains(plain(m), "esc back") {
		t.Fatalf("enter did not show the details:\n%s", plain(m))
	}
	press(m, "j")
	press(m, "j")
	press(m, "k")
	if s.scroll != 1 || s.cursor != 0 {
		t.Fatalf("j j k in the details: scroll %d cursor %d", s.scroll, s.cursor)
	}
	checkFits(t, m)
	press(m, "esc")
	if s.detail || m.active != scrSources {
		t.Fatalf("esc: detail %v screen %d", s.detail, m.active)
	}

	// A click picks a row; a second click opens it; the wheel moves.
	_, rowAt, off := s.listLines(m, tui.Inner(80), tui.InnerRows(m.bodyHeight()))
	y := -1
	for i, r := range rowAt {
		if r == 2 {
			y = tui.NavHeight + 1 + i - off
		}
	}
	click(m, 5, y)
	if s.cursor != 2 || s.detail {
		t.Fatalf("click: cursor %d detail %v", s.cursor, s.detail)
	}
	click(m, 5, y)
	if !s.detail {
		t.Fatal("second click did not open the details")
	}
	press(m, "esc")
	wheel(m, 5, y, true)
	if s.cursor != 3 {
		t.Fatalf("wheel: cursor %d", s.cursor)
	}
}

func TestUISourcesEmptyAndFits(t *testing.T) {
	m := testModel(t)
	resize(m, 100, 24)
	press(m, "6")
	if got := folded(plain(m)); !strings.Contains(got, "No supported messaging app was found") {
		t.Fatalf("Sources with no app:\n%s", plain(m))
	}

	stubPlatforms(t, fixturePlatforms())
	press(m, "r")
	for _, size := range [][2]int{{140, 40}, {120, 30}, {96, 24}, {95, 24}, {80, 20}, {60, 16}, {44, 12}, {30, 10}, {20, 8}} {
		resize(m, size[0], size[1])
		for _, k := range []string{"g", "j", "j", "pgdown", "i", "G", "enter", "j", "pgdown", "esc", "i"} {
			press(m, k)
			checkFits(t, m)
			if got := plain(m); !strings.Contains(got, "╭") {
				t.Fatalf("%dx%d after %s: no panels:\n%s", size[0], size[1], k, got)
			}
		}
		press(m, "?")
		checkFits(t, m)
		press(m, "esc")
	}
	if m.active != scrSources {
		t.Fatalf("left Sources: screen %d", m.active)
	}
}
