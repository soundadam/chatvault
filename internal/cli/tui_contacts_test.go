package cli

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
	press(m, "3")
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

// pressMsg sends k to the model and settles what follows.
func pressMsg(m *uiModel, k tea.KeyPressMsg) {
	_, cmd := m.Update(k)
	settle(m, cmd)
}

var (
	spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	ctrlA    = tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
)

// rowOf is the screen line that lists name, or "" if none does.
func rowOf(m *uiModel, name string) string {
	for _, line := range strings.Split(plain(m), "\n") {
		if i := strings.Index(line, "││"); i >= 0 {
			line = line[:i]
		}
		if strings.Contains(line, " "+name+" ") {
			return line
		}
	}
	return ""
}

// sectionText is a guide section as "keys: what" lines.
func sectionText(sec tui.Section) string {
	var b strings.Builder
	for _, k := range sec.Keys {
		b.WriteString(k.Keys + ": " + k.What + "\n")
	}
	return b.String()
}

// chatScopeOf is chat's scope as the vault sees it.
func chatScopeOf(t *testing.T, m *uiModel, src int64, chat string) vault.ChatScope {
	t.Helper()
	id := vault.PrefID{SourceID: src, Chat: chat}
	sc, err := m.v.ChatScopes(context.Background(), []vault.PrefID{id})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := sc[id]
	if !ok {
		return vault.ChatScope{InScope: true}
	}
	return got
}

func TestContactsColdArchiveToggle(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	src := s.all[0].SourceID
	if err := m.v.MarkChats(context.Background(), src, vault.MarkExclude, []string{"wxid_bob"}); err != nil {
		t.Fatal(err)
	}
	settle(m, s.open(m))
	// The curated view leaves the cold chat out and says so.
	if got := plain(m); strings.Contains(got, "BobNick") || !strings.Contains(got, "V curated") {
		t.Fatalf("curated contacts:\n%s", got)
	}
	press(m, "V")
	if !s.showCold || !strings.Contains(m.status, "cold archive") {
		t.Fatalf("V: showCold %v, status %q", s.showCold, m.status)
	}
	row := rowOf(m, "BobNick")
	if !strings.Contains(row, "◌") {
		t.Fatalf("cold row has no ◌: %q\n%s", row, plain(m))
	}
	if strings.Contains(rowOf(m, "AliceR"), "◌") {
		t.Fatal("active row marked cold")
	}
	if !strings.Contains(plain(m), "V +cold") {
		t.Fatalf("status line lacks V +cold:\n%s", plain(m))
	}
	selectContact(t, m, s, "wxid_bob")
	settle(m, s.loadDetail(m))
	if got := folded(plain(m)); !strings.Contains(got, "curation ◌ cold archive: history kept") {
		t.Fatalf("cold card:\n%s", plain(m))
	}
	selectContact(t, m, s, "wxid_alice")
	settle(m, s.loadDetail(m))
	if got := folded(plain(m)); !strings.Contains(got, "curation ● active (x excludes)") {
		t.Fatalf("active card:\n%s", plain(m))
	}
	selectContact(t, m, s, "wxid_lurker")
	settle(m, s.loadDetail(m))
	if got := folded(plain(m)); !strings.Contains(got, "follows the groups they speak in") {
		t.Fatalf("group-only card:\n%s", plain(m))
	}
	// The guide and help name the toggle.
	if g := sectionText(s.guide(m.loc)); !strings.Contains(g, "V: the active curated set, or also the cold archive") {
		t.Fatalf("guide lacks V: %s", g)
	}
	checkFits(t, m)

	press(m, "V")
	if s.showCold || strings.Contains(plain(m), "BobNick") {
		t.Fatalf("V again still shows the cold chat:\n%s", plain(m))
	}
}

func TestContactsPicks(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	press(m, "g")
	first := s.selected().Username
	pressMsg(m, spaceKey)
	if len(s.picked) != 1 || s.selected().Username == first {
		t.Fatalf("space: picked %v, cursor on %s", s.picked, s.selected().Username)
	}
	if got := plain(m); !strings.Contains(got, "1 picked") || !strings.Contains(got, "✓") {
		t.Fatalf("pick not shown:\n%s", got)
	}
	pressMsg(m, ctrlA)
	if len(s.picked) != len(s.shown) {
		t.Fatalf("ctrl+a picked %d of %d", len(s.picked), len(s.shown))
	}
	pressMsg(m, ctrlA)
	if len(s.picked) != 0 {
		t.Fatalf("ctrl+a again left %d picks", len(s.picked))
	}
	pressMsg(m, spaceKey)
	press(m, "esc")
	if len(s.picked) != 0 {
		t.Fatalf("esc left %d picks", len(s.picked))
	}
	checkFits(t, m)
}

func TestContactsCurate(t *testing.T) {
	m, s := contactsModel(t, 120, 30)
	src := s.all[0].SourceID

	// A group-only speaker alone: nothing to mark, a friendly word.
	selectContact(t, m, s, "wxid_lurker")
	press(m, "x")
	if !strings.Contains(m.status, "group-only speakers have no chat of their own") {
		t.Fatalf("group-only x: %q", m.status)
	}

	// Picked contacts: the group-only one is skipped, the rest excluded.
	pressMsg(m, spaceKey)
	selectContact(t, m, s, "wxid_alice")
	pressMsg(m, spaceKey)
	selectContact(t, m, s, "wxid_bob")
	pressMsg(m, spaceKey)
	press(m, "x")
	for _, want := range []string{"excluded 2 chats", "1 group-only skipped", "V shows the cold archive"} {
		if !strings.Contains(m.status, want) {
			t.Fatalf("x status %q lacks %q", m.status, want)
		}
	}
	if len(s.picked) != 0 {
		t.Fatal("x kept the picks")
	}
	for _, chat := range []string{"wxid_alice", "wxid_bob"} {
		if sc := chatScopeOf(t, m, src, chat); sc.InScope || sc.Mark != vault.MarkExclude {
			t.Fatalf("%s after x: %+v", chat, sc)
		}
	}
	if got := plain(m); strings.Contains(got, "AliceR") || strings.Contains(got, "BobNick") {
		t.Fatalf("excluded chats still listed:\n%s", got)
	}

	// In the cold view, i brings one back by hand and c clears the mark.
	press(m, "V")
	selectContact(t, m, s, "wxid_alice")
	press(m, "i")
	if sc := chatScopeOf(t, m, src, "wxid_alice"); !sc.InScope || sc.Mark != vault.MarkInclude || !strings.Contains(m.status, "included 1 chat") {
		t.Fatalf("i: %+v, status %q", sc, m.status)
	}
	selectContact(t, m, s, "wxid_alice")
	settle(m, s.loadDetail(m))
	if got := folded(plain(m)); !strings.Contains(got, "◆ active, included by hand") {
		t.Fatalf("included card:\n%s", plain(m))
	}
	press(m, "c")
	if sc := chatScopeOf(t, m, src, "wxid_alice"); sc.Mark != "" || !strings.Contains(m.status, "cleared 1 chat") {
		t.Fatalf("c: %+v, status %q", sc, m.status)
	}
	// Hidden is a separate switch: curating leaves it alone.
	ps, err := m.v.Prefs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ps[vault.PrefID{SourceID: src, Chat: "wxid_bob"}].Hidden {
		t.Fatal("x hid the chat")
	}
}
