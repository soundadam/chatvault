package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/vault"
)

// TestModel drives the screens without a terminal. It is for tests of other
// packages only (internal/cli's end-to-end tests run commands and the screens
// on one vault); nothing in the program uses it. Tests in this package work
// on uiModel directly.
type TestModel struct {
	t TestingT
	m *uiModel
}

// TestingT is the part of *testing.T the harness needs, so that the program
// does not link package testing.
type TestingT interface {
	Helper()
	Fatalf(format string, args ...any)
	Cleanup(func())
}

// NewTestModel opens the screens on v at w × h cells and runs what they load
// first. Until the test ends nothing in this package looks at this machine's
// apps or helper tools, and Search does not wait for typing to pause.
func NewTestModel(ctx context.Context, t TestingT, cfg Config, v *vault.Vault, w, h int) *TestModel {
	t.Helper()
	inspect, setup, probe, clean, delay := inspectPlatforms, startPlatformSetup, probeHelperTools, cleanHelperTool, searchDelay
	t.Cleanup(func() {
		inspectPlatforms, startPlatformSetup, probeHelperTools, cleanHelperTool, searchDelay = inspect, setup, probe, clean, delay
	})
	inspectPlatforms = func(context.Context, *vault.Vault) []PlatformOverview { return nil }
	startPlatformSetup = func(context.Context, Config, string, string) tea.Cmd { return nil }
	probeHelperTools = func(context.Context) []StorageEntry { return nil }
	cleanHelperTool = func(_ context.Context, id string) CleanResult { return CleanResult{ID: id} }
	searchDelay = time.Millisecond

	tm := &TestModel{t: t, m: newUIModel(ctx, cfg, v)}
	tm.Drive(tm.Send(tea.WindowSizeMsg{Width: w, Height: h}))
	tm.Drive(tm.m.Init())
	return tm
}

// TestKey is the press of k: enter, esc, tab, shift+tab or one character.
func TestKey(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

// Send hands msg to the screens and returns the command they answer with,
// not run.
func (tm *TestModel) Send(msg tea.Msg) tea.Cmd {
	_, cmd := tm.m.Update(msg)
	return cmd
}

// Drive runs cmd and feeds the screens every message it and what follows
// produce: their loads, a sync's progress and outcome, and the export
// drawer's outcomes. Ticks and other repeating messages are dropped so it
// ends.
func (tm *TestModel) Drive(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			tm.Drive(c)
		}
	case loadedMsg, monthMsg, revealMsg, mediaLoadedMsg, contactsLoadedMsg, contactDetailMsg,
		searchTickMsg, searchResultMsg, searchPreviewMsg, searchIndexMsg, searchIndexDoneMsg,
		curateLoadedMsg, curatePreviewMsg, sourcesLoadedMsg, storageLoadedMsg,
		syncEventMsg, syncDoneMsg, exportDrawerRanMsg, exportDrawerSavedMsg:
		tm.Drive(tm.Send(msg))
	}
}

// Press presses k and drives what follows.
func (tm *TestModel) Press(k tea.KeyPressMsg) { tm.Drive(tm.Send(k)) }

// Keys presses each key (see TestKey).
func (tm *TestModel) Keys(keys ...string) {
	for _, k := range keys {
		tm.Press(TestKey(k))
	}
}

// Type types s into whatever takes the keys.
func (tm *TestModel) Type(s string) {
	for _, r := range s {
		tm.Keys(string(r))
	}
}

// Sync syncs one account, or every account when both names are empty, and
// waits for it.
func (tm *TestModel) Sync(platform, account string, catalog bool) {
	tm.Drive(tm.m.startSyncFor(platform, account, catalog))
}

// Screen is the shown screen's number, the key that opens it.
func (tm *TestModel) Screen() int { return tm.m.active + 1 }

// Status is the status line's last message.
func (tm *TestModel) Status() string { return tm.m.status }

// Syncing reports whether a sync is running.
func (tm *TestModel) Syncing() bool { return tm.m.syncing }

// Typing reports whether a text input has the keys.
func (tm *TestModel) Typing() bool { return tm.m.typing() }

// AccountFilter is the source A narrowed screens 2 to 5 to; 0 is every one.
func (tm *TestModel) AccountFilter() int64 { return tm.m.acct.only }

// Text is the whole screen without styles.
func (tm *TestModel) Text() string { return plainText(tm.m.View().Content) }

// plainText is s without styles, its non-breaking spaces plain ones.
func plainText(s string) string { return strings.ReplaceAll(ansi.Strip(s), " ", " ") }

// Chats is 2 Chats' list, in order, and whether it includes paused chats.
func (tm *TestModel) Chats() (chats []string, paused bool) {
	for _, i := range tm.m.shown {
		chats = append(chats, tm.m.chats[i].Chat)
	}
	return chats, tm.m.view.showCold
}

