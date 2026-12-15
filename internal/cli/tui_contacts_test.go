package cli

import (
	"context"
	"strings"
	"testing"

	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// contactsModel is the workspace over seedContactsVault, on the Contacts
// screen of a w by h terminal.
func contactsModel(t *testing.T, w, h int) (*uiModel, *contactsScreen) {
	t.Helper()
	dir, _ := seedContactsVault(t)
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	m := newUIModel(context.Background(), &App{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	resize(m, w, h)
	press(m, "2")
	return m, m.screens[scrContacts].(*contactsScreen)
}

// selectContact moves the cursor onto username.
func selectContact(t *testing.T, m *uiModel, s *contactsScreen, username string) {
	t.Helper()
	press(m, "g")
	for range s.shown {
		if c := s.selected(); c != nil && c.Username == username {
			return
		}
		press(m, "j")
	}
	t.Fatalf("%s not listed", username)
}

func TestUIContactsListAndInspector(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	got := plain(m)
	for _, want := range []string{"all 4", "unaliased", "group-only", "wxid_lurker", "AliceR", "WorkGroup"} {
		if !strings.Contains(got, want) {
			t.Errorf("contacts list has no %q", want)
		}
	}
	selectContact(t, m, s, "wxid_alice")
	// Quiet (the default): no legend, and an empty alias is a dash.
	got = plain(m)
	if strings.Contains(got, "alias set") || strings.Contains(got, "none: press a") || !strings.Contains(got, "alias     -") {
		t.Fatalf("quiet contacts show the legend or the alias prompt:\n%s", got)
	}
	m.detailed = true
	got = plain(m)
	for _, want := range []string{"remark    AliceR", "nickname  AliceNewNick", "Earlier names", "AliceOldNick",
		"Shared groups", "WorkGroup (1)", "Recent messages", "a3", "none: press a", "alias set"} {
		if !strings.Contains(got, want) {
			t.Errorf("inspector has no %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("contacts:\n%s", got)
	}
	checkFits(t, m)

	// A group-only speaker's card shows where they spoke.
	selectContact(t, m, s, "wxid_lurker")
	if got := plain(m); !strings.Contains(got, "member") || !strings.Contains(got, "latest words") {
		t.Fatalf("member card:\n%s", got)
	}

	// Views and search narrow the list.
	press(m, "]")
	if contactViews[s.viewAt] != "unaliased" || len(s.shown) != 4 {
		t.Fatalf("unaliased view: %d", len(s.shown))
	}
	press(m, "]")
	press(m, "]")
	press(m, "]")
	if contactViews[s.viewAt] != "group-only" || len(s.shown) != 1 || s.selected().Username != "wxid_lurker" {
		t.Fatalf("group-only view: %+v", s.shown)
	}
	press(m, "]")
	press(m, "/")
	for _, r := range "bob" {
		press(m, string(r))
	}
	press(m, "enter")
	if len(s.shown) != 1 || s.selected().Username != "wxid_bob" {
		t.Fatalf("search bob: %d shown", len(s.shown))
	}
	press(m, "esc")
	if len(s.shown) != 4 {
		t.Fatalf("esc did not clear the search: %d", len(s.shown))
	}

	// Clicking a view selects it; clicking a row selects it.
	_, hits := s.viewTabs(m, tui.Inner(s.split(m).leftW))
	click(m, hits[4].X0+2, tui.NavHeight+1)
	if contactViews[s.viewAt] != "group-only" {
		t.Fatalf("click on group-only showed %s", contactViews[s.viewAt])
	}
	click(m, hits[0].X0+2, tui.NavHeight+1)
	click(m, 5, tui.NavHeight+1+contactsHead+1)
	if s.cursor != 1 {
		t.Fatalf("click selected %d", s.cursor)
	}
}

func TestUIContactsTriage(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	ctx := context.Background()
	srcID := s.all[0].SourceID
	pref := func(u string) vault.PrefRow {
		t.Helper()
		ps, err := m.v.Prefs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return ps[vault.PrefID{SourceID: srcID, Chat: u}]
	}

	// a starts from the remark: one key locks it.
	selectContact(t, m, s, "wxid_alice")
	press(m, "a")
	if !s.typing(m) || s.input.Value() != "AliceR" {
		t.Fatalf("alias prompt %q", s.input.Value())
	}
	press(m, "2") // typed, not a screen switch
	press(m, "enter")
	if p := pref("wxid_alice"); p.Alias != "AliceR2" || p.ReviewedName == "" || m.active != scrContacts {
		t.Fatalf("alias not saved with a review: %+v", p)
	}
	if s.selected().Username != "wxid_alice" || s.selected().Alias != "AliceR2" {
		t.Fatalf("selection lost after saving: %+v", s.selected())
	}

	// t, N, f, h; folder completion cycles the vault's folders.
	press(m, "t")
	for _, r := range "work; Audio, work" {
		press(m, string(r))
	}
	press(m, "enter")
	press(m, "N")
	for _, r := range "met at PyCon" {
		press(m, string(r))
	}
	press(m, "enter")
	press(m, "f")
	for _, r := range "friends/" {
		press(m, string(r))
	}
	press(m, "enter")
	if p := pref("wxid_alice"); p.Tags != "work,Audio" || p.Note != "met at PyCon" || p.Folder != "friends" {
		t.Fatalf("tags/note/folder: %+v", p)
	}
	if got := plain(m); !strings.Contains(got, "#work") || !strings.Contains(got, "met at PyCon") {
		t.Fatalf("badges or note not shown:\n%s", got)
	}
	selectContact(t, m, s, "wxid_bob")
	press(m, "f")
	press(m, "ctrl+u")
	press(m, "tab")
	if s.input.Value() != "friends" {
		t.Fatalf("folder completion %q", s.input.Value())
	}
	press(m, "esc")
	press(m, "h")
	if p := pref("wxid_bob"); !p.Hidden || !s.selected().Hidden {
		t.Fatalf("h did not hide bob: %+v", p)
	}

	// n walks the triage queue: shown, not hidden, unaliased or drifted.
	press(m, "g")
	seen := map[string]bool{}
	for range 6 {
		press(m, "n")
		c := s.selected()
		if c.Hidden || (c.Alias != "" && !c.Drifted) {
			t.Fatalf("n stopped on %+v", c)
		}
		seen[c.Username] = true
	}
	if len(seen) != 2 || !seen["wxid_lurker"] || !seen["room1@chatroom"] {
		t.Fatalf("queue visited %v", seen)
	}

	// Upstream renames Alice: she drifts; v accepts the new name.
	src, err := m.v.Source(ctx, srcID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{{Username: "wxid_alice", Remark: "Alice Wang",
		Raw: map[string]any{"username": "wxid_alice", "remark": "Alice Wang"}}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	press(m, "r")
	press(m, "]")
	press(m, "]") // drifted
	if len(s.shown) != 1 || s.selected().Username != "wxid_alice" || !strings.Contains(plain(m), "(v)") {
		t.Fatalf("drift not shown (quiet):\n%s", plain(m))
	}
	m.detailed = true
	if !strings.Contains(plain(m), "v marks it reviewed") {
		t.Fatalf("drift not shown:\n%s", plain(m))
	}
	m.detailed = false
	press(m, "v")
	if len(s.shown) != 0 || pref("wxid_alice").ReviewedName != "Alice Wang" {
		t.Fatalf("v did not clear the drift: %d shown", len(s.shown))
	}
}

func TestUIContactsNarrowDrillDown(t *testing.T) {
	m, s := contactsModel(t, 70, 20)
	if got := plain(m); strings.Contains(got, "Shared groups") {
		t.Fatalf("narrow list shows the card:\n%s", got)
	}
	selectContact(t, m, s, "wxid_alice")
	press(m, "enter")
	if !s.inspect || !strings.Contains(plain(m), "AliceOldNick") {
		t.Fatalf("enter did not show the card:\n%s", plain(m))
	}
	checkFits(t, m)
	press(m, "esc")
	if s.inspect {
		t.Fatal("esc did not go back")
	}
	for _, w := range []int{20, 44, 96} {
		resize(m, w, 12)
		checkFits(t, m)
	}
}
