package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// seedTwoAccounts fills v with two WeChat accounts that share a friend,
// wxid_shared ("Shared"): wxid_a_1111 (self wxid_a) also has wxid_onlya,
// wxid_b_2222 (self wxid_b) a group; every chat has one missing file.
func seedTwoAccounts(t *testing.T, v *vault.Vault) (a, b vault.Source) {
	t.Helper()
	ctx := context.Background()
	ts := time.Date(2026, 10, 1, 9, 0, 0, 0, time.Local).Unix()
	file := func(id int64, sender, name string) vault.Message {
		return vault.Message{ServerID: id, LocalType: 49 | (6 << 32), Time: ts + id, Sender: sender,
			Content: []byte(`<msg><appmsg><title>` + name + `</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`)}
	}
	seed := func(account, self string, base int64, chats map[string]string) vault.Source {
		src, err := v.EnsureSource(ctx, "wechat", account, self)
		if err != nil {
			t.Fatal(err)
		}
		run, err := v.BeginRun(ctx, src, "test")
		if err != nil {
			t.Fatal(err)
		}
		var cs []vault.UpstreamContact
		for user, name := range chats {
			cs = append(cs, vault.UpstreamContact{Username: user, Remark: name, Raw: map[string]any{"remark": name}})
		}
		if err := run.Contacts(ctx, cs); err != nil {
			t.Fatal(err)
		}
		i := base
		for user := range chats {
			i++
			msgs := []vault.Message{
				{ServerID: i * 10, LocalType: 1, Time: ts + i, Sender: user, Content: []byte("hi from " + user)},
				file(i*10+1, user, user+".pdf"),
			}
			if err := run.Messages(ctx, user, msgs); err != nil {
				t.Fatal(err)
			}
		}
		if err := run.Finish(ctx); err != nil {
			t.Fatal(err)
		}
		return src
	}
	a = seed("wxid_a_1111", "wxid_a", 0, map[string]string{"wxid_shared": "Shared", "wxid_onlya": "OnlyA"})
	b = seed("wxid_b_2222", "wxid_b", 100, map[string]string{"wxid_shared": "Shared", "room9@chatroom": "GroupB"})
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, src := range []vault.Source{a, b} {
		cands, err := v.PendingMedia(ctx, src.ID, false, false)
		if err != nil || len(cands) != 2 {
			t.Fatalf("candidates of %s: %d %v", src.Account, len(cands), err)
		}
		var atts []vault.Attachment
		for _, c := range cands {
			atts = append(atts, vault.Attachment{MessageID: c.MessageID, SourceID: src.ID, Role: "file",
				Status: vault.MediaMissing, Filename: fmt.Sprintf("m%d.pdf", c.ServerID)})
		}
		if _, err := v.UpsertAttachments(ctx, atts); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

func twoAccountVault(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	seedTwoAccounts(t, v)
	return dir
}

func TestFindChatAcrossAccounts(t *testing.T) {
	dir := twoAccountVault(t)

	// The friend both accounts share is ambiguous by username and by name.
	for _, q := range []string{"wxid_shared", "Shared"} {
		code, _, errOut := runCLI(dir, "", "show", q)
		errOut = folded(errOut)
		if code == 0 || !strings.Contains(errOut, "in wxid_a_1111") || !strings.Contains(errOut, "in wxid_b_2222") ||
			!strings.Contains(errOut, "account <id>") {
			t.Errorf("show %s: %d %q", q, code, errOut)
		}
	}
	// --account picks one, by directory ID, username or source number.
	for _, acct := range []string{"wxid_b_2222", "wxid_b", "2"} {
		out := mustRun(t, dir, "", "show", "Shared", "--account", acct)
		if !strings.Contains(out, "hi from wxid_shared") {
			t.Errorf("show --account %s: %q", acct, out)
		}
	}
	mustRun(t, dir, "", "chat", "set", "wxid_shared", "--account", "wxid_a", "--alias", "Shared at A")
	out := mustRun(t, dir, "", "chats")
	if !strings.Contains(out, "ACCOUNT") || !strings.Contains(out, "Shared at A") || !strings.Contains(out, "wxid_b_2222") {
		t.Errorf("chats:\n%s", out)
	}
	out = mustRun(t, dir, "", "chats", "--account", "wxid_a")
	if strings.Contains(out, "ACCOUNT") || strings.Contains(out, "GroupB") || !strings.Contains(out, "OnlyA") {
		t.Errorf("chats --account wxid_a:\n%s", out)
	}
	if code, _, errOut := runCLI(dir, "", "chats", "--account", "nobody"); code == 0 ||
		!strings.Contains(folded(errOut), "wxid_a_1111 (wxid_a), wxid_b_2222 (wxid_b)") {
		t.Errorf("unknown account: %d %q", code, errOut)
	}
}

func TestSingleAccountChatsUnchanged(t *testing.T) {
	dir, _ := seedAliasVault(t)
	out := mustRun(t, dir, "", "chats")
	if strings.Contains(out, "ACCOUNT") {
		t.Errorf("single-account chats show accounts:\n%s", out)
	}
	if code, _, errOut := runCLI(dir, "", "show", "wxid_"); code == 0 || strings.Contains(folded(errOut), "account <id>") {
		t.Errorf("single-account ambiguity: %q", errOut)
	}
}

func TestContactsAliasMediaByAccount(t *testing.T) {
	dir := twoAccountVault(t)

	if code, _, errOut := runCLI(dir, "", "contacts", "show", "wxid_shared"); code == 0 || !strings.Contains(folded(errOut), "account <id>") {
		t.Errorf("contacts show ambiguous: %d %q", code, errOut)
	}
	out := mustRun(t, dir, "", "contacts", "show", "wxid_shared", "--account", "wxid_b")
	if !strings.Contains(out, "Shared (wxid_shared)") {
		t.Errorf("contacts show --account:\n%s", out)
	}
	mustRun(t, dir, "", "contacts", "set", "Shared", "--account", "wxid_b_2222", "--alias", "Bee")
	out = mustRun(t, dir, "", "contacts", "audit", "--account", "wxid_a")
	if !strings.Contains(out, "OnlyA") || strings.Contains(out, "GroupB") || strings.Contains(out, "Bee") {
		t.Errorf("audit --account wxid_a:\n%s", out)
	}

	out = mustRun(t, dir, "", "alias", "export", "--account", "wxid_b")
	recs, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil || len(recs) != 3 {
		t.Fatalf("alias export --account: %v\n%s", err, out)
	}
	for _, r := range recs[1:] {
		if r[len(aliasCSVHeader)-1] != "2" {
			t.Errorf("row of another account: %v", r)
		}
	}
	// Rows without a source are the --account's; other accounts' are skipped.
	csvIn := "chat,alias,source\nwxid_shared,ShA,\nwxid_onlya,X,1\nwxid_shared,ShB,2\n"
	if code, _, errOut := runCLI(dir, csvIn, "alias", "import", "-"); code == 0 || !strings.Contains(folded(errOut), "or --account") {
		t.Errorf("import without source or --account: %d %q", code, errOut)
	}
	out = mustRun(t, dir, "chat,alias,source\nwxid_shared,ShA,\nwxid_onlya,X,2\n", "alias", "import", "-", "--account", "wxid_a")
	if !strings.Contains(out, "skipped 1 rows") || !strings.Contains(out, "1 updated") {
		t.Errorf("import --account:\n%s", out)
	}

	out = mustRun(t, dir, "", "media", "status", "--account", "wxid_a")
	if !strings.Contains(out, "total  0       0        2") || strings.Contains(out, "GroupB") {
		t.Errorf("media status --account:\n%s", out)
	}
	out = mustRun(t, dir, "", "media", "status")
	if !strings.Contains(out, "ACCOUNT") || !strings.Contains(out, "total  0       0        4") {
		t.Errorf("media status:\n%s", out)
	}
	out = mustRun(t, dir, "", "media", "missing", "--account", "wxid_b")
	if !strings.Contains(out, "2 missing in 2 chats") || strings.Contains(out, "OnlyA") {
		t.Errorf("media missing --account:\n%s", out)
	}
}

func TestExportByAccount(t *testing.T) {
	dir := twoAccountVault(t)
	if code, _, errOut := runCLI(dir, "", "export", "add", "b", "--format", "jsonl", "--account", "nobody"); code == 0 ||
		!strings.Contains(folded(errOut), "no account") {
		t.Errorf("export add unknown account: %d %q", code, errOut)
	}
	mustRun(t, dir, "", "export", "add", "b", "--format", "jsonl", "--account", "wxid_b")
	out := mustRun(t, dir, "", "export", "list")
	if !strings.Contains(out, "wxid_b_2222") {
		t.Errorf("export list:\n%s", out)
	}
	mustRun(t, dir, "", "export", "run", "b")
	files := exportedChats(t, filepath.Join(dir, "export", "b"))
	if len(files) != 2 || !files["room9@chatroom"] || !files["wxid_shared (2)"] {
		t.Errorf("export b wrote %v", files)
	}

	// Chat folders stay as with every account, so changing the filter does
	// not move files.
	// Saved configs keep working: no accounts is every account.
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
		if tg.Name == "jsonl" && len(tg.Config.Accounts) != 0 {
			t.Errorf("default target has accounts %v", tg.Config.Accounts)
		}
	}
}

// exportedChats are the chat IDs an export wrote files for.
func exportedChats(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".jsonl") {
			out[filepath.Base(filepath.Dir(p))] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// folded is s with its whitespace, such as the wrapping of an error box,
// folded to single spaces.
func folded(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestSearchAndBulkHideAccountFilter(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedTwoAccounts(t, v)
	v.Close()

	// Search across all accounts shows ACCOUNT column and hits from both.
	out := mustRun(t, dir, "", "search", "hi from")
	if !strings.Contains(out, "ACCOUNT") || !strings.Contains(out, "wxid_a_1111") || !strings.Contains(out, "wxid_b_2222") {
		t.Fatalf("multi-account search:\n%s", out)
	}
	// Narrowing with --account (by self username) filters hits and drops ACCOUNT column.
	out = mustRun(t, dir, "", "search", "hi from", "--account", "wxid_a")
	if strings.Contains(out, "ACCOUNT") || strings.Contains(out, "GroupB") || !strings.Contains(out, "OnlyA") {
		t.Fatalf("search --account wxid_a:\n%s", out)
	}
	// --chat Shared is ambiguous without --account, resolved with it.
	if code, _, errOut := runCLI(dir, "", "search", "hi from", "--chat", "Shared"); code == 0 || !strings.Contains(errOut, "--account") {
		t.Fatalf("ambiguous search --chat: code %d err %q", code, errOut)
	}
	out = mustRun(t, dir, "", "search", "hi from", "--chat", "Shared", "--account", "wxid_b")
	if !strings.Contains(out, "hi from wxid_shared") {
		t.Fatalf("search --chat Shared --account wxid_b:\n%s", out)
	}

	// Bulk chat hide/unhide respects --account.
	out = mustRun(t, dir, "", "chat", "hide", "--kind", "direct", "--account", "wxid_a")
	if !strings.Contains(out, "Hidden 2 chats") {
		t.Fatalf("chat hide --account wxid_a:\n%s", out)
	}
	// Account B's Shared direct chat stays visible.
	out = mustRun(t, dir, "", "chats", "--account", "wxid_b")
	if !strings.Contains(out, "Shared") || !strings.Contains(out, "GroupB") {
		t.Fatalf("account B chats affected by hiding A:\n%s", out)
	}
	out = mustRun(t, dir, "", "chats", "--account", "wxid_a")
	if strings.Contains(out, "OnlyA") || strings.Contains(out, "Shared") {
		t.Fatalf("account A direct chats should be hidden:\n%s", out)
	}
	mustRun(t, dir, "", "chat", "unhide", "--kind", "direct", "--account", "wxid_a")
	out = mustRun(t, dir, "", "chats", "--account", "wxid_a")
	if !strings.Contains(out, "OnlyA") {
		t.Fatalf("chat unhide --account wxid_a:\n%s", out)
	}
}
