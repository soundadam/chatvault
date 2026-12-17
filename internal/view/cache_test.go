package view

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// openVault is an empty scratch vault, and its one WeChat source.
func openVault(t *testing.T) (*vault.Vault, vault.Source) {
	t.Helper()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, err := v.EnsureSource(context.Background(), "wechat", "wxid_me_0001", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	return v, src
}

// storeVoice archives a voice note in v and returns its hash.
func storeVoice(t *testing.T, v *vault.Vault, src vault.Source) string {
	t.Helper()
	ctx := context.Background()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{{ServerID: 1, LocalType: 34,
		Time: 1790000000, Sender: "wxid_alice", Content: []byte("<msg/>")}}); err != nil {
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
	return sha
}

func TestPruneCache(t *testing.T) {
	ctx := context.Background()
	v, src := openVault(t)
	sha := storeVoice(t, v, src)
	gone := strings.Repeat("ab", 32)
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// What a plain prune takes and leaves; every file is 4 bytes.
	stale := []string{
		"audio/ab/" + gone + ".m4a", // the vault holds no such voice note
		"audio/ef/deep/old.m4a.tmp.m4a",
	}
	kept := []string{
		"audio/" + sha[:2] + "/" + sha + ".m4a",
		"audio/cd/new.m4a.tmp.m4a",  // may be being written
		"audio/cd/" + gone + ".m4a", // in another hash's folder
		"notes.txt",
	}
	links := map[string]string{"link": outside, "audio/cd/cd" + gone[2:] + ".ogg": victim} // the second named as a voice copy
	for _, all := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "cache")
		for _, rel := range slices.Concat(stale, kept) {
			p := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(filepath.Join(dir, stale[1]), old, old); err != nil {
			t.Fatal(err)
		}
		for rel, to := range links {
			if err := os.Symlink(to, filepath.Join(dir, rel)); err != nil {
				t.Skip(err)
			}
		}
		check := func(when string, want bool, rels ...string) {
			t.Helper()
			for _, rel := range rels {
				if _, err := os.Lstat(filepath.Join(dir, rel)); (err == nil) != want {
					t.Errorf("all=%v, %s: %s exists = %v", all, when, rel, !want)
				}
			}
		}
		wantGone, wantLeft := slices.Clone(stale), slices.Clone(kept)
		if all {
			wantGone, wantLeft = append(wantGone, kept...), nil
		}
		for rel := range links {
			if all {
				wantGone = append(wantGone, rel)
			} else {
				wantLeft = append(wantLeft, rel)
			}
		}

		var would []string
		dry, err := PruneCache(ctx, v, dir, all, true, func(p string) {
			rel, _ := filepath.Rel(dir, p)
			would = append(would, rel)
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(would)
		slices.Sort(wantGone)
		if !slices.Equal(would, wantGone) {
			t.Errorf("all=%v: dry run names %q, want %q", all, would, wantGone)
		}
		check("dry run", true, slices.Concat(wantGone, wantLeft)...)

		got, err := PruneCache(ctx, v, dir, all, false, nil)
		if err != nil || got != dry || got.Files != len(wantGone) {
			t.Errorf("all=%v: pruned %+v, %v; dry run said %+v", all, got, err, dry)
		}
		if !all && got.Bytes != 8 {
			t.Errorf("pruned %d bytes, want 8", got.Bytes)
		}
		check("pruned", false, wantGone...)
		check("pruned", true, wantLeft...)
		check("emptied folders", false, "audio/ab", "audio/ef") // ef only once its own folder went
		check("folders in use", !all, "audio", "audio/cd")
		check("the cache itself", true, ".")
	}

	// A cache folder that is itself a link is not entered either.
	link := filepath.Join(t.TempDir(), "cache")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	if got, err := PruneCache(ctx, v, link, true, false, nil); err != nil || got.Files != 0 {
		t.Errorf("linked cache: %+v, %v", got, err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("a link was followed: %v", err)
	}
}

func TestVoiceLinkingTargets(t *testing.T) {
	ctx := context.Background()
	v, _ := openVault(t)
	for name, cfg := range map[string]export.Config{
		"default-m4a":  {Format: "md", Voice: "m4a"},
		"relative-m4a": {Format: "md", Voice: "m4a", MediaMode: export.MediaRelative},
		"clone-m4a":    {Format: "md", Voice: "m4a", MediaMode: export.MediaClone}, // has its own copy
		"none-m4a":     {Format: "md", Voice: "m4a", MediaMode: export.MediaNone},
		"orig":         {Format: "md", Voice: "orig"}, // links into media/
		"plain":        {Format: "md"},
	} {
		if err := export.Save(ctx, v, name, "", cfg); err != nil {
			t.Fatal(err)
		}
	}
	got, err := VoiceLinkingTargets(ctx, v)
	if err != nil || !slices.Equal(got, []string{"default-m4a", "relative-m4a"}) {
		t.Errorf("VoiceLinkingTargets = %q, %v", got, err)
	}
}
