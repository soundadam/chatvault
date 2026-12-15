package qq

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"

	"github.com/soundadam/chatvault/internal/export"
	vaultmcp "github.com/soundadam/chatvault/internal/mcp"
	_ "github.com/soundadam/chatvault/internal/parse/qq"
	"github.com/soundadam/chatvault/internal/sqlcipher"
	"github.com/soundadam/chatvault/internal/vault"
)

func makeNTQQFixtureDB(t *testing.T, dst, passphrase string, setupSQL string) {
	t.Helper()
	p := sqlcipher.NTQQ
	plain := filepath.Join(t.TempDir(), "plain.db")
	db, err := sql.Open("sqlite", "file:"+plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA page_size = 4096; CREATE TABLE _seed(x); DROP TABLE _seed; VACUUM;`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	raw, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	raw[20] = byte(p.Reserve)
	binary.BigEndian.PutUint16(raw[105:107], uint16(p.PageSize-p.Reserve))
	if err := os.WriteFile(plain, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", "file:"+plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(setupSQL); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	hdr := make([]byte, p.HeaderOffset)
	copy(hdr, "QQ_NT DB HMAC_SHA1")
	if err := sqlcipher.EncryptFileWithProfile(plain, dst, []byte(passphrase), hdr, p); err != nil {
		t.Fatal(err)
	}
}

func TestLoadKeysFormats(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"plain", "abcd1234efgh5678\n", "abcd1234efgh5678"},
		{"kv", "# comment\ndbkey = abcd1234efgh5678\n", "abcd1234efgh5678"},
		{"json-dbkey", `{"dbkey": "abcd1234efgh5678"}`, "abcd1234efgh5678"},
		{"json-keys", `{"keys": ["abcd1234efgh5678"]}`, "abcd1234efgh5678"},
		{"json-per-db", `{"nt_msg.db": {"enc_key": "abcd1234efgh5678"}}`, "abcd1234efgh5678"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := filepath.Join(t.TempDir(), "key.txt")
			if err := os.WriteFile(f, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			keys, err := LoadKeys(f)
			if err != nil {
				t.Fatalf("LoadKeys: %v", err)
			}
			found := false
			for _, k := range keys {
				if string(k) == tc.want {
					found = true
				}
			}
			if !found {
				t.Fatalf("did not parse expected key from %s", tc.name)
			}
		})
	}
}

func TestDriverImportAndPrepareNTQQ(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvRoot, root)

	acctDir := filepath.Join(root, "nt_qq_deadbeef0123456789abcdef01234567")
	msgDB := filepath.Join(acctDir, "nt_db", "nt_msg.db")
	const passphrase = "ntqq_test_key_16"
	makeNTQQFixtureDB(t, msgDB, passphrase, `
		CREATE TABLE c2c_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40800] BLOB
		);
		INSERT INTO c2c_msg_table VALUES (1, 10001, 10001, 1700000000, X'0a0568656c6c6f');
	`)

	keyFile := filepath.Join(t.TempDir(), "qq_key.txt")
	if err := os.WriteFile(keyFile, []byte(passphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	d := NewDriver()
	accts, err := d.Discover()
	if err != nil || len(accts) != 1 {
		t.Fatalf("Discover = %v, %v", accts, err)
	}

	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	cov, err := d.ImportKeys(v, accts[0], keyFile)
	if err != nil || len(cov.Opened) != 1 || len(cov.Missing) != 0 {
		t.Fatalf("ImportKeys = %+v, %v", cov, err)
	}

	res, err := d.Prepare(context.Background(), v, accts[0], nil)
	if err != nil || len(res.Changed) != 1 || len(res.Failed) != 0 {
		t.Fatalf("Prepare = %+v, %v", res, err)
	}
	// Encrypted snapshots must be auto-removed once decrypted.
	snapDir := filepath.Join(v.SourceDir("qq", accts[0].ID), "snapshot")
	if _, err := os.Stat(filepath.Join(snapDir, "nt_msg.db")); !os.IsNotExist(err) {
		t.Fatalf("expected snapshot nt_msg.db to be auto-cleaned, stat err = %v", err)
	}

	// Verify decrypted plain SQLite is readable.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(res.PlainDir, "nt_msg.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM c2c_msg_table").Scan(&n); err != nil || n != 1 {
		t.Fatalf("decrypted nt_msg.db count = %d, %v", n, err)
	}

	// Second Prepare with unchanged DB must be a no-op.
	res2, err := d.Prepare(context.Background(), v, accts[0], nil)
	if err != nil || len(res2.Changed) != 0 {
		t.Fatalf("second Prepare = %+v, %v", res2, err)
	}
}

func pbVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbUint(num int, v uint64) []byte { return pbVarint(pbVarint(nil, uint64(num)<<3), v) }

func pbBytes(num int, b []byte) []byte {
	out := pbVarint(nil, uint64(num)<<3|2)
	out = pbVarint(out, uint64(len(b)))
	return append(out, b...)
}

func pbElem(elemType int, fields ...[]byte) []byte {
	inner := pbUint(45002, uint64(elemType))
	for _, f := range fields {
		inner = append(inner, f...)
	}
	return pbBytes(40800, inner)
}

func sqlHex(b []byte) string { return "X'" + hex.EncodeToString(b) + "'" }

func TestEncryptedQQEndToEnd(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv(EnvRoot, root)

	acctName := "nt_qq_cafebabe0123456789abcdef01234567"
	ntDBDir := filepath.Join(root, acctName, "nt_db")
	const passphrase = "ntqq_e2e_key_16!"
	ts := time.Date(2026, 3, 15, 10, 0, 0, 0, time.Local).Unix()

	// Build NTQQ protobuf message bodies: plain text, mixed text+image, and a recall revision.
	bodyText := pbElem(1, pbBytes(45101, []byte("周五下午一起喝咖啡")))
	bodyMixed := append(
		pbElem(1, pbBytes(45101, []byte("看下新方案"))),
		pbElem(2, pbBytes(45402, []byte("plan.png")), pbUint(45405, 4096))...,
	)
	bodyOrig := pbElem(1, pbBytes(45101, []byte("发错群了这条要撤回")))
	bodyRecall := pbElem(8, pbBytes(45101, []byte("对方撤回了一条消息")))

	makeNTQQFixtureDB(t, filepath.Join(ntDBDir, "profile_info.db"), passphrase, `
		CREATE TABLE profile_info (
			[1000] TEXT,
			[1002] INTEGER,
			[20002] TEXT,
			[20009] TEXT
		);
		INSERT INTO profile_info VALUES ('u_alice', 20001, 'AliceNick', '爱丽丝');
		INSERT INTO profile_info VALUES ('u_bob', 20002, 'BobNick', '');
	`)
	makeNTQQFixtureDB(t, filepath.Join(ntDBDir, "group_info.db"), passphrase, `
		CREATE TABLE group_info (
			[60001] INTEGER,
			[60007] TEXT
		);
		INSERT INTO group_info VALUES (900001, '产品讨论群');
	`)
	makeNTQQFixtureDB(t, filepath.Join(ntDBDir, "nt_msg.db"), passphrase, fmt.Sprintf(`
		CREATE TABLE c2c_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40003] INTEGER,
			[40011] INTEGER,
			[40012] INTEGER,
			[40020] TEXT,
			[40021] TEXT,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40090] TEXT,
			[40093] TEXT,
			[40800] BLOB
		);
		CREATE TABLE group_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40003] INTEGER,
			[40011] INTEGER,
			[40012] INTEGER,
			[40020] TEXT,
			[40021] TEXT,
			[40027] INTEGER,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40090] TEXT,
			[40093] TEXT,
			[40800] BLOB
		);
		INSERT INTO c2c_msg_table VALUES (101, 1, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
		INSERT INTO c2c_msg_table VALUES (102, 2, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
		INSERT INTO group_msg_table VALUES (201, 1, 2, 0, 'u_bob', '900001', 900001, 900001, 20002, %d, '鲍勃卡片', 'BobNick', %s);
	`, ts, sqlHex(bodyText), ts+60, sqlHex(bodyOrig), ts+120, sqlHex(bodyMixed)))

	keyFile := filepath.Join(t.TempDir(), "qq_key.txt")
	if err := os.WriteFile(keyFile, []byte("dbkey="+passphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	vaultDir := t.TempDir()
	v, err := vault.Open(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	d := NewDriver()
	accts, err := d.Discover()
	if err != nil || len(accts) != 1 {
		t.Fatalf("Discover = %v, %v", accts, err)
	}
	if _, err := d.ImportKeys(v, accts[0], keyFile); err != nil {
		t.Fatalf("ImportKeys: %v", err)
	}

	// Sync #1: decrypt encrypted NTQQ DBs, merge into vault, reparse with internal/parse/qq.
	syncOnce := func() {
		t.Helper()
		prep, err := d.Prepare(ctx, v, accts[0], nil)
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		src, err := v.EnsureSource(ctx, d.Platform(), accts[0].ID, "")
		if err != nil {
			t.Fatalf("EnsureSource: %v", err)
		}
		if _, err := d.Merge(ctx, v, src, accts[0], prep.PlainDir, "e2e", nil); err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if _, err := v.Reparse(ctx, nil); err != nil {
			t.Fatalf("Reparse: %v", err)
		}
	}
	syncOnce()

	// Sync #2: message 102 is recalled upstream (rewritten to gray tip type 5 / subtype 4).
	// Make sure mtime/size changes so Prepare detects it.
	makeNTQQFixtureDB(t, filepath.Join(ntDBDir, "nt_msg.db"), passphrase, fmt.Sprintf(`
		CREATE TABLE c2c_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40003] INTEGER,
			[40011] INTEGER,
			[40012] INTEGER,
			[40020] TEXT,
			[40021] TEXT,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40090] TEXT,
			[40093] TEXT,
			[40800] BLOB
		);
		CREATE TABLE group_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40003] INTEGER,
			[40011] INTEGER,
			[40012] INTEGER,
			[40020] TEXT,
			[40021] TEXT,
			[40027] INTEGER,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40090] TEXT,
			[40093] TEXT,
			[40800] BLOB
		);
		INSERT INTO c2c_msg_table VALUES (101, 1, 2, 0, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
		INSERT INTO c2c_msg_table VALUES (102, 2, 5, 4, 'u_alice', 'u_alice', 20001, 20001, %d, '', 'AliceNick', %s);
		INSERT INTO group_msg_table VALUES (201, 1, 2, 0, 'u_bob', '900001', 900001, 900001, 20002, %d, '鲍勃卡片', 'BobNick', %s);
	`, ts, sqlHex(bodyText), ts+60, sqlHex(bodyRecall), ts+120, sqlHex(bodyMixed)))
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(ntDBDir, "nt_msg.db"), future, future)
	syncOnce()

	// 1. Verify full-text search finds QQ messages (including preserved recalled text & mixed text).
	hits, err := v.Search(ctx, vault.SearchQuery{Platform: "qq", Query: "咖啡"})
	if err != nil || len(hits) != 1 || hits[0].Chat != "c2c:20001" {
		t.Fatalf("Search 咖啡 = %+v, %v", hits, err)
	}
	hits2, err := v.Search(ctx, vault.SearchQuery{Platform: "qq", Query: "新方案"})
	if err != nil || len(hits2) != 1 || hits2[0].Chat != "group:900001" || hits2[0].MsgKind != "mixed" {
		t.Fatalf("Search 新方案 = %+v, %v", hits2, err)
	}

	// 2. Verify tiered export writes qq/<account>/<kind>/<chat>/YYYY-MM.md with recalled marker.
	exportDir := filepath.Join(t.TempDir(), "out")
	if err := export.Save(ctx, v, "md", exportDir, export.Config{Format: "md", Layout: export.LayoutTiered}); err != nil {
		t.Fatalf("export.Save: %v", err)
	}
	targets, err := export.Targets(ctx, v)
	if err != nil || len(targets) != 1 {
		t.Fatalf("export.Targets = %+v, %v", targets, err)
	}
	expRes, err := export.Run(ctx, v, targets[0], nil)
	if err != nil || expRes.Written < 2 {
		t.Fatalf("export.Run = %+v, %v", expRes, err)
	}
	directMD, err := os.ReadFile(filepath.Join(exportDir, "qq", acctName, "direct", export.Clean("c2c:20001"), "2026-03.md"))
	if err != nil {
		t.Fatalf("read direct export: %v", err)
	}
	if !strings.Contains(string(directMD), "爱丽丝") || !strings.Contains(string(directMD), "周五下午一起喝咖啡") || !strings.Contains(string(directMD), "发错群了这条要撤回") || !strings.Contains(string(directMD), "(已撤回)") {
		t.Fatalf("direct export unexpected:\n%s", directMD)
	}
	groupMD, err := os.ReadFile(filepath.Join(exportDir, "qq", acctName, "group", export.Clean("group:900001"), "2026-03.md"))
	if err != nil {
		t.Fatalf("read group export: %v", err)
	}
	if !strings.Contains(string(groupMD), "产品讨论群") || !strings.Contains(string(groupMD), "看下新方案 [图片]") {
		t.Fatalf("group export unexpected:\n%s", groupMD)
	}

	// 3. Verify read-only MCP server sees the QQ source, chats, search results, and recalled flag.
	srv, err := vaultmcp.Open(vaultDir, vaultmcp.Options{Version: "test"})
	if err != nil {
		t.Fatalf("mcp.Open: %v", err)
	}
	defer srv.Close()

	ct, st := sdk.NewInMemoryTransports()
	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Run(srvCtx, st) }()

	client := sdk.NewClient(&sdk.Implementation{Name: "e2e-test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("mcp client connect: %v", err)
	}
	defer func() {
		_ = cs.Close()
		cancel()
		<-srvDone
	}()

	callTool := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("CallTool %s failed: err=%v isError=%v", name, err, res != nil && res.IsError)
		}
		b, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	srcs := callTool("list_sources", map[string]any{})
	srcList, _ := srcs["sources"].([]any)
	if len(srcList) != 1 || srcList[0].(map[string]any)["platform"] != "qq" {
		t.Fatalf("mcp list_sources = %+v", srcs)
	}

	searchOut := callTool("search_messages", map[string]any{"query": "发错群", "platform": "qq"})
	msgs, _ := searchOut["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("mcp search_messages = %+v", searchOut)
	}
	m0 := msgs[0].(map[string]any)
	if m0["recalled"] != true {
		t.Fatalf("expected recalled=true in MCP search hit, got %+v", m0)
	}
}
