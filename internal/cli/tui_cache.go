package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/vault"
)

// The preview cache is <vault>/cache/: derived files (playable voice
// copies) made on demand. The Overview shows its size and X cleans it:
// emptied outright when no export links into it, otherwise pruned like
// `chatvault cache prune` so export links keep working. vault.sqlite and
// media/ are never touched.

// tuiCacheDir is the preview cache of the vault in dir.
func tuiCacheDir(vaultDir string) string { return filepath.Join(vaultDir, "cache") }

// tuiCacheSize is the bytes and files under <vault>/cache/. Symbolic links
// are counted as themselves, never followed; a missing cache is empty.
func tuiCacheSize(vaultDir string) (bytes int64, files int, err error) {
	dir := tuiCacheDir(vaultDir)
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if !st.IsDir() {
		return 0, 0, nil // a symlink or a file: nothing of ours to count
	}
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // gone while walking
			}
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			bytes += info.Size()
			files++
		}
		return nil
	})
	return bytes, files, err
}

// tuiClearCache deletes everything under <vault>/cache/, keeping the
// directory itself, and returns the bytes and files freed. Links inside
// the cache are removed, not followed; a cache that is itself a link (or
// not a directory) is left alone with an error, since what it points to is
// not the vault's to delete.
func tuiClearCache(vaultDir string) (bytes int64, files int, err error) {
	if vaultDir == "" {
		return 0, 0, errors.New("no vault directory")
	}
	dir := tuiCacheDir(vaultDir)
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
		return 0, 0, fmt.Errorf("%s is not a plain directory; left as it is", tilde(dir))
	}
	bytes, files, err = tuiCacheSize(vaultDir)
	if err != nil {
		return 0, 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, err
	}
	var errs []error
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		// ReadDir names are single path elements, so p stays in dir;
		// RemoveAll unlinks a symlink rather than descending into it.
		if filepath.Dir(p) != dir {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		left, n, _ := tuiCacheSize(vaultDir)
		return max(0, bytes-left), max(0, files-n), err
	}
	return bytes, files, nil
}

// tuiPruneCache deletes from <vault>/cache/ only what `chatvault cache
// prune` would (unfinished transcodes and copies of voice notes the vault
// no longer holds) and returns what it freed and how many files are left.
// The same link rules as tuiClearCache apply.
func tuiPruneCache(ctx context.Context, v *vault.Vault) (bytes int64, files, kept int, err error) {
	dir := tuiCacheDir(v.Dir)
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, 0, nil
	}
	if err != nil {
		return 0, 0, 0, err
	}
	if st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
		return 0, 0, 0, fmt.Errorf("%s is not a plain directory; left as it is", tilde(dir))
	}
	u, err := pruneCache(ctx, v, dir, false, false, nil)
	_, kept, _ = tuiCacheSize(v.Dir)
	return u.bytes, u.files, kept, err
}

// tuiCleanCache is X: it empties the cache when no export target links
// into it, and otherwise prunes it, naming the targets that keep the rest.
// If the targets cannot be read it refuses rather than guess.
func tuiCleanCache(ctx context.Context, v *vault.Vault) tuiCacheClearedMsg {
	targets, err := voiceLinkingTargets(ctx, v)
	if err != nil {
		return tuiCacheClearedMsg{err: fmt.Errorf("reading export targets: %w", err)}
	}
	if len(targets) == 0 {
		b, n, err := tuiClearCache(v.Dir)
		return tuiCacheClearedMsg{bytes: b, files: n, err: err}
	}
	b, n, kept, err := tuiPruneCache(ctx, v)
	return tuiCacheClearedMsg{bytes: b, files: n, kept: kept, targets: targets, err: err}
}

// tuiCacheClearedMsg is the outcome of X on the Overview.
type tuiCacheClearedMsg struct {
	bytes   int64
	files   int
	kept    int      // files left because export targets may link them
	targets []string // export targets linking playable voice copies
	err     error
}

// clearCache cleans the preview cache off the UI loop.
func (m *uiModel) clearCache() tea.Cmd {
	ctx, v := m.ctx, m.v
	m.setStatus("clearing the preview cache…", false)
	return func() tea.Msg { return tuiCleanCache(ctx, v) }
}

// cacheCleared reports a cleaned cache in the status line.
func (m *uiModel) cacheCleared(msg tuiCacheClearedMsg) {
	switch {
	case msg.err != nil:
		m.setStatus("clear cache: "+oneLine(msg.err.Error()), true)
	case msg.kept > 0:
		freed := "nothing unused to clear"
		if msg.files > 0 {
			freed = fmt.Sprintf("freed %s in %d file%s", humanSize(msg.bytes), msg.files, plural(msg.files))
		}
		m.setStatus(fmt.Sprintf("preview cache: %s; kept %d file%s linked by export targets %s — to drop them: `chatvault cache prune --all`, then `chatvault export run --rebuild`",
			freed, msg.kept, plural(msg.kept), strings.Join(msg.targets, ", ")), false)
	case msg.files == 0:
		m.setStatus("preview cache was already empty", false)
	default:
		m.setStatus(fmt.Sprintf("preview cache cleared: %s in %d file%s (made again when needed)",
			humanSize(msg.bytes), msg.files, plural(msg.files)), false)
	}
}
