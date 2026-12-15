// Package vault is chatvault's own store: one SQLite file, vault.sqlite,
// holding every message ever imported, plus per-source working directories
// for the platform's raw and decrypted copies.
//
// Layout of the vault directory:
//
//	vault.sqlite                      messages, contacts, derived and user tables
//	media/<sha256[:2]>/<sha256>.<ext> content-addressed archived media assets
//	cache/                            derived files (playable voice copies); deletable
//	sources/<platform>/<account>/     keys.json, state.json, snapshot/, plain/
//	export/<target>/                  default home of export targets
package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// EnvHome overrides the default vault directory.
const EnvHome = "CHATVAULT_HOME"

// DefaultDir is $CHATVAULT_HOME, else ~/Documents/ChatVault.
func DefaultDir() (string, error) {
	if d := os.Getenv(EnvHome); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Documents", "ChatVault"), nil
}

// Vault is an open vault directory.
type Vault struct {
	Dir string
	DB  *sql.DB
}

// SchemaVersion is the newest schema this build knows.
func SchemaVersion() int { return len(migrations) }

// Open opens (creating if needed) the vault at dir and brings its schema up
// to date. A vault written by a newer chatvault is refused, not guessed at.
func Open(dir string) (*Vault, error) { return openAt(dir, len(migrations)) }

// OpenReadOnly opens an existing vault strictly read-only at the SQLite layer
// (mode=ro, PRAGMA query_only=1): it never creates files, never runs migrations,
// and SQLite itself rejects any write attempt. A vault written by a newer
// chatvault is still refused.
func OpenReadOnly(dir string) (*Vault, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if !Exists(dir) {
		return nil, fmt.Errorf("%s: %w", dir, ErrNoVault)
	}
	path := filepath.Join(dir, "vault.sqlite")
	db, err := sql.Open("sqlite", "file:"+path+
		"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	var cur int
	if err := db.QueryRow("PRAGMA user_version").Scan(&cur); err != nil {
		db.Close()
		return nil, err
	}
	if cur > len(migrations) {
		db.Close()
		return nil, &SchemaTooNewError{Vault: cur, Known: len(migrations)}
	}
	return &Vault{Dir: dir, DB: db}, nil
}

// openAt opens the vault and migrates it up to schema version `to` (tests
// use it to make a vault as an older release left it).
func openAt(dir string, to int) (*Vault, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "vault.sqlite")
	db, err := sql.Open("sqlite", "file:"+path+
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	v := &Vault{Dir: dir, DB: db}
	if err := v.migrate(to); err != nil {
		db.Close()
		return nil, err
	}
	return v, nil
}

// Exists reports whether dir already holds a vault.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "vault.sqlite"))
	return err == nil
}

func (v *Vault) Close() error { return v.DB.Close() }

