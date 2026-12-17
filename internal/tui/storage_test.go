package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

func TestCollectStorageReportAndSafeCleanup(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// Seed media, preview cache, snapshot, plain, and protected credentials/state.
	writeBytes := func(rel string, n int) string {
		p := filepath.Join(v.Dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mediaFile := writeBytes("media/ab/abcd.jpg", 400)
	writeBytes("cache/audio/cd/cdef.m4a", 300)
	writeBytes("sources/wechat/wxid_a/snapshot/message/message_0.db", 500)
	writeBytes("sources/qq/nt_qq_1/snapshot/nt_msg.db", 250)
	writeBytes("sources/wechat/wxid_a/plain/contact/contact.db", 600)
	credFile := writeBytes("sources/wechat/wxid_a/keys.json", 64)
	stateFile := writeBytes("sources/wechat/wxid_a/state.json", 32)

	// Configure one export target (clone mode so cache is not linked) and one backup target.
	expDir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(expDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(expDir, "chat.md"), make([]byte, 120), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := export.Save(ctx, v, "notes", expDir, export.Config{Format: "md", MediaMode: export.MediaClone}); err != nil {
		t.Fatal(err)
	}
	bkDir := filepath.Join(t.TempDir(), "nas")
	if err := os.MkdirAll(bkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bkDir, "snap.sqlite"), make([]byte, 800), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := backup.Save(ctx, v, "nas", bkDir, backup.Config{}); err != nil {
		t.Fatal(err)
	}

	// Stub external tool entries.
	oldProbe, oldClean := probeHelperTools, cleanHelperTool
	qqToolCleaned := false
	probeHelperTools = func(context.Context) []StorageEntry {
		var qqBytes int64 = 150
		qqFiles := 2
		if qqToolCleaned {
			qqBytes, qqFiles = 0, 0
		}
		return []StorageEntry{
			{ID: "tool:qq", Group: StorageTools, Label: "QQ temporary debug copy", Bytes: qqBytes, Files: qqFiles, Cleanable: qqBytes > 0, SafeAuto: true, AutoCleaned: true},
			{ID: "tool:wechat-helper", Group: StorageTools, Label: "WeChat helper", Bytes: 1000, Files: 5, Cleanable: true, SafeAuto: false},
		}
	}
	cleanHelperTool = func(_ context.Context, id string) CleanResult {
		if id == "tool:qq" {
			qqToolCleaned = true
			return CleanResult{ID: id, Label: "QQ temporary debug copy", Bytes: 150, Files: 2}
		}
		return CleanResult{ID: id, Label: "WeChat helper", Bytes: 1000, Files: 5}
	}
	t.Cleanup(func() { probeHelperTools, cleanHelperTool = oldProbe, oldClean })

	rep, err := collectStorageReport(ctx, v)
	if err != nil {
		t.Fatalf("collectStorageReport: %v", err)
	}
	byID := map[string]StorageEntry{}
	for _, e := range rep.Entries {
		byID[e.ID] = e
	}
	if byID["core:db"].Bytes <= 0 || !byID["core:db"].Protected {
		t.Fatalf("core:db = %+v", byID["core:db"])
	}
	if byID["core:media"].Bytes != 400 || !byID["core:media"].Protected {
		t.Fatalf("core:media = %+v", byID["core:media"])
	}
	if byID["cache:preview"].Bytes != 300 || !byID["cache:preview"].SafeAuto {
		t.Fatalf("cache:preview = %+v", byID["cache:preview"])
	}
	if byID["working:snapshots"].Bytes != 750 || byID["working:snapshots"].Files != 2 || !byID["working:snapshots"].SafeAuto {
		t.Fatalf("working:snapshots = %+v", byID["working:snapshots"])
	}
	if byID["working:plain"].Bytes != 600 || byID["working:plain"].SafeAuto {
		t.Fatalf("working:plain = %+v", byID["working:plain"])
	}
	if byID["export:notes"].Bytes != 120 || !byID["export:notes"].Protected {
		t.Fatalf("export:notes = %+v", byID["export:notes"])
	}
	if byID["backup:nas"].Bytes != 800 || !byID["backup:nas"].Protected {
		t.Fatalf("backup:nas = %+v", byID["backup:nas"])
	}
	if rep.SafeBytes != 300+750+150 {
		t.Fatalf("SafeBytes = %d, want %d", rep.SafeBytes, 300+750+150)
	}
	if rep.ReclaimableBytes != 300+750+600+150+1000 {
		t.Fatalf("ReclaimableBytes = %d, want %d", rep.ReclaimableBytes, 300+750+600+150+1000)
	}

	// Protected entries must be refused by cleanStorageByID.
	for _, pid := range []string{"core:db", "core:media", "export:notes", "backup:nas"} {
		if r := cleanStorageByID(ctx, v, pid); r.Err == nil {
			t.Fatalf("expected error cleaning protected entry %s", pid)
		}
	}

	// Safe cleanup cleans cache:preview, working:snapshots, and tool:qq,
	// leaving working:plain, tool:wechat-helper, media, keys.json, state.json intact.
	res := cleanAllSafeStorageEntries(ctx, v)
	if len(res) != 3 {
		t.Fatalf("cleanAllSafeStorageEntries returned %d results: %+v", len(res), res)
	}
	for _, r := range res {
		if r.Err != nil {
			t.Fatalf("safe clean %s failed: %v", r.ID, r.Err)
		}
	}
	for _, keep := range []string{mediaFile, credFile, stateFile, filepath.Join(v.Dir, "sources/wechat/wxid_a/plain/contact/contact.db")} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("expected %s preserved after safe cleanup: %v", keep, err)
		}
	}

	// Explicit cleanup of working:plain deletes plain/ while preserving keys.json & state.json.
	rp := cleanStorageByID(ctx, v, "working:plain")
	if rp.Err != nil || rp.Bytes != 600 || rp.Files != 1 {
		t.Fatalf("clean working:plain = %+v", rp)
	}
	if _, err := os.Stat(credFile); err != nil {
		t.Fatalf("keys.json lost after cleaning working:plain: %v", err)
	}
	if _, err := os.Stat(stateFile); err != nil {
		t.Fatalf("state.json lost after cleaning working:plain: %v", err)
	}
}

func TestStorageIgnoresSymlinkedSubdirs(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	outside := t.TempDir()
	secret := filepath.Join(outside, "do-not-delete.txt")
	if err := os.WriteFile(secret, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	acctDir := filepath.Join(v.Dir, "sources", "wechat", "wxid_sym")
	if err := os.MkdirAll(acctDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(acctDir, "snapshot")); err != nil {
		t.Fatal(err)
	}

	r := cleanStorageByID(ctx, v, "working:snapshots")
	if r.Err != nil || r.Files != 0 {
		t.Fatalf("symlinked snapshot clean = %+v", r)
	}
	if _, err := os.Stat(secret); err != nil {
		t.Fatalf("symlink target was deleted: %v", err)
	}
}

func TestStorageMigrationSnapshots(t *testing.T) {
	ctx := withSandbox(context.Background())
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	entry := func() StorageEntry {
		t.Helper()
		rep, err := collectStorageReport(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range rep.Entries {
			if e.ID == "working:migrations" {
				return e
			}
		}
		t.Fatal("no working:migrations entry")
		return StorageEntry{}
	}
	if e := entry(); e.Bytes != 0 || e.Cleanable {
		t.Fatalf("empty entry = %+v", e)
	}

	for range 2 {
		if _, err := v.Snapshot(ctx, "pre-test"); err != nil {
			t.Fatal(err)
		}
	}
	mig := v.MigrationsDir()
	keep := filepath.Join(mig, "README.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "other.sqlite")
	if err := os.WriteFile(outside, []byte("not mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mig, "link.sqlite")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	e := entry()
	if e.Bytes <= 0 || e.Files < 2 || !e.Cleanable || e.SafeAuto || e.Protected {
		t.Fatalf("entry = %+v", e)
	}
	for _, r := range cleanAllSafeStorageEntries(ctx, v) {
		if r.ID == "working:migrations" {
			t.Fatal("snapshots were cleaned as safe-auto")
		}
	}
	res := cleanStorageByID(ctx, v, "working:migrations")
	if res.Err != nil || res.Files != 2 || res.Bytes <= 0 {
		t.Fatalf("clean = %+v", res)
	}
	if snaps, _ := v.ListSnapshots(); len(snaps) != 0 {
		t.Fatalf("snapshots left: %+v", snaps)
	}
	for _, p := range []string{keep, link, outside} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s was removed: %v", p, err)
		}
	}

	// A symlinked .migrations is refused, and its target left alone.
	if err := os.RemoveAll(mig); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	victim := filepath.Join(target, "x.sqlite")
	if err := os.WriteFile(victim, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, mig); err != nil {
		t.Fatal(err)
	}
	if res := cleanStorageByID(ctx, v, "working:migrations"); res.Err == nil {
		t.Fatalf("clean through a symlinked %s succeeded: %+v", vault.MigrationsDirName, res)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("symlink target was touched: %v", err)
	}
}
