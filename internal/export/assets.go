package export

import (
	"context"

	"github.com/soundadam/chatvault/internal/vault"
)

// assets decides, for one export run, what a file links an archived
// attachment as.
type assets struct {
	ctx      context.Context
	vaultDir string
	voice    string // Config.Voice
	voiceErr error  // set once the voice tools are found missing

	Transcoded    int // playable voice copies made
	VoiceFallback int // voice notes linked as recorded for want of a copy
}

func newAssets(ctx context.Context, v *vault.Vault, cfg Config) *assets {
	return &assets{ctx: ctx, vaultDir: v.Dir, voice: cfg.Voice}
}
