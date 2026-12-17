package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// curateDrive feeds the desk (and, for a sync, the model) what cmd and what
// follows produce. The desk may be a standalone one (curateFixture), so its
// messages go to it directly.
func curateDrive(m *uiModel, s *curateScreen, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			curateDrive(m, s, c)
		}
	case curateLoadedMsg, curatePreviewMsg:
		next, _ := s.update(m, msg)
		curateDrive(m, s, next)
	case syncEventMsg, syncDoneMsg:
		_, next := m.Update(msg)
		curateDrive(m, s, next)
	}
}

func curateKey(m *uiModel, s *curateScreen, k tea.KeyPressMsg) {
	curateDrive(m, s, s.key(m, k))
}

func curatePress(m *uiModel, s *curateScreen, keys ...string) {
	for _, k := range keys {
		curateKey(m, s, key(k))
	}
}

// curateView is the desk at w × h without styles, and checks it fits.
func curateView(t *testing.T, m *uiModel, s *curateScreen, w, h int) string {
	t.Helper()
	out := s.view(m, w, h)
	rows := strings.Split(out, "\n")
	if len(rows) != h {
		t.Errorf("%d rows at %dx%d:\n%s", len(rows), w, h, ansi.Strip(out))
	}
	for i, r := range rows {
		if n := ansi.StringWidth(r); n > w {
			t.Errorf("row %d is %d wide at %dx%d: %q", i, n, w, h, ansi.Strip(r))
		}
	}
	return strings.ReplaceAll(ansi.Strip(out), "\u00a0", " ")
}

// curateFixture is testModel's vault on the curated preset: alice (direct,
// in through the track), bob excluded (a cold archive), and a group only
// in the chat list, offered 3 messages by a sync that left them out.
func curateFixture(t *testing.T) (*uiModel, *curateScreen) {
	t.Helper()
	m := testModel(t)
	ctx := context.Background()
	srcs, err := m.v.Sources(ctx)
	if err != nil || len(srcs) != 1 {
		t.Fatalf("sources %v, %v", srcs, err)
	}
	src := srcs[0]
	if err := m.v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if err := m.v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	run, err := m.v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local).Unix()
	var msgs []vault.Message
	for i := range 3 {
		msgs = append(msgs, vault.Message{ServerID: 900 + int64(i), LocalType: 1, Time: ts + int64(i), Sender: "carol", Content: []byte("group hi")})
	}
	if err := run.Messages(ctx, "room1@chatroom", msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	s := &curateScreen{}
	curateDrive(m, s, s.open(m))
	if !s.has() || len(s.chats) != 3 {
		t.Fatalf("desk did not load: has %v, %+v", s.has(), s.chats)
	}
	return m, s
}

func curateFind(s *curateScreen, chat string) *vault.ScopeChat {
	for i := range s.chats {
		if s.chats[i].Chat.Chat == chat {
			return &s.chats[i]
		}
	}
	return nil
}

func curateCursorTo(t *testing.T, m *uiModel, s *curateScreen, chat string) {
	t.Helper()
	for i, j := range s.shown {
		if s.chats[j].Chat.Chat == chat {
			curateDrive(m, s, s.move(m, i))
			return
		}
	}
	t.Fatalf("%s is not listed", chat)
}

