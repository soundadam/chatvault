package cli

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// settle feeds the screen what cmd and the commands after it produce,
// leaving out the updater's own and the sync's.
func settle(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			settle(m, c)
		}
	case loadedMsg, monthMsg, revealMsg, mediaLoadedMsg, contactsLoadedMsg, contactDetailMsg,
		searchTickMsg, searchResultMsg, searchPreviewMsg, searchIndexMsg, searchIndexDoneMsg, curateLoadedMsg, curatePreviewMsg,
		sourcesLoadedMsg, storageLoadedMsg, storageCleanedMsg, onboardPlatformsMsg, setupFinishedMsg:
		_, next := m.Update(msg)
		settle(m, next)
	}
}

func press(m *uiModel, k string) {
	_, cmd := m.Update(key(k))
	settle(m, cmd)
}

func click(m *uiModel, x, y int) {
	_, cmd := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	settle(m, cmd)
}

func wheel(m *uiModel, x, y int, down bool) {
	b := tea.MouseWheelUp
	if down {
		b = tea.MouseWheelDown
	}
	_, cmd := m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: b})
	settle(m, cmd)
}

func resize(m *uiModel, w, h int) {
	_, cmd := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	settle(m, cmd)
}

func TestUIScreensFitWideAndNarrow(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	settle(m, m.load())
	for _, size := range [][2]int{{140, 40}, {96, 24}, {95, 24}, {80, 20}, {60, 16}, {44, 12}, {20, 8}} {
		resize(m, size[0], size[1])
		for _, scr := range []string{"1", "2", "3", "4", "5", "6", "7"} {
			press(m, scr)
			if m.typing() {
				press(m, "esc") // the Search input takes the keys when empty
			}
			checkFits(t, m)
			if got := plain(m); !strings.Contains(got, "╭") {
				t.Fatalf("%dx%d screen %s has no panels:\n%s", size[0], size[1], scr, got)
			}
			press(m, "?")
			checkFits(t, m)
			press(m, "esc")
		}
		press(m, "2")
		press(m, "enter") // the reader, beside the list or instead of it
		checkFits(t, m)
		press(m, "esc")
	}
}

func TestUIWideChatsPreviewAndFocus(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 24)
	press(m, "g")
	for m.selected().Chat != "bob" {
		press(m, "j")
	}
	if m.mode != modeList || m.chat == nil || m.chat.Chat != "bob" {
		t.Fatalf("no preview of bob beside the list: %+v", m.chat)
	}
	if got := plain(m); !strings.Contains(got, "hi from bob") || !strings.Contains(got, "alice") {
		t.Fatalf("wide chats do not show list and reader:\n%s", got)
	}
	// tab gives the reader the keys; esc gives them back, keeping the preview.
	press(m, "tab")
	if m.mode != modeChat {
		t.Fatal("tab did not focus the reader")
	}
	press(m, "esc")
	if m.mode != modeList || m.chat == nil {
		t.Fatalf("esc: mode %v chat %v", m.mode, m.chat)
	}
	// Narrow, the list is shown alone and esc from the reader drops it.
	resize(m, 80, 20)
	if got := plain(m); strings.Contains(got, "hi from bob") {
		t.Fatalf("narrow list shows the reader:\n%s", got)
	}
}

