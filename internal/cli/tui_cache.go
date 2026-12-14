package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// The preview cache is <vault>/cache/: derived files (playable voice
// copies) made on demand and safe to delete. The Overview shows its size
// and X empties it; vault.sqlite and media/ are never touched.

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

// tuiCacheClearedMsg is the outcome of X on the Overview.
type tuiCacheClearedMsg struct {
	bytes int64
	files int
	err   error
}

// clearCache empties the preview cache off the UI loop.
func (m *uiModel) clearCache() tea.Cmd {
	dir := m.v.Dir
	m.setStatus("clearing the preview cache…", false)
	return func() tea.Msg {
		b, n, err := tuiClearCache(dir)
		return tuiCacheClearedMsg{bytes: b, files: n, err: err}
	}
}

// cacheCleared reports a cleared cache in the status line.
func (m *uiModel) cacheCleared(msg tuiCacheClearedMsg) {
	switch {
	case msg.err != nil:
		m.setStatus("clear cache: "+oneLine(msg.err.Error()), true)
	case msg.files == 0:
		m.setStatus("preview cache was already empty", false)
	default:
		m.setStatus(fmt.Sprintf("preview cache cleared: %s in %d file%s (made again when needed)",
			humanSize(msg.bytes), msg.files, plural(msg.files)), false)
	}
}
