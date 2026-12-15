package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/source"
	_ "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
)

// step is the next thing to do before the vault holds messages.
type step int

const (
	stepNone   step = iota // set up and synced
	stepSource             // no local messaging account found
	stepKeys               // keys not imported
	stepSync               // ready, never synced
)

// setup is how far along the way to a first sync this machine is.
type setup struct {
	step step
	// why explains stepSource: the error from finding accounts.
	why error
}

// diagnose looks at local sources, the vault and the imported keys, reading only.
func (app *App) diagnose(ctx context.Context) setup {
	if !vault.Exists(app.VaultDir) {
		return diagnose(ctx, nil)
	}
	v, err := vault.Open(app.VaultDir)
	if err != nil {
		return setup{}
	}
	defer v.Close()
	return diagnose(ctx, v)
}

// diagnose is app.diagnose on an open vault, or none (nil).
func diagnose(ctx context.Context, v *vault.Vault) setup {
	accts, errs := source.DiscoverAll("")
	if len(accts) == 0 {
		why := errs["wechat"]
		if why == nil {
			for _, err := range errs {
				why = err
				break
			}
		}
		return setup{step: stepSource, why: why}
	}
	if v == nil {
		return setup{step: stepKeys}
	}
	keyed := false
	for _, a := range accts {
		if pipeline.HasKeysFor(v, a) {
			keyed = true
			break
		}
	}
	if !keyed {
		return setup{step: stepKeys}
	}
	if s, err := v.Stats(ctx); err == nil && s.Runs == 0 {
		return setup{step: stepSync}
	}
	return setup{}
}

// hint is the next step as a line for the command line, or "".
func (s setup) hint() string {
	switch s.step {
	case stepSource:
		return fmt.Sprintf("%v; then run `chatvault check`", s.why)
	case stepKeys:
		return "read the database keys with `chatvault keys extract` (or `chatvault keys import <keyfile>`), then `chatvault sync`"
	case stepSync:
		return "keys are in; run `chatvault sync` to copy, decrypt and merge your messages"
	}
	return ""
}

// uiHint is the next step as the interactive screen puts it, in its
// language; the commands it names stay as typed.
func (s setup) uiHint(l loc) string {
	switch s.step {
	case stepSync:
		return l.T("Keys are in. Press s to sync.")
	case stepKeys:
		return l.T("Next: press 6 to open Sources and set up an account (or read the database keys with `chatvault keys extract` (or `chatvault keys import <keyfile>`), then `chatvault sync`).")
	case stepSource:
		return l.Tf("Next: %v; then run `chatvault check`. Press 6 for Sources to check the apps and set one up.", s.why)
	}
	return l.T("Press s to sync.")
}

// shortKeyHint is a driver's key hint cut to its first command, as
// "chatvault keys extract --account wxid_x".
func shortKeyHint(h string) string {
	h = strings.TrimPrefix(h, "run ")
	if i := strings.Index(h, " (or "); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "`")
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