// SelectChat moves 2 Chats' cursor onto chat, failing the test if it is not
// listed.
func (tm *TestModel) SelectChat(chat string) {
	tm.t.Helper()
	tm.Send(TestKey("g"))
	for range tm.m.shown {
		if c := tm.m.selected(); c != nil && c.Chat == chat {
			return
		}
		tm.Send(TestKey("j"))
	}
	tm.t.Fatalf("chat %q not in the list", chat)
}

// Reading reports whether the reader has the keys, and how many months the
// open chat has.
func (tm *TestModel) Reading() (reading bool, months int) {
	return tm.m.mode == modeChat, len(tm.m.months)
}

// Contacts is 3 Contacts' list, by username, and whether it includes paused
// chats.
func (tm *TestModel) Contacts() (users []string, paused bool) {
	s := tm.m.screens[scrContacts].(*contactsScreen)
	for _, i := range s.shown {
		users = append(users, s.all[i].Username)
	}
	return users, s.showCold
}

// MediaChats is the chat of each of 4 Media's items, sorted, and whether it
// includes paused chats.
func (tm *TestModel) MediaChats() (chats []string, paused bool) {
	s := tm.m.screens[scrMedia].(*mediaScreen)
	for _, it := range s.items {
		chats = append(chats, it.Chat)
	}
	slices.Sort(chats)
	return chats, s.showCold
}

// SearchState is what 5 Search found.
type SearchState struct {
	Hits       []vault.SearchHit
	Paused     bool // paused chats are searched too
	PausedOnly bool // nothing found, but paused chats have matches
}

// Search is 5 Search's state.
func (tm *TestModel) Search() SearchState {
	s := tm.m.screens[scrSearch].(*searchScreen)
	return SearchState{Hits: s.hits, Paused: s.showCold, PausedOnly: s.coldHas}
}

// DeskState is 1 Curate's state.
type DeskState struct {
	Source  vault.Source // the account shown; the zero Source is none
	Chats   []vault.ScopeChat
	Curated bool     // the account is on the direct all preset
	Picked  []string // sorted
	EditFor string   // alias, folder, tags or note while that is edited
}

// Chat is chat on the desk; nil if the account has none such.
func (d DeskState) Chat(chat string) *vault.ScopeChat {
	for i := range d.Chats {
		if d.Chats[i].Chat.Chat == chat {
			return &d.Chats[i]
		}
	}
	return nil
}

// Desk is 1 Curate's state now.
func (tm *TestModel) Desk() DeskState {
	s := tm.m.curate()
	d := DeskState{Source: s.src, Chats: s.chats, Curated: s.curatedPreset(), EditFor: s.editFor}
	for chat, on := range s.picked {
		if on {
			d.Picked = append(d.Picked, chat)
		}
	}
	slices.Sort(d.Picked)
	return d
}

// DeskReload reads 1 Curate's account afresh.
func (tm *TestModel) DeskReload() { tm.Drive(tm.m.curate().reload(tm.m)) }

// DeskSelect moves 1 Curate's cursor onto chat, failing the test if it is not
// listed.
func (tm *TestModel) DeskSelect(chat string) {
	tm.t.Helper()
	s := tm.m.curate()
	for i, j := range s.shown {
		if s.chats[j].Chat.Chat == chat {
			tm.Drive(s.move(tm.m, i))
			return
		}
	}
	tm.t.Fatalf("%s is not listed", chat)
}

// DeskText is 1 Curate at w × h without styles.
func (tm *TestModel) DeskText(w, h int) string { return ansi.Strip(tm.m.curate().view(tm.m, w, h)) }

// DeskSummary is 1 Curate's summary line at w cells, without styles.
func (tm *TestModel) DeskSummary(w int) string { return ansi.Strip(tm.m.curate().summary(tm.m, w)) }

// ExportState is the export drawer's state.
type ExportState struct {
	Open    bool
	Scope   string // what is exported: picked, filtered, curated or fixed
	Scopes  int    // how many scopes ←/→ goes through
	OnScope bool   // the cursor is on the scope
	OutDir  string // where the last one-off export wrote
	Note    string
}

// Export is the export drawer's state now.
func (tm *TestModel) Export() ExportState {
	d := &tm.m.xd
	e := ExportState{Open: d.active(), Scopes: len(d.scopes), OnScope: d.cursor == xdFieldScope, OutDir: d.lastOutDir, Note: d.note}
	if e.Open {
		e.Scope = map[exportDrawerScope]string{xdScopePicked: "picked", xdScopeFiltered: "filtered",
			xdScopeCurated: "curated", xdScopeFixed: "fixed"}[d.curScope()]
	}
	return e
}
