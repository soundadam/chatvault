package qq

import (
	"context"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// readPlainDBs reads already-decrypted plain SQLite files under plainDir
// (nt_msg.db, profile_info.db, group_info.db, ...) and ingests contacts and
// messages into run. Wave 1 (Workstream C) implements the full c2c_msg_table /
// group_msg_table reader here without touching any key or decryption code.
func readPlainDBs(ctx context.Context, run *vault.Run, plainDir string, progress func(source.Event)) error {
	_ = ctx
	_ = run
	_ = plainDir
	_ = progress
	return nil
}
