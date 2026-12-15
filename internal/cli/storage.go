package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// collectStorageReport aggregates disk usage across every area belonging to v:
// protected core data (vault.sqlite, media/), derived preview cache (cache/),
// per-account working copies and snapshots (sources/*/*/{snapshot,plain}),
// external helper directories (via probeHelperTools), and configured export
// and backup targets (read-only info).
//
// Symlinks are never followed when measuring disk usage.
func collectStorageReport(ctx context.Context, v *vault.Vault) (StorageReport, error) {
	rep := StorageReport{VaultDir: v.Dir}

	// 1. Core vault database (vault.sqlite + WAL/SHM).
	var dbBytes int64
	var dbFiles int
	for _, name := range []string{"vault.sqlite", "vault.sqlite-wal", "vault.sqlite-shm"} {
		b, n := pathUsageNoFollow(filepath.Join(v.Dir, name))
		dbBytes += b
		dbFiles += n
	}
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "core:db",
		Group:     StorageCore,
		Label:     "Vault database",
		Path:      tilde(filepath.Join(v.Dir, "vault.sqlite")),
		Bytes:     dbBytes,
		Files:     dbFiles,
		Protected: true,
		Summary:   "Append-only plaintext SQLite vault holding all messages, contacts, search index, and settings.",
		Impact:    "Protected core data. Never deleted by storage cleanup.",
	})
	rep.CoreBytes += dbBytes
	rep.TotalVaultBytes += dbBytes

	// 2. Archived media directory.
	mediaDir := filepath.Join(v.Dir, "media")
	mediaBytes, mediaFiles := pathUsageNoFollow(mediaDir)
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "core:media",
		Group:     StorageCore,
		Label:     "Archived media",
		Path:      tilde(mediaDir),
		Bytes:     mediaBytes,
		Files:     mediaFiles,
		Protected: true,
		Summary:   "Content-addressed original images, videos, files, and voice notes archived from chats.",
		Impact:    "Protected archive data. Never deleted by storage cleanup.",
	})
	rep.CoreBytes += mediaBytes
	rep.TotalVaultBytes += mediaBytes

	// 3. Preview cache (<vault>/cache/).
	cacheBytes, cacheFiles, _ := tuiCacheSize(v.Dir)
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "cache:preview",
		Group:     StorageCache,
		Label:     "Preview & voice cache",
		Path:      tilde(tuiCacheDir(v.Dir)),
		Bytes:     cacheBytes,
		Files:     cacheFiles,
		Cleanable: cacheBytes > 0 || cacheFiles > 0,
		SafeAuto:  true,
		Summary:   "Derived playable voice copies and preview files generated on demand.",
		Impact:    "Safe to clean: removes unused files while preserving voice copies linked by relative-mode export targets; regenerated automatically when needed.",
	})
	rep.TotalVaultBytes += cacheBytes
	rep.ReclaimableBytes += cacheBytes
	rep.SafeBytes += cacheBytes

	// 4. Per-account transient sync snapshots (<vault>/sources/*/*/snapshot/).
	snapBytes, snapFiles := sourceSubdirUsage(v.Dir, "snapshot")
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:          "working:snapshots",
		Group:       StorageWorking,
		Label:       "Sync snapshots",
		Path:        tilde(filepath.Join(v.Dir, "sources", "*", "*", "snapshot")),
		Bytes:       snapBytes,
		Files:       snapFiles,
		Cleanable:   snapBytes > 0 || snapFiles > 0,
		SafeAuto:    true,
		AutoCleaned: true,
		Summary:     "Temporary file snapshots taken during sync so messaging apps can stay open.",
		Impact:      "Auto-cleaned after each sync. Deleting any leftover files from older runs is completely safe with zero impact on future syncs.",
	})
	rep.TotalVaultBytes += snapBytes
	rep.ReclaimableBytes += snapBytes
	rep.SafeBytes += snapBytes

	// 5. Per-account local working copies (<vault>/sources/*/*/plain/).
	plainBytes, plainFiles := sourceSubdirUsage(v.Dir, "plain")
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "working:plain",
		Group:     StorageWorking,
		Label:     "Sync working copies",
		Path:      tilde(filepath.Join(v.Dir, "sources", "*", "*", "plain")),
		Bytes:     plainBytes,
		Files:     plainFiles,
		Cleanable: plainBytes > 0 || plainFiles > 0,
		SafeAuto:  false,
		Summary:   "Per-account working copies kept to speed up incremental sync and media rescan.",
		Impact:    "Safe to delete (never touches vault.sqlite, media/, or saved account access). The next sync rebuilds them on demand.",
	})
	rep.TotalVaultBytes += plainBytes
	rep.ReclaimableBytes += plainBytes

	// 6. External helper tools and temporary app copies (outside vault).
	for _, tool := range probeHelperTools(ctx) {
		rep.Entries = append(rep.Entries, tool)
		rep.ToolsBytes += tool.Bytes
		rep.ReclaimableBytes += tool.Bytes
		if tool.SafeAuto {
			rep.SafeBytes += tool.Bytes
		}
	}

	// 7. Configured export and backup targets (external outputs, read-only info).
	if exports, err := export.Targets(ctx, v); err == nil {
		for _, t := range exports {
			b, n := pathUsageNoFollow(t.Dir)
			mode := or(t.Config.MediaMode, "relative")
			rep.Entries = append(rep.Entries, StorageEntry{
				ID:        "export:" + t.Name,
				Group:     StorageOutputs,
				Label:     "Export · " + t.Name,
				Path:      tilde(t.Dir),
				Bytes:     b,
				Files:     n,
				Protected: true,
				Summary:   fmt.Sprintf("%s export · media %s", t.Config.Format, mode),
				Impact:    "External export folder. Managed via `chatvault export`; never deleted from Storage.",
			})
		}
	}
	if backups, err := backup.Targets(ctx, v); err == nil {
		for _, bk := range backups {
			b, n := pathUsageNoFollow(bk.Dir)
			what := "plain backup"
			if bk.Encrypted() {
				what = "encrypted backup"
			}
			if bk.Config.IncludeMedia {
				what += " + media"
			}
			rep.Entries = append(rep.Entries, StorageEntry{
				ID:        "backup:" + bk.Name,
				Group:     StorageOutputs,
				Label:     "Backup · " + bk.Name,
				Path:      tilde(bk.Dir),
				Bytes:     b,
				Files:     n,
				Protected: true,
				Summary:   what,
				Impact:    "External backup destination. Managed via `chatvault backup`; never deleted from Storage.",
			})
		}
	}

	return rep, nil
}

