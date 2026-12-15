package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

func addRun(t *testing.T, v *vault.Vault, src vault.Source, id int64) {
	t.Helper()
	ctx := context.Background()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	msg := vault.Message{ServerID: id, LocalType: 1, Time: 1_790_000_000 + id, Sender: "bob", Content: []byte("hi")}
	if err := run.Messages(ctx, "bob", []vault.Message{msg}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
}

// tick moves the clock copies are named by one minute per call.
func tick(t *testing.T) {
	t.Helper()
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	n := 0
	now = func() time.Time { n++; return base.Add(time.Duration(n) * time.Minute) }
	t.Cleanup(func() { now = time.Now })
}

func setup(t *testing.T) (*vault.Vault, vault.Source, string) {
	t.Helper()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, err := v.EnsureSource(context.Background(), "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	return v, src, filepath.Join(t.TempDir(), "drive", "ChatVault")
}

func target(t *testing.T, v *vault.Vault, name string) Target {
	t.Helper()
	ts, err := Targets(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range ts {
		if x.Name == name {
			return x
		}
	}
	t.Fatalf("no target %s in %v", name, ts)
	return Target{}
}

func TestBackupSkipsUnchangedAndPrunes(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	if err := Save(ctx, v, "drive", dir, Config{Keep: 2}); err != nil {
		t.Fatal(err)
	}

	r, err := Run(ctx, v, target(t, v, "drive"), false, nil)
	if err != nil || r.Skipped || r.File == "" {
		t.Fatalf("first run: %+v %v", r, err)
	}
	r, err = Run(ctx, v, target(t, v, "drive"), false, nil)
	if err != nil || !r.Skipped {
		t.Fatalf("unchanged vault should be skipped: %+v %v", r, err)
	}

	// A chat pref change is user data and needs a copy.
	if err := v.SetPref(ctx, src.ID, "bob", vault.Pref{Alias: ptr("Bobby")}); err != nil {
		t.Fatal(err)
	}
	if r, err = Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("pref change: %+v %v", r, err)
	}
	// So is a note, though it leaves chat_prefs.updated_at alone.
	if err := v.SetPref(ctx, src.ID, "bob", vault.Pref{Note: ptr("from work")}); err != nil {
		t.Fatal(err)
	}
	if r, err = Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped || r.Pruned != 1 {
		t.Fatalf("note change: %+v %v", r, err)
	}
	addRun(t, v, src, 2)
	if r, err = Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped || r.Pruned != 1 {
		t.Fatalf("new run: %+v %v", r, err)
	}
	cs, err := Copies(dir)
	if err != nil || len(cs) != 2 {
		t.Fatalf("copies after prune: %v %v", cs, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 4 { // two copies, two sha256 files
		t.Fatalf("dir holds %d files, want 4", len(ents))
	}

	// Files that are not ours are left alone.
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600)
	if _, err := Run(ctx, v, target(t, v, "drive"), true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Fatal("prune removed a file it did not write")
	}
}

// A saved view filter is user data too, though it lives outside chat_prefs.
func TestBackupSeesViewFilters(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	if err := Save(ctx, v, "drive", dir, Config{Keep: 3}); err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("first run: %+v %v", r, err)
	}
	if err := v.SaveViewFilter(ctx, vault.ViewChats, vault.ViewFilter{Off: []string{"official"}}); err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("view filter change: %+v %v", r, err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || !r.Skipped {
		t.Fatalf("unchanged after view filter: %+v %v", r, err)
	}

	// Sync scope changes (mode or chat marks) also trigger a new backup.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("after scope mode change: %+v %v", r, err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"wxid_a"}); err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("after scope mark change: %+v %v", r, err)
	}
	if err := v.SetScopeKindMode(ctx, src.ID, "group", vault.ScopeAll); err != nil {
		t.Fatal(err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || r.Skipped {
		t.Fatalf("after scope kind change: %+v %v", r, err)
	}
	if r, err := Run(ctx, v, target(t, v, "drive"), false, nil); err != nil || !r.Skipped {
		t.Fatalf("unchanged after scope change: %+v %v", r, err)
	}
}

func TestBackupRestorePlainAndEncrypted(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	addRun(t, v, src, 2)

	id := filepath.Join(t.TempDir(), "backup.key")
	rcpt, err := Keygen(id)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(id); st.Mode().Perm() != 0o600 {
		t.Fatalf("identity file mode %v", st.Mode().Perm())
	}
	fromFile, err := ReadRecipients(id)
	if err != nil || len(fromFile) != 1 || fromFile[0] != rcpt {
		t.Fatalf("recipients from identity file: %v %v", fromFile, err)
	}
	ids, err := ReadIdentities(id)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		cfg  Config
	}{
		{"plain", Config{}},
		{"sealed", Config{Recipients: []string{rcpt}}},
	} {
		d := filepath.Join(dir, tc.name)
		if err := Save(ctx, v, tc.name, d, tc.cfg); err != nil {
			t.Fatal(err)
		}
		r, err := Run(ctx, v, target(t, v, tc.name), false, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := strings.HasSuffix(r.File, ".age"); got != (tc.name == "sealed") {
			t.Fatalf("%s: wrote %s", tc.name, r.File)
		}

		dst := filepath.Join(t.TempDir(), "restored", "vault.sqlite")
		if tc.name == "sealed" {
			if err := Restore(ctx, r.File, dst, nil); err == nil {
				t.Fatal("restored an encrypted copy without an identity")
			}
		}
		if err := Restore(ctx, r.File, dst, ids); err != nil {
			t.Fatalf("%s restore: %v", tc.name, err)
		}
		rv, err := vault.Open(filepath.Dir(dst))
		if err != nil {
			t.Fatal(err)
		}
		var n int
		rv.DB.QueryRow("SELECT count(*) FROM messages").Scan(&n)
		rv.Close()
		if n != 2 {
			t.Fatalf("%s: restored vault has %d messages, want 2", tc.name, n)
		}
		if err := Restore(ctx, r.File, dst, ids); err == nil {
			t.Fatal("restore overwrote an existing database")
		}
	}
}

func TestRestoreRefusesDamagedCopy(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	if err := Save(ctx, v, "d", dir, Config{}); err != nil {
		t.Fatal(err)
	}
	r, err := Run(ctx, v, target(t, v, "d"), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(r.File)
	b[len(b)/2] ^= 0xff
	os.WriteFile(r.File, b, 0o600)
	if err := Restore(ctx, r.File, filepath.Join(t.TempDir(), "vault.sqlite"), nil); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("damaged copy: %v", err)
	}
}

func TestSaveRejects(t *testing.T) {
	ctx := context.Background()
	v, _, dir := setup(t)
	if err := Save(ctx, v, "in", filepath.Join(v.Dir, "backups"), Config{}); err == nil {
		t.Fatal("accepted a directory inside the vault")
	}
	if err := Save(ctx, v, "bad", dir, Config{Recipients: []string{"not-a-key"}}); err == nil {
		t.Fatal("accepted a bad recipient")
	}
	if err := Save(ctx, v, "", dir, Config{}); err == nil {
		t.Fatal("accepted an empty name")
	}
}

func TestRunReportsMissingDir(t *testing.T) {
	ctx := context.Background()
	v, _, dir := setup(t)
	if err := Save(ctx, v, "d", dir, Config{}); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(dir)
	if _, err := Run(ctx, v, target(t, v, "d"), false, nil); err == nil || !strings.Contains(err.Error(), "mounted") {
		t.Fatalf("missing dir: %v", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("run created the missing directory")
	}
}

func ptr[T any](v T) *T { return &v }
