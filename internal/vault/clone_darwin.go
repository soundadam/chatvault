//go:build darwin

package vault

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// cloneOrCopyFile writes src to dst atomically, preferring an instant APFS
// clone and falling back to a byte copy on non-APFS volumes.
func cloneOrCopyFile(src, dst string) error {
	f, err := os.CreateTemp(filepath.Dir(dst), ".media-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()
	os.Remove(tmp)

	if err := unix.Clonefile(src, tmp, unix.CLONE_NOFOLLOW); err != nil {
		if err := plainCopyFile(src, tmp); err != nil {
			os.Remove(tmp)
			return err
		}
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
