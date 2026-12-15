package pipeline

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/sqlcipher"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

func makeEncryptedFixtureDB(t *testing.T, dst string, p sqlcipher.Profile, key, header []byte, setupSQL string) {
	t.Helper()
	plainPath := filepath.Join(t.TempDir(), "plain.db")
	db, err := sql.Open("sqlite", "file:"+plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA page_size = 4096; CREATE TABLE _seed(x); DROP TABLE _seed; VACUUM;`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	raw, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	raw[20] = byte(p.Reserve)
	binary.BigEndian.PutUint16(raw[105:107], uint16(p.PageSize-p.Reserve))
	if err := os.WriteFile(plainPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err = sql.Open("sqlite", "file:"+plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(setupSQL); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sqlcipher.EncryptFileWithProfile(plainPath, dst, key, header, p); err != nil {
		t.Fatalf("EncryptFileWithProfile(%s): %v", dst, err)
	}
}

func ntqqHeader() []byte {
	hdr := make([]byte, 1024)
	copy(hdr, "QQ_NT DB HMAC_SHA1")
	return hdr
}

func pbVarintBytes(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbTextElem(text string) []byte {
	inner := pbVarintBytes(pbVarintBytes(nil, uint64(45002)<<3), 1)
	txt := []byte(text)
	inner = pbVarintBytes(inner, uint64(45101)<<3|2)
	inner = pbVarintBytes(inner, uint64(len(txt)))
	inner = append(inner, txt...)
	out := pbVarintBytes(nil, uint64(40800)<<3|2)
	out = pbVarintBytes(out, uint64(len(inner)))
	return append(out, inner...)
}

func hexLiteral(b []byte) string { return "X'" + hex.EncodeToString(b) + "'" }

func md5Name(s string) string {
	h := md5.Sum([]byte(s))
	return "Msg_" + hex.EncodeToString(h[:])
}

func TestRealQQSelectiveSyncAndBackfill(t *testing.T) {
	ctx := context.Background()
	qqRoot := t.TempDir()
	t.Setenv(qq.EnvRoot, qqRoot)

	acctID := "nt_qq_11223344556677889900aabbccddeeff"
	ntDBDir := filepath.Join(qqRoot, acctID, "nt_db")
	pass := []byte("ntqq_scope_key16")
	ts := time.Date(2026, 4, 1, 10, 0, 0, 0, time.Local).Unix()

	makeEncryptedFixtureDB(t, filepath.Join(ntDBDir, "profile_info.db"), sqlcipher.NTQQ, pass, ntqqHeader(), `
		CREATE TABLE profile_info ([1000] TEXT, [1002] INTEGER, [20002] TEXT, [20009] TEXT);
		INSERT INTO profile_info VALUES ('u_alice', 20001, 'AliceNick', '爱丽丝');
		INSERT INTO profile_info VALUES ('u_bob', 20002, 'BobNick', '鲍勃');
	`)
	makeEncryptedFixtureDB(t, filepath.Join(ntDBDir, "group_info.db"), sqlcipher.NTQQ, pass, ntqqHeader(), `
		CREATE TABLE group_info ([60001] INTEGER, [60007] TEXT);
		INSERT INTO group_info VALUES (900001, '研发群');
	`)
	writeMsgDB := func(extraAlice bool) {
		extra := ""
		if extraAlice {
			extra = fmt.Sprintf(`INSERT INTO c2c_msg_table VALUES (103, 3, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);`,
				ts+300, hexLiteral(pbTextElem("alice third message")))
		}
		makeEncryptedFixtureDB(t, filepath.Join(ntDBDir, "nt_msg.db"), sqlcipher.NTQQ, pass, ntqqHeader(), fmt.Sprintf(`
			CREATE TABLE c2c_msg_table (
				[40001] INTEGER PRIMARY KEY, [40003] INTEGER, [40011] INTEGER, [40012] INTEGER,
				[40020] TEXT, [40021] TEXT, [40030] INTEGER, [40033] INTEGER,
				[40050] INTEGER, [40090] TEXT, [40093] TEXT, [40800] BLOB
			);
			CREATE TABLE group_msg_table (
				[40001] INTEGER PRIMARY KEY, [40003] INTEGER, [40011] INTEGER, [40012] INTEGER,
				[40020] TEXT, [40021] TEXT, [40027] INTEGER, [40030] INTEGER, [40033] INTEGER,
				[40050] INTEGER, [40090] TEXT, [40093] TEXT, [40800] BLOB
			);
			INSERT INTO c2c_msg_table VALUES (100, 0, 2, 0, '', '', 0, 0, %d, '', '', %s);
			INSERT INTO c2c_msg_table VALUES (101, 1, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
			INSERT INTO c2c_msg_table VALUES (102, 2, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
			INSERT INTO c2c_msg_table VALUES (104, 1, 2, 0, 'u_bob', 'u_bob', 20002, 20002, %d, '', 'BobNick', %s);
			INSERT INTO group_msg_table VALUES (201, 1, 2, 0, 'u_bob', '900001', 900001, 900001, 20002, %d, '群名片', 'BobNick', %s);
			%s
		`, ts-10, hexLiteral(pbTextElem("orphan row")),
			ts, hexLiteral(pbTextElem("alice one")),
			ts+60, hexLiteral(pbTextElem("alice two")),
			ts+120, hexLiteral(pbTextElem("bob one")),
			ts+180, hexLiteral(pbTextElem("group one")),
			extra))
	}
	writeMsgDB(false)

	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	keyFile := filepath.Join(t.TempDir(), "qq_key.txt")
	if err := os.WriteFile(keyFile, []byte("dbkey="+string(pass)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	drv, ok := source.Get("qq")
	if !ok {
		t.Fatal("qq driver not registered")
	}
	acct := source.Account{Platform: "qq", ID: acctID, Root: filepath.Join(qqRoot, acctID)}
	if _, err := drv.ImportKeys(v, acct, keyFile); err != nil {
		t.Fatalf("ImportKeys: %v", err)
	}

	opt := Options{Platform: "qq", Account: acctID, NoMedia: true, NoExport: true, NoBackup: true}

	// 1. Catalog-only sync: populates chat_catalog & contacts, stores 0 messages, ignores orphan row.
	catOpt := opt
	catOpt.Catalog = true
	rep, err := Sync(ctx, v, catOpt, nil)
	if err != nil || rep.Added != 0 {
		t.Fatalf("qq catalog sync: rep=%+v err=%v", rep, err)
	}
	src, err := v.EnsureSource(ctx, "qq", acctID, "")
	if err != nil {
		t.Fatal(err)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 3 {
		t.Fatalf("qq catalog chats = %d (%+v), err=%v (want 3, no empty orphan chat)", len(chats), chats, err)
	}

	// 2. Select only c2c:20001 and sync: real state.json must be unmerged and only c2c:20001 ingested.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"c2c:20001"}); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 2 || scopeCount(t, v, "c2c:20001") != 2 || scopeCount(t, v, "group:900001") != 0 {
		t.Fatalf("qq selected sync: added=%d alice=%d group=%d err=%v", rep.Added, scopeCount(t, v, "c2c:20001"), scopeCount(t, v, "group:900001"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending backfill after selected sync = %d, want 0", n)
	}

	// Idle sync adds nothing.
	if rep, err = Sync(ctx, v, opt, nil); err != nil || rep.Added != 0 {
		t.Fatalf("qq idle sync: added=%d err=%v", rep.Added, err)
	}

	// 3. Re-include group:900001: backfills from unchanged nt_msg.db without duplicating c2c:20001.
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"group:900001"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending backfill before group include = %d, want 1", n)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "group:900001") != 1 || scopeCount(t, v, "c2c:20001") != 2 {
		t.Fatalf("qq group backfill: added=%d group=%d alice=%d err=%v", rep.Added, scopeCount(t, v, "group:900001"), scopeCount(t, v, "c2c:20001"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending backfill after group backfill = %d, want 0", n)
	}

	// 4. Exclude c2c:20001, add a 3rd message upstream, sync: existing 2 kept, 3rd skipped.
	if err := v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"c2c:20001"}); err != nil {
		t.Fatal(err)
	}
	writeMsgDB(true)
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(ntDBDir, "nt_msg.db"), future, future)

	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 0 || scopeCount(t, v, "c2c:20001") != 2 {
		t.Fatalf("qq excluded sync: added=%d alice=%d err=%v", rep.Added, scopeCount(t, v, "c2c:20001"), err)
	}

	// 5. Re-include c2c:20001: backfills the 3rd message cleanly.
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"c2c:20001"}); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "c2c:20001") != 3 {
		t.Fatalf("qq re-include backfill: added=%d alice=%d err=%v", rep.Added, scopeCount(t, v, "c2c:20001"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending backfill final = %d, want 0", n)
	}
}

func TestRealWeChatSelectiveSyncAndBackfillWithFailedAuxiliaryDB(t *testing.T) {
	ctx := context.Background()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	acctID := "wxid_self_a1b2"
	acctDir := filepath.Join(wechat.Root(), acctID)
	dbDir := filepath.Join(acctDir, "db_storage")

	// Raw 32-byte key for essential DBs; different unknown key for an auxiliary DB.
	rawKey := make([]byte, 32)
	otherKey := make([]byte, 32)
	for i := range rawKey {
		rawKey[i] = byte(0x10 + i)
		otherKey[i] = byte(0x90 + i)
	}

	makeEncryptedFixtureDB(t, filepath.Join(dbDir, "contact", "contact.db"), sqlcipher.WeChat4, rawKey, nil, `
		CREATE TABLE contact (username TEXT, remark TEXT, nick_name TEXT, alias TEXT);
		INSERT INTO contact VALUES ('wxid_alice', 'AliceR', 'AliceN', '');
		INSERT INTO contact VALUES ('wxid_bob', '', 'BobN', '');
		INSERT INTO contact VALUES ('team@chatroom', '', 'TeamGroup', '');
	`)

	tAlice := md5Name("wxid_alice")
	tBob := md5Name("wxid_bob")
	tTeam := md5Name("team@chatroom")

	makeEncryptedFixtureDB(t, filepath.Join(dbDir, "message", "message_0.db"), sqlcipher.WeChat4, rawKey, nil, fmt.Sprintf(`
		CREATE TABLE Name2Id (user_name TEXT);
		INSERT INTO Name2Id (rowid, user_name) VALUES (1, 'wxid_alice'), (2, 'team@chatroom');
		CREATE TABLE %q (server_id INTEGER, local_id INTEGER, sort_seq INTEGER, local_type INTEGER, create_time INTEGER, real_sender_id INTEGER, message_content BLOB, source BLOB, packed_info_data BLOB);
		INSERT INTO %q VALUES (1001, 1, 1, 1, 1700000001, 1, X'6131', NULL, NULL);
		CREATE TABLE %q (server_id INTEGER, local_id INTEGER, sort_seq INTEGER, local_type INTEGER, create_time INTEGER, real_sender_id INTEGER, message_content BLOB, source BLOB, packed_info_data BLOB);
		INSERT INTO %q VALUES (2001, 1, 1, 1, 1700000002, 1, X'7431', NULL, NULL);
	`, tAlice, tAlice, tTeam, tTeam))

	makeEncryptedFixtureDB(t, filepath.Join(dbDir, "message", "message_1.db"), sqlcipher.WeChat4, rawKey, nil, fmt.Sprintf(`
		CREATE TABLE Name2Id (user_name TEXT);
		INSERT INTO Name2Id (rowid, user_name) VALUES (1, 'wxid_bob'), (2, 'team@chatroom');
		CREATE TABLE %q (server_id INTEGER, local_id INTEGER, sort_seq INTEGER, local_type INTEGER, create_time INTEGER, real_sender_id INTEGER, message_content BLOB, source BLOB, packed_info_data BLOB);
		INSERT INTO %q VALUES (3001, 1, 1, 1, 1700000003, 1, X'6231', NULL, NULL);
		CREATE TABLE %q (server_id INTEGER, local_id INTEGER, sort_seq INTEGER, local_type INTEGER, create_time INTEGER, real_sender_id INTEGER, message_content BLOB, source BLOB, packed_info_data BLOB);
		INSERT INTO %q VALUES (2002, 2, 2, 1, 1700000004, 1, X'7432', NULL, NULL);
	`, tBob, tBob, tTeam, tTeam))

	// Unkeyed auxiliary DB (WeChat commonly has auxiliary DBs without keys).
	makeEncryptedFixtureDB(t, filepath.Join(dbDir, "sns", "sns.db"), sqlcipher.WeChat4, otherKey, nil, `
		CREATE TABLE feed (id INTEGER);
	`)

	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	keyFile := filepath.Join(t.TempDir(), "keys.json")
	if err := wechat.SaveKeys(keyFile, [][]byte{rawKey}); err != nil {
		t.Fatal(err)
	}
	drv, ok := source.Get("wechat")
	if !ok {
		t.Fatal("wechat driver not registered")
	}
	acct := source.Account{Platform: "wechat", ID: acctID, Self: "wxid_self", Root: acctDir}
	if _, err := drv.ImportKeys(v, acct, keyFile); err != nil {
		t.Fatalf("ImportKeys: %v", err)
	}

	opt := Options{Platform: "wechat", Account: acctID, NoMedia: true, NoExport: true, NoBackup: true}

	// 1. Catalog sync across both shards with auxiliary sns.db failing decrypt.
	catOpt := opt
	catOpt.Catalog = true
	rep, err := Sync(ctx, v, catOpt, nil)
	if err != nil || rep.Added != 0 {
		t.Fatalf("wechat catalog sync: rep=%+v err=%v", rep, err)
	}
	if len(rep.FailedEssential()) != 0 || len(rep.FailedAuxiliary()) != 1 {
		t.Fatalf("failed essential=%v auxiliary=%v, want 0 essential and 1 auxiliary (sns/sns.db)", rep.FailedEssential(), rep.FailedAuxiliary())
	}
	src, err := v.EnsureSource(ctx, "wechat", acctID, "wxid_self")
	if err != nil {
		t.Fatal(err)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 3 {
		t.Fatalf("wechat catalog chats = %d, err=%v", len(chats), err)
	}

	// 2. Select wxid_alice and sync: sns.db still fails, yet backfill must complete cleanly.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"wxid_alice"}); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "wxid_alice") != 1 || scopeCount(t, v, "team@chatroom") != 0 {
		t.Fatalf("wechat selected sync: added=%d alice=%d team=%d err=%v", rep.Added, scopeCount(t, v, "wxid_alice"), scopeCount(t, v, "team@chatroom"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending backfill stuck despite only auxiliary DB failing: %d", n)
	}

	// 3. Re-include team@chatroom: backfills from BOTH unchanged shards (message_0.db & message_1.db).
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 2 || scopeCount(t, v, "team@chatroom") != 2 || scopeCount(t, v, "wxid_alice") != 1 {
		t.Fatalf("wechat team backfill: added=%d team=%d alice=%d err=%v", rep.Added, scopeCount(t, v, "team@chatroom"), scopeCount(t, v, "wxid_alice"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending backfill after team = %d, want 0", n)
	}

	// 4. Switch selected -> all: brings in wxid_bob without duplicating anything.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeAll); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "wxid_bob") != 1 {
		t.Fatalf("wechat to all: added=%d bob=%d err=%v", rep.Added, scopeCount(t, v, "wxid_bob"), err)
	}
	var total, distinct int
	if err := v.DB.QueryRow("SELECT count(*), count(DISTINCT chat || msg_key) FROM messages").Scan(&total, &distinct); err != nil {
		t.Fatal(err)
	}
	if total != 4 || distinct != 4 {
		t.Fatalf("wechat total=%d distinct=%d, want 4", total, distinct)
	}
	// Encrypted snapshots must be auto-removed once decrypted.
	snapDir := filepath.Join(v.SourceDir("wechat", acctID), "snapshot")
	if _, err := os.Stat(snapDir); !os.IsNotExist(err) {
		t.Fatalf("expected wechat snapshot dir to be auto-cleaned, stat err = %v", err)
	}
}
