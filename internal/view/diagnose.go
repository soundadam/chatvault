package view

import (
	"context"
	"strings"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/source"
	_ "github.com/soundadam/chatvault/internal/source/all" // the drivers Diagnose asks
	"github.com/soundadam/chatvault/internal/vault"
)

// Step is the next thing to do before the vault holds messages.
type Step int

// The steps, in the order a new machine takes them.
const (
	StepNone   Step = iota // set up and synced
	StepSource             // no local messaging account found
	StepKeys               // keys not imported
	StepSync               // ready, never synced
)

// Setup is how far along the way to a first sync this machine is.
type Setup struct {
	Step Step
	// Why explains StepSource: the error from finding accounts.
	Why error
}

// Diagnose looks at local sources, the open vault v (nil: there is none)
// and the imported keys, reading only.
func Diagnose(ctx context.Context, v *vault.Vault) Setup {
	accts, errs := source.DiscoverAll("")
	if len(accts) == 0 {
		why := errs["wechat"]
		if why == nil {
			for _, err := range errs {
				why = err
				break
			}
		}
		return Setup{Step: StepSource, Why: why}
	}
	if v == nil {
		return Setup{Step: StepKeys}
	}
	keyed := false
	for _, a := range accts {
		if pipeline.HasKeysFor(v, a) {
			keyed = true
			break
		}
	}
	if !keyed {
		return Setup{Step: StepKeys}
	}
	if s, err := v.Stats(ctx); err == nil && s.Runs == 0 {
		return Setup{Step: StepSync}
	}
	return Setup{}
}

// ShortKeyHint is a driver's key hint cut to its first command, as
// "chatvault keys extract --account wxid_x".
func ShortKeyHint(h string) string {
	h = strings.TrimPrefix(h, "run ")
	if i := strings.Index(h, " (or "); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "`")
}
