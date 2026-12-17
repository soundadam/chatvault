package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/view"
)

func TestSetupHints(t *testing.T) {
	for _, tc := range []struct {
		s    view.Setup
		want string
	}{
		{view.Setup{Step: view.StepSource, Why: errors.New("no WeChat 4.x data at /x")}, "no WeChat 4.x data at /x; then run `chatvault check`"},
		{view.Setup{Step: view.StepKeys}, "chatvault keys extract"},
		{view.Setup{Step: view.StepSync}, "run `chatvault sync`"},
		{view.Setup{}, ""},
	} {
		if got := setupHint(tc.s); tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("step %d hint = %q, want %q", tc.s.Step, got, tc.want)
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