func (v *Vault) migrate(to int) error {
	var cur int
	if err := v.DB.QueryRow("PRAGMA user_version").Scan(&cur); err != nil {
		return err
	}
	if cur > len(migrations) {
		return &SchemaTooNewError{Vault: cur, Known: len(migrations)}
	}
	if cur > 0 && cur < to {
		// An existing vault is about to change shape: keep a consistent copy
		// of it first, so a failed or regretted upgrade can be rolled back by
		// hand. No snapshot, no migration.
		if _, err := v.Snapshot(context.Background(), fmt.Sprintf("pre-v%d-to-v%d", cur, to)); err != nil {
			return fmt.Errorf("schema upgrade %d -> %d not started: pre-migration snapshot failed: %w", cur, to, err)
		}
	}
	for i := cur; i < to; i++ {
		tx, err := v.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("schema %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// MigrationsDirName is the vault subdirectory holding the safety snapshots
// taken before a schema upgrade, a derived-table rebuild or a merge.
const MigrationsDirName = ".migrations"

// SnapshotKeep is how many snapshots MigrationsDirName retains; older ones
// are pruned whenever a new snapshot is taken.
const SnapshotKeep = 3

// MigrationsDir is <vault>/.migrations.
func (v *Vault) MigrationsDir() string { return filepath.Join(v.Dir, MigrationsDirName) }

// Snapshot writes a consistent copy of vault.sqlite (VACUUM INTO) to
// .migrations/<prefix>-<UTC timestamp>.sqlite and prunes the directory to the
// SnapshotKeep newest snapshots. The copy is written to a temporary name and
// renamed into place, so a crash never leaves a half-written *.sqlite behind.
// It returns the snapshot's path.
func (v *Vault) Snapshot(ctx context.Context, prefix string) (string, error) {
	dir := v.MigrationsDir()
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if fi, err := os.Lstat(dir); err != nil {
		return "", err
	} else if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	tmpf, err := os.CreateTemp(dir, ".snapshot-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := tmpf.Name()
	tmpf.Close()
	// VACUUM INTO refuses an existing (even empty) target.
	if err := os.Remove(tmp); err != nil {
		return "", err
	}
	if _, err := v.DB.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return "", err
	}
	base := prefix + "-" + time.Now().UTC().Format("20060102T150405Z")
	final := filepath.Join(dir, base+".sqlite")
	for n := 2; ; n++ {
		if _, err := os.Lstat(final); errors.Is(err, os.ErrNotExist) {
			break
		}
		final = filepath.Join(dir, fmt.Sprintf("%s-%d.sqlite", base, n))
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := pruneSnapshots(dir, SnapshotKeep, final); err != nil {
		return final, fmt.Errorf("snapshot %s written, pruning older ones failed: %w", filepath.Base(final), err)
	}
	return final, nil
}

// SnapshotFile is one regular *.sqlite file in .migrations.
type SnapshotFile struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// ListSnapshots returns the snapshots in .migrations, newest first. Symlinks
// and other non-regular entries are ignored. A missing directory is no error.
func (v *Vault) ListSnapshots() ([]SnapshotFile, error) { return listSnapshots(v.MigrationsDir()) }

func listSnapshots(dir string) ([]SnapshotFile, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []SnapshotFile
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".sqlite") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, SnapshotFile{Path: filepath.Join(dir, e.Name()), Size: fi.Size(), ModTime: fi.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].Path > out[j].Path
	})
	return out, nil
}

// pruneSnapshots keeps the `keep` newest snapshots in dir; `fresh` (the one
// just written) is never removed.
func pruneSnapshots(dir string, keep int, fresh string) error {
	snaps, err := listSnapshots(dir)
	if err != nil {
		return err
	}
	kept := 0
	for _, s := range snaps {
		if s.Path == fresh {
			kept++
		}
	}
	for _, s := range snaps {
		if s.Path == fresh {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// SourceDir is the working directory of one platform account.
func (v *Vault) SourceDir(platform, account string) string {
	return filepath.Join(v.Dir, "sources", platform, account)
}

// Source is one imported account.
type Source struct {
	ID       int64
	Platform string
	Account  string
	Self     string
}

// Ref returns the canonical "<platform>:<account>" source identifier.
func (s Source) Ref() string {
	if s.Platform == "" {
		return s.Account
	}
	return s.Platform + ":" + s.Account
}

// EnsureSource returns the source row for platform/account, creating it.
func (v *Vault) EnsureSource(ctx context.Context, platform, account, self string) (Source, error) {
	s := Source{Platform: platform, Account: account, Self: self}
	err := v.DB.QueryRowContext(ctx,
		`INSERT INTO sources (platform, account, self) VALUES (?, ?, ?)
		 ON CONFLICT (platform, account) DO UPDATE SET self = coalesce(excluded.self, self)
		 RETURNING id`, platform, account, nullStr(self)).Scan(&s.ID)
	return s, err
}

// Sources lists every imported account.
func (v *Vault) Sources(ctx context.Context) ([]Source, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT id, platform, account, coalesce(self, '') FROM sources ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Source
	for rows.Next() {
		var s Source
		if err := rows.Scan(&s.ID, &s.Platform, &s.Account, &s.Self); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Run is one import into a source.
type Run struct {
	ID      int64
	Source  Source
	Added   int
	Revised int
	touched map[string]bool
	scope   runScope // which chats it stores; see scope.go
	v       *Vault
}

// BeginRun records the start of an import.
func (v *Vault) BeginRun(ctx context.Context, src Source, toolVersion string) (*Run, error) {
	r := &Run{Source: src, v: v, touched: map[string]bool{}}
	err := v.DB.QueryRowContext(ctx,
		"INSERT INTO runs (source_id, started_at, tool_version) VALUES (?, ?, ?) RETURNING id",
		src.ID, time.Now().Unix(), toolVersion).Scan(&r.ID)
	if err == nil {
		err = r.loadScope(ctx)
	}
	return r, err
}

// Finish refreshes the chat summaries the run touched and closes the run.
func (r *Run) Finish(ctx context.Context) error {
	tx, err := r.v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	up, err := tx.PrepareContext(ctx, `
		INSERT INTO chats (source_id, chat, kind, first_time, last_time, message_count)
		SELECT ?, ?, ?, min(time), max(time), count(*) FROM messages WHERE source_id = ? AND chat = ?
		ON CONFLICT (source_id, chat) DO UPDATE SET
		    first_time = excluded.first_time, last_time = excluded.last_time,
		    message_count = excluded.message_count, kind = excluded.kind`)
	if err != nil {
		return err
	}
	defer up.Close()
	for chat := range r.touched {
		if _, err := up.ExecContext(ctx, r.Source.ID, chat, ChatKindFor(r.Source.Platform, chat), r.Source.ID, chat); err != nil {
			return err
		}
	}
	if err := r.finishCatalog(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE runs SET finished_at = ?, added = ?, revised = ? WHERE id = ?",
		time.Now().Unix(), r.Added, r.Revised, r.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SchemaTooNewError means the vault was written by a newer chatvault than the
// one running. The vault is left untouched.
type SchemaTooNewError struct {
	Vault int // the vault's user_version
	Known int // the newest schema this binary knows
}

func (e *SchemaTooNewError) Error() string {
	return fmt.Sprintf("vault schema %d is newer than this chatvault knows (%d), so it was not opened.\n"+
		"An older chatvault is probably earlier in PATH than the one that last synced: run `which -a chatvault` "+
		"and `chatvault version` to see which one runs, then upgrade it "+
		"(`chatvault update` or `brew upgrade --cask chatvault`; from source, `make install`) "+
		"or call the newer binary directly", e.Vault, e.Known)
}

// ErrNoVault means the directory has no vault yet.
var ErrNoVault = errors.New("no vault here yet")