func TestCurateFunnelAndGlyphs(t *testing.T) {
	m, s := curateFixture(t)
	// The wide list pane shows counts on the current pill only.
	got := curateView(t, m, s, 140, 24)
	for _, want := range []string{"[All 1/3]", "[Direct · all]", "[Group]", "● alice", "○ bob", "· room1@chatroom", "~3", "syncing", "paused", "off"} {
		if !strings.Contains(got, want) {
			t.Errorf("wide view lacks %q:\n%s", want, got)
		}
	}
	// Narrow, the list has the whole width.
	got = curateView(t, m, s, 95, 24)
	for _, want := range []string{"[All 1/3]", "[Direct · all 1/2]", "[Group 0/1]", "Syncing 1 / 3 · direct all"} {
		if !strings.Contains(got, want) {
			t.Errorf("narrow view lacks %q:\n%s", want, got)
		}
	}
	// No glyphs on category pills, no legend, no jargon.
	for _, gone := range []string{"●]", "○ 0", "◐", "◆", "◌", "cold archive", "Curated", "→ Sync"} {
		if strings.Contains(got, gone) {
			t.Errorf("narrow view still has %q:\n%s", gone, got)
		}
	}

	// Including the group turns it on and asks for a sync.
	curateCursorTo(t, m, s, "room1@chatroom")
	curatePress(m, s, "i")
	if c := curateFind(s, "room1@chatroom"); c == nil || !c.InScope || c.Mark != vault.MarkInclude {
		t.Fatalf("room after i: %+v", c)
	}
	if !strings.Contains(m.status, "turned on 1 chat") || !strings.Contains(m.status, "1 to sync (press s)") {
		t.Errorf("status after i: %q", m.status)
	}
	got = curateView(t, m, s, 95, 24)
	for _, want := range []string{"[Group 1/1]", "● room1@chatroom", "to sync", "Syncing 2 / 3 · direct all · 1 to sync (press s)"} {
		if !strings.Contains(got, want) {
			t.Errorf("narrow view after i lacks %q:\n%s", want, got)
		}
	}
	got = curateView(t, m, s, 140, 24)
	for _, want := range []string{"● Waiting to sync · press s", "space turns off", "Press s to pull its messages now.", "No local messages yet."} {
		if !strings.Contains(got, want) {
			t.Errorf("view after i lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "space turns it on") {
		t.Errorf("view after i contradicts itself with 'space turns it on':\n%s", got)
	}
}

func TestCurateDefaultsToFirstAccount(t *testing.T) {
	m := testModel(t)
	ctx := context.Background()
	qq, err := m.v.EnsureSource(ctx, "qq", "10001", "")
	if err != nil {
		t.Fatal(err)
	}
	settle(m, m.load())
	if !m.acct.multi() || m.acct.only != 0 {
		t.Fatalf("want two accounts, none picked: %+v", m.acct)
	}
	s := &curateScreen{}
	curateDrive(m, s, s.open(m))
	if !s.has() || s.src.Platform != "wechat" || len(s.chats) != 2 {
		t.Fatalf("two accounts, none picked: src %+v, %d chats", s.src, len(s.chats))
	}
	got := curateView(t, m, s, 120, 20)
	for _, want := range []string{"[WeChat 2/2]", "[QQ 0/0]", "alice"} {
		if !strings.Contains(got, want) {
			t.Fatalf("account pills lack %q:\n%s", want, got)
		}
	}

	// A switches the desk's own account only; switching drops the picks.
	ctrlA := tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	curateKey(m, s, ctrlA)
	if len(s.picked) == 0 {
		t.Fatal("ctrl+a picked nothing")
	}
	curateDrive(m, s, s.nextSource(m)) // A, routed by the shell
	if s.src.ID != qq.ID || len(s.chats) != 0 || len(s.picked) != 0 || m.acct.only != 0 {
		t.Fatalf("A on qq: src %+v, chats %d, picked %v, only %d", s.src, len(s.chats), s.picked, m.acct.only)
	}
	if got := curateView(t, m, s, 120, 20); !strings.Contains(got, "No chat known yet") {
		t.Fatalf("empty account:\n%s", got)
	}
	// A click on the WeChat pill goes back; the global filter never moves.
	resize(m, 120, 20)
	_, hits := s.accountPills(m, curateSplit(120).leftW-3)
	if len(hits) != 2 {
		t.Fatalf("account hits %v", hits)
	}
	curateDrive(m, s, s.mouse(m, mouseEvent{x: hits[0].X0 + 2, y: 1, click: true}))
	if s.src.Platform != "wechat" || m.acct.only != 0 {
		t.Fatalf("click on WeChat: src %+v, only %d", s.src, m.acct.only)
	}
	// A cycle of the global filter leaves the desk alone.
	m.acct.only = qq.ID
	curateDrive(m, s, s.open(m))
	if s.src.Platform != "wechat" {
		t.Fatalf("the global filter moved the desk: %+v", s.src)
	}
}

func TestCurateKeys(t *testing.T) {
	m, s := curateFixture(t)
	ctx := context.Background()

	// → shows the direct track, ← back to all.
	curateKey(m, s, tea.KeyPressMsg{Code: tea.KeyRight})
	if tr := s.track(); tr == nil || tr.Kind != "direct" || len(s.shown) != 2 {
		t.Fatalf("→: track %+v, shown %v", tr, s.shown)
	}
	curatePress(m, s, "]")
	if tr := s.track(); tr == nil || tr.Kind != "group" || len(s.shown) != 1 {
		t.Fatalf("]: track %+v, shown %v", tr, s.shown)
	}
	curatePress(m, s, "[")
	curateKey(m, s, tea.KeyPressMsg{Code: tea.KeyLeft})
	if s.trackAt != 0 || len(s.shown) != 3 {
		t.Fatalf("back to all: %d, %v", s.trackAt, s.shown)
	}

	// m on every category only says what to do.
	curatePress(m, s, "m")
	if !strings.Contains(m.status, "m switches one category") {
		t.Fatalf("m on all: %q", m.status)
	}

	// u: selected, then all again.
	for _, want := range []int{1, 3} {
		curatePress(m, s, "u")
		if len(s.shown) != want {
			t.Fatalf("slice %d: shown %d, want %d", s.slice, len(s.shown), want)
		}
	}
	if s.slice != sliceAll {
		t.Fatalf("u did not come back to all: %d", s.slice)
	}

	// space turns the chat under the cursor on and off in one step, with
	// no mark left over, and the cursor stays on it.
	curateCursorTo(t, m, s, "room1@chatroom")
	at := s.cursor
	curatePress(m, s, "space")
	if c := curateFind(s, "room1@chatroom"); !c.InScope || c.Mark != vault.MarkInclude || s.selected().Chat.Chat != "room1@chatroom" {
		t.Fatalf("space on the room: %+v, cursor %d (was %d)", c, s.cursor, at)
	}
	if !strings.Contains(m.status, "room1@chatroom turned on") {
		t.Errorf("status after space: %q", m.status)
	}
	curatePress(m, s, "space")
	if c := curateFind(s, "room1@chatroom"); c.InScope || c.Mark != "" || len(s.picked) != 0 {
		t.Fatalf("space again on the room: %+v, picked %v", c, s.picked)
	}
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "space")
	if c := curateFind(s, "alice"); c.InScope || c.Mark != vault.MarkExclude {
		t.Fatalf("space on alice: %+v", c)
	}
	curatePress(m, s, "space")
	if c := curateFind(s, "alice"); !c.InScope || c.Mark != "" {
		t.Fatalf("space again on alice: %+v", c)
	}
	// In the selected view a chat turned off leaves; the cursor rests near.
	curatePress(m, s, "u")
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "space")
	if len(s.shown) != 0 || s.cursor != 0 {
		t.Fatalf("selected view after space: shown %v, cursor %d", s.shown, s.cursor)
	}
	curatePress(m, s, "u")
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "space")
	if c := curateFind(s, "alice"); !c.InScope || c.Mark != "" {
		t.Fatalf("alice back on: %+v", c)
	}

	// ctrl+a picks all, again none; esc drops picks.
	ctrlA := tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
	curateKey(m, s, ctrlA)
	if len(s.picked) != 3 {
		t.Fatalf("ctrl+a: %v", s.picked)
	}
	curateKey(m, s, ctrlA)
	if len(s.picked) != 0 {
		t.Fatalf("ctrl+a again: %v", s.picked)
	}
	curateKey(m, s, ctrlA)
	curatePress(m, s, "esc")
	if len(s.picked) != 0 {
		t.Fatalf("esc kept picks: %v", s.picked)
	}

	// / filters by words AND, #tag by tag; esc clears it.
	src := s.src.ID
	tags := "work, family"
	if err := m.v.SetPref(ctx, src, "bob", vault.Pref{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	curatePress(m, s, "r")
	curatePress(m, s, "/", "#", "w", "o", "enter")
	if !s.typing(m) && (len(s.shown) != 1 || s.selected().Chat.Chat != "bob") {
		t.Fatalf("#wo: %v", s.shown)
	}
	curatePress(m, s, "/", " ", "a", "l")
	if len(s.shown) != 0 {
		t.Fatalf("#wo al matched %v", s.shown)
	}
	curatePress(m, s, "esc")
	if s.typing(m) || len(s.shown) != 3 {
		t.Fatalf("esc in the filter: typing %v, shown %v", s.typing(m), s.shown)
	}
	curatePress(m, s, "/", "r", "o", "o", "m", "enter", "esc")
	if s.query.Value() != "" || len(s.shown) != 3 {
		t.Fatalf("esc did not clear the filter: %q", s.query.Value())
	}

	// m on the group category sets it to all, and again back.
	curatePress(m, s, "]", "]")
	curatePress(m, s, "m")
	ss, err := m.v.SyncScope(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if ss.KindModes["group"] != vault.ScopeAll || !curateFind(s, "room1@chatroom").InScope {
		t.Fatalf("m on group: %+v", ss.KindModes)
	}
	if !strings.Contains(m.status, "group: every chat syncs") {
		t.Errorf("status after m: %q", m.status)
	}
	curatePress(m, s, "m")
	if ss, _ = m.v.SyncScope(ctx, src); ss.KindModes["group"] != "" {
		t.Fatalf("m again: %+v", ss.KindModes)
	}

	// P cycles direct all → all chats → manual → direct all.
	curatePress(m, s, "P")
	if ss, _ = m.v.SyncScope(ctx, src); ss.Mode != vault.ScopeAll || s.curated() != 2 || s.preset() != vault.ScopePresetFull {
		t.Fatalf("P: %+v, curated %d", ss, s.curated())
	}
	if !strings.Contains(m.status, "preset all chats") {
		t.Errorf("status after P: %q", m.status)
	}
	curatePress(m, s, "P")
	if ss, _ = m.v.SyncScope(ctx, src); ss.Mode != vault.ScopeSelected || len(ss.KindModes) != 0 || s.preset() != vault.ScopePresetPick {
		t.Fatalf("P to manual: %+v", ss)
	}
	if got := curateView(t, m, s, 95, 24); !strings.Contains(got, "· manual") {
		t.Errorf("summary lacks manual:\n%s", got)
	}
	curatePress(m, s, "P")
	if ss, _ = m.v.SyncScope(ctx, src); ss.Mode != vault.ScopeSelected || ss.KindModes["direct"] != vault.ScopeAll {
		t.Fatalf("P again: %+v", ss)
	}
	// From a custom scope P starts over at manual.
	curatePress(m, s, "m") // still on the group category
	if s.preset() != "" || !strings.Contains(curateView(t, m, s, 95, 24), "· custom") {
		t.Fatalf("custom: preset %q", s.preset())
	}
	curatePress(m, s, "P")
	if s.preset() != vault.ScopePresetPick {
		t.Fatalf("P from custom: %q", s.preset())
	}
	curatePress(m, s, "P")

	// x and c mark the picked chats, else the one under the cursor.
	curatePress(m, s, "[", "[", "g")
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "x")
	if c := curateFind(s, "alice"); c.InScope || c.Mark != vault.MarkExclude {
		t.Fatalf("alice after x: %+v", c)
	}
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "c")
	if c := curateFind(s, "alice"); !c.InScope || c.Mark != "" {
		t.Fatalf("alice after c: %+v", c)
	}
	if ss, _ = m.v.SyncScope(ctx, src); ss.Exclude["alice"] {
		t.Fatalf("c left the mark: %+v", ss)
	}
}

