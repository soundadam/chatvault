package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// Every test in the package sees no local messaging apps, accounts or host
// tool directories unless it says otherwise, and no terminal setup runs, so
// TUI tests never read this machine's real archives or apps.
func init() {
	inspectPlatforms = func(context.Context, *vault.Vault) []PlatformOverview { return nil }
	startPlatformSetup = func(context.Context, Config, string, string) tea.Cmd { return nil }
	probeHelperTools = func(context.Context) []StorageEntry { return nil }
	cleanHelperTool = func(_ context.Context, id string) CleanResult { return CleanResult{ID: id} }
}

// stubTools makes Storage find helper tool entries for the test, recording
// which ids get cleaned.
func stubTools(t *testing.T, tools ...StorageEntry) *[]string {
	t.Helper()
	var mu sync.Mutex
	var cleaned []string
	oldProbe, oldClean := probeHelperTools, cleanHelperTool
	probeHelperTools = func(context.Context) []StorageEntry {
		mu.Lock()
		defer mu.Unlock()
		var out []StorageEntry
		for _, e := range tools {
			if slices.Contains(cleaned, e.ID) {
				e.Bytes, e.Files, e.Cleanable = 0, 0, false
			}
			out = append(out, e)
		}
		return out
	}
	cleanHelperTool = func(_ context.Context, id string) CleanResult {
		mu.Lock()
		defer mu.Unlock()
		cleaned = append(cleaned, id)
		for _, e := range tools {
			if e.ID == id {
				return CleanResult{ID: id, Label: e.Label, Bytes: e.Bytes, Files: e.Files}
			}
		}
		return CleanResult{ID: id}
	}
	t.Cleanup(func() { probeHelperTools, cleanHelperTool = oldProbe, oldClean })
	return &cleaned
}

// drive runs cmd and feeds the model every message it and what follows
// produce, the sync's and a terminal setup's included.
func drive(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			drive(m, c)
		}
	case storageLoadedMsg, storageCleanedMsg, sourcesLoadedMsg, onboardPlatformsMsg, SetupFinishedMsg,
		tuiCacheClearedMsg, syncEventMsg, syncDoneMsg, loadedMsg, monthMsg, curateLoadedMsg, curatePreviewMsg:
		_, next := m.Update(msg)
		drive(m, next)
	}
}

func pressDrive(m *uiModel, k string) {
	_, cmd := m.Update(key(k))
	drive(m, cmd)
}

func storageOf(m *uiModel) *storageScreen { return m.screens[scrStorage].(*storageScreen) }

// selectEntry moves the Storage cursor onto entry id.
func selectEntry(t *testing.T, m *uiModel, id string) {
	t.Helper()
	s := storageOf(m)
	press(m, "g")
	for range s.order {
		if e := s.selected(); e != nil && e.ID == id {
			return
		}
		press(m, "j")
	}
	t.Fatalf("no storage entry %q", id)
}