// cleanStorageByID cleans a single reclaimable StorageEntry by its ID.
// Protected entries are always refused.
func cleanStorageByID(ctx context.Context, v *vault.Vault, id string) CleanResult {
	switch {
	case id == "cache:preview":
		msg := tuiCleanCache(ctx, v)
		return CleanResult{
			ID:      id,
			Label:   "Preview & voice cache",
			Bytes:   msg.bytes,
			Files:   msg.files,
			Kept:    msg.kept,
			Targets: msg.targets,
			Err:     msg.err,
		}
	case id == "working:snapshots":
		b, n, err := cleanSourceSubdirs(v.Dir, "snapshot")
		return CleanResult{
			ID:    id,
			Label: "Sync snapshots",
			Bytes: b,
			Files: n,
			Err:   err,
		}
	case id == "working:plain":
		b, n, err := cleanSourceSubdirs(v.Dir, "plain")
		return CleanResult{
			ID:    id,
			Label: "Sync working copies",
			Bytes: b,
			Files: n,
			Note:  "rebuilt automatically on the next sync",
			Err:   err,
		}
	case strings.HasPrefix(id, "tool:"):
		return cleanHelperTool(ctx, id)
	default:
		return CleanResult{
			ID:  id,
			Err: fmt.Errorf("%s is protected and cannot be deleted from Storage", id),
		}
	}
}

