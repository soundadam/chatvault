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

func TestScopeKindCommand(t *testing.T) {
	ctx := context.Background()
	dir, src := seedAliasVault(t)

	// The header has a track per WeChat kind, empty ones included, and the
	// table has a kind column.
	out := mustRun(t, dir, "", "scope", "--all")
	for _, want := range []string{
		"tracks    direct:all (2/2)  group:all (1/1)  openim:all (0/0)  official:all (0/0)\n",
		"#  state     kind      mark     messages  chat",
		"in        group     -               2  WorkGroup (room1@chatroom)",
		"in        direct    -",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("scope --all lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "system:") || strings.Contains(out, "other:") {
		t.Fatalf("scope shows tracks WeChat has no chat of:\n%s", out)
	}

	// Groups selected: the group is out, its messages kept.
	out = mustRun(t, dir, "", "scope", "kind", "group", "selected")
	for _, want := range []string{"acct: group chats follow mode selected", "group: 0 of 1 known chat in scope",
		"no group chat is included yet", "keep the 2 messages"} {
		if !strings.Contains(out, want) {
			t.Fatalf("kind group selected lacks %q:\n%s", want, out)
		}
	}
	s := scopeOf(t, dir, src.ID)
	if s.KindModes["group"] != vault.ScopeSelected || s.InScope("room1@chatroom", "group") || !s.InScope("wxid_bob", "direct") {
		t.Fatalf("scope after kind group selected: %+v", s)
	}
	out = mustRun(t, dir, "", "scope", "--all")
	if !strings.Contains(out, "group:selected (0/1)") || !strings.Contains(out, "out·kept  group") {
		t.Fatalf("scope after kind group selected:\n%s", out)
	}

	// A sync while groups are out leaves the group's new message out;
	// turning groups back to all says the next sync backfills it.
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "room1@chatroom", []vault.Message{{ServerID: 90, LocalType: 1, Time: 1700000100, Sender: "wxid_bob", Content: []byte("missed")}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	v.Close()
	out = mustRun(t, dir, "", "scope", "kind", "group", "all")
	if !strings.Contains(out, "group chats follow mode all") || !strings.Contains(out, "backfill 1 chat") {
		t.Fatalf("kind group all lacks the backfill:\n%s", out)
	}
	out = mustRun(t, dir, "", "scope")
	if !strings.Contains(out, "backfill  group") {
		t.Fatalf("scope lacks the backfill row:\n%s", out)
	}

	// clear drops the override: the kind follows the account's mode.
	mustRun(t, dir, "", "scope", "mode", "selected")
	out = mustRun(t, dir, "", "scope", "kind", "group", "clear")
	if !strings.Contains(out, "group chats follow the account's mode (selected) again") {
		t.Fatalf("kind group clear:\n%s", out)
	}
	if s := scopeOf(t, dir, src.ID); len(s.KindModes) != 0 || s.InScope("room1@chatroom", "group") {
		t.Fatalf("scope after kind clear: %+v", s)
	}

	// Errors: unknown kind, bad mode, missing mode; nothing changes.
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"scope", "kind", "channel", "all"}, `scope kind "channel": want one of direct, group, openim, official, system, other`},
		{[]string{"scope", "kind", "group", "some"}, `mode "some" for group: want all, selected or clear`},
		{[]string{"scope", "kind", "group"}, "accepts 2 arg(s)"},
	} {
		if code, _, errOut := runCLI(dir, "", c.args...); code == 0 || !strings.Contains(errOut, c.want) {
			t.Fatalf("%v: %d %s", c.args, code, errOut)
		}
	}
	if s := scopeOf(t, dir, src.ID); len(s.KindModes) != 0 {
		t.Fatalf("a failed kind command changed the scope: %+v", s)
	}
}

func TestScopePresetCommand(t *testing.T) {
	dir, src := seedAliasVault(t)
	mustRun(t, dir, "", "scope", "include", "WorkGroup")
	mustRun(t, dir, "", "scope", "exclude", "BobNick")

	// curated: whitelist with direct chats in; marks win over the tracks.
	out := mustRun(t, dir, "", "scope", "preset", "curated")
	for _, want := range []string{"acct: preset curated, mode selected",
		"direct    all       own mode        1/2 in scope",
		"group     selected  account's mode  1/1 in scope",
		"openim    selected  account's mode  0/0 in scope",
		"keep the 1 message the vault has"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset curated lacks %q:\n%s", want, out)
		}
	}
	s := scopeOf(t, dir, src.ID)
	if s.Mode != vault.ScopeSelected || len(s.KindModes) != 1 || s.KindModes["direct"] != vault.ScopeAll ||
		!s.InScope("wxid_alice", "direct") || s.InScope("wxid_bob", "direct") || !s.InScope("room1@chatroom", "group") ||
		s.InScope("gh_news", "official") {
		t.Fatalf("scope after preset curated: %+v", s)
	}
	out = mustRun(t, dir, "", "scope")
	if !strings.Contains(out, "mode      selected: sync stores only the included chats, except where a kind's own mode (tracks) says otherwise") || !strings.Contains(out, "tracks    direct:all (1/2)  group:selected (1/1)  openim:selected (0/0)  official:selected (0/0)") {
		t.Fatalf("scope after preset curated:\n%s", out)
	}

	// mode selected with a track at all does not warn that nothing syncs.
	mustRun(t, dir, "", "scope", "clear", "WorkGroup")
	if out := mustRun(t, dir, "", "scope", "mode", "selected"); strings.Contains(out, "no chat is included yet") {
		t.Fatalf("mode selected with direct:all warns:\n%s", out)
	}
	mustRun(t, dir, "", "scope", "include", "WorkGroup")

	// full: mode all, no override; the marks stay.
	mustRun(t, dir, "", "scope", "kind", "official", "selected")
	out = mustRun(t, dir, "", "scope", "preset", "full")
	if !strings.Contains(out, "acct: preset full, mode all") || !strings.Contains(out, "group     all       account's mode  1/1 in scope") {
		t.Fatalf("preset full:\n%s", out)
	}
	s = scopeOf(t, dir, src.ID)
	if s.Mode != vault.ScopeAll || len(s.KindModes) != 0 || !s.Include["room1@chatroom"] || !s.Exclude["wxid_bob"] {
		t.Fatalf("scope after preset full: %+v", s)
	}

	if code, _, errOut := runCLI(dir, "", "scope", "preset", "loose"); code == 0 || !strings.Contains(errOut, `scope preset "loose": want pick, curated or full`) {
		t.Fatalf("bad preset: %d %s", code, errOut)
	}
}

