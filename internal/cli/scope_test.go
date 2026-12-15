package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

func scopeOf(t *testing.T, dir string, id int64) *vault.SyncScope {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, err := v.SyncScope(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestScopeCommand(t *testing.T) {
	dir, src := seedAliasVault(t)

	out := mustRun(t, dir, "", "scope")
	for _, want := range []string{"account   acct (wechat)", "mode      all", "3 known, 3 in scope, 0 marked", "3 more; `chatvault scope --all`"} {
		if !strings.Contains(out, want) {
			t.Fatalf("scope lacks %q:\n%s", want, out)
		}
	}
	out = mustRun(t, dir, "", "scope", "--all")
	if !strings.Contains(out, "WorkGroup (room1@chatroom)") || !strings.Contains(out, "AliceR (wxid_alice)") {
		t.Fatalf("scope --all:\n%s", out)
	}

	// Exclude by name: messages already there are kept, and said so.
	out = mustRun(t, dir, "", "scope", "exclude", "WorkGroup")
	if !strings.Contains(out, "excluded 1 chat: WorkGroup (room1@chatroom)") || !strings.Contains(out, "keep the 2 messages") {
		t.Fatalf("exclude:\n%s", out)
	}
	if s := scopeOf(t, dir, src.ID); !s.Exclude["room1@chatroom"] || s.InScope("room1@chatroom", "") {
		t.Fatalf("scope after exclude: %+v", s)
	}
	out = mustRun(t, dir, "", "scope")
	if !strings.Contains(out, "out·kept") || !strings.Contains(out, "exclude") {
		t.Fatalf("scope after exclude:\n%s", out)
	}

	// Selected with nothing included warns; include by id and by contact
	// name works.
	out = mustRun(t, dir, "", "scope", "mode", "selected")
	if !strings.Contains(out, "mode selected") || !strings.Contains(out, "no chat is included yet") {
		t.Fatalf("mode:\n%s", out)
	}
	mustRun(t, dir, "", "scope", "include", "wxid_alice", "BobNick", "wxid_alice")
	s := scopeOf(t, dir, src.ID)
	if s.Mode != vault.ScopeSelected || len(s.Include) != 2 || !s.InScope("wxid_bob", "") || s.InScope("room1@chatroom", "") {
		t.Fatalf("scope after include: %+v", s)
	}
	mustRun(t, dir, "", "scope", "clear", "room1@chatroom", "wxid_bob")
	if s := scopeOf(t, dir, src.ID); len(s.Exclude) != 0 || len(s.Include) != 1 {
		t.Fatalf("scope after clear: %+v", s)
	}

	// Errors: unknown chat, bad mode.
	if code, _, errOut := runCLI(dir, "", "scope", "include", "nobody-at-all"); code == 0 || !strings.Contains(errOut, "no chat matches") {
		t.Fatalf("unknown chat: %d %s", code, errOut)
	}
	if code, _, errOut := runCLI(dir, "", "scope", "mode", "some"); code == 0 || !strings.Contains(errOut, "want") {
		t.Fatalf("bad mode: %d %s", code, errOut)
	}
}

func TestScopeCommandNeedsOneAccount(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	v.Close()
	if code, _, errOut := runCLI(dir, "", "scope"); code == 0 || !strings.Contains(errOut, "sync --catalog") {
		t.Fatalf("empty vault: %d %s", code, errOut)
	}
	v, _ = vault.Open(dir)
	a, _ := v.EnsureSource(ctx, "wechat", "wxid_a", "")
	v.EnsureSource(ctx, "qq", "10001", "")
	v.Close()
	if code, _, errOut := runCLI(dir, "", "scope"); code == 0 || !strings.Contains(errOut, "--account") {
		t.Fatalf("two accounts: %d %s", code, errOut)
	}
	// A new account's scope can be set before it has any message; its
	// chats can be named before the catalog knows them only as contacts.
	out := mustRun(t, dir, "", "scope", "--account", "wechat:wxid_a", "mode", "selected")
	if !strings.Contains(out, "mode selected") {
		t.Fatalf("mode on an empty account:\n%s", out)
	}
	if s := scopeOf(t, dir, a.ID); s.Mode != vault.ScopeSelected {
		t.Fatalf("scope %+v", s)
	}
	if code, _, errOut := runCLI(dir, "", "scope", "--account", "wxid_a", "include", "x"); code == 0 || !strings.Contains(errOut, "sync --catalog") {
		t.Fatalf("include before catalog: %d %s", code, errOut)
	}
}

func TestSyncHasCatalogFlag(t *testing.T) {
	dir := t.TempDir()
	out := mustRun(t, dir, "", "sync", "--help")
	if !strings.Contains(out, "--catalog") {
		t.Fatalf("sync --help lacks --catalog:\n%s", out)
	}
	out = mustRun(t, dir, "", "--help")
	if !strings.Contains(out, "scope") {
		t.Fatalf("root help lacks scope:\n%s", out)
	}
}
