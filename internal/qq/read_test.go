package qq

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	_ "github.com/soundadam/chatvault/internal/parse/qq"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// Synthetic NTQQ message bodies (see internal/parse/qq for the fields).

func rtVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func rtV(num int, v uint64) []byte { return rtVarint(rtVarint(nil, uint64(num)<<3), v) }

func rtB(num int, b []byte) []byte {
	return append(rtVarint(rtVarint(nil, uint64(num)<<3|2), uint64(len(b))), b...)
}

func rtS(num int, s string) []byte { return rtB(num, []byte(s)) }

func rtElem(typ int, fs ...[]byte) []byte {
	inner := rtV(45002, uint64(typ))
	for _, f := range fs {
		inner = append(inner, f...)
	}
	return rtB(40800, inner)
}

func rtText(s string) []byte { return rtElem(1, rtS(45101, s)) }

func rtJoin(bs ...[]byte) []byte {
	var out []byte
	for _, b := range bs {
		out = append(out, b...)
	}
	return out
}

func rtExec(t *testing.T, path string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

type rtRow struct {
	table              string
	id, seq            int64
	typ, sub           int64
	senderUID, peerUID string
	groupCode, peerUin int64
	senderUin, time    int64
	card, nick         string
	body               []byte
}

func rtInsert(t *testing.T, path string, rows ...rtRow) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		cols := `"40001","40003","40011","40012","40020","40021","40030","40033","40050","40090","40093","40800"`
		args := []any{r.id, r.seq, r.typ, r.sub, r.senderUID, r.peerUID, r.peerUin, r.senderUin, r.time, r.card, r.nick, r.body}
		marks := "?,?,?,?,?,?,?,?,?,?,?,?"
		if r.table == "group_msg_table" {
			cols += `,"40027"`
			args = append(args, r.groupCode)
			marks += ",?"
		}
		if _, err := tx.Exec(`INSERT INTO `+r.table+` (`+cols+`) VALUES (`+marks+`)`, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

const rtMsgCols = `"40001" INTEGER PRIMARY KEY, "40002" INTEGER, "40003" INTEGER, "40010" INTEGER,
	"40011" INTEGER, "40012" INTEGER, "40020" TEXT, "40021" TEXT, "40030" INTEGER, "40033" INTEGER,
	"40050" INTEGER, "40058" INTEGER, "40090" TEXT, "40093" TEXT, "40800" BLOB, "40900" BLOB`

// rtFixture writes nt_msg.db, profile_info.db and group_info.db under a new
// plain directory.
func rtFixture(t *testing.T) string {
	t.Helper()
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	msgDB := filepath.Join(plain, "nt_msg.db")
	rtExec(t, msgDB,
		`CREATE TABLE c2c_msg_table (`+rtMsgCols+`)`,
		`CREATE TABLE group_msg_table (`+rtMsgCols+`, "40027" INTEGER)`,
		`CREATE TABLE unrelated (x)`,
	)
	reply := rtElem(7, rtV(47402, 9001), rtS(47403, "u_captain"), rtV(47404, 1700001000),
		rtB(47423, rtJoin(rtV(45002, 1), rtS(45101, "周末一起去爬山"))))
	rtInsert(t, msgDB,
		rtRow{table: "c2c_msg_table", id: 1001, seq: 1, typ: 2, senderUID: "u_friend", peerUID: "u_friend", peerUin: 20002,
			senderUin: 20002, time: 1700000000, nick: "小张", body: rtText("今天的会议记录发你了")},
		rtRow{table: "c2c_msg_table", id: 1002, seq: 2, typ: 3, senderUID: "u_self", peerUID: "u_friend", peerUin: 20002,
			senderUin: 10001, time: 1700000050, nick: "我自己", body: rtElem(3, rtS(45402, "会议纪要.docx"), rtV(45405, 2048))},
		rtRow{table: "c2c_msg_table", id: 1003, seq: 3, typ: 2, senderUID: "u_friend", peerUID: "u_friend", peerUin: 20002,
			senderUin: 20002, time: 1700000100, nick: "小张", body: rtText("这条消息会被撤回")},
		// A temporary chat without the peer's uin: the profile maps its uid.
		rtRow{table: "c2c_msg_table", id: 1101, seq: 1, typ: 2, senderUID: "u_stranger", peerUID: "u_stranger",
			time: 1700000200, nick: "路人甲", body: rtText("临时会话你好")},
		// No uin anywhere: the chat is named by uid.
		rtRow{table: "c2c_msg_table", id: 1201, seq: 1, typ: 2, senderUID: "u_unmapped", peerUID: "u_unmapped",
			time: 1700000300, body: rtText("谁也不认识")},
		rtRow{table: "group_msg_table", id: 2001, seq: 10, typ: 2, senderUID: "u_captain", peerUID: "300001", groupCode: 300001,
			senderUin: 20004, time: 1700001000, card: "队长", nick: "阿强", body: rtText("周末一起去爬山")},
		rtRow{table: "group_msg_table", id: 2002, seq: 11, typ: 2, senderUID: "u_friend", peerUID: "300001", groupCode: 300001,
			senderUin: 20002, time: 1700001100, nick: "小张", body: rtElem(2, rtS(45402, "summit.jpg"), rtV(45405, 4096))},
		rtRow{table: "group_msg_table", id: 2003, seq: 12, typ: 9, senderUID: "u_friend", peerUID: "300001", groupCode: 300001,
			senderUin: 20002, time: 1700001200, nick: "小张", body: rtJoin(reply, rtText("算我一个"))},
	)
	rtExec(t, filepath.Join(plain, "profile_info.db"),
		`CREATE TABLE profile_info_v6 ("1000" TEXT, "1001" TEXT, "1002" INTEGER, "20002" TEXT, "20009" TEXT)`,
		`INSERT INTO profile_info_v6 VALUES ('u_friend', '', 20002, '小张', '老同学'),
			('u_stranger', '', 20003, '路人甲', NULL)`,
	)
	rtExec(t, filepath.Join(plain, "group_info.db"),
		`CREATE TABLE group_list ("60001" INTEGER, "60007" TEXT)`,
		`INSERT INTO group_list VALUES (300001, '周末登山群'), (300002, '没有消息的群')`,
	)
	return plain
}

func rtEntries(t *testing.T, v *vault.Vault, src int64, chat string) []vault.Entry {
	t.Helper()
	var out []vault.Entry
	if err := v.Entries(context.Background(), src, chat, 0, 1<<40, func(e *vault.Entry) error {
		out = append(out, *e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestReadPlainDBsEndToEnd(t *testing.T) {
	ctx := context.Background()
	plain := rtFixture(t)
	v, err := vault.Open(filepath.Join(t.TempDir(), "vault"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "qq", "nt_qq_test", "10001")
	if err != nil {
		t.Fatal(err)
	}

	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	var events []source.Event
	if err := readPlainDBs(ctx, run, plain, func(e source.Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if run.Added != 8 {
		t.Fatalf("added %d; want 8", run.Added)
	}
	if len(events) < 3 {
		t.Fatalf("events = %+v", events)
	}
	for _, e := range events {
		if e.Stage != "merge" || e.Total != 8 || e.Done > e.Total {
			t.Fatalf("event %+v", e)
		}
	}
	if last := events[len(events)-1]; last.Done != 8 {
		t.Fatalf("last event %+v", last)
	}
	if n, err := v.Reparse(ctx, nil); err != nil || n != 8 {
		t.Fatalf("Reparse = %d, %v", n, err)
	}

	chats, err := v.Chats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]vault.Chat{}
	for _, c := range chats {
		got[c.Chat] = c
	}
	for chat, want := range map[string][2]string{
		"c2c:20002":      {"direct", "老同学"},
		"c2c:20003":      {"direct", "路人甲"},
		"c2c:u_unmapped": {"direct", "c2c:u_unmapped"},
		"group:300001":   {"group", "周末登山群"},
	} {
		c, ok := got[chat]
		if !ok || c.Kind != want[0] || c.Name() != want[1] {
			t.Errorf("chat %q = %+v (name %q); want %v", chat, c, c.Name(), want)
		}
	}
	if len(got) != 4 {
		t.Errorf("chats = %v", got)
	}

	direct := rtEntries(t, v, src.ID, "c2c:20002")
	if len(direct) != 3 || direct[0].Kind != "text" || direct[0].Text != "今天的会议记录发你了" || direct[0].Sender != "20002" ||
		direct[1].Kind != "file" || direct[1].Text != "[文件] 会议纪要.docx" || direct[1].Sender != "10001" {
		t.Fatalf("direct entries = %+v", direct)
	}
	group := rtEntries(t, v, src.ID, "group:300001")
	if len(group) != 3 || group[1].Kind != "image" || group[2].Kind != "quote" || group[2].Text != "算我一个" ||
		!strings.Contains(string(group[2].Data), "周末一起去爬山") {
		t.Fatalf("group entries = %+v", group)
	}

	hits, err := v.Search(ctx, vault.SearchQuery{Query: "一起去爬山"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Platform != "qq" || hits[0].ChatKind != "group" || hits[0].ChatName != "周末登山群" ||
		hits[0].Sender != "20004" || hits[0].SenderName != "阿强" || hits[0].MsgKind != "text" {
		t.Fatalf("search hits = %+v", hits)
	}
	if hits, err := v.Search(ctx, vault.SearchQuery{Query: "会议纪要", Platform: "qq"}); err != nil || len(hits) != 1 ||
		hits[0].MsgKind != "file" || !hits[0].Self || hits[0].ChatName != "老同学" {
		t.Fatalf("file search = %+v, %v", hits, err)
	}

	// The friend's recall: NTQQ rewrites row 1003 as a gray tip; another
	// message arrives. The next sync keeps the original and records the
	// recall as a revision.
	rtExec(t, filepath.Join(plain, "nt_msg.db"),
		`UPDATE c2c_msg_table SET "40011" = 5, "40012" = 4, "40800" = x'`+hexOf(rtElem(8, rtB(48214, rtS(2, "对方撤回了一条消息"))))+`' WHERE "40001" = 1003`)
	rtInsert(t, filepath.Join(plain, "nt_msg.db"), rtRow{table: "c2c_msg_table", id: 1004, seq: 4, typ: 2,
		peerUID: "u_friend", peerUin: 20002, senderUin: 20002, time: 1700000400, nick: "小张", body: rtText("刚才发错了")})
	run2, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := readPlainDBs(ctx, run2, plain, nil); err != nil {
		t.Fatal(err)
	}
	if err := run2.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if run2.Added != 1 || run2.Revised != 1 {
		t.Fatalf("second run added %d revised %d; want 1, 1", run2.Added, run2.Revised)
	}

	// A WeChat account in the same vault, with its own recall.
	wx, err := v.EnsureSource(ctx, "wechat", "wxid_test", "wxid_test")
	if err != nil {
		t.Fatal(err)
	}
	wr, _ := v.BeginRun(ctx, wx, "test")
	if err := wr.Messages(ctx, "wxid_friend", []vault.Message{
		{ServerID: 1, LocalType: 1, Time: 1700000000, Content: []byte("微信这边一起去爬山吗")},
		{ServerID: 2, LocalType: 1, Time: 1700000010, Content: []byte("微信撤回前")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := wr.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	wr2, _ := v.BeginRun(ctx, wx, "test")
	if err := wr2.Messages(ctx, "wxid_friend", []vault.Message{{ServerID: 2, LocalType: 10000, Time: 1700000010,
		Content: []byte(`<sysmsg type="revokemsg"><revokemsg><content>"朋友" 撤回了一条消息</content></revokemsg></sysmsg>`)}}); err != nil {
		t.Fatal(err)
	}
	if err := wr2.Finish(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	direct = rtEntries(t, v, src.ID, "c2c:20002")
	if len(direct) != 4 || !direct[2].Recalled || direct[2].Text != "这条消息会被撤回" || direct[2].Kind != "text" ||
		direct[0].Recalled || direct[3].Text != "刚才发错了" {
		t.Fatalf("direct entries after recall = %+v", direct)
	}

	rows, err := v.DB.QueryContext(ctx, `SELECT platform, count(*), sum(recalled), group_concat(DISTINCT chat_kind)
		FROM v_messages GROUP BY platform ORDER BY platform`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	summary := map[string][3]any{}
	for rows.Next() {
		var p, kinds string
		var n, recalled int
		if err := rows.Scan(&p, &n, &recalled, &kinds); err != nil {
			t.Fatal(err)
		}
		summary[p] = [3]any{n, recalled, kinds}
	}
	if s := summary["qq"]; s[0] != 9 || s[1] != 1 {
		t.Errorf("v_messages qq = %v", s)
	}
	if s := summary["wechat"]; s[0] != 2 || s[1] != 1 {
		t.Errorf("v_messages wechat = %v", s)
	}
	var senderName, kind, chatKind string
	if err := v.DB.QueryRowContext(ctx, `SELECT sender_name, kind, chat_kind FROM v_messages
		WHERE platform = 'qq' AND chat = 'group:300001' AND text = '周末一起去爬山'`).Scan(&senderName, &kind, &chatKind); err != nil {
		t.Fatal(err)
	}
	if senderName != "阿强" || kind != "text" || chatKind != "group" {
		t.Errorf("v_messages group row = %q %q %q", senderName, kind, chatKind)
	}

	// Both platforms are searched together, and filtered apart.
	if hits, err := v.Search(ctx, vault.SearchQuery{Query: "一起去爬山"}); err != nil || len(hits) != 2 {
		t.Fatalf("cross-platform search = %+v, %v", hits, err)
	}
	if hits, err := v.Search(ctx, vault.SearchQuery{Query: "一起去爬山", Platform: "wechat"}); err != nil || len(hits) != 1 ||
		hits[0].Platform != "wechat" {
		t.Fatalf("wechat search = %+v, %v", hits, err)
	}
}

func hexOf(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// A database with only some of the columns, no profile or group database,
// and a chat larger than one batch.
func TestReadPlainDBsMinimalColumns(t *testing.T) {
	ctx := context.Background()
	plain := t.TempDir()
	msgDB := filepath.Join(plain, "nt_msg.db")
	rtExec(t, msgDB, `CREATE TABLE group_msg_table ("40001" INTEGER, "40021" TEXT, "40050" INTEGER, "40800" BLOB)`)
	db, err := sql.Open("sqlite", msgDB)
	if err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	n := mergeBatch + 3
	for i := range n {
		if _, err := tx.Exec(`INSERT INTO group_msg_table VALUES (?, '424242', ?, ?)`, i+1, 1700000000+i, rtText("消息")); err != nil {
			t.Fatal(err)
		}
	}
	// A row with no group at all is skipped, not filed under "group:".
	if _, err := tx.Exec(`INSERT INTO group_msg_table VALUES (999999, NULL, 1700000000, NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()

	v, err := vault.Open(filepath.Join(t.TempDir(), "vault"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "qq", "nt_qq_min", "")
	run, _ := v.BeginRun(ctx, src, "test")
	var last source.Event
	if err := readPlainDBs(ctx, run, plain, func(e source.Event) { last = e }); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if run.Added != n || last.Done != n+1 || last.Total != n+1 {
		t.Fatalf("added %d, last event %+v; want %d", run.Added, last, n)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	es := rtEntries(t, v, src.ID, "group:424242")
	if len(es) != n || es[0].Kind != "text" || es[0].Sender != "" {
		t.Fatalf("%d entries, first %+v", len(es), es[0])
	}
	chats, _ := v.Chats(ctx)
	if len(chats) != 1 || chats[0].Kind != "group" {
		t.Fatalf("chats = %+v", chats)
	}
}

func TestReadPlainDBsErrors(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(filepath.Join(t.TempDir(), "vault"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "qq", "nt_qq_err", "")
	run, _ := v.BeginRun(ctx, src, "test")

	if err := readPlainDBs(ctx, run, t.TempDir(), nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing nt_msg.db: %v", err)
	}

	plain := rtFixture(t)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := readPlainDBs(cctx, run, plain, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}

	// Cancelled midway: the first chat's batch is written, then it stops.
	cctx, cancel = context.WithCancel(ctx)
	defer cancel()
	err = readPlainDBs(cctx, run, plain, func(e source.Event) {
		if e.Done > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled midway: %v", err)
	}

	// Garbage in place of a database.
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "nt_msg.db"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := readPlainDBs(ctx, run, bad, nil); err == nil {
		t.Fatal("garbage nt_msg.db: no error")
	}
}
