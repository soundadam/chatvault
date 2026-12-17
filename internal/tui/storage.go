package tui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// collectStorageReport aggregates disk usage across every area belonging to v:
// protected core data (vault.sqlite, media/), derived preview cache (cache/),
// per-account working copies and snapshots (sources/*/*/{snapshot,plain}),
// external helper directories (via probeHelperTools), and configured export
// and backup targets (read-only info).
//
// Symlinks are never followed when measuring disk usage. Labels and
// explanations are in the language ctx carries (withUILang), English by
// default. In a sandbox (withSandbox: the demo) nothing outside v.Dir is
// measured: probeHelperTools is not called.
func collectStorageReport(ctx context.Context, v *vault.Vault) (StorageReport, error) {
	rep := StorageReport{VaultDir: v.Dir}
	l := newLoc(LangFromContext(ctx))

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
		Label:     l.T("Vault database"),
		Path:      tilde(filepath.Join(v.Dir, "vault.sqlite")),
		Bytes:     dbBytes,
		Files:     dbFiles,
		Protected: true,
		Summary:   l.T("Append-only plaintext SQLite vault holding all messages, contacts, search index, and settings."),
		Impact:    l.T("Protected core data. Never deleted by storage cleanup."),
	})
	rep.CoreBytes += dbBytes
	rep.TotalVaultBytes += dbBytes

	// 2. Archived media directory.
	mediaDir := filepath.Join(v.Dir, "media")
	mediaBytes, mediaFiles := pathUsageNoFollow(mediaDir)
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "core:media",
		Group:     StorageCore,
		Label:     l.T("Archived media"),
		Path:      tilde(mediaDir),
		Bytes:     mediaBytes,
		Files:     mediaFiles,
		Protected: true,
		Summary:   l.T("Content-addressed original images, videos, files, and voice notes archived from chats."),
		Impact:    l.T("Protected archive data. Never deleted by storage cleanup."),
	})
	rep.CoreBytes += mediaBytes
	rep.TotalVaultBytes += mediaBytes

	// 3. Preview cache (<vault>/cache/).
	cacheBytes, cacheFiles, _ := tuiCacheSize(v.Dir)
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "cache:preview",
		Group:     StorageCache,
		Label:     l.T("Preview & voice cache"),
		Path:      tilde(tuiCacheDir(v.Dir)),
		Bytes:     cacheBytes,
		Files:     cacheFiles,
		Cleanable: cacheBytes > 0 || cacheFiles > 0,
		SafeAuto:  true,
		Summary:   l.T("Derived playable voice copies and preview files generated on demand."),
		Impact:    l.T("Safe to clean: removes unused files while preserving voice copies linked by relative-mode export targets; regenerated automatically when needed."),
	})
	rep.TotalVaultBytes += cacheBytes
	rep.ReclaimableBytes += cacheBytes
	rep.SafeBytes += cacheBytes

	// 4. Per-account transient sync snapshots (<vault>/sources/*/*/snapshot/).
	snapBytes, snapFiles := sourceSubdirUsage(v.Dir, "snapshot")
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:          "working:snapshots",
		Group:       StorageWorking,
		Label:       l.T("Sync snapshots"),
		Path:        tilde(filepath.Join(v.Dir, "sources", "*", "*", "snapshot")),
		Bytes:       snapBytes,
		Files:       snapFiles,
		Cleanable:   snapBytes > 0 || snapFiles > 0,
		SafeAuto:    true,
		AutoCleaned: true,
		Summary:     l.T("Temporary file snapshots taken during sync so messaging apps can stay open."),
		Impact:      l.T("Auto-cleaned after each sync. Deleting any leftover files from older runs is completely safe with zero impact on future syncs."),
	})
	rep.TotalVaultBytes += snapBytes
	rep.ReclaimableBytes += snapBytes
	rep.SafeBytes += snapBytes

	// 5. Per-account local working copies (<vault>/sources/*/*/plain/).
	plainBytes, plainFiles := sourceSubdirUsage(v.Dir, "plain")
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "working:plain",
		Group:     StorageWorking,
		Label:     l.T("Sync working copies"),
		Path:      tilde(filepath.Join(v.Dir, "sources", "*", "*", "plain")),
		Bytes:     plainBytes,
		Files:     plainFiles,
		Cleanable: plainBytes > 0 || plainFiles > 0,
		SafeAuto:  false,
		Summary:   l.T("Per-account working copies kept to speed up incremental sync and media rescan."),
		Impact:    l.T("Safe to delete (never touches vault.sqlite, media/, or saved account access). The next sync rebuilds them on demand."),
	})
	rep.TotalVaultBytes += plainBytes
	rep.ReclaimableBytes += plainBytes

	// 5b. Pre-migration / pre-rebuild / pre-merge vault snapshots
	// (<vault>/.migrations/), capped at the newest few by the vault itself.
	migDir := filepath.Join(v.Dir, vault.MigrationsDirName)
	migBytes, migFiles := pathUsageNoFollow(migDir)
	rep.Entries = append(rep.Entries, StorageEntry{
		ID:        "working:migrations",
		Group:     StorageWorking,
		Label:     l.T("Migration snapshots"),
		Path:      tilde(migDir),
		Bytes:     migBytes,
		Files:     migFiles,
		Cleanable: migBytes > 0 || migFiles > 0,
		SafeAuto:  false,
		Summary:   l.T("Full copies of vault.sqlite taken before each schema upgrade, doctor rebuild, or merge; only the newest 3 are kept."),
		Impact:    l.T("Safe to delete once the vault works. Deleting removes your way back to the state before the last upgrade, rebuild, or merge."),
	})
	rep.TotalVaultBytes += migBytes
	rep.ReclaimableBytes += migBytes

	// 6. External helper tools and temporary app copies (outside vault);
	// never in a sandbox.
	var tools []StorageEntry
	if !inSandbox(ctx) {
		tools = probeHelperTools(ctx)
	}
	for _, tool := range tools {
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
			mode := view.Or(t.Config.MediaMode, "relative")
			rep.Entries = append(rep.Entries, StorageEntry{
				ID:        "export:" + t.Name,
				Group:     StorageOutputs,
				Label:     l.Tf("Export · %s", t.Name),
				Path:      tilde(t.Dir),
				Bytes:     b,
				Files:     n,
				Protected: true,
				Summary:   l.Tf("%s export · media %s", t.Config.Format, mode),
				Impact:    l.T("External export folder. Managed via `chatvault export`; never deleted from Storage."),
			})
		}
	}
	if backups, err := backup.Targets(ctx, v); err == nil {
		for _, bk := range backups {
			b, n := pathUsageNoFollow(bk.Dir)
			what := l.T("plain backup")
			if bk.Encrypted() {
				what = l.T("encrypted backup")
			}
			if bk.Config.IncludeMedia {
				what += l.T(" + media")
			}
			rep.Entries = append(rep.Entries, StorageEntry{
				ID:        "backup:" + bk.Name,
				Group:     StorageOutputs,
				Label:     l.Tf("Backup · %s", bk.Name),
				Path:      tilde(bk.Dir),
				Bytes:     b,
				Files:     n,
				Protected: true,
				Summary:   what,
				Impact:    l.T("External backup destination. Managed via `chatvault backup`; never deleted from Storage."),
			})
		}
	}

	return rep, nil
}

