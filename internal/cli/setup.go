package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// diagnose looks at local sources, the vault and the imported keys, reading only.
func (app *App) diagnose(ctx context.Context) view.Setup {
	if !vault.Exists(app.VaultDir) {
		return view.Diagnose(ctx, nil)
	}
	v, err := vault.Open(app.VaultDir)
	if err != nil {
		return view.Setup{}
	}
	defer v.Close()
	return view.Diagnose(ctx, v)
}

// setupHint is the next step as a line for the command line, or "".
func setupHint(s view.Setup) string {
	switch s.Step {
	case view.StepSource:
		return fmt.Sprintf("%v; then run `chatvault check`", s.Why)
	case view.StepKeys:
		return "read the database keys with `chatvault keys extract` (or `chatvault keys import <keyfile>`), then `chatvault sync`"
	case view.StepSync:
		return "keys are in; run `chatvault sync` to copy, decrypt and merge your messages"
	}
	return ""
}

// keysCandidates are where `keys import` looks when given no file.
func keysCandidates() []string {
	home, _ := os.UserHomeDir()
	out := []string{"keys.json"}
	for _, d := range []string{"Downloads", "Desktop", "Documents", ""} {
		out = append(out, filepath.Join(home, d, "keys.json"))
	}
	return out
}

// findKeysFile returns the first keys.json among the candidates.
func findKeysFile(candidates []string) (string, error) {
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no keys.json in %s; give its path: chatvault keys import <file>", strings.Join(candidates, ", "))
}
