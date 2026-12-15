package qq

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/soundadam/chatvault/internal/sqlcipher"
	"github.com/soundadam/chatvault/internal/vault"
)

// Paths locates the working files for one QQ account inside the vault.
type Paths struct {
	Snapshot string
	Plain    string
	State    string
	Keys     string
}

// DBState remembers what Prepare/Merge last did for one database.
type DBState struct {
	Sig     string `json:"sig"`
	PageKey string `json:"page_key,omitempty"` // cached 32-byte derived key (hex), 0600 file only
	Profile string `json:"profile,omitempty"`  // sha1, sha256, sha512, plain
	Plain   bool   `json:"plain"`
	Merged  bool   `json:"merged"`
}

// State tracks all databases for one QQ account.
type State struct {
	DBs map[string]*DBState `json:"dbs"`
}

// LoadState reads state.json, returning an empty State if it does not exist.
func LoadState(path string) (*State, error) {
	st := &State{DBs: map[string]*DBState{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, err
	}
	if st.DBs == nil {
		st.DBs = map[string]*DBState{}
	}
	return st, nil
}

// Save writes state.json atomically with 0600 permissions.
func (s *State) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Event reports per-database decrypt progress.
type Event struct {
	DB    string
	Done  int
	Total int
	Err   error
}

// Prepare snapshots every NTQQ database used by sync (nt_msg.db,
// profile_info.db, group_info.db) under acct.DBDir() whose signature changed
// and decrypts it in pure Go into paths.Plain.
func Prepare(ctx context.Context, acct Account, paths Paths, st *State, keys [][]byte, progress func(Event)) (changed, failed []string, err error) {
	allDBs, err := ListDBs(acct.DBDir())
	if err != nil {
		return nil, nil, err
	}
	var dbs []string
	for _, rel := range allDBs {
		if SyncDB(rel) {
			dbs = append(dbs, rel)
		}
	}
	total := len(dbs)
	for i, rel := range dbs {
		if err := ctx.Err(); err != nil {
			return changed, failed, err
		}
		src := filepath.Join(acct.DBDir(), rel)
		sig, serr := dbSignature(src)
		if serr != nil {
			failed = append(failed, rel)
			if progress != nil {
				progress(Event{DB: rel, Done: i + 1, Total: total, Err: serr})
			}
			continue
		}
		prev := st.DBs[rel]
		plainPath := filepath.Join(paths.Plain, rel)
		if prev != nil && prev.Plain && prev.Sig == sig {
			if _, statErr := os.Stat(plainPath); statErr == nil {
				if progress != nil {
					progress(Event{DB: rel, Done: i + 1, Total: total})
				}
				continue
			}
		}

		// Snapshot DB (+ optional WAL/SHM) via APFS clonefile so QQ can stay open.
		// Once decrypted (or failed), remove the transient snapshot immediately so
		// stale encrypted copies do not accumulate in the vault.
		snapPath := filepath.Join(paths.Snapshot, rel)
		if cerr := snapshotDB(src, snapPath); cerr != nil {
			removeSnapshot(snapPath)
			failed = append(failed, rel)
			if progress != nil {
				progress(Event{DB: rel, Done: i + 1, Total: total, Err: cerr})
			}
			continue
		}

		candidates := keys
		if prev != nil && prev.PageKey != "" {
			if pk, derr := hex.DecodeString(prev.PageKey); derr == nil && len(pk) == 32 {
				candidates = append([][]byte{pk}, keys...)
			}
		}

		profile, pageKey, ok, perr := probeDB(snapPath, candidates)
		if perr != nil || !ok {
			removeSnapshot(snapPath)
			failed = append(failed, rel)
			if progress != nil {
				evErr := perr
				if evErr == nil {
					evErr = fmt.Errorf("no key opens %s", rel)
				}
				progress(Event{DB: rel, Done: i + 1, Total: total, Err: evErr})
			}
			continue
		}

		if len(pageKey) == 0 {
			// Unencrypted auxiliary SQLite file: copy straight to plain/.
			if err := os.MkdirAll(filepath.Dir(plainPath), 0o755); err != nil {
				removeSnapshot(snapPath)
				return changed, failed, err
			}
			if err := vault.CloneFile(snapPath, plainPath, 0o600); err != nil {
				removeSnapshot(snapPath)
				failed = append(failed, rel)
				continue
			}
			removeSnapshot(snapPath)
			st.DBs[rel] = &DBState{Sig: sig, Profile: "plain", Plain: true, Merged: false}
		} else {
			if derr := sqlcipher.DecryptFileWithProfile(snapPath, plainPath, pageKey, profile); derr != nil {
				removeSnapshot(snapPath)
				failed = append(failed, rel)
				if progress != nil {
					progress(Event{DB: rel, Done: i + 1, Total: total, Err: derr})
				}
				continue
			}
			removeSnapshot(snapPath)
			st.DBs[rel] = &DBState{
				Sig:     sig,
				PageKey: hex.EncodeToString(pageKey),
				Profile: profileName(profile),
				Plain:   true,
				Merged:  false,
			}
		}
		changed = append(changed, rel)
		if progress != nil {
			progress(Event{DB: rel, Done: i + 1, Total: total})
		}
	}
	pruneEmptyDirs(paths.Snapshot)
	return changed, failed, nil
}

func profileName(p sqlcipher.Profile) string {
	switch p.HMACHash {
	case sqlcipher.HashSHA512:
		return "sha512"
	case sqlcipher.HashSHA256:
		return "sha256"
	default:
		return "sha1"
	}
}

func dbSignature(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	sig := fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
	if wst, err := os.Stat(path + "-wal"); err == nil {
		sig += fmt.Sprintf("|wal:%d:%d", wst.Size(), wst.ModTime().UnixNano())
	}
	return sig, nil
}

func snapshotDB(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := vault.CloneFile(src, dst, 0o600); err != nil {
		return err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		s := src + suf
		d := dst + suf
		if _, err := os.Stat(s); err == nil {
			if err := vault.CloneFile(s, d, 0o600); err != nil {
				return err
			}
		} else {
			_ = os.Remove(d)
		}
	}
	return nil
}

func removeSnapshot(dst string) {
	for _, p := range []string{dst, dst + "-wal", dst + "-shm"} {
		_ = os.Remove(p)
	}
}

func pruneEmptyDirs(root string) {
	if root == "" {
		return
	}
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
}
