//go:build darwin

package vault

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// CloneFile writes src to dst atomically with the given mode, preferring an
// instant APFS clone (copy-on-write, so changing one never changes the
// other) and falling back to a byte copy on other volumes.
func CloneFile(src, dst string, mode os.FileMode) error {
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
