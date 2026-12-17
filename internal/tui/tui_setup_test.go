package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

func TestUIHint(t *testing.T) {
	for _, tc := range []struct {
		s    view.Setup
		want string
	}{
		{view.Setup{Step: view.StepSource, Why: errors.New("no WeChat 4.x data at /x")}, "Press 6 for Sources"},
		{view.Setup{Step: view.StepKeys}, "Next: press 6 to open Sources and set up an account (or read the database keys"},
		{view.Setup{Step: view.StepSync}, "Press s to sync"},
		{view.Setup{}, "Press s to sync"},
	} {
		if got := uiHint(loc{}, tc.s); !strings.Contains(got, tc.want) {
			t.Errorf("step %d uiHint = %q, want %q", tc.s.Step, got, tc.want)
		}
	}
}

func TestUIEmptyVaultSaysWhatToDo(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	cfg := Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}
	m := newUIModel(ctx, cfg, v)
	m.active = scrChats
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.Update(loadedMsg{setup: view.Setup{Step: view.StepKeys}})
	// Quiet (the default): one line saying where to go.
	if got := screenText(m); !strings.Contains(got, "No chats yet") || !strings.Contains(got, "6 Sources") || strings.Contains(got, "chatvault keys extract") {
		t.Fatalf("quiet empty view:\n%s", got)
	}
	m.detailed = true
	got := screenText(m)
	if !strings.Contains(got, "The vault is empty.") || !strings.Contains(got, "chatvault keys extract") {
		t.Fatalf("empty view:\n%s", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(l); w > 60 {
			t.Fatalf("line wider than the screen (%d): %q", w, l)
		}
	}

	m.Update(loadedMsg{setup: view.Setup{Step: view.StepSync}})
	if got := screenText(m); !strings.Contains(got, "Press s to sync") {
		t.Fatalf("ready view:\n%s", got)
	}
}