func writeFile(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUIStorageBreakdownAndOverview(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	ctx := context.Background()
	if err := export.Save(ctx, m.v, "notes", "", export.Config{Format: "md", MediaMode: export.MediaClone}); err != nil {
		t.Fatal(err)
	}
	if err := backup.Save(ctx, m.v, "nas", t.TempDir(), backup.Config{IncludeMedia: true}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(m.v.Dir, "cache", "audio", "ab", "x.m4a"), 2048)
	stubTools(t, StorageEntry{ID: "tool:qq", Group: StorageTools, Label: "QQ temp app copy", Path: "~/tmp/QQ.app",
		Bytes: 3 << 20, Files: 4, Cleanable: true, SafeAuto: true, AutoCleaned: true, Summary: "A copy of QQ used once for setup.", Impact: "Safe to delete."})
	resize(m, 140, 60)
	press(m, "7")
	if m.active != scrStorage {
		t.Fatalf("7 showed screen %d", m.active)
	}
	got := folded(plain(m))
	for _, want := range []string{
		"vault total", "protected", "reclaimable", "safe to clean", "helper tools 3.0 MB",
		"Protected vault data", "Vault database", "Archived media",
		"Cache & working copies", "Preview & voice cache 2.0 KB safe", "Sync snapshots empty auto-cleaned", "Sync working copies empty optional",
		"Helper tools & temp files", "QQ temp app copy 3.0 MB auto-cleaned",
		"External outputs", "Export · notes", "Backup · nas", "output",
		// The first entry's card (quiet: its state, not its prose).
		"protected · never deleted",
		// The vault overview below it.
		"Vault overview", "Messages by kind", "direct", "stored", "2 (25 B)", "pending", "missing",
		"notes md · media clone", "nas plain + media", "e export now", "Recent syncs", "+34 new",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("storage lacks %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("storage:\n%s", plain(m))
	}
	for _, no := range []string{"Append-only plaintext SQLite vault", "Protected core data", "s sync now · M rescan media"} {
		if strings.Contains(got, no) {
			t.Errorf("quiet storage shows %q", no)
		}
	}
	checkFits(t, m)
	m.detailed = true
	got = folded(plain(m))
	for _, want := range []string{"Append-only plaintext SQLite vault", "Protected core data", "protected · never deleted", "Vault overview", "s sync now · M rescan media"} {
		if !strings.Contains(got, want) {
			t.Errorf("detailed storage lacks %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("detailed storage:\n%s", plain(m))
	}
	checkFits(t, m)
	m.detailed = false

	// An empty auto-cleaned entry says cleanup left nothing behind.
	selectEntry(t, m, "working:snapshots")
	if got := folded(plain(m)); !strings.Contains(got, "auto-cleanup left zero residual files") || !strings.Contains(got, "already clean") {
		t.Fatalf("snapshots card:\n%s", plain(m))
	}
	selectEntry(t, m, "cache:preview")
	if got := folded(plain(m)); !strings.Contains(got, "d clean this item") || !strings.Contains(got, "2.0 KB in 1 file") {
		t.Fatalf("cache card:\n%s", plain(m))
	}

	// Every size fits; narrow, enter shows the details and esc goes back.
	for _, size := range [][2]int{{140, 40}, {120, 30}, {96, 24}, {95, 24}, {80, 20}, {60, 16}, {44, 12}, {20, 8}} {
		resize(m, size[0], size[1])
		checkFits(t, m)
		press(m, "j")
		checkFits(t, m)
		if size[0] < splitWide {
			press(m, "enter")
			if !storageOf(m).detail || !strings.Contains(plain(m), "Details") && size[0] >= 30 {
				t.Fatalf("%dx%d: enter did not show the details:\n%s", size[0], size[1], plain(m))
			}
			press(m, "j")
			checkFits(t, m)
			press(m, "esc")
			if storageOf(m).detail {
				t.Fatalf("%dx%d: esc did not go back", size[0], size[1])
			}
		}
		press(m, "?")
		checkFits(t, m)
		press(m, "esc")
	}

	// The wheel moves the list; a click picks a row.
	resize(m, 140, 40)
	press(m, "g")
	wheel(m, 5, 10, true)
	if storageOf(m).cursor != 1 {
		t.Fatalf("wheel down: cursor %d", storageOf(m).cursor)
	}
	_, rowAt, off := storageOf(m).listLines(m, 54, 37)
	for i, r := range rowAt {
		if r == 3 {
			click(m, 5, 3+1+i-off)
			break
		}
	}
	if storageOf(m).cursor != 3 {
		t.Fatalf("click on row 3: cursor %d", storageOf(m).cursor)
	}
}

func TestUIStorageCleanOneAndRefusals(t *testing.T) {
	m := testModel(t)
	writeFile(t, filepath.Join(m.v.Dir, "cache", "audio", "ab", "x.m4a"), 2048)
	plainFile := filepath.Join(m.v.Dir, "sources", "wechat", "acct", "plain", "message_0.db")
	writeFile(t, plainFile, 4096)
	resize(m, 120, 40)
	press(m, "7")

	// Protected data is never deleted.
	selectEntry(t, m, "core:db")
	pressDrive(m, "d")
	if m.statusErr || m.status != "Vault database is protected and never deleted" {
		t.Fatalf("d on the database: %q", m.status)
	}
	if _, err := os.Stat(filepath.Join(m.v.Dir, "vault.sqlite")); err != nil {
		t.Fatal(err)
	}
	selectEntry(t, m, "core:media")
	pressDrive(m, "x")
	if m.status != "Archived media is protected and never deleted" {
		t.Fatalf("x on media: %q", m.status)
	}

	// Not while a sync may be writing.
	selectEntry(t, m, "cache:preview")
	m.syncing = true
	pressDrive(m, "d")
	if !m.statusErr || !strings.Contains(m.status, "wait for the sync") {
		t.Fatalf("d during a sync: %q", m.status)
	}
	pressDrive(m, "X")
	if !m.statusErr || !strings.Contains(m.status, "wait for the sync") {
		t.Fatalf("X during a sync: %q", m.status)
	}
	m.syncing = false

	pressDrive(m, "d")
	if m.statusErr || m.status != "Preview & voice cache: freed 2.0 KB in 1 file" {
		t.Fatalf("d on the cache: %q", m.status)
	}
	if n, _, _ := tuiCacheSize(m.v.Dir); n != 0 {
		t.Fatalf("cache still holds %d bytes", n)
	}
	// Reloaded: the cache is empty now, and the cursor stayed on it.
	if e := storageOf(m).selected(); e == nil || e.ID != "cache:preview" || e.Bytes != 0 {
		t.Fatalf("after d: %+v", e)
	}
	pressDrive(m, "d")
	if m.status != "Preview & voice cache is already clean" {
		t.Fatalf("second d: %q", m.status)
	}

	// The working copies go only when asked, with a note.
	selectEntry(t, m, "working:plain")
	pressDrive(m, "d")
	if m.statusErr || !strings.Contains(m.status, "Sync working copies: freed 4.0 KB in 1 file") || !strings.Contains(m.status, "rebuilt automatically") {
		t.Fatalf("d on working copies: %q", m.status)
	}
	if _, err := os.Stat(plainFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("working copy left: %v", err)
	}
}

// X cleans only what is safe: the unused cache (keeping the voice copies an
// export links), leftover snapshots and residual helper copies, never the
// working copies or a helper tool kept for setup.
func TestUIStorageCleanSafeAll(t *testing.T) {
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
	snap := filepath.Join(dir, "sources", "wechat", "wxid_me_0001", "snapshot", "db_storage", "message_0.db")
	writeFile(t, snap, 1000)
	plainFile := filepath.Join(dir, "sources", "wechat", "wxid_me_0001", "plain", "message_0.db")
	writeFile(t, plainFile, 500)
	cleaned := stubTools(t,
		StorageEntry{ID: "tool:qq", Group: StorageTools, Label: "QQ temp app copy", Bytes: 100, Files: 1, Cleanable: true, SafeAuto: true, AutoCleaned: true},
		StorageEntry{ID: "tool:wechat-helper", Group: StorageTools, Label: "WeChat helper", Bytes: 900, Files: 2, Cleanable: true},
	)
	m := newUIModel(ctx, Config{}, v)
	resize(m, 120, 40)
	press(m, "7")
	pressDrive(m, "X")
	for _, want := range []string{"safe cleanup: freed", "kept 3 files linked by export targets md", "chatvault cache prune --all"} {
		if m.statusErr || !strings.Contains(m.status, want) {
			t.Fatalf("X status %q lacks %q", m.status, want)
		}
	}
	if strings.Join(*cleaned, ",") != "tool:qq" {
		t.Fatalf("X cleaned helper tools %v; want only tool:qq", *cleaned)
	}
	for rel, want := range map[string]bool{
		keepRel:                                true, // an export may link it
		"cache/audio/ab":                       false,
		"sources/wechat/wxid_me_0001/snapshot": false,
		"sources/wechat/wxid_me_0001/plain/message_0.db": true,
		"vault.sqlite": true,
		"media":        true,
	} {
		if exists(dir, rel) != want {
			t.Errorf("%s exists = %v, want %v", rel, !want, want)
		}
	}
	// The list is measured again.
	for _, e := range storageOf(m).d.rep.Entries {
		if e.ID == "working:snapshots" && (e.Bytes != 0 || e.Files != 0) {
			t.Fatalf("snapshots after X: %+v", e)
		}
		if e.ID == "working:plain" && e.Bytes != 500 {
			t.Fatalf("working copies after X: %+v", e)
		}
	}
	checkFits(t, m)
}

func TestCleanStatus(t *testing.T) {
	for _, c := range []struct {
		msg   storageCleanedMsg
		want  string
		isErr bool
	}{
		{storageCleanedMsg{all: true}, "safe cleanup: nothing to clean", false},
		{storageCleanedMsg{results: []CleanResult{{Label: "Sync snapshots"}}}, "Sync snapshots: nothing to free", false},
		{storageCleanedMsg{results: []CleanResult{{Label: "X", Err: errors.New("busy\nnow")}}}, "clean X: busy now", true},
		{storageCleanedMsg{all: true, results: []CleanResult{{Label: "A", Bytes: 1024, Files: 1}, {Label: "B", Bytes: 1024, Files: 2, Err: errors.New("denied")}}},
			"safe cleanup: freed 2.0 KB in 3 files across 2 items; failed: B: denied", true},
	} {
		got, isErr := cleanStatus(loc{}, c.msg)
		if got != c.want || isErr != c.isErr {
			t.Errorf("cleanStatus(%+v) = %q, %v; want %q, %v", c.msg, got, isErr, c.want, c.isErr)
		}
	}
}

func TestUIStorageNoExports(t *testing.T) {
	m := testModel(t)
	resize(m, 120, 40)
	press(m, "7")
	got := folded(plain(m))
	// Quiet: the overview says there are none, without the advice.
	if !strings.Contains(got, "Exports") || !strings.Contains(got, "none") || strings.Contains(got, "exports are optional") {
		t.Fatalf("quiet storage without exports:\n%s", plain(m))
	}
	if strings.Contains(got, "e export") || strings.Contains(got, "External outputs") {
		t.Fatalf("e or outputs offered with no export targets:\n%s", plain(m))
	}
	checkFits(t, m)
	m.detailed = true
	got = folded(plain(m))
	for _, want := range []string{"exports are optional", "read the vault directly", "chatvault export add <name>"} {
		if !strings.Contains(got, want) {
			t.Fatalf("storage without exports lacks %q:\n%s", want, plain(m))
		}
	}
	if strings.Contains(got, "e export") || strings.Contains(got, "External outputs") {
		t.Fatalf("e or outputs offered with no export targets:\n%s", plain(m))
	}
	pressDrive(m, "e")
	if m.syncing || m.statusErr || !strings.Contains(m.status, "chatvault export add") {
		t.Fatalf("e without targets: syncing %v, status %q", m.syncing, m.status)
	}
	checkFits(t, m)
	resize(m, 50, 20)
	checkFits(t, m)
}

func TestUIStorageExportKey(t *testing.T) {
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
	press(m, "7")
	if got := plain(m); !strings.Contains(got, "e export") || strings.Contains(got, "exports are optional") {
		t.Fatalf("storage with a target:\n%s", got)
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

// TestStorageRecentSyncsNameTheAccount: on a vault of two accounts, each
// recent run says whose it was; on one account it does not.
func TestStorageRecentSyncsNameTheAccount(t *testing.T) {
	m, _, _ := twoAccountModel(t, 160, 60)
	press(m, "7")
	settle(m, storageOf(m).open(m))
	got := plain(m)
	for _, want := range []string{"Recent syncs", "wxid_a_1111 · +", "wxid_b_2222 · +"} {
		if !strings.Contains(got, want) {
			t.Errorf("storage lacks %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("storage:\n%s", got)
	}
	checkFits(t, m)
}
