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
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// cacheDirName is the vault's folder of derived files: playable voice copies
// under audio/<sha[:2]>/<sha>.<format>, made again on demand. Nothing in it
// is the only copy of anything; vault.sqlite and media/ are never in it.
const cacheDirName = "cache"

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

func (app *App) cacheStatus() error {
	dir, err := app.cacheDir()
	if err != nil {
		return err
	}
	if dir == "" {
		fmt.Fprintf(app.Out, "cache    %s: empty\n", filepath.Join(app.VaultDir, cacheDirName))
		return nil
	}
	usage := map[string]*view.CacheUsage{}
	var total view.CacheUsage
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
			u = &view.CacheUsage{}
			usage[top] = u
		}
		var size int64
		if info, err := d.Info(); err == nil {
			size = info.Size()
		}
		u.Files++
		u.Bytes += size
		total.Files++
		total.Bytes += size
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(app.Out, "cache    %s: %d files, %s\n", dir, total.Files, view.HumanSize(total.Bytes))
	if total.Files == 0 {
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
		fmt.Fprintf(tw, "%s\t%d\t%s\n", name, usage[name].Files, view.HumanSize(usage[name].Bytes))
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

	removed, err := view.PruneCache(ctx, v, dir, all, dryRun, func(p string) {
		fmt.Fprintf(app.Out, "would delete %s\n", p)
	})
	if err != nil {
		return err
	}
	verb := "deleted"
	if dryRun {
		verb = "would delete"
	}
	fmt.Fprintf(app.Out, "cache    %s %d files, %s\n", verb, removed.Files, view.HumanSize(removed.Bytes))
	if all && removed.Files > 0 {
		if names, _ := view.VoiceLinkingTargets(ctx, v); len(names) > 0 {
			fmt.Fprintf(app.Out, "export targets %s link playable voice copies in the cache; make them again with `chatvault export run --rebuild`\n",
				strings.Join(names, ", "))
		}
	}
	return nil
}
