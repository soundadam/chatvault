package cli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// exportTarget opens the vault at dir and returns its saved target name.
func exportTarget(t *testing.T, dir, name string) export.Target {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ts, err := export.Targets(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range ts {
		if tg.Name == name {
			return tg
		}
	}
	t.Fatalf("no export target %s", name)
	return export.Target{}
}

func sourceIDs(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	srcs, err := v.Sources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, s := range srcs {
		out[s.Account] = s.ID
	}
	return out
}

func TestExportAddCuratedFlags(t *testing.T) {
	dir := twoAccountVault(t)
	ids := sourceIDs(t, dir)
	mustRun(t, dir, "", "export", "add", "cur", "--format", "jsonl", "--curated",
		"--tag", "Work", "--tag", "family,work", "--folder", "/work/clients/",
		"--since-month", "2026-01", "--until-month", "2026-12")
	cfg := exportTarget(t, dir, "cur").Config
	if !cfg.CuratedOnly || !slices.Equal(cfg.Tags, []string{"family", "Work"}) || cfg.Folder != "work/clients" ||
		cfg.SinceMonth != "2026-01" || cfg.UntilMonth != "2026-12" {
		t.Errorf("saved config = %+v", cfg)
	}
	out := mustRun(t, dir, "", "export", "list")
	if !strings.Contains(out, "FILTER") || !strings.Contains(out, "curated") || !strings.Contains(out, "folder:work/clients") ||
		!strings.Contains(out, "months:2026-01..2026-12") {
		t.Errorf("export list:\n%s", out)
	}

	// --chat by name, username or number; an ambiguous name is refused
	// unless one --account settles it.
	mustRun(t, dir, "", "export", "add", "picked", "--format", "jsonl", "--chat", "OnlyA", "--chat", "room9@chatroom")
	want := []export.ChatRef{{SourceID: ids["wxid_a_1111"], Chat: "wxid_onlya"}, {SourceID: ids["wxid_b_2222"], Chat: "room9@chatroom"}}
	slices.SortFunc(want, func(a, b export.ChatRef) int { return int(a.SourceID - b.SourceID) })
	if got := exportTarget(t, dir, "picked").Config.Chats; !slices.Equal(got, want) {
		t.Errorf("chats = %+v, want %+v", got, want)
	}
	if code, _, errOut := runCLI(dir, "", "export", "add", "amb", "--format", "jsonl", "--chat", "Shared"); code == 0 ||
		!strings.Contains(folded(errOut), "wxid_b_2222") {
		t.Errorf("ambiguous --chat: %d %q", code, errOut)
	}
	mustRun(t, dir, "", "export", "add", "amb", "--format", "jsonl", "--chat", "Shared", "--account", "wxid_b")
	if got := exportTarget(t, dir, "amb").Config.Chats; !slices.Equal(got, []export.ChatRef{{SourceID: ids["wxid_b_2222"], Chat: "wxid_shared"}}) {
		t.Errorf("chats = %+v", got)
	}
	if code, _, _ := runCLI(dir, "", "export", "add", "none", "--format", "jsonl", "--chat", "nobody-at-all"); code == 0 {
		t.Error("unknown --chat accepted")
	}

	mustRun(t, dir, "", "export", "run", "picked")
	if files := exportedChats(t, filepath.Join(dir, "export", "picked")); len(files) != 2 || !files["wxid_onlya"] || !files["room9@chatroom"] {
		t.Errorf("export picked wrote %v", files)
	}
}

func TestExportAddRejectsBadMonths(t *testing.T) {
	dir := twoAccountVault(t)
	for _, args := range [][]string{
		{"--since-month", "2026-1"},
		{"--until-month", "2026-13"},
		{"--since-month", "2026-05", "--until-month", "2026-04"},
	} {
		full := append([]string{"export", "add", "bad", "--format", "md"}, args...)
		if code, _, _ := runCLI(dir, "", full...); code == 0 {
			t.Errorf("export add %v accepted", args)
		}
	}
	if out := mustRun(t, dir, "", "export", "list"); strings.Contains(out, "bad") {
		t.Errorf("a refused target was saved:\n%s", out)
	}
}

func TestExportRunCuratedAndTag(t *testing.T) {
	dir := twoAccountVault(t)
	ids := sourceIDs(t, dir)
	mustRun(t, dir, "", "export", "add", "cur", "--format", "jsonl", "--curated")
	mustRun(t, dir, "", "export", "add", "tag", "--format", "jsonl", "--tag", "family")

	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := v.ApplyScopePreset(ctx, ids["wxid_b_2222"], vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	tags := "Family"
	if err := v.SetPref(ctx, ids["wxid_a_1111"], "wxid_onlya", vault.Pref{Tags: &tags}); err != nil {
		t.Fatal(err)
	}
	v.Close()

	mustRun(t, dir, "", "export", "run", "cur")
	// Account a has no scope rows (all in); b's group waits to be picked.
	if files := exportedChats(t, filepath.Join(dir, "export", "cur")); len(files) != 2 || !files["wxid_onlya"] || !files["wxid_shared"] || files["room9@chatroom"] {
		t.Errorf("export cur wrote %v", files)
	}
	mustRun(t, dir, "", "export", "run", "tag")
	if files := exportedChats(t, filepath.Join(dir, "export", "tag")); len(files) != 1 || !files["wxid_onlya"] {
		t.Errorf("export tag wrote %v", files)
	}
}