func TestCurateEditPrefs(t *testing.T) {
	m, s := curateFixture(t)
	ctx := context.Background()
	curateCursorTo(t, m, s, "room1@chatroom")
	curatePress(m, s, "f")
	if !s.typing(m) || s.editFor != "folder" {
		t.Fatal("f did not start the folder edit")
	}
	for _, r := range "/Fam/" {
		curatePress(m, s, string(r))
	}
	curatePress(m, s, "enter")
	if c := curateFind(s, "room1@chatroom"); c.Folder != "Fam" || s.typing(m) {
		t.Fatalf("folder after f: %+v", c)
	}
	if !strings.Contains(m.status, "saved for room1@chatroom") {
		t.Errorf("status after f: %q", m.status)
	}
	curatePress(m, s, "t", "x", ",", "y", "enter")
	if c := curateFind(s, "room1@chatroom"); strings.Join(c.Tags, ",") != "x,y" {
		t.Fatalf("tags: %+v", c.Tags)
	}
	curatePress(m, s, "N", "z", "esc")
	if c := curateFind(s, "room1@chatroom"); c.Note != "" || s.typing(m) {
		t.Fatalf("esc saved the note: %+v", c)
	}
	// hidden is never touched.
	chats, err := m.v.Chats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.Hidden {
			t.Fatalf("%s was hidden", c.Chat)
		}
	}
}

