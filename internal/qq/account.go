// Package qq reads macOS NTQQ (QQ NT architecture) local databases: it
// discovers account directories, validates imported dbkeys, snapshots and
// decrypts SQLCipher databases in pure Go, and ingests plain SQLite message
// tables into the chatvault store.
package qq

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// EnvRoot overrides the macOS NTQQ data root directory.
const EnvRoot = "CHATVAULT_QQ_ROOT"

// ErrNoQQ reports that no macOS NTQQ data directory was found.
var ErrNoQQ = fmt.Errorf("no NTQQ data: %w", os.ErrNotExist)

// Root returns where macOS NTQQ stores per-account directories (nt_qq_<md5>).
func Root() string {
	if d := os.Getenv(EnvRoot); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Containers/com.tencent.qq/Data/Library/Application Support/QQ")
}

// Account is one macOS NTQQ account directory (typically nt_qq_<md5>).
type Account struct {
	Dir string
}

// ID is the directory name, the account's stable identity in the vault.
func (a Account) ID() string { return filepath.Base(a.Dir) }

// DBDir holds NTQQ's encrypted SQLite databases (nt_msg.db, profile_info.db, ...).
func (a Account) DBDir() string { return filepath.Join(a.Dir, "nt_db") }

// MsgDB is the main message database path.
func (a Account) MsgDB() string { return filepath.Join(a.DBDir(), "nt_msg.db") }

// EssentialDB reports whether sync requires the NTQQ database at rel (relative to nt_db).
func EssentialDB(rel string) bool {
	return filepath.ToSlash(rel) == "nt_msg.db"
}

// SyncDB reports whether sync reads the NTQQ database at rel (relative to nt_db).
// Skipping unused auxiliary databases (like the 100+ MB FTS index databases)
// avoids unnecessary snapshot and decryption work.
func SyncDB(rel string) bool {
	switch filepath.ToSlash(rel) {
	case "nt_msg.db", "profile_info.db", "group_info.db":
		return true
	default:
		return false
	}
}

// ListDBs lists the .db files directly under nt_db (and one level below),
// returning paths relative to nt_db.
func ListDBs(dbDir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dbDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && path == dbDir {
				return err
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".db") {
			rel, rerr := filepath.Rel(dbDir, path)
			if rerr == nil {
				out = append(out, rel)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(out)
	return out, nil
}

// Accounts lists NTQQ account directories under root that contain nt_db/nt_msg.db.
func Accounts(root string) ([]Account, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w at %s", ErrNoQQ, root)
	}
	if errors.Is(err, os.ErrPermission) {
		return nil, fmt.Errorf("cannot read %s (%w); give the terminal Full Disk Access in System Settings → Privacy & Security", root, err)
	}
	if err != nil {
		return nil, err
	}
	var out []Account
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if st, err := os.Stat(filepath.Join(dir, "nt_db", "nt_msg.db")); err == nil && !st.IsDir() {
			out = append(out, Account{Dir: dir})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w at %s", ErrNoQQ, root)
	}
	return ByRecentActivity(out), nil
}

// CheckLayout verifies that nt_db/nt_msg.db exists and is a regular file.
func (a Account) CheckLayout() error {
	st, err := os.Stat(a.MsgDB())
	if err != nil {
		return fmt.Errorf("%s does not look like NTQQ data (missing nt_db/nt_msg.db): %w", a.Dir, err)
	}
	if st.IsDir() {
		return fmt.Errorf("%s is a directory, expected nt_msg.db file", a.MsgDB())
	}
	return nil
}

// FindAccount resolves query (a directory name, prefix, absolute path, or ""
// when there is exactly one account).
func FindAccount(root, query string) (Account, error) {
	if query != "" && filepath.IsAbs(query) {
		return Account{Dir: query}, nil
	}
	all, err := Accounts(root)
	if err != nil {
		return Account{}, err
	}
	if query != "" {
		for _, a := range all {
			if a.ID() == query || strings.EqualFold(a.ID(), query) {
				return a, nil
			}
		}
		var prefix []Account
		for _, a := range all {
			if strings.HasPrefix(strings.ToLower(a.ID()), strings.ToLower(query)) {
				prefix = append(prefix, a)
			}
		}
		if len(prefix) == 1 {
			return prefix[0], nil
		}
		return Account{}, fmt.Errorf("no QQ account %q under %s; the accounts are %s", query, root, accountIDs(all))
	}
	if len(all) != 1 {
		return Account{}, fmt.Errorf("found %d QQ accounts under %s (%s); pick one with --platform qq --account", len(all), root, accountIDs(all))
	}
	return all[0], nil
}

// LastActive returns the latest modification time of nt_msg.db-wal or nt_msg.db.
func (a Account) LastActive() time.Time {
	var best time.Time
	for _, p := range []string{a.MsgDB() + "-wal", a.MsgDB(), a.DBDir(), a.Dir} {
		if st, err := os.Stat(p); err == nil && st.ModTime().After(best) {
			best = st.ModTime()
		}
	}
	return best
}

// ByRecentActivity sorts accounts most recently modified first, ties broken by ID.
func ByRecentActivity(as []Account) []Account {
	out := slices.Clone(as)
	when := make(map[string]time.Time, len(out))
	for _, a := range out {
		when[a.Dir] = a.LastActive()
	}
	slices.SortStableFunc(out, func(a, b Account) int {
		if c := when[b.Dir].Compare(when[a.Dir]); c != 0 {
			return c
		}
		return strings.Compare(a.ID(), b.ID())
	})
	return out
}

func accountIDs(as []Account) string {
	ids := make([]string, len(as))
	for i, a := range as {
		ids[i] = a.ID()
	}
	return strings.Join(ids, ", ")
}
