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
			checkCurated(t, v, srcs[0].ID, srcs[1].ID)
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

// checkCurated checks the WeChat account's curated scope: one-to-one chats
// in, groups picked one by one, WeChat Work and official accounts not
// picked, cold archive kept, and two chats only listed in chat_catalog. The
// QQ account syncs everything.
func checkCurated(t *testing.T, v *vault.Vault, wx, qq int64) {
	t.Helper()
	ctx := context.Background()
	sc, err := v.SyncScope(ctx, wx)
	if err != nil {
		t.Fatal(err)
	}
	if sc.Mode != vault.ScopeSelected || len(sc.KindModes) != 1 || sc.KindModes["direct"] != vault.ScopeAll {
		t.Errorf("wechat scope mode %q, kinds %v; want selected with direct: all", sc.Mode, sc.KindModes)
	}
	if len(sc.Exclude) != 0 || len(sc.Include) != 1 || !sc.Include[ChatHikers] {
		t.Errorf("wechat marks include %v, exclude %v; want only %s included", sc.Include, sc.Exclude, ChatHikers)
	}
	for kind, want := range map[string]string{"direct": vault.ScopeAll, "group": vault.ScopeSelected,
		"openim": vault.ScopeSelected, "official": vault.ScopeSelected} {
		if got := sc.EffectiveKindMode(kind); got != want {
			t.Errorf("%s follows %q, want %q", kind, got, want)
		}
	}
	if qs, err := v.SyncScope(ctx, qq); err != nil || qs.Narrowed() {
		t.Errorf("qq scope %+v, %v; want everything", qs, err)
	}

	chats, err := v.ScopeChats(ctx, wx)
	if err != nil {
		t.Fatal(err)
	}
	type state struct {
		kind, reason string
		in, kept     bool
		count, seen  int
	}
	got := map[string]state{}
	// The per-kind funnel: chats in scope out of chats known.
	in, known := map[string]int{}, map[string]int{}
	for _, c := range chats {
		_, reason := sc.Reason(c.Chat.Chat, c.Kind)
		got[c.Chat.Chat] = state{c.Kind, reason, c.InScope, c.Kept(), c.Count, c.Seen}
		known[c.Kind]++
		if c.InScope {
			in[c.Kind]++
		}
		if want := sc.InScope(c.Chat.Chat, c.Kind); c.InScope != want {
			t.Errorf("%s: view in_scope %v, SyncScope %v", c.Chat.Chat, c.InScope, want)
		}
	}
	want := map[string]state{
		ChatLinXia:   {"direct", vault.ScopeReasonKindAll, true, false, 12, 0},
		ChatHikers:   {"group", vault.ScopeReasonChatInclude, true, false, 10, 0},
		ChatOldOffic: {"group", vault.ScopeReasonSourceSelected, false, true, 5, 0},
		ChatDigest:   {"official", vault.ScopeReasonSourceSelected, false, true, 4, 0},
		ChatAds:      {"group", vault.ScopeReasonSourceSelected, false, false, 0, 4},
		ChatSupport:  {"openim", vault.ScopeReasonSourceSelected, false, false, 0, 2},
	}
	if len(got) != len(want) {
		t.Errorf("%d wechat scope chats, want %d: %v", len(got), len(want), got)
	}
	for chat, w := range want {
		g, ok := got[chat]
		if w.seen == 0 {
			g.seen = 0 // stored chats: seen is whatever the syncs offered
		}
		if !ok || g != w {
			t.Errorf("%s: %+v, want %+v", chat, g, w)
		}
	}
	funnel := map[string][2]int{"direct": {1, 1}, "group": {1, 3}, "openim": {0, 1}, "official": {0, 1}}
	for kind, f := range funnel {
		if in[kind] != f[0] || known[kind] != f[1] {
			t.Errorf("%s: %d of %d in scope, want %d of %d", kind, in[kind], known[kind], f[0], f[1])
		}
	}
	if n, err := v.PendingBackfill(ctx, wx); err != nil || n != 0 {
		t.Errorf("pending backfill %d, %v; want 0", n, err)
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
