package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
)

// seedSearchUI adds to testModel's vault a group with a busy August (the
// 发票 message in its middle) and a quieter September, and a hidden chat
// that mentions 发票 too.
func seedSearchUI(t *testing.T, m *uiModel) {
	t.Helper()
	ctx := context.Background()
	v := m.v
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	aug := time.Date(2026, 8, 15, 8, 0, 0, 0, time.Local).Unix()
	var msgs []vault.Message
	for i := range 80 {
		text := fmt.Sprintf("filler %d", i)
		if i == 40 {
			text = "发票 for Q3 please"
		}
		msgs = append(msgs, vault.Message{ServerID: 9000 + int64(i), LocalType: 1, Time: aug + int64(i)*60,
			Sender: "bob", Content: []byte("bob:\n" + text)})
	}
	sep := time.Date(2026, 9, 3, 8, 0, 0, 0, time.Local).Unix()
	for i := range 5 {
		msgs = append(msgs, vault.Message{ServerID: 9500 + int64(i), LocalType: 1, Time: sep + int64(i)*60,
			Sender: "bob", Content: []byte(fmt.Sprintf("bob:\nseptember %d", i))})
	}
	if err := run.Messages(ctx, "room@chatroom", msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "carol", []vault.Message{{ServerID: 9900, LocalType: 1, Time: sep, Sender: "carol",
		Content: []byte("carol's 发票")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	hidden := true
	if err := v.SetPref(ctx, src.ID, "carol", vault.Pref{Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	settle(m, m.load())
}

func fastSearch(t *testing.T) {
	old := searchDelay
	searchDelay = time.Millisecond
	t.Cleanup(func() { searchDelay = old })
}

func typeIn(m *uiModel, s string) {
	for _, r := range s {
		press(m, string(r))
	}
}

func searchOf(m *uiModel) *searchScreen { return m.screens[scrSearch].(*searchScreen) }

func TestUISearchFindsFiltersAndJumps(t *testing.T) {
	fastSearch(t)
	m := testModel(t)
	seedSearchUI(t, m)
	resize(m, 120, 30)
	s := searchOf(m)

	// ctrl+k opens Search with the input taking the keys; digits type.
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	settle(m, cmd)
	if m.active != scrSearch || !m.typing() {
		t.Fatalf("ctrl+k: screen %d typing %v", m.active, m.typing())
	}
	typeIn(m, "发票") // two runes: found without the trigram index
	if m.active != scrSearch || len(s.hits) != 1 || s.hits[0].Chat != "room@chatroom" {
		t.Fatalf("发票: %+v", s.hits)
	}
	got := plain(m)
	for _, want := range []string{"1 found", "发票 for Q3 please", "2026-08-15 Sat", "filler 39", "filler 41"} {
		if !strings.Contains(got, want) {
			t.Fatalf("search screen lacks %q:\n%s", want, got)
		}
	}
	checkFits(t, m)

	// Filters run the search again: hidden chats, then chat kinds.
	press(m, "esc")
	if m.typing() {
		t.Fatal("esc left the input the keys")
	}
	press(m, "H")
	if len(s.hits) != 2 || !s.hits[0].Hidden {
		t.Fatalf("with hidden: %+v", s.hits)
	}
	press(m, "c") // direct
	if len(s.hits) != 1 || s.hits[0].Chat != "carol" {
		t.Fatalf("direct, with hidden: %+v", s.hits)
	}
	press(m, "H")
	if len(s.hits) != 0 || !strings.Contains(plain(m), "No messages match") {
		t.Fatalf("direct, no hidden: %+v\n%s", s.hits, plain(m))
	}
	press(m, "c") // group
	if len(s.hits) != 1 {
		t.Fatalf("group: %+v", s.hits)
	}

	// A result overtaken by a newer search is dropped.
	m.Update(searchResultMsg{seq: s.seq - 1, hits: nil})
	if len(s.hits) != 1 {
		t.Fatal("a stale result replaced the hits")
	}

	// enter opens the hit in Chats at its month, scrolled to it and marked.
	press(m, "enter")
	if m.active != scrChats || m.mode != modeChat || m.chat == nil || m.chat.Chat != "room@chatroom" {
		t.Fatalf("jump: screen %d mode %v chat %+v", m.active, m.mode, m.chat)
	}
	if mo := m.months[m.month].Month.Format("2006-01"); mo != "2026-08" || len(m.months) != 2 {
		t.Fatalf("jump opened %s of %d months", mo, len(m.months))
	}
	if c := m.selected(); c == nil || c.Chat != "room@chatroom" {
		t.Fatalf("list cursor on %+v", c)
	}
	from, to := m.hitRows()
	if m.hit == 0 || from < m.scroll || to > m.scroll+m.bodyRows() {
		t.Fatalf("hit rows [%d,%d) not in view from %d (%d rows)", from, to, m.scroll, m.bodyRows())
	}
	if m.scroll == 0 || m.scroll == m.maxScroll() {
		t.Fatalf("scroll %d of %d: not moved to the hit", m.scroll, m.maxScroll())
	}
	if got := plain(m); !strings.Contains(got, "发票 for Q3 please") || !strings.Contains(got, "2026-08") {
		t.Fatalf("reader after the jump:\n%s", got)
	}
	// Leaving the month drops the mark.
	press(m, "]")
	if m.hit != 0 || m.months[m.month].Month.Format("2006-01") != "2026-09" {
		t.Fatalf("next month: hit %d month %d", m.hit, m.month)
	}
}

func TestUISearchJumpsIntoHiddenChatNarrow(t *testing.T) {
	fastSearch(t)
	m := testModel(t)
	seedSearchUI(t, m)
	resize(m, 80, 20)
	press(m, "5")
	if m.active != scrSearch || !m.typing() {
		t.Fatalf("4: screen %d typing %v", m.active, m.typing())
	}
	typeIn(m, "carol's")
	press(m, "enter")
	s := searchOf(m)
	if len(s.hits) != 0 {
		t.Fatalf("hidden chat found without H: %+v", s.hits)
	}
	press(m, "H")
	if len(s.hits) != 1 {
		t.Fatalf("H: %+v", s.hits)
	}
	if got := plain(m); strings.Contains(got, "╮╭") {
		t.Fatalf("narrow search shows the preview:\n%s", got)
	}
	checkFits(t, m)
	press(m, "enter")
	if m.active != scrChats || m.chat == nil || m.chat.Chat != "carol" || !m.view.hidden {
		t.Fatalf("jump to hidden: screen %d chat %+v hidden %v", m.active, m.chat, m.view.hidden)
	}
	if c := m.selected(); c == nil || c.Chat != "carol" {
		t.Fatalf("list cursor on %+v", c)
	}
	if got := plain(m); !strings.Contains(got, "carol's 发票") {
		t.Fatalf("narrow reader after the jump:\n%s", got)
	}
	checkFits(t, m)
}

func TestUISearchMouseAndTyping(t *testing.T) {
	fastSearch(t)
	m := testModel(t)
	seedSearchUI(t, m)
	resize(m, 120, 30)
	press(m, "5")
	typeIn(m, "filler 1") // trigram AND a short term: 1, 10-19, 21, ..., 71
	s := searchOf(m)
	if len(s.hits) != 17 {
		t.Fatalf("filler 1: %d hits", len(s.hits))
	}
	// Backspace searches again.
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	settle(m, cmd)
	if len(s.hits) != 79 { // all but the 发票 message
		t.Fatalf("filler: %d hits", len(s.hits))
	}
	// Click the third hit, then again to open it.
	row := kit.NavHeight + 1 + searchHead + 2 // nav, border, input and status, then the third hit
	click(m, 5, row)
	if m.typing() || s.cursor != 2 || s.pv.id != s.hits[2].MessageID {
		t.Fatalf("click: typing %v cursor %d preview %d", m.typing(), s.cursor, s.pv.id)
	}
	click(m, 5, row)
	if m.active != scrChats || m.hit == 0 {
		t.Fatalf("second click: screen %d hit %d", m.active, m.hit)
	}
	if l := m.lines[m.hit-1]; !strings.Contains(l, "filler 77") { // newest first: 79, 78, 77
		t.Fatalf("the marked line is %q", l)
	}
}

func TestUISearchBackfillsInBackground(t *testing.T) {
	fastSearch(t)
	m := testModel(t)
	seedSearchUI(t, m)
	ctx := context.Background()
	// As a vault from before the index: empty, the backfill not started.
	if _, err := m.v.DB.ExecContext(ctx, "DELETE FROM messages_fts"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.v.DB.ExecContext(ctx, "UPDATE search_state SET upto = 0, complete = 0"); err != nil {
		t.Fatal(err)
	}
	s := searchOf(m)
	cmd := m.indexSearch()
	if !s.indexing || m.indexSearch() != nil {
		t.Fatal("not indexing, or indexing twice")
	}
	settle(m, cmd)
	if s.indexing || s.idxErr != nil {
		t.Fatalf("indexing %v err %v", s.indexing, s.idxErr)
	}
	if ok, err := m.v.SearchIndexComplete(ctx); err != nil || !ok {
		t.Fatalf("index complete %v %v", ok, err)
	}
	press(m, "5")
	typeIn(m, "please")
	if len(s.hits) != 1 {
		t.Fatalf("after the backfill: %+v", s.hits)
	}
}

func TestUIMediaSearch(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	resize(m, 120, 24)
	press(m, "4")
	ms := m.screens[scrMedia].(*mediaScreen)
	all := len(ms.items)
	press(m, "/")
	if !m.typing() {
		t.Fatal("/ did not focus the search")
	}
	typeIn(m, "missing")
	if m.active != scrMedia || len(ms.items) != 1 || ms.items[0].Filename != "missing.docx" {
		t.Fatalf("missing: %+v", ms.items)
	}
	if got := plain(m); !strings.Contains(got, "/ missing") {
		t.Fatalf("media search line:\n%s", got)
	}
	press(m, "enter")
	if m.typing() || len(ms.items) != 1 {
		t.Fatal("enter did not keep the search")
	}
	press(m, "esc")
	if len(ms.items) != all {
		t.Fatalf("esc: %d items, want %d", len(ms.items), all)
	}
	press(m, "/")
	typeIn(m, "alice")
	if len(ms.items) != all {
		t.Fatalf("by chat: %d items, want %d", len(ms.items), all)
	}
	press(m, "esc")
	if m.typing() || len(ms.items) != all {
		t.Fatal("esc in the search did not clear it")
	}
}

func TestSearchColdArchiveToggle(t *testing.T) {
	fastSearch(t)
	m := testModel(t)
	seedSearchUI(t, m)
	resize(m, 120, 30)
	s := searchOf(m)
	ctx := context.Background()
	src, err := m.v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"room@chatroom"}); err != nil {
		t.Fatal(err)
	}
	press(m, "5") // the input has the keys
	typeIn(m, "发票")
	if len(s.hits) != 0 || !s.coldHas {
		t.Fatalf("curated search %q: %d hits, coldHas %v", s.input.Value(), len(s.hits), s.coldHas)
	}
	if got := folded(plain(m)); !strings.Contains(got, "paused chats have some: V shows them") || !strings.Contains(got, "V paused") {
		t.Fatalf("curated search screen:\n%s", plain(m))
	}
	curated := s.request(m)
	press(m, "esc")
	if m.typing() {
		t.Fatal("esc left the input the keys")
	}
	press(m, "V")
	if !s.showCold || s.request(m) == curated {
		t.Fatalf("V: showCold %v, request %q unchanged", s.showCold, curated)
	}
	if len(s.hits) != 1 || s.hits[0].Chat != "room@chatroom" || s.coldHas {
		t.Fatalf("cold search: %+v coldHas %v", s.hits, s.coldHas)
	}
	if got := plain(m); !strings.Contains(got, "V hide paused") {
		t.Fatalf("cold search status:\n%s", got)
	}
	if g := sectionText(s.guide(m.loc)); !strings.Contains(g, "V: search the chats being synced") {
		t.Fatalf("guide lacks V: %s", g)
	}
	checkFits(t, m)
	press(m, "V")
	if s.showCold || len(s.hits) != 0 || s.request(m) != curated {
		t.Fatalf("V again: showCold %v, %d hits", s.showCold, len(s.hits))
	}
}
