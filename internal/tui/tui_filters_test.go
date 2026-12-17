package tui

import (
	"context"
	"strings"
	"testing"

	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// chatsModel is the workspace over v on the Chats screen of a w by h
// terminal.
func chatsModel(t *testing.T, v *vault.Vault, w, h int) *uiModel {
	t.Helper()
	m := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	resize(m, w, h)
	press(m, "2")
	return m
}

func openVault(t *testing.T, dir string) *vault.Vault {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return v
}

// shownChats is the chats listed, in order.
func shownChats(m *uiModel) string {
	var out []string
	for _, i := range m.shown {
		out = append(out, m.chats[i].Chat)
	}
	return strings.Join(out, ",")
}

// panelTitle is the first panel title line of the body.
func panelTitle(m *uiModel) string {
	return strings.Split(plain(m), "\n")[kit.NavHeight]
}

func TestUIChatsFilterPillsByKeyboard(t *testing.T) {
	dir, _ := seedAliasVault(t)
	v := openVault(t, dir)
	m := chatsModel(t, v, 80, 20)
	if len(m.shown) != 3 || !strings.Contains(plain(m), "●direct ●group ●official ●openim ●other ○hidden") {
		t.Fatalf("every kind should start shown:\n%s", plain(m))
	}
	if strings.Contains(panelTitle(m), "Chats ·") {
		t.Fatalf("no filter, yet the title has one: %s", panelTitle(m))
	}

	press(m, "F")
	if !m.view.focus {
		t.Fatal("F did not focus the pills")
	}
	press(m, "l") // group
	press(m, "space")
	if got := shownChats(m); strings.Contains(got, "room1") || len(m.shown) != 2 {
		t.Fatalf("group still shown: %s", got)
	}
	if got := panelTitle(m); !strings.Contains(got, "Chats · no group · 2/3") {
		t.Fatalf("title does not say why rows are missing: %s", got)
	}
	if !strings.Contains(plain(m), "○group") {
		t.Fatalf("group pill not off:\n%s", plain(m))
	}

	press(m, "h") // direct
	press(m, "o") // direct only
	if got := panelTitle(m); !strings.Contains(got, "Chats · direct · 2/3") {
		t.Fatalf("only direct: %s", got)
	}
	press(m, "a")
	if len(m.shown) != 3 || strings.Contains(panelTitle(m), "Chats ·") {
		t.Fatalf("a did not show all: %d, %s", len(m.shown), panelTitle(m))
	}

	// The size pill drops chats with fewer than 2 messages: Bob has 1.
	press(m, "G")
	press(m, "space")
	if got := shownChats(m); strings.Contains(got, "wxid_bob") || len(m.shown) != 2 {
		t.Fatalf("≥2 kept %s", got)
	}
	if !strings.Contains(panelTitle(m), "≥2 msgs") {
		t.Fatalf("title: %s", panelTitle(m))
	}

	// Keys go back to the list once the pills let go of them.
	press(m, "esc")
	if m.view.focus {
		t.Fatal("esc did not leave the pills")
	}
	press(m, "j")
	if m.cursor != 1 {
		t.Fatalf("j moved the cursor to %d", m.cursor)
	}
}

func TestUIChatsFilterSaveDefaultAndReset(t *testing.T) {
	dir, _ := seedAliasVault(t)
	v := openVault(t, dir)
	ctx := context.Background()
	before, err := v.Prefs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 80, 20)
	press(m, "F")
	press(m, "l")
	press(m, "space") // group off
	press(m, "d")
	f, ok, err := v.ViewFilter(ctx, vault.ViewChats)
	if err != nil || !ok || strings.Join(f.Off, ",") != "group" {
		t.Fatalf("saved %+v %v %v", f, ok, err)
	}
	if !strings.Contains(plain(m), "saved as the default view") {
		t.Fatalf("no word of the save:\n%s", plain(m))
	}
	// Saving a view is no chat preference: chat_prefs is as it was.
	after, err := v.Prefs(ctx)
	if err != nil || len(after) != len(before) {
		t.Fatalf("chat_prefs changed: %v -> %v (%v)", before, after, err)
	}

	// A new session opens with the saved view.
	m2 := chatsModel(t, v, 80, 20)
	if got := shownChats(m2); strings.Contains(got, "room1") || !strings.Contains(panelTitle(m2), "2/3") {
		t.Fatalf("saved view not applied: %s, %s", got, panelTitle(m2))
	}
	// Reloading (after h, a sync, r) keeps what is on screen.
	press(m2, "F")
	press(m2, "a")
	press(m2, "esc")
	press(m2, "r")
	if len(m2.shown) != 3 {
		t.Fatalf("reload put the saved view back: %s", shownChats(m2))
	}
	// u goes back to the saved default; a then d saves "all".
	press(m2, "F")
	press(m2, "u")
	if len(m2.shown) != 2 {
		t.Fatalf("u did not restore the saved view: %s", shownChats(m2))
	}
	press(m2, "a")
	press(m2, "d")
	if f, _, _ := v.ViewFilter(ctx, vault.ViewChats); len(f.Off) != 0 || f.MinMessages != 0 || f.Hidden != nil {
		t.Fatalf("saving all kept %+v", f)
	}
}