// cleanStorageByID cleans a single reclaimable StorageEntry by its ID.
// Protected entries are always refused, and so are helper tools in a
// sandbox.
func cleanStorageByID(ctx context.Context, v *vault.Vault, id string) CleanResult {
	l := newLoc(LangFromContext(ctx))
	switch {
	case id == "cache:preview":
		msg := tuiCleanCache(ctx, v)
		return CleanResult{
			ID:      id,
			Label:   l.T("Preview & voice cache"),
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
			Label: l.T("Sync snapshots"),
			Bytes: b,
			Files: n,
			Err:   err,
		}
	case id == "working:plain":
		b, n, err := cleanSourceSubdirs(v.Dir, "plain")
		return CleanResult{
			ID:    id,
			Label: l.T("Sync working copies"),
			Bytes: b,
			Files: n,
			Note:  l.T("rebuilt automatically on the next sync"),
			Err:   err,
		}
	case id == "working:migrations":
		b, n, err := cleanMigrationSnapshots(v.Dir)
		return CleanResult{
			ID:    id,
			Label: l.T("Migration snapshots"),
			Bytes: b,
			Files: n,
			Err:   err,
		}
	case strings.HasPrefix(id, "tool:") && inSandbox(ctx):
		return CleanResult{ID: id, Err: errors.New(l.T("the demo never touches helper tools outside its folder"))}
	case strings.HasPrefix(id, "tool:"):
		return cleanHelperTool(ctx, id)
	default:
		return CleanResult{
			ID:  id,
			Err: errors.New(l.Tf("%s is protected and cannot be deleted from Storage", id)),
		}
	}
}

type sandboxCtxKey struct{}

// withSandbox marks ctx as the demo's: storage measures and cleans only
// inside the vault's own folder, never helper tools or apps elsewhere.
func withSandbox(ctx context.Context) context.Context {
	return context.WithValue(ctx, sandboxCtxKey{}, true)
}

// inSandbox reports whether ctx is the demo's.
func inSandbox(ctx context.Context) bool {
	b, _ := ctx.Value(sandboxCtxKey{}).(bool)
	return b
}

// cleanAllSafeStorageEntries cleans every reclaimable entry marked SafeAuto
// (preview cache via safe prune, leftover sync snapshots, and auto-cleaned
// residual helper copies). It intentionally leaves working:plain and
// tool:wechat-helper untouched unless the user cleans them explicitly.
func cleanAllSafeStorageEntries(ctx context.Context, v *vault.Vault) []CleanResult {
	rep, err := collectStorageReport(ctx, v)
	if err != nil {
		return []CleanResult{{ID: "safe-all", Label: newLoc(LangFromContext(ctx)).T("Safe cleanup"), Err: err}}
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

// cleanMigrationSnapshots deletes the regular *.sqlite files directly inside
// <dir>/.migrations. It never follows symlinks: a symlinked .migrations is
// refused, and symlinks, subdirectories and other files inside it are left
// alone. A missing directory is not an error.
func cleanMigrationSnapshots(dir string) (bytes int64, files int, err error) {
	mig := filepath.Join(dir, vault.MigrationsDirName)
	st, err := os.Lstat(mig)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if !st.IsDir() {
		return 0, 0, errors.New(mig + " is not a plain directory; not touching it")
	}
	ents, err := os.ReadDir(mig)
	if err != nil {
		return 0, 0, err
	}
	var errs []error
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".sqlite") {
			continue
		}
		p := filepath.Join(mig, e.Name())
		info, ierr := os.Lstat(p)
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		if rerr := os.Remove(p); rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		bytes += info.Size()
		files++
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