func TestCurateCard(t *testing.T) {
	m, s := curateFixture(t)
	curateCursorTo(t, m, s, "alice")
	got := curateView(t, m, s, 140, 24)
	for _, want := range []string{"● Syncing (all direct)", "space turns off", "Recent messages", "hi from alice"} {
		if !strings.Contains(got, want) {
			t.Errorf("alice's card lacks %q:\n%s", want, got)
		}
	}
	curateCursorTo(t, m, s, "bob")
	got = curateView(t, m, s, 140, 24)
	for _, want := range []string{"○ Paused · 1 local message kept", "space turns on", "hi from bob"} {
		if !strings.Contains(got, want) {
			t.Errorf("bob's card lacks %q:\n%s", want, got)
		}
	}
	curateCursorTo(t, m, s, "room1@chatroom")
	got = curateView(t, m, s, 140, 24)
	for _, want := range []string{"· Not syncing · ~3 messages in app", "space turns on", "No local messages yet"} {
		if !strings.Contains(got, want) {
			t.Errorf("room's card lacks %q:\n%s", want, got)
		}
	}
	if s.pv.chat != "" {
		t.Errorf("a catalog-only chat read a preview: %+v", s.pv)
	}

	// A preview overtaken by a move is dropped.
	curateCursorTo(t, m, s, "alice")
	s.pv = curatePreview{}
	stale := s.loadPreview(m)
	curateCursorTo(t, m, s, "bob")
	curateDrive(m, s, stale)
	if s.pv.chat != "bob" || len(s.pv.msgs) != 1 || !strings.Contains(s.pv.msgs[0].Text, "bob") {
		t.Fatalf("stale preview shown: %+v", s.pv)
	}

	// Chinese.
	m.loc = newLoc("zh_CN.UTF-8")
	curateCursorTo(t, m, s, "room1@chatroom")
	got = curateView(t, m, s, 140, 24) + curateView(t, m, s, 95, 24)
	for _, want := range []string{"策展", "已选 1 / 3 · 单聊全选", "· 未选 · 应用内约 3 条", "space 开启同步", "[群聊 0/1]", "[单聊·全选 1/2]", "约 3 条", "未选", "同步中", "已停"} {
		if !strings.Contains(got, want) {
			t.Errorf("zh view lacks %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"策展台", "人工精选", "随轨道纳入", "轨道模式", "切片", "待补全", "范围外·保留"} {
		if strings.Contains(got, gone) {
			t.Errorf("zh view still has %q:\n%s", gone, got)
		}
	}
}

func TestCurateHooksAndTargets(t *testing.T) {
	m, s := curateFixture(t)
	picked, filtered, n := s.exportTargets()
	if len(picked) != 0 || len(filtered) != 3 || n != 1 {
		t.Fatalf("targets: %v %v %d", picked, filtered, n)
	}
	s.picked = map[string]bool{"bob": true} // as ctrl+a after a search
	curatePress(m, s, "]")                  // direct: alice and bob
	picked, filtered, _ = s.exportTargets()
	if len(picked) != 1 || picked[0] != (export.ChatRef{SourceID: s.src.ID, Chat: "bob"}) || len(filtered) != 2 {
		t.Fatalf("targets on direct: %v %v", picked, filtered)
	}

	// E without a hook does nothing; with one it gets the targets.
	if cmd := s.key(m, key("E")); cmd != nil {
		t.Fatal("E without a hook returned a command")
	}
	var gotN int
	var gotPicked []export.ChatRef
	s.onExport = func(_ *uiModel, p, _ []export.ChatRef, n int) tea.Cmd { gotPicked, gotN = p, n; return nil }
	curatePress(m, s, "E")
	if len(gotPicked) != 1 || gotN != 1 {
		t.Fatalf("onExport got %v, %d", gotPicked, gotN)
	}

	// enter opens a chat with messages; on a catalog-only one it shows the card.
	var opened string
	s.onOpenChat = func(_ *uiModel, c vault.Chat) tea.Cmd { opened = c.Chat; return nil }
	curateCursorTo(t, m, s, "alice")
	curatePress(m, s, "enter")
	if opened != "alice" || s.card {
		t.Fatalf("enter on alice: opened %q, card %v", opened, s.card)
	}
	curatePress(m, s, "[")
	curateCursorTo(t, m, s, "room1@chatroom")
	opened = ""
	curatePress(m, s, "enter")
	if opened != "" || !s.card {
		t.Fatalf("enter on the room: opened %q, card %v", opened, s.card)
	}
	// esc drops the picks first, then leaves the card.
	curatePress(m, s, "esc")
	if len(s.picked) != 0 || !s.card {
		t.Fatalf("first esc: picked %v, card %v", s.picked, s.card)
	}
	curatePress(m, s, "esc")
	if s.card {
		t.Fatal("second esc kept the card")
	}
}

func TestCurateMouse(t *testing.T) {
	m, s := curateFixture(t)
	resize(m, 140, 24)
	sp := curateSplit(140)
	if !sp.wide {
		t.Fatal("140 is not wide")
	}
	_, hits := s.funnel(m, sp.leftW-3)
	if len(hits) < 3 {
		t.Fatalf("funnel hits %v", hits)
	}
	// Click the group pill.
	curateDrive(m, s, s.mouse(m, mouseEvent{x: hits[2].X0 + 2, y: 1, click: true}))
	if tr := s.track(); tr == nil || tr.Kind != "group" {
		t.Fatalf("click on the group pill: %+v", tr)
	}
	curateDrive(m, s, s.mouse(m, mouseEvent{x: hits[0].X0 + 2, y: 1, click: true}))
	if s.trackAt != 0 {
		t.Fatal("click on All did not show every track")
	}
	// The slice line cycles the slice.
	curateDrive(m, s, s.mouse(m, mouseEvent{x: 5, y: 3, click: true}))
	if s.slice != sliceActive {
		t.Fatalf("click on the slice: %d", s.slice)
	}
	curatePress(m, s, "u")
	// Rows: a click moves, a click on the cursor row toggles like space.
	row := 1 + s.headerLines(m) + 2
	curateDrive(m, s, s.mouse(m, mouseEvent{x: 5, y: row, click: true}))
	if c := s.selected(); s.cursor != 2 || c.Chat.Chat != "bob" || c.InScope {
		t.Fatalf("click on row 2: cursor %d, %+v", s.cursor, c)
	}
	curateDrive(m, s, s.mouse(m, mouseEvent{x: 5, y: row, click: true}))
	if c := s.selected(); c == nil || c.Chat.Chat != "bob" || !c.InScope || c.Mark != "" || len(s.picked) != 0 {
		t.Fatalf("second click did not turn bob on: %+v, picked %v", c, s.picked)
	}
	curateDrive(m, s, s.mouse(m, mouseEvent{x: 5, y: row, wheel: -1}))
	if s.cursor != 0 {
		t.Fatalf("wheel: cursor %d", s.cursor)
	}
	// A click on the card focuses it.
	curateDrive(m, s, s.mouse(m, mouseEvent{x: sp.leftW + 3, y: 5, click: true}))
	if !s.card {
		t.Fatal("click on the card did not focus it")
	}
}

func TestCurateFitsEverySize(t *testing.T) {
	m, s := curateFixture(t)
	for _, zh := range []bool{false, true} {
		m.loc = newLoc("en_US.UTF-8")
		if zh {
			m.loc = newLoc("zh_CN.UTF-8")
		}
		for _, detailed := range []bool{false, true} {
			m.detailed = detailed
			for _, size := range [][2]int{{160, 40}, {120, 24}, {96, 24}, {95, 20}, {80, 20}, {60, 16}, {44, 12}, {20, 8}} {
				resize(m, size[0], size[1])
				h := m.bodyHeight()
				s.card = false
				got := curateView(t, m, s, size[0], h)
				if size[0] >= 60 && h >= 8 && !strings.Contains(got, "alice") {
					t.Errorf("%v %dx%d lacks alice:\n%s", zh, size[0], h, got)
				}
				s.card = true
				curateView(t, m, s, size[0], h)
				if len(s.help(m)) == 0 {
					t.Error("no help")
				}
			}
		}
	}
	if g := s.guide(m.loc); len(g.Keys) == 0 || g.Title == "" {
		t.Errorf("guide: %+v", g)
	}
}

func TestCurateCatalogSync(t *testing.T) {
	m, s := curateFixture(t)
	var got []pipeline.Options
	old := tuiSync
	t.Cleanup(func() { tuiSync = old })
	tuiSync = func(_ context.Context, _ *vault.Vault, opt pipeline.Options, _ func(pipeline.Event)) (*pipeline.Report, error) {
		got = append(got, opt)
		return &pipeline.Report{}, nil
	}
	curatePress(m, s, "C")
	if len(got) != 1 || !got[0].Catalog || got[0].Account != "acct" || got[0].Platform != "wechat" {
		t.Fatalf("C ran %+v", got)
	}
}

// TestUICurateTab drives the desk as the first tab of the shell: what the
// retired Scope screen's tests covered (marks keep history, the empty
// vault's hint) through the model's own key and message routing.
func TestUICurateTab(t *testing.T) {
	m := testModel(t)
	m = newUIModel(m.ctx, m.cfg, m.v) // a fresh shell: testModel starts on Chats
	resize(m, 120, 24)
	settle(m, m.Init())
	s := m.curate()
	if m.active != scrCurate || !s.has() || len(s.chats) != 2 {
		t.Fatalf("first tab: active %d, has %v, %+v", m.active, s.has(), s.chats)
	}
	if got := plain(m); !strings.Contains(got, "1 Curate") || !strings.Contains(got, "2 Chats") {
		t.Fatalf("navigation:\n%s", got)
	}

	// x pauses alice: her message stays, the status says so.
	curateCursorTo(t, m, s, "alice")
	press(m, "x")
	sc, err := m.v.SyncScope(context.Background(), s.src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Exclude["alice"] || sc.InScope("alice", "") {
		t.Fatalf("scope after x: %+v", sc)
	}
	if !strings.Contains(m.status, "turned off 1 chat · 1 local message kept") {
		t.Fatalf("status after x: %q", m.status)
	}

	// E opens the export drawer over the desk; esc closes it.
	press(m, "E")
	if !m.xd.active() || !strings.Contains(plain(m), "enter export") {
		t.Fatalf("E did not open the drawer:\n%s", plain(m))
	}
	press(m, "esc")
	if m.xd.active() {
		t.Fatal("esc did not close the drawer")
	}

	// 2 shows Chats; a sync done reloads the desk without leaving it.
	press(m, "2")
	if m.active != scrChats {
		t.Fatalf("2 showed tab %d", m.active)
	}
}

func TestUICurateEmptyVault(t *testing.T) {
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	m := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	resize(m, 100, 20)
	settle(m, m.Init())
	if got := plain(m); m.active != scrCurate || !strings.Contains(got, "no account yet") || !strings.Contains(got, "C stores the contacts") {
		t.Fatalf("empty vault desk:\n%s", got)
	}
}

func TestCurateCardSelfLabelAndWrapping(t *testing.T) {
	m, s := curateFixture(t)
	ctx := context.Background()
	if _, err := m.v.DB.ExecContext(ctx, `UPDATE sources SET self = ? WHERE id = ?`, "wxid_self", s.src.ID); err != nil {
		t.Fatal(err)
	}
	src := s.src
	src.Self = "wxid_self"
	run, err := m.v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 2, 12, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "alice", []vault.Message{
		{ServerID: 99, LocalType: 1, Time: t0, Sender: "wxid_self", Content: []byte("reply from self")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	curateDrive(m, s, s.reload(m))

	// Self sender renders as "me:" rather than the raw account ID.
	curateCursorTo(t, m, s, "alice")
	got := curateView(t, m, s, 116, 28)
	if !strings.Contains(got, "me: reply from self") || strings.Contains(got, "wxid_self:") {
		t.Errorf("card should render self sender as me:\n%s", got)
	}

	// At 116 columns the paused verdict and the list's state column stay
	// intact.
	curateCursorTo(t, m, s, "bob")
	got = curateView(t, m, s, 116, 28)
	if !strings.Contains(got, "○ Paused · 1 local message kept") {
		t.Errorf("116-col card truncated the paused verdict:\n%s", got)
	}
	if !strings.Contains(got, "paused") {
		t.Errorf("116-col list truncated paused:\n%s", got)
	}
}