func TestUIChatsFilterPillClick(t *testing.T) {
	dir, _ := seedAliasVault(t)
	m := chatsModel(t, openVault(t, dir), 80, 20)
	_, hits := m.view.render(loc{}, m.theme, kit.Inner(80), nil)
	group := hits[1]
	y := kit.NavHeight + 2 // the panel's border, the stats, then the pills
	click(m, 1+group.X0, y)
	if len(m.shown) != 2 || !m.view.off["group"] {
		t.Fatalf("clicking group: %s", shownChats(m))
	}
	click(m, 1+group.X0, y)
	if len(m.shown) != 3 {
		t.Fatalf("clicking group again: %s", shownChats(m))
	}
	hid := hits[len(view.ChatKinds)]
	click(m, 1+hid.X0, y)
	if !m.view.hidden || !strings.Contains(panelTitle(m), "+hidden") {
		t.Fatalf("clicking hidden: %v %s", m.view.hidden, panelTitle(m))
	}
	// Clicking past the pills changes nothing.
	click(m, 78, y)
	if len(m.view.off) != 0 || !m.view.hidden {
		t.Fatalf("a click past the pills toggled one: %+v", m.view)
	}
}

func TestUIChatsSearchEarlierNamesAndWords(t *testing.T) {
	dir, _ := seedAliasVault(t)
	m := chatsModel(t, openVault(t, dir), 80, 20)
	search := func(q string) string {
		press(m, "/")
		typeText(m, q)
		press(m, "enter")
		got := shownChats(m)
		press(m, "esc")
		return got
	}
	// Alice is AliceR (remark) and AliceNewNick now; AliceOldNick only in
	// contact_history.
	if got := search("aliceoldnick"); got != "wxid_alice" {
		t.Fatalf("old nickname found %q", got)
	}
	if got := search("WORK group"); got != "room1@chatroom" {
		t.Fatalf("two words found %q", got)
	}
	if got := search("work alice"); got != "" {
		t.Fatalf("words must all match, found %q", got)
	}
	if got := search("wxid_ b"); got != "wxid_bob" {
		t.Fatalf("username words found %q", got)
	}
	if len(m.shown) != 3 {
		t.Fatalf("esc did not clear the search: %s", shownChats(m))
	}
}

