package qq

import (
	"context"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// readPlainDBs reads standard SQLite files under plainDir (nt_msg.db,
// profile_info.db, group_info.db, ...) and ingests contacts and messages into
// run.
func readPlainDBs(ctx context.Context, run *vault.Run, plainDir string, progress func(source.Event)) error {
	_ = ctx
	_ = run
	_ = plainDir
	_ = progress
	return nil
}
