package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

type doctorJSON struct {
	Vault  string `json:"vault"`
	Status string `json:"status"`
	Schema int    `json:"schema"`
	Checks []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"checks"`
	Counts map[string]int64 `json:"counts"`
}

func TestDoctorCommandIsReadOnly(t *testing.T) {
	dir := seedMissingVault(t)
	before, err := os.ReadFile(filepath.Join(dir, "vault.sqlite"))
	if err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, dir, "", "doctor")
	for _, want := range []string{"database integrity", "schema and views", "media files", "next: add one", "healthy, 1 warning"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}

	out = mustRun(t, dir, "", "doctor", "--json", "--deep", "--verify-media")
	var rep doctorJSON
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, out)
	}
	if rep.Status != "warn" || rep.Schema != vault.SchemaVersion() || len(rep.Checks) != 11 || rep.Counts["messages"] != 5 {
		t.Fatalf("doctor --json = %+v", rep)
	}

	if _, err := os.Lstat(filepath.Join(dir, vault.MigrationsDirName)); !os.IsNotExist(err) {
		t.Fatalf("doctor created %s: %v", vault.MigrationsDirName, err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "vault.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("doctor changed vault.sqlite")
	}
}

func TestDoctorRedactLeaksNothing(t *testing.T) {
	dir := seedMissingVault(t)
	text := mustRun(t, dir, "", "doctor", "--redact")
	js := mustRun(t, dir, "", "doctor", "--redact", "--json")
	for _, want := range []string{"os:", "schema:", "status:", "backups=warn", "messages=5"} {
		if !strings.Contains(text, want) {
			t.Fatalf("--redact lacks %q:\n%s", want, text)
		}
	}
	var red map[string]any
	if err := json.Unmarshal([]byte(js), &red); err != nil {
		t.Fatalf("--redact --json: %v\n%s", err, js)
	}
	for _, out := range []string{text, js} {
		for _, secret := range []string{dir, filepath.Dir(dir), "wxid", "Alice", "Family", "chatroom", ".pdf", "media/", "next:"} {
			if strings.Contains(out, secret) {
				t.Fatalf("redacted output contains %q:\n%s", secret, out)
			}
		}
	}
}

func TestDoctorCommandFailures(t *testing.T) {
	dir := seedMissingVault(t)
	files, _ := filepath.Glob(filepath.Join(dir, "media", "*", "*"))
	if len(files) != 1 {
		t.Fatalf("media files: %v", files)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(dir, "", "doctor")
	if code == 0 || !strings.Contains(out, "FAIL") || !strings.Contains(errOut, "failing check") {
		t.Fatalf("doctor with a missing media file: code %d\n%s\n%s", code, out, errOut)
	}

	// A file that is not a database is reported, not crashed on.
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "vault.sqlite"), []byte(strings.Repeat("not a database ", 400)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(bad, "", "doctor")
	if code == 0 || !strings.Contains(out, "FAIL") || !strings.Contains(out, "--salvage") {
		t.Fatalf("doctor on garbage: code %d\n%s", code, out)
	}

	if code, _, _ := runCLI(t.TempDir(), "", "doctor"); code == 0 {
		t.Fatal("doctor on an empty directory succeeded")
	}
	if code, _, _ := runCLI(dir, "", "doctor", "--rebuild-derived", "--salvage", t.TempDir()); code == 0 {
		t.Fatal("--rebuild-derived with --salvage succeeded")
	}
}

func TestDoctorRebuildDerivedAndSalvage(t *testing.T) {
	dir, _ := seedAliasVault(t) // messages never parsed: parsed messages warns

	out := mustRun(t, dir, "", "doctor", "--rebuild-derived")
	for _, want := range []string{"rebuilt  ", "6 parsed messages", "snapshot ", "every message is parsed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("--rebuild-derived lacks %q:\n%s", want, out)
		}
	}
	snaps, _ := filepath.Glob(filepath.Join(dir, vault.MigrationsDirName, "*.sqlite"))
	if len(snaps) != 1 || !strings.HasPrefix(filepath.Base(snaps[0]), "pre-rebuild") {
		t.Fatalf("snapshots after rebuild: %v", snaps)
	}

	dest := filepath.Join(t.TempDir(), "salvaged")
	out = mustRun(t, dir, "", "doctor", "--salvage", dest)
	if !strings.Contains(out, "salvaged ") || !strings.Contains(out, "the damaged vault was not changed") {
		t.Fatalf("--salvage:\n%s", out)
	}
	var rep doctorJSON
	if err := json.Unmarshal([]byte(mustRun(t, dest, "", "doctor", "--json")), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Counts["messages"] != 6 || rep.Counts["contacts"] != 3 || rep.Status == "fail" {
		t.Fatalf("salvaged vault: %+v", rep)
	}
	if code, _, errOut := runCLI(dir, "", "doctor", "--salvage", dest); code == 0 {
		t.Fatal("salvage into a non-empty directory succeeded")
	} else if errOut == "" {
		t.Fatal("salvage refusal printed no error")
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
