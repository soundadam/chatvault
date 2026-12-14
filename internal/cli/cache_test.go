package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// seedCacheVault is a scratch vault holding one voice note, with a cache
// that has a playable copy of it, a copy of a voice note the vault does not
// hold, unfinished transcodes old and new, and a file of unknown origin.
func seedCacheVault(t *testing.T) (dir, keepRel string) {
	t.Helper()
	ctx := context.Background()
	dir = t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_0001", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{{ServerID: 1, LocalType: 34,
		Time: time.Date(2026, 10, 5, 12, 0, 0, 0, time.Local).Unix(), Sender: "wxid_alice", Content: []byte("<msg/>")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	var msgID int64
	if err := v.DB.QueryRow(`SELECT id FROM messages LIMIT 1`).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := v.StoreMediaBytes([]byte("#!SILK_V3 voice"), "silk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: msgID, SourceID: src.ID, Role: "voice",
		Status: vault.MediaStored, SHA256: sha, Ext: "silk", Size: size, RelPath: rel}}); err != nil {
		t.Fatal(err)
	}

	gone := strings.Repeat("ab", 32)
	keepRel = "cache/audio/" + sha[:2] + "/" + sha + ".m4a"
	old := time.Now().Add(-time.Hour)
	for rel, mtime := range map[string]time.Time{
		keepRel:                           {},
		"cache/audio/ab/" + gone + ".m4a": {},
		"cache/audio/ab/" + gone + ".m4a.tmp.m4a": old,
		"cache/audio/cd/fresh.m4a.tmp.m4a":        {},
		"cache/notes.txt":                         {},
	} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !mtime.IsZero() {
			os.Chtimes(p, mtime, mtime)
		}
	}
	return dir, keepRel
}

func exists(dir, rel string) bool {
	_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

func TestCacheStatusAndPrune(t *testing.T) {
	dir, keepRel := seedCacheVault(t)

	out := mustRun(t, dir, "", "cache")
	for _, want := range []string{"5 files", "audio", "4"} {
		if !strings.Contains(out, want) {
			t.Fatalf("cache status lacks %q:\n%s", want, out)
		}
	}
	if out2 := mustRun(t, dir, "", "cache", "status"); out2 != out {
		t.Fatalf("cache status differs from cache:\n%s\n%s", out2, out)
	}

	out = mustRun(t, dir, "", "cache", "prune", "--dry-run")
	if !strings.Contains(out, "would delete 2 files") {
		t.Fatalf("dry run:\n%s", out)
	}
	if !exists(dir, "cache/audio/ab") {
		t.Fatal("dry run deleted files")
	}

	out = mustRun(t, dir, "", "cache", "prune")
	if !strings.Contains(out, "deleted 2 files") {
		t.Fatalf("prune:\n%s", out)
	}
	for rel, want := range map[string]bool{
		keepRel:                            true,  // the vault holds its voice note
		"cache/audio/ab":                   false, // orphan and old temp file, then the empty folder
		"cache/audio/cd/fresh.m4a.tmp.m4a": true,  // may be being written
		"cache/notes.txt":                  true,  // not ours to judge
	} {
		if exists(dir, rel) != want {
			t.Errorf("%s exists = %v, want %v", rel, !want, want)
		}
	}

	mustRun(t, dir, "", "export", "add", "md", "--format", "md", "--voice", "m4a")
	out = mustRun(t, dir, "", "cache", "prune", "--all")
	if !strings.Contains(out, "deleted 3 files") || !strings.Contains(out, "export targets md link playable voice copies") {
		t.Fatalf("prune --all:\n%s", out)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "cache"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("cache after prune --all: %v %v", entries, err)
	}
	if !exists(dir, "media") {
		t.Fatal("media/ removed")
	}
	if _, err := os.Stat(filepath.Join(dir, "vault.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestCacheRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	elsewhere := t.TempDir()
	victim := filepath.Join(elsewhere, "keep.txt")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "cache")); err != nil {
		t.Skip(err)
	}
	if code, _, _ := runCLI(dir, "", "cache", "prune", "--all"); code == 0 {
		t.Fatal("prune followed a symlinked cache")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal(err)
	}
	// No cache at all is fine.
	os.Remove(filepath.Join(dir, "cache"))
	if out := mustRun(t, dir, "", "cache", "prune"); !strings.Contains(out, "nothing to prune") {
		t.Fatalf("prune without cache:\n%s", out)
	}
}
