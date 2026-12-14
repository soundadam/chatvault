package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// cacheDirName is the vault's folder of derived files: playable voice copies
// under audio/<sha[:2]>/<sha>.<format>, made again on demand. Nothing in it
// is the only copy of anything; vault.sqlite and media/ are never in it.
const cacheDirName = "cache"

var (
	// cachedVoice is a playable copy of the voice note whose hash it bears.
	cachedVoice = regexp.MustCompile(`^audio/([0-9a-f]{2})/([0-9a-f]{64})\.[a-z0-9]+$`)
	// cacheTemp is a transcode that never finished (<file>.tmp.<format>).
	cacheTemp = regexp.MustCompile(`\.tmp\.[a-z0-9]+$`)
)

// cacheTempAge is how old an unfinished transcode must be before prune takes
// it, so one being written by a running export is left alone.
const cacheTempAge = 10 * time.Minute

func (app *App) newCacheCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Show or clean the vault's cache of derived files",
		Long: `<vault>/cache holds files chatvault derives and can make again, such as
playable copies of voice notes (cache/audio). This shows how much it holds;
"cache prune" deletes what is no longer needed. vault.sqlite and media/ are
never touched.`,
		GroupID: groupSetup,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.cacheStatus()
		},
	}
	status := &cobra.Command{
		Use:   "status",
		Short: "Show what the cache holds (the default)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.cacheStatus()
		},
	}
	var all, dryRun bool
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Delete cached files nothing needs",
		Long: `Without --all, prune deletes unfinished transcodes, playable copies of voice
notes the vault no longer holds, and empty folders; files it does not
recognise are kept. --all empties the cache: everything in it is made again
when needed, but exports with media-mode relative that link playable voice
copies (--voice) need "chatvault export run --rebuild" to make them again.`,
		Example: `  chatvault cache prune --dry-run
  chatvault cache prune --all`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.cachePrune(cmd.Context(), all, dryRun)
		},
	}
	prune.Flags().BoolVar(&all, "all", false, "delete everything in the cache")
	prune.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "only say what would be deleted")
	cmd.AddCommand(status, prune)
	return cmd
}

// cacheDir returns the vault's cache folder, or "" when there is none. A
// cache that is a symlink or not a folder is an error: prune would reach
// outside the vault.
func (app *App) cacheDir() (string, error) {
	if !vault.Exists(app.VaultDir) {
		return "", fmt.Errorf("%s: %w", app.VaultDir, vault.ErrNoVault)
	}
	dir := filepath.Join(app.VaultDir, cacheDirName)
	st, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", err
	case !st.IsDir():
		return "", fmt.Errorf("%s is not a folder; leaving it alone", dir)
	}
	return dir, nil
}

type cacheUsage struct {
	files int
	bytes int64
}

func (app *App) cacheStatus() error {
	dir, err := app.cacheDir()
	if err != nil {
		return err
	}
	if dir == "" {
		fmt.Fprintf(app.Out, "cache    %s: empty\n", filepath.Join(app.VaultDir, cacheDirName))
		return nil
	}
	usage := map[string]*cacheUsage{}
	var total cacheUsage
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		top, _, nested := strings.Cut(filepath.ToSlash(rel), "/")
		if !nested {
			top = "."
		}
		u := usage[top]
		if u == nil {
			u = &cacheUsage{}
			usage[top] = u
		}
		var size int64
		if info, err := d.Info(); err == nil {
			size = info.Size()
		}
		u.files++
		u.bytes += size
		total.files++
		total.bytes += size
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(app.Out, "cache    %s: %d files, %s\n", dir, total.files, humanSize(total.bytes))
	if total.files == 0 {
		return nil
	}
	names := make([]string, 0, len(usage))
	for name := range usage {
		names = append(names, name)
	}
	slices.Sort(names)
	tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "FOLDER\tFILES\tSIZE")
	for _, name := range names {
		fmt.Fprintf(tw, "%s\t%d\t%s\n", name, usage[name].files, humanSize(usage[name].bytes))
	}
	return tw.Flush()
}