// cleanAllSafeStorageEntries cleans every reclaimable entry marked SafeAuto
// (preview cache via safe prune, leftover sync snapshots, and auto-cleaned
// residual helper copies). It intentionally leaves working:plain and
// tool:wechat-helper untouched unless the user cleans them explicitly.
func cleanAllSafeStorageEntries(ctx context.Context, v *vault.Vault) []CleanResult {
	rep, err := collectStorageReport(ctx, v)
	if err != nil {
		return []CleanResult{{ID: "safe-all", Label: "Safe cleanup", Err: err}}
	}
	var results []CleanResult
	for _, e := range rep.Entries {
		if e.Protected || !e.SafeAuto || !e.Cleanable {
			continue
		}
		results = append(results, cleanStorageByID(ctx, v, e.ID))
	}
	return results
}

// sourceSubdirs returns every <vault>/sources/<platform>/<account>/<subName>
// path (and legacy <vault>/sources/<account>/<subName> if present) that exists
// as a plain directory (never following symlinks).
func sourceSubdirs(vaultDir, subName string) []string {
	root := filepath.Join(vaultDir, "sources")
	st, err := os.Lstat(root)
	if err != nil || !st.IsDir() || st.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	var out []string
	platforms, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	checkDir := func(p string) {
		if info, err := os.Lstat(p); err == nil && info.IsDir() && info.Mode()&fs.ModeSymlink == 0 {
			out = append(out, p)
		}
	}
	for _, pe := range platforms {
		if !pe.IsDir() || pe.Type()&fs.ModeSymlink != 0 {
			continue
		}
		pDir := filepath.Join(root, pe.Name())
		// Legacy 1-level layout (<vault>/sources/<acct>/<subName>).
		checkDir(filepath.Join(pDir, subName))
		// Standard 2-level layout (<vault>/sources/<platform>/<acct>/<subName>).
		accts, err := os.ReadDir(pDir)
		if err != nil {
			continue
		}
		for _, ae := range accts {
			if !ae.IsDir() || ae.Type()&fs.ModeSymlink != 0 {
				continue
			}
			checkDir(filepath.Join(pDir, ae.Name(), subName))
		}
	}
	slices.Sort(out)
	return out
}

func sourceSubdirUsage(vaultDir, subName string) (bytes int64, files int) {
	for _, dir := range sourceSubdirs(vaultDir, subName) {
		b, n := pathUsageNoFollow(dir)
		bytes += b
		files += n
	}
	return bytes, files
}

func cleanSourceSubdirs(vaultDir, subName string) (bytes int64, files int, err error) {
	dirs := sourceSubdirs(vaultDir, subName)
	var errs []error
	for _, dir := range dirs {
		b, n := pathUsageNoFollow(dir)
		if rerr := os.RemoveAll(dir); rerr != nil {
			leftB, leftN := pathUsageNoFollow(dir)
			bytes += max(0, b-leftB)
			files += max(0, n-leftN)
			errs = append(errs, rerr)
			continue
		}
		bytes += b
		files += n
	}
	return bytes, files, errors.Join(errs...)
}

// pathUsageNoFollow returns regular file bytes and count under path without
// following symlinks. Missing paths return (0, 0).
func pathUsageNoFollow(path string) (bytes int64, files int) {
	st, err := os.Lstat(path)
	if err != nil {
		return 0, 0
	}
	if st.Mode()&fs.ModeSymlink != 0 {
		return 0, 0
	}
	if st.Mode().IsRegular() {
		return st.Size(), 1
	}
	if !st.IsDir() {
		return 0, 0
	}
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				bytes += info.Size()
				files++
			}
		}
		return nil
	})
	return bytes, files
}
