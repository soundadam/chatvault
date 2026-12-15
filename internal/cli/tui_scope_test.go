package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

func scopeScr(m *uiModel) *scopeScreen { return m.screens[scrScope].(*scopeScreen) }

func scopeNow(t *testing.T, m *uiModel) *vault.SyncScope {
	t.Helper()
	s, err := m.v.SyncScope(context.Background(), scopeScr(m).src.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestUIScopeScreen(t *testing.T) {
	m := testModel(t)
	ctx := context.Background()
	resize(m, 120, 24)
	press(m, "5")
	s := scopeScr(m)
	if m.active != scrScope || !s.has() || len(s.chats) != 2 || s.selected().Chat.Chat != "alice" {
		t.Fatalf("scope screen: active %d, %+v", m.active, s.chats)
	}
	if got := plain(m); !strings.Contains(got, "mode all") || !strings.Contains(got, "2 known · 2 in scope · 0 marked") || !strings.Contains(got, "bob") {
		t.Fatalf("scope view:\n%s", got)
	}

	// Pick alice, exclude her: her message stays, and the screen says so.
	press(m, "space")
	if !s.picked["alice"] || s.selected().Chat.Chat != "bob" {
		t.Fatalf("space did not pick alice and move on: %v", s.picked)
	}
	press(m, "x")
	if sc := scopeNow(t, m); !sc.Exclude["alice"] || sc.InScope("alice", "") || !sc.InScope("bob", "") {
		t.Fatalf("scope after x: %+v", sc)
	}
	if !strings.Contains(m.status, "excluded 1 chat") || !strings.Contains(m.status, "keeps the 1 message") || len(s.picked) != 0 {
		t.Fatalf("status after x: %q, picked %v", m.status, s.picked)
	}
	if got := plain(m); !strings.Contains(got, "out·kept") || !strings.Contains(got, "1 msg kept") {
		t.Fatalf("quiet view after x:\n%s", got)
	}
	m.detailed = true
	if got := plain(m); !strings.Contains(got, "out·kept") || !strings.Contains(got, "keeps 1 message of 1 out-of-scope chat (append-only)") {
		t.Fatalf("view after x:\n%s", got)
	}

	// m switches to selected; with nothing included the screen warns.
	press(m, "m")
	if sc := scopeNow(t, m); sc.Mode != vault.ScopeSelected {
		t.Fatalf("mode after m: %+v", sc)
	}
	if got := plain(m); !strings.Contains(got, "mode selected") || !strings.Contains(got, "nothing is included") {
		t.Fatalf("view in mode selected:\n%s", got)
	}

	// / narrows the list; i includes the chat under the cursor.
	press(m, "/")
	if !m.typing() {
		t.Fatal("/ did not focus the filter")
	}
	for _, k := range []string{"b", "o", "b", "enter"} {
		press(m, k)
	}
	if len(s.shown) != 1 || s.selected().Chat.Chat != "bob" {
		t.Fatalf("filter bob: %v", s.shown)
	}
	press(m, "i")
	if sc := scopeNow(t, m); !sc.Include["bob"] || !sc.InScope("bob", "") || sc.InScope("alice", "") {
		t.Fatalf("scope after i: %+v", sc)
	}
	press(m, "esc")
	if len(s.shown) != 2 {
		t.Fatalf("esc kept the filter: %v", s.shown)
	}

	// a picks both, c clears both marks.
	press(m, "a")
	if len(s.picked) != 2 {
		t.Fatalf("a picked %v", s.picked)
	}
	press(m, "c")
	if sc := scopeNow(t, m); len(sc.Include)+len(sc.Exclude) != 0 {
		t.Fatalf("scope after c: %+v", sc)
	}

	// A sync while alice is out of scope leaves her new message out; including
	// her shows the backfill the next sync does.
	run, err := m.v.BeginRun(ctx, s.src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 3, 9, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "alice", []vault.Message{{ServerID: 77, LocalType: 1, Time: ts, Sender: "alice", Content: []byte("missed")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	press(m, "r")
	press(m, "g")
	if s.selected().Chat.Chat != "alice" || scopeState(s.selected()) != "out·kept" {
		t.Fatalf("alice after the sync: %+v", s.selected())
	}
	press(m, "i")
	if !strings.Contains(m.status, "backfill 1 chat") || scopeState(s.selected()) != "backfill" {
		t.Fatalf("status after including alice: %q, %+v", m.status, s.selected())
	}
	if got := plain(m); !strings.Contains(got, "next sync reads the account again to backfill 1 chat") {
		t.Fatalf("view with a backfill:\n%s", got)
	}
	m.detailed = false
	if got := plain(m); !strings.Contains(got, "backfill 1 · 1 msg kept") || strings.Contains(got, "append-only") || s.headerLines(m) != 3 {
		t.Fatalf("quiet view with a backfill:\n%s", got)
	}
	m.detailed = true

	// C syncs the chat list only, of this account.
	var got []pipeline.Options
	old := tuiSync
	t.Cleanup(func() { tuiSync = old })
	tuiSync = func(_ context.Context, _ *vault.Vault, opt pipeline.Options, _ func(pipeline.Event)) (*pipeline.Report, error) {
		got = append(got, opt)
		return &pipeline.Report{}, nil
	}
	_, cmd := m.Update(key("C"))
	scopeDrive(m, cmd)
	if len(got) != 1 || !got[0].Catalog || got[0].Account != "acct" || got[0].Platform != "wechat" {
		t.Fatalf("C ran %+v", got)
	}

	// Narrow screens still fit.
	for _, size := range [][2]int{{60, 16}, {44, 12}, {20, 8}} {
		resize(m, size[0], size[1])
		checkFits(t, m)
	}
	resize(m, 120, 24)

	// With two accounts the scope waits for A to pick one.
	if _, err := m.v.EnsureSource(ctx, "qq", "10001", ""); err != nil {
		t.Fatal(err)
	}
	settle(m, m.load())
	press(m, "r")
	if s.has() || !strings.Contains(plain(m), "A picks the account") {
		t.Fatalf("two accounts, none picked:\n%s", plain(m))
	}
	press(m, "A")
	if !s.has() || !strings.Contains(plain(m), "Scope · ") {
		t.Fatalf("A did not pick an account:\n%s", plain(m))
	}
}

// scopeDrive feeds the model what cmd and what follows produce, a sync's
// messages included.
func scopeDrive(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			scopeDrive(m, c)
		}
	case syncEventMsg, syncDoneMsg, loadedMsg, scopeLoadedMsg:
		_, next := m.Update(msg)
		scopeDrive(m, next)
	}
}

func TestUIScopeEmptyVault(t *testing.T) {
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	m := newUIModel(context.Background(), &App{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	resize(m, 100, 20)
	press(m, "5")
	if got := plain(m); !strings.Contains(got, "no account yet") || !strings.Contains(got, "C stores the contacts") {
		t.Fatalf("empty vault scope:\n%s", got)
	}
}
