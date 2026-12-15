package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestMergeCommand(t *testing.T) {
	dir, _ := seedAliasVault(t)  // wechat:acct, 6 messages
	other := seedMissingVault(t) // wechat:wxid_me_0001, 5 messages, 1 media file
	otherDB, err := os.ReadFile(filepath.Join(other, "vault.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	snapshots := func() []string {
		s, _ := filepath.Glob(filepath.Join(dir, vault.MigrationsDirName, "*.sqlite"))
		return s
	}

	out := mustRun(t, dir, "", "merge", other, "--dry-run")
	for _, want := range []string{"would add 1 account", "would add 5 messages", "would add 2 contacts",
		"would add 5 attachments", "would copy 1 media file", "dry run: nothing was written"} {
		if !strings.Contains(out, want) {
			t.Fatalf("merge --dry-run lacks %q:\n%s", want, out)
		}
	}
	if len(snapshots()) != 0 {
		t.Fatalf("dry run wrote a snapshot: %v", snapshots())
	}
	var rep doctorJSON
	if err := json.Unmarshal([]byte(mustRun(t, dir, "", "doctor", "--json")), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Counts["messages"] != 6 || rep.Counts["sources"] != 1 {
		t.Fatalf("dry run changed the vault: %+v", rep.Counts)
	}

	out = mustRun(t, dir, "", "merge", other)
	for _, want := range []string{"added     1 account", "added     5 messages", "copied    1 media file", "snapshot  "} {
		if !strings.Contains(out, want) {
			t.Fatalf("merge lacks %q:\n%s", want, out)
		}
	}
	if s := snapshots(); len(s) != 1 || !strings.HasPrefix(filepath.Base(s[0]), "pre-merge") {
		t.Fatalf("snapshots after merge: %v", s)
	}
	if err := json.Unmarshal([]byte(mustRun(t, dir, "", "doctor", "--json")), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Counts["messages"] != 11 || rep.Counts["sources"] != 2 || rep.Counts["media_stored"] != 1 || rep.Status == "fail" {
		t.Fatalf("after merge: %+v", rep)
	}

	out = mustRun(t, dir, "", "merge", other)
	if !strings.Contains(out, "nothing to merge") || len(snapshots()) != 1 {
		t.Fatalf("second merge:\n%s\nsnapshots %v", out, snapshots())
	}
	var js struct {
		From   string `json:"from"`
		DryRun bool   `json:"dry_run"`
		Total  int    `json:"total"`
	}
	if err := json.Unmarshal([]byte(mustRun(t, dir, "", "merge", other, "--json", "--dry-run")), &js); err != nil {
		t.Fatal(err)
	}
	if js.Total != 0 || !js.DryRun || js.From == "" {
		t.Fatalf("merge --json = %+v", js)
	}

	if after, _ := os.ReadFile(filepath.Join(other, "vault.sqlite")); string(after) != string(otherDB) {
		t.Fatal("merge changed the source vault")
	}
}

func TestMergeCommandRefusals(t *testing.T) {
	dir, _ := seedAliasVault(t)
	if code, _, errOut := runCLI(dir, "", "merge", dir); code == 0 || !strings.Contains(errOut, "is this vault") {
		t.Fatalf("self merge: code %d %s", code, errOut)
	}
	if code, _, _ := runCLI(dir, "", "merge", t.TempDir()); code == 0 {
		t.Fatal("merge from an empty directory succeeded")
	}
	if code, _, _ := runCLI(dir, "", "merge"); code == 0 {
		t.Fatal("merge without an argument succeeded")
	}
}
