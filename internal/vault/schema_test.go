package vault

import (
	"context"
	"errors"
	"fmt"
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
