//go:build !darwin

package vault

import (
	"os"
	"path/filepath"
)

// CloneFile writes a copy of src to dst atomically with the given mode.
// Never a hard link: a change to one would change the other.
func CloneFile(src, dst string, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".media-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()

	if err := plainCopyFile(src, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
