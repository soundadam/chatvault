package demo

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

func build(t *testing.T, lang string) (Info, *vault.Vault) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	info, err := Build(context.Background(), dir, lang)
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return info, v
}

func TestBuildShowcase(t *testing.T) {
	ctx := context.Background()
	for _, lang := range []string{"en", "zh"} {
		t.Run(lang, func(t *testing.T) {
			info, v := build(t, lang)
			if !IsDemo(info.Dir) {
				t.Fatal("no marker")
			}
			if got := Lang(info.Dir); got != lang {
				t.Fatalf("Lang() = %q, want %q", got, lang)
			}
			if info.Messages < 40 || info.Messages > 60 {
				t.Fatalf("%d messages, want 40-60", info.Messages)
			}
			if info.Bytes > 200<<10 {
				t.Fatalf("demo is %d bytes, want under 200 KB", info.Bytes)
			}
			srcs, err := v.Sources(ctx)
			if err != nil || len(srcs) != 2 {
				t.Fatalf("sources = %v, %v", srcs, err)
			}
			chats, err := v.Chats(ctx)
			if err != nil {
				t.Fatal(err)
			}
			kinds := map[string]bool{}
			hidden := 0
			for _, c := range chats {
				if c.Hidden {
					hidden++
				}
				if err := v.Entries(ctx, c.SourceID, c.Chat, 0, 1<<40, func(e *vault.Entry) error {
					kinds[e.Kind] = true
					if e.Recalled {
						kinds["recalled"] = true
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if len(chats) != 6 || hidden != 1 {
				t.Fatalf("%d chats, %d hidden; want 6, 1", len(chats), hidden)
			}
			for _, k := range []string{"text", "quote", "mixed", "file", "image", "link", "recalled"} {
				if !kinds[k] {
					t.Errorf("no %s message; have %v", k, kinds)
				}
			}
			names, err := v.FormerNames(ctx, srcs[0].ID, ChatLinXia)
			if err != nil || len(names) == 0 {
				t.Errorf("former names of Lin Xia = %v, %v", names, err)
			}
			sc, err := v.SyncScope(ctx, srcs[0].ID)
			if err != nil || !sc.Exclude[ChatOldOffic] {
				t.Fatalf("scope = %+v, %v", sc, err)
			}
			kept := 0
			if err := v.Entries(ctx, srcs[0].ID, ChatOldOffic, 0, 1<<40, func(*vault.Entry) error { kept++; return nil }); err != nil || kept != 5 {
				t.Fatalf("excluded group kept %d messages, want 5 (%v)", kept, err)
			}
			missing, err := v.CountMissing(ctx, vault.MissingFilter{})
			if err != nil {
				t.Fatal(err)
			}
			all, err := v.CountMissing(ctx, vault.MissingFilter{IncludePending: true})
			if err != nil {
				t.Fatal(err)
			}
			if missing.Items != 1 || all.Items != 2 {
				t.Errorf("missing %+v, with pending %+v; want 1 and 2", missing, all)
			}
		})
	}
}

func TestBuildDeterministic(t *testing.T) {
	a, _ := build(t, "zh")
	b, _ := build(t, "zh")
	for _, rel := range []string{"media", "cache", "sources"} {
		fa, fb := tree(t, filepath.Join(a.Dir, rel)), tree(t, filepath.Join(b.Dir, rel))
		if len(fa) == 0 || len(fa) != len(fb) {
			t.Fatalf("%s: %d vs %d files", rel, len(fa), len(fb))
		}
		for k, va := range fa {
			if fb[k] != va {
				t.Fatalf("%s/%s differs between builds", rel, k)
			}
		}
	}
}

func TestBuildRefusesNonEmptyDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(context.Background(), dir, "en"); err == nil {
		t.Fatal("Build into a non-empty folder succeeded")
	}
	if IsDemo(dir) {
		t.Fatal("marker written into a non-empty folder")
	}
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
