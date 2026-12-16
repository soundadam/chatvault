package cli

import (
	"context"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// scopeMarks is each chat's scope mark for src, "-" for none.
func scopeMarks(t *testing.T, v *vault.Vault, src int64) map[string]string {
	t.Helper()
	rows, err := v.ScopeChats(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		mark := r.Mark
		if mark == "" {
			mark = "-"
		}
		out[r.Chat.Chat] = mark
	}
	return out
}

func TestChatColdArchiveHiddenUntilV(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	if err := v.MarkChats(context.Background(), src.ID, vault.MarkExclude, []string{"room1@chatroom"}); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 100, 20)
	if got := shownChats(m); strings.Contains(got, "room1@chatroom") || len(m.shown) != 2 {
		t.Fatalf("cold chat listed by default: %s", got)
	}
	if !strings.Contains(plain(m), "1 cold (V)") {
		t.Fatalf("count line should say a cold chat is left out:\n%s", plain(m))
	}
	if strings.Contains(panelTitle(m), "+cold") || strings.Contains(plain(m), "◌") {
		t.Fatalf("no cold marks before V:\n%s", plain(m))
	}

	press(m, "V")
	if !m.view.showCold || len(m.shown) != 3 {
		t.Fatalf("V should list the cold archive too: %s", shownChats(m))
	}
	if !strings.Contains(panelTitle(m), "+cold") {
		t.Fatalf("title should say +cold: %s", panelTitle(m))
	}
	if !strings.Contains(plain(m), "◌ WorkGroup") || strings.Contains(plain(m), "cold (V)") {
		t.Fatalf("cold row should be marked ◌:\n%s", plain(m))
	}
	if m.status != "showing all chats (including cold archive)" {
		t.Fatalf("status %q", m.status)
	}

	press(m, "V")
	if m.view.showCold || len(m.shown) != 2 || m.status != "showing curated chats only" {
		t.Fatalf("second V should hide the cold archive: %s, %q", shownChats(m), m.status)
	}
}

func TestChatJumpToColdChatShowsColdArchive(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	if err := v.MarkChats(context.Background(), src.ID, vault.MarkExclude, []string{"wxid_bob"}); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 100, 20)
	m.selectID = "wxid_bob"
	m.applyFilter()
	if c := m.selected(); !m.view.showCold || c == nil || c.Chat != "wxid_bob" {
		t.Fatalf("a jump to a cold chat should list and select it: showCold %v, %s", m.view.showCold, shownChats(m))
	}
}

