package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

func TestShortKeyHint(t *testing.T) {
	for in, want := range map[string]string{
		"run `chatvault keys extract --account x` (or `chatvault keys import --account x keys.json`)": "chatvault keys extract --account x",
		"run `chatvault keys import --platform qq <qq_key.txt>`":                                      "chatvault keys import --platform qq <qq_key.txt>",
	} {
		if got := view.ShortKeyHint(in); got != want {
			t.Errorf("shortKeyHint(%q) = %q, want %q", in, got, want)
		}
	}
}

// cacheVault is a vault with a preview cache holding two files, a link
// out of the cache and a link into media/, plus a file outside the vault
// the link points at.
func cacheVault(t *testing.T) (v *vault.Vault, outside, mediaFile string) {
	t.Helper()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(v.Dir, "cache")
	write(filepath.Join(cache, "audio", "ab", "abcd.m4a"), "0123456789")
	write(filepath.Join(cache, "top.wav"), "12345")
	outDir := t.TempDir()
	outside = filepath.Join(outDir, "keep.txt")
	write(outside, "not the vault's")
	mediaFile = filepath.Join(v.Dir, "media", "ab", "file.jpg")
	write(mediaFile, "jpeg")
	if err := os.Symlink(outDir, filepath.Join(cache, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mediaFile, filepath.Join(cache, "audio", "media-link")); err != nil {
		t.Fatal(err)
	}
	return v, outside, mediaFile
}

func TestTUICacheSizeAndClear(t *testing.T) {
	v, outside, mediaFile := cacheVault(t)
	n, files, err := tuiCacheSize(v.Dir)
	if err != nil || n != 15 || files != 2 {
		t.Fatalf("size = %d bytes, %d files, %v; want 15, 2 (links not followed)", n, files, err)
	}
	n, files, err = tuiClearCache(v.Dir)
	if err != nil || n != 15 || files != 2 {
		t.Fatalf("clear = %d bytes, %d files, %v", n, files, err)
	}
	entries, err := os.ReadDir(filepath.Join(v.Dir, "cache"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("cache after clear: %v, %v", entries, err)
	}
	for _, p := range []string{outside, mediaFile, filepath.Join(v.Dir, vaultDBName(t, v))} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("clearing the cache removed %s: %v", p, err)
		}
	}
	if _, err := v.Stats(context.Background()); err != nil {
		t.Fatalf("vault unusable after clearing the cache: %v", err)
	}
	// Empty and missing caches are nothing to clear.
	if n, files, err := tuiClearCache(v.Dir); n != 0 || files != 0 || err != nil {
		t.Fatalf("clearing an empty cache: %d, %d, %v", n, files, err)
	}
	if err := os.Remove(filepath.Join(v.Dir, "cache")); err != nil {
		t.Fatal(err)
	}
	if n, files, err := tuiClearCache(v.Dir); n != 0 || files != 0 || err != nil {
		t.Fatalf("clearing a missing cache: %d, %d, %v", n, files, err)
	}
	if _, _, err := tuiClearCache(""); err == nil {
		t.Fatal("cleared the cache of no vault")
	}
}

// vaultDBName is the vault's database file, which must survive.
func vaultDBName(t *testing.T, v *vault.Vault) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(v.Dir, "vault.sqlite")); err != nil {
		t.Fatalf("no vault.sqlite in %s: %v", v.Dir, err)
	}
	return "vault.sqlite"
}

func TestTUIClearCacheRefusesALinkedCache(t *testing.T) {
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	elsewhere := t.TempDir()
	keep := filepath.Join(elsewhere, "keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(v.Dir, "cache")); err != nil {
		t.Fatal(err)
	}
	if n, files, err := tuiCacheSize(v.Dir); n != 0 || files != 0 || err != nil {
		t.Fatalf("size of a linked cache: %d, %d, %v", n, files, err)
	}
	if _, _, err := tuiClearCache(v.Dir); err == nil {
		t.Fatal("cleared a cache that links elsewhere")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("what the linked cache points at is gone: %v", err)
	}
}

// With an export linking playable voice copies, X prunes like `cache prune`
// instead of emptying the cache, and says which targets keep the rest.
func TestTUICleanCacheKeepsExportLinks(t *testing.T) {
	ctx := context.Background()
	dir, keepRel := seedCacheVault(t)
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	if err := export.Save(ctx, v, "md", "", export.Config{Format: "md", Voice: "m4a"}); err != nil {
		t.Fatal(err)
	}

	msg := tuiCleanCache(ctx, v)
	if msg.err != nil || msg.files != 2 || msg.kept != 3 || strings.Join(msg.targets, ",") != "md" {
		t.Fatalf("clean = %+v; want 2 pruned, 3 kept, targets [md]", msg)
	}
	for rel, want := range map[string]bool{
		keepRel:                            true,  // an export may link it
		"cache/audio/ab":                   false, // orphan and old temp file, then the empty folder
		"cache/audio/cd/fresh.m4a.tmp.m4a": true,  // may be being written
		"cache/notes.txt":                  true,  // not ours to judge
		"vault.sqlite":                     true,
		"media":                            true,
	} {
		if exists(dir, rel) != want {
			t.Errorf("%s exists = %v, want %v", rel, !want, want)
		}
	}

	m := newUIModel(ctx, Config{}, v)
	m.cacheCleared(msg)
	for _, want := range []string{"freed 8 B in 2 files", "kept 3 files linked by export targets md",
		"chatvault cache prune --all", "chatvault export run --rebuild"} {
		if m.statusErr || !strings.Contains(m.status, want) {
			t.Fatalf("status %q lacks %q", m.status, want)
		}
	}

	// Nothing left to prune: still names the targets.
	m.cacheCleared(tuiCleanCache(ctx, v))
	if !strings.Contains(m.status, "nothing unused to clear; kept 3 files") {
		t.Fatalf("second X status %q", m.status)
	}

	// Without such targets, X empties the cache.
	if err := export.Remove(ctx, v, "md", false); err != nil {
		t.Fatal(err)
	}
	msg = tuiCleanCache(ctx, v)
	if msg.err != nil || msg.files != 3 || msg.kept != 0 || len(msg.targets) != 0 {
		t.Fatalf("clean without linking targets = %+v", msg)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "cache")); err != nil || len(entries) != 0 {
		t.Fatalf("cache after clean: %v, %v", entries, err)
	}
}

// If the export targets cannot be read, X refuses rather than guess.
func TestTUICleanCacheRefusesUnreadableTargets(t *testing.T) {
	ctx := context.Background()
	dir, keepRel := seedCacheVault(t)
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if msg := tuiCleanCache(cctx, v); msg.err == nil {
		t.Fatalf("cleaned with unreadable targets: %+v", msg)
	}
	if !exists(dir, keepRel) || !exists(dir, "cache/notes.txt") {
		t.Fatal("refused clean still deleted files")
	}
}
