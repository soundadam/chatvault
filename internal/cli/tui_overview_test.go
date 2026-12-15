package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// Every test in the package sees no local messaging accounts, apps, or host
// tool directories unless it says otherwise, so TUI tests never read this
// machine's real archives or apps.
func init() {
	tuiLocalSources = func(*vault.Vault) []tuiLocalSource { return nil }
	inspectPlatforms = func(context.Context, *vault.Vault) []PlatformOverview { return nil }
	startPlatformSetup = func(*App, string, string) tea.Cmd { return nil }
	probeHelperTools = func() []StorageEntry { return nil }
	cleanHelperTool = func(id string) CleanResult { return CleanResult{ID: id} }
}

// stubLocal makes the Overview find ls on this machine for the test.
func stubLocal(t *testing.T, ls ...tuiLocalSource) {
	t.Helper()
	old := tuiLocalSources
	tuiLocalSources = func(*vault.Vault) []tuiLocalSource { return ls }
	t.Cleanup(func() { tuiLocalSources = old })
}

// drive runs cmd and feeds the model every message it and what follows
// produce that the Overview, the sync line or the lists handle.
func drive(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			drive(m, c)
		}
	case overviewMsg, tuiCacheClearedMsg, syncEventMsg, syncDoneMsg, loadedMsg, monthMsg:
		_, next := m.Update(msg)
		drive(m, next)
	}
}

func pressDrive(m *uiModel, k string) {
	_, cmd := m.Update(key(k))
	drive(m, cmd)
}

func TestUIOverviewLocalSources(t *testing.T) {
	stubLocal(t,
		tuiLocalSource{Platform: "wechat", ID: "wxid_a_1111", Self: "wxid_a", Keyed: true},
		tuiLocalSource{Platform: "wechat", ID: "wxid_b_2222", Self: "wxid_b", Hint: "chatvault keys extract --account wxid_b_2222"},
		tuiLocalSource{Platform: "qq", ID: "12345", Self: "12345", Hint: "chatvault keys import --platform qq --account 12345 <qq_key.txt>"},
		tuiLocalSource{Platform: "wechat", ID: "wxid_new_3333", Self: "wxid_new", Keyed: true},
	)
	m, _, _ := twoAccountModel(t, 140, 60)
	press(m, "4")
	got := folded(plain(m))
	for _, want := range []string{
		"Sources in the vault", "WX · wxid_a_1111 (wxid_a)", "WX · wxid_b_2222 (wxid_b)",
		"no keys", "chatvault keys extract --account wxid_b_2222",
		"Found on this machine, not in the vault",
		"QQ · 12345 · not set up", "--platform qq",
		"WX · wxid_new_3333 (wxid_new) · keys in", "press s to sync it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
	if strings.Contains(got, "QQ · 12345 (12345)") {
		t.Errorf("a self equal to the id is repeated")
	}
	if t.Failed() {
		t.Fatalf("overview:\n%s", plain(m))
	}
	// wxid_a is here with keys: nothing more to say about it.
	if strings.Contains(got, "wxid_a_1111 (wxid_a) · keys in") || strings.Contains(got, "extract --account wxid_a_1111") {
		t.Fatalf("a configured source is listed as found:\n%s", plain(m))
	}
	checkFits(t, m)
	resize(m, 60, 30)
	checkFits(t, m)

	// A source in the vault but not on this machine says so.
	stubLocal(t)
	press(m, "r")
	if got := folded(plain(m)); !strings.Contains(got, "not on this mach") || strings.Contains(got, "Found on this machine") {
		t.Fatalf("sources absent here:\n%s", plain(m))
	}
}

func TestUIOverviewSingleSourceFindsAnother(t *testing.T) {
	stubLocal(t,
		tuiLocalSource{Platform: "wechat", ID: "acct", Self: "me", Keyed: true},
		tuiLocalSource{Platform: "qq", ID: "777", Hint: "chatvault keys import --platform qq <qq_key.txt>"},
	)
	m := testModel(t)
	resize(m, 120, 40)
	press(m, "4")
	got := folded(plain(m))
	for _, want := range []string{"Sources in the vault", "WX · acct (me)", "QQ · 777 · not set up", "<qq_key.txt>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("overview lacks %q:\n%s", want, plain(m))
		}
	}
	// One source in the vault: still no A selector.
	if strings.Contains(got, "A account") || strings.Contains(got, "A source") {
		t.Fatalf("single-source vault shows A:\n%s", plain(m))
	}
	checkFits(t, m)
}