func (app *App) cachePrune(ctx context.Context, all, dryRun bool) error {
	dir, err := app.cacheDir()
	if err != nil {
		return err
	}
	if dir == "" {
		fmt.Fprintln(app.Out, "cache    nothing to prune")
		return nil
	}
	v, err := vault.OpenReadOnly(app.VaultDir)
	if err != nil {
		return err
	}
	defer v.Close()

	removed, err := pruneCache(ctx, v, dir, all, dryRun, func(p string) {
		fmt.Fprintf(app.Out, "would delete %s\n", p)
	})
	if err != nil {
		return err
	}
	verb := "deleted"
	if dryRun {
		verb = "would delete"
	}
	fmt.Fprintf(app.Out, "cache    %s %d files, %s\n", verb, removed.files, humanSize(removed.bytes))
	if all && removed.files > 0 {
		if names, _ := voiceLinkingTargets(ctx, v); len(names) > 0 {
			fmt.Fprintf(app.Out, "export targets %s link playable voice copies in the cache; make them again with `chatvault export run --rebuild`\n",
				strings.Join(names, ", "))
		}
	}
	return nil
}

// pruneCache deletes from the cache folder dir what nothing needs: with all,
// every file; otherwise unfinished transcodes older than cacheTempAge and
// playable copies of voice notes v no longer holds, leaving files it does
// not recognise alone. Folders left empty go too. With dryRun nothing is
// deleted and would is told each file instead. Links are never followed:
// WalkDir does not descend into them and os.Remove unlinks.
func pruneCache(ctx context.Context, v *vault.Vault, dir string, all, dryRun bool, would func(path string)) (cacheUsage, error) {
	var removed cacheUsage
	var keep map[string]bool // hashes of stored voice notes
	if !all {
		var err error
		if keep, err = storedVoice(ctx, v); err != nil {
			return removed, err
		}
	}
	var dirs []string
	now := time.Now()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !all {
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			switch m := cachedVoice.FindStringSubmatch(rel); {
			case !info.Mode().IsRegular():
				return nil
			case cacheTemp.MatchString(rel):
				if now.Sub(info.ModTime()) < cacheTempAge {
					return nil
				}
			case m != nil && m[1] == m[2][:2]:
				if keep[m[2]] {
					return nil
				}
			default:
				return nil // not ours to judge
			}
		}
		removed.files++
		removed.bytes += info.Size()
		if dryRun {
			if would != nil {
				would(p)
			}
			return nil
		}
		return os.Remove(p)
	})
	if err != nil {
		return removed, err
	}
	if !dryRun {
		// Deepest first, so a folder emptied by its children goes too;
		// os.Remove fails on (and so keeps) folders that still hold files.
		slices.Reverse(dirs)
		for _, d := range dirs {
			os.Remove(d)
		}
	}
	return removed, nil
}

// storedVoice returns the hashes of the voice notes the vault holds.
func storedVoice(ctx context.Context, v *vault.Vault) (map[string]bool, error) {
	rows, err := v.DB.QueryContext(ctx, `SELECT DISTINCT sha256 FROM attachments
		WHERE role = 'voice' AND status = 'stored' AND sha256 IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out[strings.ToLower(sha)] = true
	}
	return out, rows.Err()
}

// voiceLinkingTargets are the export targets whose files link into
// <vault>/cache: relative media links with voice notes made playable.
func voiceLinkingTargets(ctx context.Context, v *vault.Vault) ([]string, error) {
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range ts {
		mode := t.Config.MediaMode
		if (mode == "" || mode == export.MediaRelative) && t.Config.Voice != "" && t.Config.Voice != "orig" {
			out = append(out, t.Name)
		}
	}
	return out, nil
}
