package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/parse"
)

func TestOpenRefusesNewerSchemaWithHint(t *testing.T) {
	dir := t.TempDir()
	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion()+1)); err != nil {
		t.Fatal(err)
	}
	v.Close()

	_, err = Open(dir)
	var tooNew *SchemaTooNewError
	if !errors.As(err, &tooNew) {
		t.Fatalf("Open = %v, want SchemaTooNewError", err)
	}
	if tooNew.Vault != SchemaVersion()+1 || tooNew.Known != SchemaVersion() {
		t.Fatalf("got %+v", tooNew)
	}
	for _, want := range []string{"which -a chatvault", "make install", "chatvault update"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error lacks %q: %v", want, err)
		}
	}
}

func TestOpenReadOnlyEnforcesNoWriteAndViews(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	if _, err := OpenReadOnly(dir); !errors.Is(err, ErrNoVault) {
		t.Fatalf("OpenReadOnly missing = %v, want ErrNoVault", err)
	}

	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	src, err := v.EnsureSource(ctx, "wechat", "wxid_a_1", "wxid_a")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "wxid_bob", []Message{
		{ServerID: 1, LocalType: 1, Time: 1700000000, Sender: "wxid_bob", Content: []byte("hello contract")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	v.Close()

	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()

	// Writes must be rejected by SQLite itself.
	if _, err := ro.DB.ExecContext(ctx, "INSERT INTO sources (platform, account) VALUES ('qq', '12345')"); err == nil {
		t.Fatal("expected read-only database to reject INSERT")
	}

	// Contract views must work cleanly.
	var platform, account, text string
	if err := ro.DB.QueryRowContext(ctx, "SELECT platform, account, text FROM v_messages").Scan(&platform, &account, &text); err != nil {
		t.Fatalf("query v_messages: %v", err)
	}
	if platform != "wechat" || account != "wxid_a_1" || text != "hello contract" {
		t.Fatalf("v_messages = (%q, %q, %q)", platform, account, text)
	}
	var srcCount, chatCount, attCount int
	if err := ro.DB.QueryRowContext(ctx, "SELECT count(*) FROM v_sources").Scan(&srcCount); err != nil || srcCount != 1 {
		t.Fatalf("v_sources = %d, %v", srcCount, err)
	}
	if err := ro.DB.QueryRowContext(ctx, "SELECT count(*) FROM v_chats").Scan(&chatCount); err != nil || chatCount != 1 {
		t.Fatalf("v_chats = %d, %v", chatCount, err)
	}
	if err := ro.DB.QueryRowContext(ctx, "SELECT count(*) FROM v_attachments").Scan(&attCount); err != nil || attCount != 0 {
		t.Fatalf("v_attachments = %d, %v", attCount, err)
	}
}

func TestMigration7BackfillsRecalled(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v6, err := openAt(dir, 6)
	if err != nil {
		t.Fatal(err)
	}
	src, err := v6.EnsureSource(ctx, "wechat", "acct1", "self1")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v6.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "wxid_peer", []Message{
		{ServerID: 42, LocalType: 1, Time: 1700000000, Content: []byte("secret")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v6.DB.ExecContext(ctx, `INSERT INTO parsed (message_id, parser, kind, text) VALUES (1, 1, 'text', 'secret')`); err != nil {
		t.Fatal(err)
	}
	// Simulate a WeChat recall revision written under schema 6.
	run2, err := v6.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run2.Messages(ctx, "wxid_peer", []Message{
		{ServerID: 42, LocalType: 10000, Time: 1700000000, Content: []byte("recalled")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run2.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	v6.Close()

	v7, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v7.Close()

	var got []Entry
	if err := v7.Entries(ctx, src.ID, "wxid_peer", 0, 1800000000, func(e *Entry) error {
		got = append(got, *e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Recalled || got[0].Text != "secret" {
		t.Fatalf("entries after migration 7 = %+v", got)
	}
}

type stubPlatformParser struct {
	ver int
}

func (p stubPlatformParser) Version() int { return p.ver }
func (p stubPlatformParser) Parse(_ int64, _ int64, raw []byte, _ bool) parse.Result {
	return parse.Result{Kind: "text", Text: "stub:" + string(raw)}
}
func (p stubPlatformParser) IsRecallRevision(typ, _ int64, _ []byte) bool { return typ == 999 }

func TestReparseMultiPlatformAndIncrementalRecall(t *testing.T) {
	ctx := context.Background()
	parse.Register("testplat", stubPlatformParser{ver: 1})

	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	wxSrc, _ := v.EnsureSource(ctx, "wechat", "wx1", "wx_self")
	tpSrc, _ := v.EnsureSource(ctx, "testplat", "tp1", "tp_self")

	r1, _ := v.BeginRun(ctx, wxSrc, "test")
	_ = r1.Messages(ctx, "wxid_u", []Message{{ServerID: 1, LocalType: 1, Time: 100, Content: []byte("hi")}})
	_ = r1.Finish(ctx)

	r2, _ := v.BeginRun(ctx, tpSrc, "test")
	_ = r2.Messages(ctx, "c2c:99", []Message{{ServerID: 1, LocalType: 1, Time: 100, Content: []byte("hello")}})
	_ = r2.Finish(ctx)

	n, err := v.Reparse(ctx, nil)
	if err != nil || n != 2 {
		t.Fatalf("Reparse = %d, %v; want 2", n, err)
	}

	// Bump testplat parser to v2: only testplat row should reparse.
	parse.Register("testplat", stubPlatformParser{ver: 2})
	n, err = v.Reparse(ctx, nil)
	if err != nil || n != 1 {
		t.Fatalf("Reparse after bump = %d, %v; want 1", n, err)
	}

	// Incremental recall revision on testplat (type 999) marks recalled on next Reparse.
	r3, _ := v.BeginRun(ctx, tpSrc, "test")
	_ = r3.Messages(ctx, "c2c:99", []Message{{ServerID: 1, LocalType: 999, Time: 100, Content: []byte("revoked")}})
	_ = r3.Finish(ctx)

	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var got []Entry
	if err := v.Entries(ctx, tpSrc.ID, "c2c:99", 0, 200, func(e *Entry) error {
		got = append(got, *e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Recalled || got[0].Text != "stub:hello" {
		t.Fatalf("testplat entries = %+v", got)
	}
}

// populateAt fills a vault created at schema version ver with one
// representative row in every table that version has, using only the columns
// that existed then, so the upgrade has real data to carry.
func populateAt(t *testing.T, v *Vault, ver int) {
	t.Helper()
	stmts := []string{
		`INSERT INTO sources (id, platform, account, self) VALUES (1, 'wechat', 'wxid_old_1', 'wxid_old')`,
		`INSERT INTO runs (id, source_id, started_at, finished_at, tool_version, added, revised) VALUES (1, 1, 1700000000, 1700000001, 'old', 2, 1)`,
		`INSERT INTO messages (id, source_id, chat, msg_key, server_id, local_id, sort_seq, type, subtype, time, sender, content, origin, hash, run_id)
			VALUES (1, 1, 'wxid_bob', 's:1', 1, 1, 1, 1, 0, 1700000000, 'wxid_bob', CAST('hello upgrade' AS BLOB), 'message_0.db', X'01', 1),
			       (2, 1, 'wxid_bob', 's:2', 2, 2, 2, 49, 6, 1700000060, 'wxid_old', CAST('<msg/>' AS BLOB), 'message_0.db', X'02', 1)`,
		`INSERT INTO revisions (message_id, run_id, type, subtype, content, hash) VALUES (1, 1, 1, 0, CAST('hello edited' AS BLOB), X'03')`,
		`INSERT INTO contacts (source_id, username, name, remark, nickname, alias, raw, run_id) VALUES (1, 'wxid_bob', 'Bob', '', 'Bob', '', '{"username":"wxid_bob"}', 1)`,
		`INSERT INTO contact_history (source_id, username, run_id, raw) VALUES (1, 'wxid_bob', 1, '{"username":"wxid_bob","nickname":"Bobby"}')`,
		`INSERT INTO chats (source_id, chat, kind, first_time, last_time, message_count) VALUES (1, 'wxid_bob', 'direct', 1700000000, 1700000060, 2)`,
		`INSERT INTO parsed (message_id, parser, kind, text, data, sender) VALUES (1, 1, 'text', 'hello upgrade', NULL, NULL), (2, 1, 'file', 'report.pdf', '{}', NULL)`,
		`INSERT INTO chat_prefs (source_id, chat, alias, folder, hidden, updated_at) VALUES (1, 'wxid_bob', 'B', 'friends/', 0, 42)`,
		`INSERT INTO exports (name, format, dir, config, run_id, parser, prefs_at, updated_at) VALUES ('md', 'md', '/nowhere', '{}', 1, 1, 42, 1700000002)`,
		`INSERT INTO export_files (export, path, source_id, chat, month, messages) VALUES ('md', 'bob/2023-11.md', 1, 'wxid_bob', '2023-11', 2)`,
	}
	if ver >= 2 {
		stmts = append(stmts, `INSERT INTO backups (name, dir, config, state, last_file, updated_at) VALUES ('usb', '/nowhere', '{}', 'x', 'vault-1.zst', 1700000003)`)
	}
	if ver >= 3 {
		stmts = append(stmts, `INSERT INTO attachments (message_id, source_id, role, variant, status, ext, filename, size, source_path, updated_at)
			VALUES (2, 1, 'file', '', 'pending', 'pdf', 'report.pdf', 0, 'msg/file/report.pdf', 1700000004)`)
	}
	if ver >= 4 {
		stmts = append(stmts, `UPDATE chat_prefs SET tags = 'work', note = 'n', reviewed_name = 'Bob', reviewed_at = 1700000005`)
	}
	if ver >= 6 {
		stmts = append(stmts, `INSERT INTO ui_prefs (key, value, updated_at) VALUES ('view.chats', '{}', 1700000006)`)
	}
	if ver >= 7 {
		stmts = append(stmts, `UPDATE parsed SET recalled = 0`)
	}
	if ver >= 8 {
		stmts = append(stmts,
			`INSERT INTO sync_scope (source_id, mode, updated_at) VALUES (1, 'selected', 1700000007)`,
			`INSERT INTO sync_scope_chats (source_id, chat, mark, updated_at) VALUES (1, 'wxid_bob', 'include', 1700000007)`,
			`INSERT INTO chat_catalog (source_id, chat, kind, seen, skipped, run_id) VALUES (1, '1@chatroom', 'group', 3, 1, 1)`)
	}
	if ver >= 9 {
		stmts = append(stmts, `INSERT INTO sync_scope_kinds (source_id, kind, mode, updated_at) VALUES (1, 'direct', 'all', 1700000008)`)
	}
	for _, s := range stmts {
		if _, err := v.DB.Exec(s); err != nil {
			t.Fatalf("v%d: %s: %v", ver, s, err)
		}
	}
}

// assertUpgraded checks a vault just brought to the latest schema.
func assertUpgraded(t *testing.T, v *Vault) {
	t.Helper()
	var ver int
	if err := v.DB.QueryRow("PRAGMA user_version").Scan(&ver); err != nil || ver != SchemaVersion() {
		t.Fatalf("user_version = %d, %v; want %d", ver, err, SchemaVersion())
	}
	var ic string
	if err := v.DB.QueryRow("PRAGMA integrity_check").Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("integrity_check = %q, %v", ic, err)
	}
	rows, err := v.DB.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	bad := 0
	for rows.Next() {
		bad++
	}
	rows.Close()
	if bad != 0 {
		t.Fatalf("foreign_key_check: %d rows", bad)
	}
	for _, view := range []string{"v_sources", "v_chats", "v_messages", "v_attachments", "v_chat_scope"} {
		rows, err := v.DB.Query("SELECT * FROM " + view)
		if err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		for rows.Next() {
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		rows.Close()
	}
	var n int
	if err := v.DB.QueryRow("SELECT count(*) FROM v_messages").Scan(&n); err != nil || n != 2 {
		t.Fatalf("v_messages rows = %d, %v; want 2", n, err)
	}
	var content string
	if err := v.DB.QueryRow("SELECT CAST(content AS TEXT) FROM messages WHERE id = 1").Scan(&content); err != nil || content != "hello upgrade" {
		t.Fatalf("message 1 = %q, %v", content, err)
	}
}

func TestUpgradeFromEveryVersionSnapshotsAndStaysConsistent(t *testing.T) {
	for from := 1; from < SchemaVersion(); from++ {
		t.Run(fmt.Sprintf("v%d", from), func(t *testing.T) {
			dir := t.TempDir()
			v, err := openAt(dir, from)
			if err != nil {
				t.Fatal(err)
			}
			populateAt(t, v, from)
			v.Close()

			v, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			assertUpgraded(t, v)

			snaps, err := v.ListSnapshots()
			if err != nil {
				t.Fatal(err)
			}
			if len(snaps) != 1 {
				t.Fatalf("snapshots = %+v, want 1", snaps)
			}
			want := fmt.Sprintf("pre-v%d-to-v%d-", from, SchemaVersion())
			if base := filepath.Base(snaps[0].Path); !strings.HasPrefix(base, want) {
				t.Fatalf("snapshot %s, want prefix %s", base, want)
			}
			if fi, err := os.Stat(snaps[0].Path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Fatalf("snapshot mode %v, %v", fi.Mode(), err)
			}
			// The snapshot is the vault exactly as it was before the upgrade.
			snapDB, err := sql.Open("sqlite", "file:"+snaps[0].Path+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer snapDB.Close()
			var sv, msgs int
			snapDB.QueryRow("PRAGMA user_version").Scan(&sv)
			snapDB.QueryRow("SELECT count(*) FROM messages").Scan(&msgs)
			if sv != from || msgs != 2 {
				t.Fatalf("snapshot user_version=%d messages=%d, want %d and 2", sv, msgs, from)
			}
		})
	}
}

func TestUpgradeSnapshotRetention(t *testing.T) {
	dir := t.TempDir()
	v, err := openAt(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	populateAt(t, v, 1)
	v.Close()
	// One upgrade step at a time: every step is an upgrade of an existing
	// vault and takes its own snapshot; only the newest SnapshotKeep stay.
	for to := 2; to <= SchemaVersion(); to++ {
		v, err := openAt(dir, to)
		if err != nil {
			t.Fatalf("to v%d: %v", to, err)
		}
		v.Close()
	}
	v, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	assertUpgraded(t, v)
	snaps, err := v.ListSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != SnapshotKeep {
		t.Fatalf("kept %d snapshots, want %d: %+v", len(snaps), SnapshotKeep, snaps)
	}
	for i, s := range snaps {
		to := SchemaVersion() - i
		want := fmt.Sprintf("pre-v%d-to-v%d-", to-1, to)
		if base := filepath.Base(s.Path); !strings.HasPrefix(base, want) {
			t.Fatalf("snapshot %d = %s, want prefix %s", i, base, want)
		}
	}
	// No temporary files are left behind.
	ents, _ := os.ReadDir(v.MigrationsDir())
	if len(ents) != SnapshotKeep {
		t.Fatalf(".migrations holds %d entries, want %d", len(ents), SnapshotKeep)
	}
}

func TestNewVaultTakesNoSnapshot(t *testing.T) {
	dir := t.TempDir()
	v, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	v.Close()
	v, err = Open(dir) // already current: nothing to snapshot either
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := os.Lstat(filepath.Join(dir, MigrationsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".migrations exists after creating a fresh vault: %v", err)
	}
}

func TestFailedSnapshotAbortsUpgrade(t *testing.T) {
	dir := t.TempDir()
	v, err := openAt(dir, SchemaVersion()-1)
	if err != nil {
		t.Fatal(err)
	}
	populateAt(t, v, SchemaVersion()-1)
	v.Close()
	// A plain file where the snapshot directory should be: no snapshot can
	// be written, so the upgrade must not start.
	if err := os.WriteFile(filepath.Join(dir, MigrationsDirName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "pre-migration snapshot failed") {
		t.Fatalf("Open = %v, want pre-migration snapshot failure", err)
	}
	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var ver int
	ro.DB.QueryRow("PRAGMA user_version").Scan(&ver)
	if ver != SchemaVersion()-1 {
		t.Fatalf("user_version = %d after aborted upgrade, want %d", ver, SchemaVersion()-1)
	}
}

// TestChatScopeV9 checks that v9 keeps v_chat_scope's twelve columns in
// order, appends kind_mode, and decides in_scope exactly as v8 did until a
// kind gets its own mode.
func TestChatScopeV9(t *testing.T) {
	const seed = `
INSERT INTO sources (id, platform, account, self) VALUES (1, 'wechat', 'wxid_me_1', 'wxid_me');
INSERT INTO runs (id, source_id, started_at) VALUES (1, 1, 1700000000);
INSERT INTO chats (source_id, chat, kind, first_time, last_time, message_count) VALUES
    (1, 'wxid_a', 'direct', 1, 10, 3), (1, '1@chatroom', 'group', 1, 20, 5), (1, '2@chatroom', 'group', 1, 30, 7);
INSERT INTO chat_catalog (source_id, chat, kind, seen, skipped, run_id) VALUES
    (1, 'wxid_b', 'direct', 4, 1, 1), (1, '3@chatroom', 'group', 9, 1, 1), (1, 'gh_x', 'official', 2, 1, 1);
INSERT INTO sync_scope (source_id, mode, updated_at) VALUES (1, 'selected', 1);
INSERT INTO sync_scope_chats (source_id, chat, mark, updated_at) VALUES
    (1, '1@chatroom', 'include', 1), (1, 'wxid_a', 'exclude', 1), (1, 'wxid_ghost', 'include', 1);`
	read := func(v *Vault, cols string) map[string]string {
		t.Helper()
		rows, err := v.DB.Query("SELECT chat, " + cols + " FROM v_chat_scope ORDER BY chat")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var chat, kind, mode, mark string
			var in, n, seen, skipped, last int64
			if err := rows.Scan(&chat, &kind, &mode, &mark, &in, &n, &seen, &skipped, &last); err != nil {
				t.Fatal(err)
			}
			out[chat] = fmt.Sprint(kind, mode, mark, in, n, seen, skipped, last)
		}
		return out
	}
	const cols = "kind, mode, mark, in_scope, message_count, seen, skipped, last_time"
	dir := t.TempDir()
	v, err := openAt(dir, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec(seed); err != nil {
		t.Fatal(err)
	}
	before := read(v, cols)
	v.Close()
	if v, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got := read(v, cols); !maps.Equal(got, before) {
		t.Fatalf("v9 view differs from v8 with no kind modes:\n got %v\nwant %v", got, before)
	}
	rows, err := v.DB.Query("SELECT * FROM v_chat_scope LIMIT 0")
	if err != nil {
		t.Fatal(err)
	}
	names, _ := rows.Columns()
	rows.Close()
	want := []string{"source_id", "platform", "account", "chat", "kind", "mode", "mark", "in_scope",
		"message_count", "seen", "skipped", "last_time", "kind_mode"}
	if !slices.Equal(names, want) {
		t.Fatalf("v_chat_scope columns = %v, want %v", names, want)
	}
	// group: all brings in every group but an excluded one; the source stays
	// selected for the other kinds.
	if _, err := v.DB.Exec(`INSERT INTO sync_scope_kinds (source_id, kind, mode, updated_at) VALUES (1, 'group', 'all', 2)`); err != nil {
		t.Fatal(err)
	}
	scope := map[string]int{}
	r2, err := v.DB.Query("SELECT chat, in_scope, kind_mode FROM v_chat_scope")
	if err != nil {
		t.Fatal(err)
	}
	for r2.Next() {
		var chat, km string
		var in int
		if err := r2.Scan(&chat, &in, &km); err != nil {
			t.Fatal(err)
		}
		scope[chat] = in
		if wantKM := map[bool]string{true: "all"}[strings.HasSuffix(chat, "@chatroom")]; km != wantKM {
			t.Errorf("%s kind_mode = %q, want %q", chat, km, wantKM)
		}
	}
	r2.Close()
	wantIn := map[string]int{"wxid_a": 0, "wxid_b": 0, "1@chatroom": 1, "2@chatroom": 1, "3@chatroom": 1, "gh_x": 0, "wxid_ghost": 1}
	if !maps.Equal(scope, wantIn) {
		t.Fatalf("in_scope with group: all = %v, want %v", scope, wantIn)
	}
}
