package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestSetupHints(t *testing.T) {
	for _, tc := range []struct {
		s        setup
		cli, tui string
	}{
		{setup{step: stepSource, why: errors.New("no WeChat 4.x data at /x")}, "no WeChat 4.x data at /x; then run `chatvault check`", "Press 6 for Sources"},
		{setup{step: stepKeys}, "chatvault keys extract", "Next: press 6 to open Sources and set up an account (or read the database keys"},
		{setup{step: stepSync}, "run `chatvault sync`", "Press s to sync"},
		{setup{}, "", "Press s to sync"},
	} {
		if got := tc.s.hint(); tc.cli == "" && got != "" || !strings.Contains(got, tc.cli) {
			t.Errorf("step %d hint = %q, want %q", tc.s.step, got, tc.cli)
		}
		if got := tc.s.uiHint(loc{}); !strings.Contains(got, tc.tui) {
			t.Errorf("step %d uiHint = %q, want %q", tc.s.step, got, tc.tui)
		}
	}
}

func TestFindKeysFile(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a", "keys.json"), filepath.Join(dir, "b", "keys.json")
	if _, err := findKeysFile([]string{a, b}); err == nil || !strings.Contains(err.Error(), a+", "+b) {
		t.Fatalf("none found: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(b), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := findKeysFile([]string{a, b}); err != nil || got != b {
		t.Fatalf("found %q, %v", got, err)
	}
}

func TestUIEmptyVaultSaysWhatToDo(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	app := &App{Identity: appkit.App{Name: "chatvault", Version: "dev"}}
	m := newUIModel(ctx, app, v)
	m.active = scrChats
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.Update(loadedMsg{setup: setup{step: stepKeys}})
	// Quiet (the default): one line saying where to go.
	if got := view(m); !strings.Contains(got, "No chats yet") || !strings.Contains(got, "6 Sources") || strings.Contains(got, "chatvault keys extract") {
		t.Fatalf("quiet empty view:\n%s", got)
	}
	m.detailed = true
	got := view(m)
	if !strings.Contains(got, "The vault is empty.") || !strings.Contains(got, "chatvault keys extract") {
		t.Fatalf("empty view:\n%s", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if w := ansi.StringWidth(l); w > 60 {
			t.Fatalf("line wider than the screen (%d): %q", w, l)
		}
	}

	m.Update(loadedMsg{setup: setup{step: stepSync}})
	if got := view(m); !strings.Contains(got, "Press s to sync") {
		t.Fatalf("ready view:\n%s", got)
	}
}