func TestShortKeyHint(t *testing.T) {
	for in, want := range map[string]string{
		"run `chatvault keys extract --account x` (or `chatvault keys import --account x keys.json`)": "chatvault keys extract --account x",
		"run `chatvault keys import --platform qq <qq_key.txt>`":                                      "chatvault keys import --platform qq <qq_key.txt>",
	} {
		if got := shortKeyHint(in); got != want {
			t.Errorf("shortKeyHint(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUIOverviewNoExports(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 30)
	press(m, "4")
	got := folded(plain(m))
	for _, want := range []string{"exports are optional", "read the vault directly", "chatvault export add <name>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("overview without exports lacks %q:\n%s", want, plain(m))
		}
	}
	if strings.Contains(got, "e export") {
		t.Fatalf("e offered with no export targets:\n%s", plain(m))
	}
	pressDrive(m, "e")
	if m.syncing || m.statusErr || !strings.Contains(m.status, "chatvault export add") {
		t.Fatalf("e without targets: syncing %v, status %q", m.syncing, m.status)
	}
	checkFits(t, m)
	resize(m, 50, 20)
	checkFits(t, m)
}

func TestUIOverviewExportKey(t *testing.T) {
	m := testModel(t)
	ctx := context.Background()
	if err := export.Save(ctx, m.v, "notes", "", export.Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	var ran atomic.Int32
	old := tuiExport
	t.Cleanup(func() { tuiExport = old })
	tuiExport = func(_ context.Context, _ *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		ran.Add(1)
		progress(pipeline.Event{Stage: pipeline.StageExport, Item: "alice", Done: 1, Total: 2})
		return &pipeline.Report{Exports: []export.Result{{Target: "notes", Written: 2}}}, nil
	}
	resize(m, 120, 30)
	press(m, "4")
	if got := plain(m); !strings.Contains(got, "e export") || strings.Contains(got, "exports are optional") {
		t.Fatalf("overview with a target:\n%s", got)
	}
	_, cmd := m.Update(key("e"))
	if !m.syncing {
		t.Fatal("e did not start the export")
	}
	if got := plain(m); !strings.Contains(got, "syncing") {
		t.Fatalf("no progress line while exporting:\n%s", got)
	}
	// Nothing else starts while it runs.
	m.Update(key("e"))
	if ran.Load() > 1 || !m.statusErr {
		t.Fatalf("second e while exporting: ran %d, status %q", ran.Load(), m.status)
	}
	drive(m, cmd)
	if m.syncing || m.statusErr || m.status != "exported: notes 2 files written, 0 removed" || ran.Load() != 1 {
		t.Fatalf("after export: syncing %v, status %q, ran %d", m.syncing, m.status, ran.Load())
	}

	tuiExport = func(context.Context, *vault.Vault, string, func(pipeline.Event)) (*pipeline.Report, error) {
		return &pipeline.Report{}, errors.New("disk full")
	}
	pressDrive(m, "e")
	if !m.statusErr || m.status != "export: disk full" {
		t.Fatalf("export error status %q", m.status)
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

func TestUIOverviewClearCache(t *testing.T) {
	m := testModel(t)
	cache := filepath.Join(m.v.Dir, "cache", "audio", "ab")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "x.m4a"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	resize(m, 120, 40)
	press(m, "4")
	if got := folded(plain(m)); !strings.Contains(got, "Preview cache") || !strings.Contains(got, "2.0 KB in 1 file · X clears it") || !strings.Contains(got, "X clear cache") {
		t.Fatalf("overview lacks the cache size:\n%s", plain(m))
	}
	checkFits(t, m)

	// Not while a sync may be writing to it.
	m.syncing = true
	pressDrive(m, "X")
	if !m.statusErr {
		t.Fatalf("X during a sync: %q", m.status)
	}
	m.syncing = false

	pressDrive(m, "X")
	if m.statusErr || !strings.Contains(m.status, "preview cache cleared: 2.0 KB in 1 file") {
		t.Fatalf("X status %q", m.status)
	}
	if n, _, _ := tuiCacheSize(m.v.Dir); n != 0 {
		t.Fatalf("cache still holds %d bytes", n)
	}
	got := folded(plain(m))
	if !strings.Contains(plain(m), "│ empty") || strings.Contains(got, "X clear") {
		t.Fatalf("overview not refreshed after X:\n%s", plain(m))
	}
	pressDrive(m, "X")
	if m.status != "preview cache was already empty" {
		t.Fatalf("second X status %q", m.status)
	}
}

func TestUISyncSelectedSource(t *testing.T) {
	m, a, _ := twoAccountModel(t, 120, 30)
	var got []pipeline.Options
	old := tuiSync
	t.Cleanup(func() { tuiSync = old })
	tuiSync = func(_ context.Context, _ *vault.Vault, opt pipeline.Options, _ func(pipeline.Event)) (*pipeline.Report, error) {
		got = append(got, opt)
		return &pipeline.Report{Added: 1}, nil
	}

	// All sources shown: s syncs every configured one.
	pressDrive(m, "s")
	if len(got) != 1 || got[0].Platform != "" || got[0].Account != "" || got[0].ToolVersion != "dev" {
		t.Fatalf("s on all sources ran %+v", got)
	}
	if strings.Contains(plain(m), "s sync wxid") {
		t.Fatalf("all-sources help names one source:\n%s", plain(m))
	}

	// A picks one: s syncs it alone, and the help says so.
	press(m, "A")
	if m.acct.only != a.ID {
		t.Fatalf("A showed %d, want %d", m.acct.only, a.ID)
	}
	if !strings.Contains(plain(m), "s sync wxid_a_1111") {
		t.Fatalf("help does not name the source s syncs:\n%s", plain(m))
	}
	_, cmd := m.Update(key("s"))
	if !strings.Contains(m.syncLine, "wxid_a_1111 only") {
		t.Fatalf("sync line %q", m.syncLine)
	}
	drive(m, cmd)
	if len(got) != 2 || got[1].Platform != "wechat" || got[1].Account != "wxid_a_1111" {
		t.Fatalf("s on one source ran %+v", got[1:])
	}
	if m.syncing || m.statusErr {
		t.Fatalf("after sync: syncing %v, status %q", m.syncing, m.status)
	}

	// The Overview marks the source s syncs.
	press(m, "4")
	if !strings.Contains(plain(m), "s syncs this") {
		t.Fatalf("overview does not mark the source s syncs:\n%s", plain(m))
	}

	// Back to all of them.
	press(m, "A")
	press(m, "A")
	pressDrive(m, "s")
	if len(got) != 3 || got[2].Account != "" {
		t.Fatalf("s after cycling back ran %+v", got[2:])
	}
}

func TestUIAccountHintNoun(t *testing.T) {
	m, _, _ := twoAccountModel(t, 120, 30)
	if got := plain(m); !strings.Contains(got, "A account") || strings.Contains(got, "A source") {
		t.Fatalf("one platform, two accounts:\n%s", got)
	}
	// A QQ account joins: A now steps through sources.
	ctx := context.Background()
	if _, err := m.v.EnsureSource(ctx, "qq", "10001", "10001"); err != nil {
		t.Fatal(err)
	}
	m.Update(m.load()())
	got := folded(plain(m))
	if !strings.Contains(got, "A source") || strings.Contains(got, "A account") || !strings.Contains(got, "Chats · all sources") {
		t.Fatalf("two platforms:\n%s", plain(m))
	}
	press(m, "4")
	if !strings.Contains(plain(m), "A source") {
		t.Fatalf("overview lacks the A hint:\n%s", plain(m))
	}
	m.guide = true
	if !strings.Contains(folded(plain(m)), "show one source") {
		t.Fatalf("guide:\n%s", plain(m))
	}
}

// With an export linking playable voice copies, X prunes like `cache prune`
// instead of emptying the cache, and says which targets keep the rest.
func TestTUICleanCacheKeepsExportLinks(t *testing.T) {
	ctx := context.Background()
	dir, keepRel := seedCacheVault(t)
	mustRun(t, dir, "", "export", "add", "md", "--format", "md", "--voice", "m4a")
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })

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

	m := newUIModel(ctx, &App{}, v)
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
	mustRun(t, dir, "", "export", "rm", "md")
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