func TestUIContactsScopePills(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	if got := plain(m); !strings.Contains(got, "3 with chats · 1 group-only") || strings.Contains(got, "filtered out") {
		t.Fatalf("breakdown:\n%s", got)
	}
	press(m, "F")
	for range 3 { // size, hidden, group-only
		press(m, "h")
	}
	press(m, "space")
	got := plain(m)
	if len(s.shown) != 3 || !strings.Contains(got, "1 filtered out") || !strings.Contains(got, "0 group-only") {
		t.Fatalf("group-only off:\n%s", got)
	}
	if !strings.Contains(panelTitle(m), "Contacts · no group-only · 3/4") {
		t.Fatalf("title: %s", panelTitle(m))
	}
	press(m, "d")
	press(m, "esc")

	// The next session opens with group-only speakers left out.
	m2 := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, m.v)
	resize(m2, 120, 30)
	press(m2, "3")
	s2 := m2.screens[scrContacts].(*contactsScreen)
	if len(s2.shown) != 3 || !s2.kf.off["member"] {
		t.Fatalf("saved scope not applied: %d %+v", len(s2.shown), s2.kf.off)
	}

	// A click on the group-only pill brings them back.
	_, hits := s2.kf.render(loc{}, m2.theme, kit.Inner(contactsSplit(120).leftW), nil)
	click(m2, 1+hits[len(view.ChatKinds)].X0, kit.NavHeight+2)
	if len(s2.shown) != 4 || strings.Contains(plain(m2), "filtered out") {
		t.Fatalf("click did not show group-only speakers: %d\n%s", len(s2.shown), plain(m2))
	}

	// Official, openim and hidden contacts are toggles like any other.
	press(m2, "F")
	press(m2, "g")
	press(m2, "o") // direct only
	for _, i := range s2.shown {
		if k := s2.all[i].Kind; k != "direct" {
			t.Fatalf("direct only shows %s", k)
		}
	}
	press(m2, "a")
	if len(s2.shown) != 4 {
		t.Fatalf("a did not show all: %d", len(s2.shown))
	}
}

func TestUIContactsSearchEarlierNamesAndWords(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	press(m, "/")
	typeText(m, "AliceOldNick")
	press(m, "enter")
	if len(s.shown) != 1 || s.selected().Username != "wxid_alice" {
		t.Fatalf("old nickname: %d", len(s.shown))
	}
	press(m, "esc")
	press(m, "/")
	typeText(m, "bob direct-nope")
	press(m, "enter")
	if len(s.shown) != 0 {
		t.Fatalf("words must all match: %d", len(s.shown))
	}
}

func TestKindFilterSummaryAndPref(t *testing.T) {
	f := newChatsFilter()
	if f.summary(loc{}) != "all" || f.active() {
		t.Fatalf("fresh filter: %q %v", f.summary(loc{}), f.active())
	}
	f.toggle(2) // official
	if got := f.summary(loc{}); got != "no official" {
		t.Fatalf("one off: %q", got)
	}
	f.only(0)
	if got := f.summary(loc{}); got != "direct" {
		t.Fatalf("only direct: %q", got)
	}
	f.toggle(len(f.kinds))     // hidden
	f.toggle(len(f.kinds) + 1) // ≥2
	if got := f.summary(loc{}); got != "direct · +hidden · ≥2 msgs" {
		t.Fatalf("all three: %q", got)
	}
	if !f.allows("direct", true, 2) || f.allows("direct", true, 1) || f.allows("group", false, 9) || f.allows("weird", false, 9) {
		t.Fatal("allows disagrees with the summary")
	}
	g := newChatsFilter()
	g.fromPref(f.toPref())
	if g.summary(loc{}) != f.summary(loc{}) {
		t.Fatalf("pref round trip: %q != %q", g.summary(loc{}), f.summary(loc{}))
	}
	f.reset()
	if f.active() {
		t.Fatalf("reset left %q", f.summary(loc{}))
	}
	// Contacts show hidden contacts unless told otherwise; "+hidden" is no
	// news there.
	c := newContactsFilter()
	if c.summary(loc{}) != "all" || !c.allows("member", true, 0) {
		t.Fatalf("contacts default: %q", c.summary(loc{}))
	}
}