func TestChatTagFilter(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	tags := "work"
	if err := v.SetPref(context.Background(), src.ID, "wxid_bob", vault.Pref{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 200, 20)
	if !strings.Contains(plain(m), "BobNick #work") {
		t.Fatalf("a wide list should show the tag:\n%s", plain(m))
	}
	press(m, "/")
	typeText(m, "#work")
	if got := shownChats(m); got != "wxid_bob" {
		t.Fatalf("#work should list only the tagged chat, got %s", got)
	}
	press(m, "enter")
	press(m, "esc")
	if len(m.shown) != 3 {
		t.Fatalf("esc should clear the filter: %s", shownChats(m))
	}
}

func TestChatSpaceTicksAndMovesOn(t *testing.T) {
	dir, _ := seedAliasVault(t)
	v := openVault(t, dir)
	m := chatsModel(t, v, 100, 20)
	first := m.selected().Chat
	press(m, "space")
	if m.cursor != 1 || len(m.pickedChats()) != 1 || m.pickedChats()[0].Chat != first {
		t.Fatalf("space should tick %s and move on: cursor %d, %d ticked", first, m.cursor, len(m.pickedChats()))
	}
	if got := plain(m); !strings.Contains(got, "1 ticked") || !strings.Contains(got, "✓ ") {
		t.Fatalf("ticked row and count not shown:\n%s", got)
	}
	m.Update(key("k"))
	press(m, "space")
	if len(m.pickedChats()) != 0 {
		t.Fatalf("space again should untick")
	}
	// Paging stays on pgdown and ctrl+f.
	press(m, "ctrl+f")
	if len(m.pickedChats()) != 0 {
		t.Fatalf("ctrl+f should page, not tick")
	}
}

func TestChatTickAllThenExcludeAndInclude(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	m := chatsModel(t, v, 100, 20)
	press(m, "ctrl+a")
	if len(m.pickedChats()) != 3 || m.status != "ticked 3 chats" {
		t.Fatalf("ctrl+a should tick every chat listed: %d, %q", len(m.pickedChats()), m.status)
	}
	picked, filtered, curated := m.chatsExportTargets()
	if len(picked) != 3 || len(filtered) != 3 || curated != 3 {
		t.Fatalf("export targets: %d picked, %d filtered, %d curated", len(picked), len(filtered), curated)
	}

	press(m, "x")
	marks := scopeMarks(t, v, src.ID)
	for _, c := range []string{"wxid_alice", "wxid_bob", "room1@chatroom"} {
		if marks[c] != vault.MarkExclude {
			t.Fatalf("%s should be excluded: %v", c, marks)
		}
	}
	if len(m.shown) != 0 || len(m.pickedChats()) != 0 || !strings.Contains(plain(m), "3 cold (V)") {
		t.Fatalf("excluded chats should leave the list and the ticks clear: %s\n%s", shownChats(m), plain(m))
	}
	if !strings.Contains(m.status, "moved 3 chats to the cold archive") {
		t.Fatalf("status %q", m.status)
	}
	if _, _, curated := m.chatsExportTargets(); curated != 0 {
		t.Fatalf("nothing should be curated, got %d", curated)
	}

	press(m, "V")
	selectChat(t, m, "wxid_bob")
	press(m, "i")
	if marks := scopeMarks(t, v, src.ID); marks["wxid_bob"] != vault.MarkInclude || marks["wxid_alice"] != vault.MarkExclude {
		t.Fatalf("i with no ticks should include the chat under the cursor only: %v", marks)
	}
	if c := m.selected(); c == nil || c.Chat != "wxid_bob" {
		t.Fatalf("the cursor should stay on the marked chat")
	}
	if m.status != "included 1 chat in the curated set: sync and MCP keep it current" {
		t.Fatalf("status %q", m.status)
	}

	press(m, "c")
	if marks := scopeMarks(t, v, src.ID); marks["wxid_bob"] != "-" {
		t.Fatalf("c should clear the mark: %v", marks)
	}
}

func TestChatExcludeMovesCursorToNextChat(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	m := chatsModel(t, v, 100, 20)
	order := strings.Split(shownChats(m), ",")
	press(m, "x")
	if marks := scopeMarks(t, v, src.ID); marks[order[0]] != vault.MarkExclude {
		t.Fatalf("x with no ticks should exclude the chat under the cursor: %v", marks)
	}
	if m.view.showCold || len(m.shown) != 2 {
		t.Fatalf("the excluded chat should leave the list: %s", shownChats(m))
	}
	if c := m.selected(); c == nil || c.Chat != order[1] {
		t.Fatalf("the cursor should move to %s, got %v", order[1], c)
	}
	if m.status != "moved 1 chat to the cold archive: its history stays, V shows it" {
		t.Fatalf("status %q", m.status)
	}
}

func TestChatEscClearsTicksThenFilter(t *testing.T) {
	dir, _ := seedAliasVault(t)
	v := openVault(t, dir)
	m := chatsModel(t, v, 100, 20)
	press(m, "/")
	typeText(m, "Alice")
	press(m, "enter")
	if len(m.shown) != 1 {
		t.Fatalf("filter: %s", shownChats(m))
	}
	press(m, "space")
	press(m, "esc")
	if len(m.pickedChats()) != 0 || m.filter.Value() != "Alice" || m.status != "ticks cleared" {
		t.Fatalf("first esc should clear only the ticks: %d ticked, filter %q", len(m.pickedChats()), m.filter.Value())
	}
	press(m, "esc")
	if m.filter.Value() != "" || len(m.shown) != 3 {
		t.Fatalf("second esc should clear the filter: %q, %s", m.filter.Value(), shownChats(m))
	}
}

func TestChatExportTargetsFollowFilter(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	if err := v.MarkChats(context.Background(), src.ID, vault.MarkExclude, []string{"wxid_bob"}); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 100, 20)
	press(m, "/")
	typeText(m, "Work")
	press(m, "enter")
	press(m, "space")
	picked, filtered, curated := m.chatsExportTargets()
	want := []export.ChatRef{{SourceID: src.ID, Chat: "room1@chatroom"}}
	if !reflect.DeepEqual(picked, want) || !reflect.DeepEqual(filtered, want) || curated != 2 {
		t.Fatalf("picked %v, filtered %v, curated %d", picked, filtered, curated)
	}
}

func TestChatReaderCopiesMonth(t *testing.T) {
	dir, _ := seedAliasVault(t)
	v := openVault(t, dir)
	if _, err := v.Reparse(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 100, 20)
	selectChat(t, m, "wxid_alice")
	_, cmd := m.Update(key("enter"))
	pump(m, cmd)
	if m.mode != modeChat || len(m.months) == 0 {
		t.Fatalf("chat not open: mode %v, %d months", m.mode, len(m.months))
	}
	month := m.months[m.month].Month.Format("2006-01")

	_, cmd = m.Update(key("y"))
	if cmd == nil {
		t.Fatal("y should return a command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatalf("y should return the clipboard write and the status, got %T", batch)
	}
	clip := reflect.ValueOf(batch[0]())
	if clip.Kind() != reflect.String || !strings.Contains(clip.String(), "a1") || !strings.Contains(clip.String(), "a3") {
		t.Fatalf("clipboard text should hold the month's messages: %v", clip)
	}
	_, next := m.Update(batch[1]())
	settle(m, next)
	if want := "copied 3 messages (" + month + ") to clipboard"; m.status != want {
		t.Fatalf("status %q, want %q", m.status, want)
	}
}

func TestChatClearMarkLeavesShowColdOff(t *testing.T) {
	dir, src := seedAliasVault(t)
	v := openVault(t, dir)
	ctx := context.Background()
	if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"room1@chatroom"}); err != nil {
		t.Fatal(err)
	}
	m := chatsModel(t, v, 100, 20)
	selectChat(t, m, "room1@chatroom")
	press(m, "c")
	if m.view.showCold {
		t.Fatalf("clearing an include mark should not flip showCold on; status=%q", m.status)
	}
	if strings.Contains(shownChats(m), "room1@chatroom") {
		t.Fatalf("room1@chatroom should have left the curated list: %s", shownChats(m))
	}
	if !strings.Contains(m.status, "cleared the mark of 1 chat") {
		t.Fatalf("status should report cleared mark, got %q", m.status)
	}
}