func TestScopeTracksQQ(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.EnsureSource(context.Background(), "qq", "10001", ""); err != nil {
		t.Fatal(err)
	}
	v.Close()
	out := mustRun(t, dir, "", "scope")
	if !strings.Contains(out, "tracks    direct:all (0/0)  group:all (0/0)  system:all (0/0)\n") {
		t.Fatalf("qq tracks:\n%s", out)
	}
	mustRun(t, dir, "", "scope", "kind", "other", "selected")
	if out := mustRun(t, dir, "", "scope"); !strings.Contains(out, "system:all (0/0)  other:selected (0/0)") {
		t.Fatalf("qq tracks with an other override:\n%s", out)
	}
}

func TestScopePresetPickCommand(t *testing.T) {
	dir, src := seedAliasVault(t)
	mustRun(t, dir, "", "scope", "preset", "curated")
	mustRun(t, dir, "", "scope", "kind", "official", "all")
	mustRun(t, dir, "", "scope", "include", "WorkGroup")
	mustRun(t, dir, "", "scope", "exclude", "BobNick")

	// pick: mode selected, every track follows it, the marks stay.
	out := mustRun(t, dir, "", "scope", "preset", "pick")
	for _, want := range []string{"acct: preset pick, mode selected",
		"direct    selected  account's mode  0/2 in scope",
		"group     selected  account's mode  1/1 in scope",
		"official  selected  account's mode  0/0 in scope",
		"keep the 4 messages the vault has"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset pick lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "own mode") || strings.Contains(out, "no chat is included yet") {
		t.Fatalf("preset pick kept an override or warned with a chat included:\n%s", out)
	}
	s := scopeOf(t, dir, src.ID)
	if s.Mode != vault.ScopeSelected || len(s.KindModes) != 0 || !s.Include["room1@chatroom"] || !s.Exclude["wxid_bob"] ||
		s.InScope("wxid_alice", "direct") || !s.InScope("room1@chatroom", "group") {
		t.Fatalf("scope after preset pick: %+v", s)
	}

	// The listing keeps its tokens: the header says selected with no
	// tracks, alice is out with her messages kept.
	out = mustRun(t, dir, "", "scope", "--all")
	for _, want := range []string{
		"mode      selected: sync stores only the included chats\n",
		"tracks    direct:selected (0/2)  group:selected (1/1)  openim:selected (0/0)  official:selected (0/0)\n",
		"in        group     include         2  WorkGroup (room1@chatroom)",
		"out·kept  direct    exclude         1  BobNick (wxid_bob)",
		"out·kept  direct    -               3  AliceR (wxid_alice)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("scope --all after pick lacks %q:\n%s", want, out)
		}
	}

	// With nothing included pick warns that nothing syncs.
	mustRun(t, dir, "", "scope", "clear", "WorkGroup")
	if out := mustRun(t, dir, "", "scope", "preset", "pick"); !strings.Contains(out, "no chat is included yet") {
		t.Fatalf("preset pick with nothing included does not warn:\n%s", out)
	}

	// pick → full: everything but bob is back, marks kept.
	mustRun(t, dir, "", "scope", "preset", "full")
	if s := scopeOf(t, dir, src.ID); s.Mode != vault.ScopeAll || len(s.KindModes) != 0 || !s.Exclude["wxid_bob"] || !s.InScope("wxid_alice", "direct") {
		t.Fatalf("scope after pick→full: %+v", s)
	}

	// Help names the three presets.
	out = mustRun(t, dir, "", "scope", "preset", "--help")
	for _, want := range []string{"preset pick|curated|full", "pick     mode selected with no kind override", "chatvault scope preset pick"} {
		if !strings.Contains(out, want) {
			t.Fatalf("preset --help lacks %q:\n%s", want, out)
		}
	}
	if out := mustRun(t, dir, "", "scope", "--help"); !strings.Contains(out, "chatvault scope preset pick") {
		t.Fatalf("scope --help lacks the pick preset:\n%s", out)
	}
	if code, _, errOut := runCLI(dir, "", "scope", "preset"); code == 0 || !strings.Contains(errOut, "accepts 1 arg(s)") {
		t.Fatalf("preset with no arg: %d %s", code, errOut)
	}
}
