package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/vault"
)

func seedAliasVault(t *testing.T) (string, vault.Source) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}

	// Run 1: initial contacts and messages.
	run1, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run1.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Nickname: "AliceOldNick", Raw: map[string]any{"username": "wxid_alice", "remark": "AliceR", "nick_name": "AliceOldNick"}},
		{Username: "wxid_bob", Nickname: "BobNick", Raw: map[string]any{"username": "wxid_bob", "nick_name": "BobNick"}},
		{Username: "room1@chatroom", Nickname: "WorkGroup", Raw: map[string]any{"username": "room1@chatroom", "nick_name": "WorkGroup"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "wxid_alice", []vault.Message{
		{ServerID: 1, LocalType: 1, Time: 1700000001, Sender: "wxid_alice", Content: []byte("a1")},
		{ServerID: 2, LocalType: 1, Time: 1700000002, Sender: "wxid_alice", Content: []byte("a2")},
		{ServerID: 3, LocalType: 1, Time: 1700000003, Sender: "wxid_alice", Content: []byte("a3")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 4, LocalType: 1, Time: 1700000004, Sender: "wxid_bob", Content: []byte("g1")},
		{ServerID: 5, LocalType: 1, Time: 1700000005, Sender: "wxid_alice", Content: []byte("g2")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Messages(ctx, "wxid_bob", []vault.Message{
		{ServerID: 6, LocalType: 1, Time: 1700000006, Sender: "wxid_bob", Content: []byte("b1")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run1.Finish(ctx); err != nil {
		t.Fatal(err)
	}

	// Run 2: Alice changes her nickname so contact_history records AliceOldNick.
	run2, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run2.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Nickname: "AliceNewNick", Raw: map[string]any{"username": "wxid_alice", "remark": "AliceR", "nick_name": "AliceNewNick"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run2.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	return dir, src
}

func runCLI(dir string, stdin string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	app := &App{
		In:       strings.NewReader(stdin),
		Out:      &out,
		Err:      &errOut,
		Identity: appkit.App{Name: "chatvault", Version: "test"},
	}
	full := append([]string{"--vault", dir}, args...)
	code := app.Execute(context.Background(), full)
	return code, out.String(), errOut.String()
}

func TestAliasExportAndImport(t *testing.T) {
	dir, src := seedAliasVault(t)

	// Export all chats with --fill-current to stdout.
	code, out, errOut := runCLI(dir, "", "alias", "export", "--fill-current")
	if code != 0 {
		t.Fatalf("alias export failed (%d): %s", code, errOut)
	}
	recs, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatalf("parse exported csv: %v\n%s", err, out)
	}
	if len(recs) != 4 {
		t.Fatalf("expected 4 rows (header + 3 chats), got %d:\n%s", len(recs), out)
	}
	// Ordered by message count descending: wxid_alice (3), room1@chatroom (2), wxid_bob (1).
	if recs[1][0] != "wxid_alice" || recs[2][0] != "room1@chatroom" || recs[3][0] != "wxid_bob" {
		t.Fatalf("unexpected row order: %v", recs)
	}
	// --fill-current populated alias with current upstream name, and history has AliceOldNick.
	if recs[1][3] != "AliceR" || recs[1][10] != "AliceOldNick" {
		t.Fatalf("alice row = %v", recs[1])
	}

	// Write CSV with UTF-8 BOM and edit aliases/folders/hidden; also add a group-only member.
	csvPath := filepath.Join(t.TempDir(), "aliases.csv")
	csvBody := "\xef\xbb\xbfchat,alias,folder,hidden\n" +
		"wxid_alice,Alice Canon,/friends/college/,false\n" +
		"room1@chatroom,Engineering,work,false\n" +
		"wxid_bob,Bob Canon,,true\n" +
		"wxid_lurker,Group Only,,false\n"
	if err := os.WriteFile(csvPath, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry run should report 4 updates without modifying the vault.
	code, out, errOut = runCLI(dir, "", "alias", "import", csvPath, "--dry-run")
	if code != 0 || !strings.Contains(out, "dry run: 4 would update, 0 unchanged") {
		t.Fatalf("dry-run got code=%d out=%q err=%q", code, out, errOut)
	}
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := v.Prefs(context.Background())
	if err != nil || len(prefs) != 0 {
		t.Fatalf("dry-run modified vault: %v %v", prefs, err)
	}
	v.Close()

	// Real import applies all 4 rows.
	code, out, errOut = runCLI(dir, "", "alias", "import", csvPath)
	if code != 0 || !strings.Contains(out, "4 updated, 0 unchanged") {
		t.Fatalf("import got code=%d out=%q err=%q", code, out, errOut)
	}

	// Re-importing the exact same CSV is a no-op.
	code, out, errOut = runCLI(dir, "", "alias", "import", csvPath)
	if code != 0 || !strings.Contains(out, "0 updated, 4 unchanged") {
		t.Fatalf("idempotent import got code=%d out=%q err=%q", code, out, errOut)
	}

	// Verify Vault.Names includes the canonical aliases (including group-only member).
	v, err = vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	names, err := v.Names(context.Background(), src.ID)
	if err != nil {
		t.Fatal(err)
	}
	for u, want := range map[string]string{
		"wxid_alice":     "Alice Canon",
		"room1@chatroom": "Engineering",
		"wxid_bob":       "Bob Canon",
		"wxid_lurker":    "Group Only",
	} {
		if names[u] != want {
			t.Fatalf("names[%q] = %q, want %q", u, names[u], want)
		}
	}

	// Export with --unaliased should now be empty (only header); --kind direct --top 1 returns only alice.
	code, out, errOut = runCLI(dir, "", "alias", "export", "--all", "--unaliased")
	if code != 0 {
		t.Fatalf("export --unaliased failed: %s", errOut)
	}
	recs, _ = csv.NewReader(strings.NewReader(out)).ReadAll()
	if len(recs) != 1 {
		t.Fatalf("expected only header for --unaliased, got %d rows", len(recs))
	}

	// Minimal CSV via stdin clearing Alice's alias without touching her folder.
	code, out, errOut = runCLI(dir, "chat,alias\nwxid_alice,\n", "alias", "import", "-")
	if code != 0 || !strings.Contains(out, "1 updated, 0 unchanged") {
		t.Fatalf("clear alias via stdin got code=%d out=%q err=%q", code, out, errOut)
	}
	prefs, err = v.Prefs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ap := prefs[vault.PrefID{SourceID: src.ID, Chat: "wxid_alice"}]
	if ap.Alias != "" || ap.Folder != "friends/college" {
		t.Fatalf("alice pref after clearing alias = %+v", ap)
	}
}

func TestAliasImportValidation(t *testing.T) {
	dir, _ := seedAliasVault(t)

	for name, body := range map[string]string{
		"missing chat col":  "alias,folder\nA,f\n",
		"missing value col": "chat,remark\nwxid_alice,A\n",
		"duplicate chat":    "chat,alias\nwxid_alice,A\nwxid_alice,B\n",
		"bad hidden":        "chat,hidden\nwxid_alice,maybe\n",
		"bad source":        "chat,alias,source\nwxid_alice,A,999\n",
	} {
		t.Run(name, func(t *testing.T) {
			code, _, _ := runCLI(dir, body, "alias", "import", "-")
			if code == 0 {
				t.Fatalf("expected error for %s, got exit 0", name)
			}
		})
	}
}