func TestUITabSwitchingByKeyAndMouse(t *testing.T) {
	m := testModel(t)
	resize(m, 100, 24)
	for i, k := range []string{"2", "3", "4", "5", "6", "7", "1"} {
		press(m, k)
		if m.typing() {
			press(m, "esc")
		}
		if want := (i + 1) % 7; m.active != want {
			t.Fatalf("key %s: screen %d, want %d", k, m.active, want)
		}
	}
	// alt+n switches even while the filter has the keys; plain digits type.
	press(m, "2")
	press(m, "/")
	press(m, "3")
	if m.active != scrChats || m.filter.Value() != "3" {
		t.Fatalf("3 in the filter: screen %d, filter %q", m.active, m.filter.Value())
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: '7', Mod: tea.ModAlt})
	settle(m, cmd)
	if m.active != scrStorage {
		t.Fatalf("alt+7: screen %d", m.active)
	}
	if m.screens[scrStorage].(*storageScreen).d == nil {
		t.Fatal("storage not loaded when shown")
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: '6', Mod: tea.ModAlt})
	settle(m, cmd)
	if m.active != scrSources || !m.screens[scrSources].(*sourcesScreen).loaded {
		t.Fatalf("alt+6: screen %d", m.active)
	}

	// All seven tabs are on the bar and clickable at 80 and 100 columns.
	for _, w := range []int{100, 80} {
		resize(m, w, 24)
		_, hits := m.nav()
		if len(hits) != 7 {
			t.Fatalf("%d columns: %d tabs clickable", w, len(hits))
		}
		for _, h := range hits {
			click(m, (h.X0+h.X1)/2, 1)
			if m.typing() {
				press(m, "esc")
			}
			if m.active != h.Tab {
				t.Fatalf("%d columns: click on tab %d showed %d", w, h.Tab, m.active)
			}
		}
	}
	resize(m, 100, 24)
	_, hits := m.nav()
	for _, h := range hits {
		click(m, (h.X0+h.X1)/2, 1)
		if m.active != h.Tab {
			t.Fatalf("click on tab %d showed %d", h.Tab, m.active)
		}
	}
}

func TestUIMouseInChats(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 24)
	m.Update(key("g"))
	first := m.selected().Chat
	// The list's rows start below the nav bar, the border and the header.
	row1 := tui.NavHeight + 1 + listHead + 1
	click(m, 5, row1)
	if m.cursor != 1 || m.chat == nil || m.chat.Chat == first {
		t.Fatalf("click on the second row: cursor %d, preview %v", m.cursor, m.chat)
	}
	click(m, 5, row1) // again: open
	if m.mode != modeChat {
		t.Fatal("second click did not open the chat")
	}
	click(m, 5, row1-1)
	if m.mode != modeList || m.cursor != 0 {
		t.Fatalf("click on the list: mode %v cursor %d", m.mode, m.cursor)
	}
	wheel(m, 5, row1, true)
	if m.cursor != 1 {
		t.Fatalf("wheel down in the list: cursor %d", m.cursor)
	}
	click(m, 80, row1) // the reader pane
	if m.mode != modeChat {
		t.Fatal("click on the reader did not focus it")
	}
	// Clicks below the body and with other buttons do nothing.
	before := m.cursor
	_, cmd := m.Update(tea.MouseClickMsg{X: 5, Y: row1, Button: tea.MouseRight})
	settle(m, cmd)
	click(m, 5, 23)
	if m.cursor != before || m.mode != modeChat {
		t.Fatalf("stray clicks moved: cursor %d mode %v", m.cursor, m.mode)
	}
}

func TestUIKeyboardGuide(t *testing.T) {
	m := testModel(t)
	resize(m, 100, 30)
	for _, open := range []string{"?", "f1"} {
		if open == "f1" {
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
			settle(m, cmd)
		} else {
			press(m, open)
		}
		if !m.guide || !strings.Contains(plain(m), "Keyboard guide") || !strings.Contains(plain(m), "rescan missing") {
			t.Fatalf("%s did not open the guide:\n%s", open, plain(m))
		}
		// Keys do not reach the screen while it is open.
		press(m, "3")
		if m.active != scrChats {
			t.Fatal("key went through the guide")
		}
		press(m, "esc")
		if m.guide {
			t.Fatal("esc did not close the guide")
		}
	}
	press(m, "?")
	click(m, 1, 1)
	if m.guide || m.active != scrChats {
		t.Fatal("a click did not just close the guide")
	}
	// ? in the filter is text.
	press(m, "/")
	press(m, "?")
	if m.guide || m.filter.Value() != "?" {
		t.Fatalf("? in the filter: guide %v, filter %q", m.guide, m.filter.Value())
	}
}
