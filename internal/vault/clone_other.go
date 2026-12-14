//go:build !darwin

package vault

import (
	"os"
	"path/filepath"
)

func cloneOrCopyFile(src, dst string) error {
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
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
