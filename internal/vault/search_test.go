package vault

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// searchSchema is the schema version just before the search index.
func searchSchema(t *testing.T) int {
	t.Helper()
	i := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "messages_fts") })
	if i < 0 {
		t.Fatal("no search index migration")
	}
	return i
}

func fileMsg(id, ts int64, sender, title string) Message {
	return Message{ServerID: id, LocalType: 49 | (6 << 32), Time: ts, Sender: sender,
		Content: []byte(`<msg><appmsg><title>` + title + `</title><type>6</type></appmsg></msg>`)}
}

// seedSearch: alice (direct), a group "Family" with bob, and an official
// account, with text in Chinese and English and one file.
func seedSearch(t *testing.T) (*contactSeed, int64) {
	t.Helper()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	ctx := context.Background()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	s := &contactSeed{v: v, src: src}
	day := time.Date(2026, 3, 10, 9, 0, 0, 0, time.Local).Unix()
	s.run(t, []UpstreamContact{
		person("wxid_alice", "Alice", ""),
		person("wxid_bob", "", "Bobby"),
		person("room1@chatroom", "", "Family"),
	}, map[string][]Message{
		"wxid_alice": {
			txt(1, day, "wxid_alice", "请把发票寄给我"),
			txt(2, day+60, "me", "Budget report attached, 50% done"),
			fileMsg(3, day+120, "wxid_alice", "季度总结"),
			txt(4, day+86400*40, "wxid_alice", "the contract 合同 is signed"),
		},
		"room1@chatroom": {
			txt(5, day+30, "wxid_bob", "wxid_bob:\n发票 in the group, budget too"),
			txt(6, day+90, "me", "me:\nfoo_bar and foo-bar"),
		},
		"gh_news": {txt(7, day+10, "gh_news", "budget news")},
	})
	var fileID int64
	if err := v.DB.QueryRow("SELECT id FROM messages WHERE server_id = 3").Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	return s, fileID
}

func hitIDs(hits []SearchHit) []int64 {
	var out []int64
	for _, h := range hits {
		out = append(out, h.MessageID)
	}
	return out
}

func serverIDs(t *testing.T, v *Vault, hits []SearchHit) string {
	t.Helper()
	var out []string
	for _, h := range hits {
		var sid string
		if err := v.DB.QueryRow("SELECT server_id FROM messages WHERE id = ?", h.MessageID).Scan(&sid); err != nil {
			t.Fatal(err)
		}
		out = append(out, sid)
	}
	return strings.Join(out, ",")
}

func TestSearchTermsAndFilters(t *testing.T) {
	s, fileID := seedSearch(t)
	v, ctx := s.v, context.Background()
	if ok, err := v.SearchIndexComplete(ctx); err != nil || !ok {
		t.Fatalf("a new vault's index is complete: %v %v", ok, err)
	}
	if _, err := v.Search(ctx, SearchQuery{}); !errors.Is(err, ErrEmptySearch) {
		t.Fatalf("empty: %v", err)
	}
	hidden := true
	if err := v.SetPref(ctx, s.src.ID, "gh_news", Pref{Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		q    SearchQuery
		want string // server IDs, newest first
	}{
		{SearchQuery{Query: "发票"}, "5,1"},          // two runes: no trigram, LIKE
		{SearchQuery{Query: "合同"}, "4"},            // two runes
		{SearchQuery{Query: "发"}, "5,1"},           // one rune
		{SearchQuery{Query: "contract"}, "4"},      // trigram
		{SearchQuery{Query: "BUDGET"}, "2,5"},      // ignoring case; hidden gh_news left out
		{SearchQuery{Query: "budget report"}, "2"}, // AND
		{SearchQuery{Query: "budget 发票"}, "5"},     // trigram AND short
		{SearchQuery{Query: "budget nothing"}, ""}, // AND, one missing
		{SearchQuery{Query: "50%"}, "2"},           // % is literal
		{SearchQuery{Query: "o_b"}, "6"},           // _ is literal (LIKE)
		{SearchQuery{Query: "foo_bar"}, "6"},       // _ is literal (MATCH)
		{SearchQuery{Query: `"quoted`}, ""},        // quotes are literal
		{SearchQuery{Query: "季度总结"}, "3"},          // the file's title
		{SearchQuery{Query: "budget", IncludeHidden: true}, "2,5,7"},
		{SearchQuery{Query: "budget", ChatKinds: []string{"group"}}, "5"},
		{SearchQuery{Query: "budget", ChatKinds: []string{"direct", "official"}, IncludeHidden: true}, "2,7"},
		{SearchQuery{Query: "发票", Chat: "wxid_alice"}, "1"},
		{SearchQuery{Query: "发票", Sender: "bobby"}, "5"}, // contact name, any case
		{SearchQuery{Query: "发票", Sender: "wxid_alice"}, "1"},
		{SearchQuery{Query: "o", Sender: "me"}, "6,2"},
		{SearchQuery{Query: "发票", MsgKinds: []string{"file"}}, ""},
		{SearchQuery{MsgKinds: []string{"file"}, Role: "file"}, ""}, // no attachment yet
		{SearchQuery{Query: "发票", Account: "acct"}, "5,1"},
		{SearchQuery{Query: "发票", Account: "other"}, ""},
		{SearchQuery{Query: "发票", SourceID: s.src.ID + 1}, ""},
		{SearchQuery{Query: "e", Since: time.Date(2026, 4, 1, 0, 0, 0, 0, time.Local).Unix()}, "4"},
		{SearchQuery{Query: "发票", Until: time.Date(2026, 3, 10, 9, 0, 30, 0, time.Local).Unix()}, "1"},
		{SearchQuery{Query: "o", Limit: 2}, "4,6"},
		{SearchQuery{Query: "o", Limit: 2, Offset: 1}, "6,2"},
	} {
		hits, err := v.Search(ctx, c.q)
		if err != nil {
			t.Fatalf("%+v: %v", c.q, err)
		}
		if got := serverIDs(t, v, hits); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.q, got, c.want)
		}
	}

	hits, err := v.Search(ctx, SearchQuery{Query: "发票"})
	if err != nil || len(hits) != 2 {
		t.Fatal(hits, err)
	}
	h := hits[0]
	if h.Chat != "room1@chatroom" || h.ChatName != "Family" || h.ChatKind != "group" || h.Sender != "wxid_bob" ||
		h.SenderName != "Bobby" || h.MsgKind != "text" || h.Account != "acct" || h.Self || h.Snippet == "" {
		t.Fatalf("hit %+v", h)
	}
	if h.Hidden {
		t.Fatalf("hit in a shown chat marked hidden: %+v", h)
	}
	if hid, _ := v.Search(ctx, SearchQuery{Query: "budget", ChatKinds: []string{"official"}, IncludeHidden: true}); len(hid) != 1 || !hid[0].Hidden {
		t.Fatalf("hit in a hidden chat: %+v", hid)
	}
	if mine, _ := v.Search(ctx, SearchQuery{Query: "foo"}); len(mine) != 1 || !mine[0].Self {
		t.Fatalf("own message %+v", mine)
	}

	// A filename is searchable once the attachment is recorded, and the
	// file is then found by role.
	if _, err := v.UpsertAttachments(ctx, []Attachment{{MessageID: fileID, SourceID: s.src.ID, Role: "file",
		Status: MediaMissing, Filename: "Q3-Report.pdf"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []SearchQuery{{Query: "report.pdf"}, {Query: "q3"}, {Role: "file"}, {Query: "季度 pdf", MsgKinds: []string{"file"}}} {
		hits, err := v.Search(ctx, q)
		if err != nil || !slices.Equal(hitIDs(hits), []int64{fileID}) {
			t.Fatalf("%+v: %v %v", q, hitIDs(hits), err)
		}
		if hits[0].AttachmentFilenames[0] != "Q3-Report.pdf" || hits[0].AttachmentRoles[0] != "file" {
			t.Fatalf("attachments %+v", hits[0])
		}
	}
	if hits, _ := v.Search(ctx, SearchQuery{HasMedia: true}); len(hits) != 0 {
		t.Fatalf("missing media is not media: %v", hitIDs(hits))
	}
	// Renamed: the old name is gone from the index.
	if _, err := v.UpsertAttachments(ctx, []Attachment{{MessageID: fileID, SourceID: s.src.ID, Role: "file",
		Status: MediaStored, SHA256: "ab", Ext: "pdf", Filename: "final.pdf", RelPath: "media/ab/ab.pdf"}}); err != nil {
		t.Fatal(err)
	}
	if hits, _ := v.Search(ctx, SearchQuery{Query: "report.pdf"}); len(hits) != 0 {
		t.Fatalf("old filename still found: %v", hitIDs(hits))
	}
	if hits, _ := v.Search(ctx, SearchQuery{Query: "final.pdf", HasMedia: true}); !slices.Equal(hitIDs(hits), []int64{fileID}) {
		t.Fatalf("new filename: %v", hitIDs(hits))
	}
	if hits, _ := v.Search(ctx, SearchQuery{Query: "final.pdf"}); hits[0].Snippet != "[文件] 季度总结" {
		t.Fatalf("filename hit's snippet %q", hits[0].Snippet)
	}

	// Reparsing (a parser bump) replaces index rows, never doubles them.
	if _, err := v.DB.Exec("UPDATE parsed SET parser = 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if hits, _ := v.Search(ctx, SearchQuery{Query: "budget", IncludeHidden: true}); serverIDs(t, v, hits) != "2,5,7" {
		t.Fatalf("after reparse: %s", serverIDs(t, v, hits))
	}
	var n int
	v.DB.QueryRow("SELECT count(*) FROM messages_fts WHERE messages_fts MATCH '\"final.pdf\"'").Scan(&n)
	if n != 1 {
		t.Fatalf("index rows for the file: %d", n)
	}
}

func TestSearchBackfillsAnOlderVault(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	v, err := openAt(dir, searchSchema(t))
	if err != nil {
		t.Fatal(err)
	}
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	var msgs []Message
	for i := range 7 {
		body := "plain message"
		if i%2 == 0 {
			body = "invoice 发票 number"
		}
		msgs = append(msgs, txt(int64(i+1), int64(1000+i), "wxid_a", body))
	}
	if err := run.Messages(ctx, "wxid_a", msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	// What the older chatvault's parse left (Reparse now writes the index
	// too, which this schema has not got).
	if _, err := v.DB.Exec(`INSERT INTO parsed (message_id, parser, kind, text)
		SELECT id, 1000000, 'text', CAST(content AS TEXT) FROM messages`); err != nil {
		t.Fatal(err)
	}
	v.Close()

	v, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if ok, _ := v.SearchIndexComplete(ctx); ok {
		t.Fatal("an upgraded vault with messages needs a backfill")
	}
	// Before the backfill, a search scans: slower, still right.
	if hits, err := v.Search(ctx, SearchQuery{Query: "invoice"}); err != nil || len(hits) != 4 {
		t.Fatalf("scan: %d %v", len(hits), err)
	}

	defer func(n int) { searchBatch = n }(searchBatch)
	searchBatch = 2
	// Stopped after the first batch, then resumed where it was.
	cctx, cancel := context.WithCancel(ctx)
	var seen [][2]int
	n, err := v.EnsureSearchIndex(cctx, func(done, total int) {
		seen = append(seen, [2]int{done, total})
		cancel()
	})
	if !errors.Is(err, context.Canceled) || n != 2 || len(seen) != 1 || seen[0] != [2]int{2, 7} {
		t.Fatalf("stopped: %d %v %v", n, err, seen)
	}
	seen = nil
	n, err = v.EnsureSearchIndex(ctx, func(done, total int) { seen = append(seen, [2]int{done, total}) })
	if err != nil || n != 5 || len(seen) != 3 || seen[2] != [2]int{5, 5} {
		t.Fatalf("resumed: %d %v %v", n, err, seen)
	}
	if ok, _ := v.SearchIndexComplete(ctx); !ok {
		t.Fatal("not complete")
	}
	if n, err := v.EnsureSearchIndex(ctx, nil); n != 0 || err != nil {
		t.Fatalf("again: %d %v", n, err)
	}
	var rows int
	v.DB.QueryRow("SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'invoice'").Scan(&rows)
	if rows != 4 {
		t.Fatalf("indexed rows %d", rows)
	}
	for _, q := range []string{"invoice", "发票", "invoice 发票", "number"} {
		if hits, err := v.Search(ctx, SearchQuery{Query: q}); err != nil || len(hits) != 4 {
			t.Fatalf("%s: %d %v", q, len(hits), err)
		}
	}
}

func TestMatchSpansAndSnippet(t *testing.T) {
	s := "Ünïcode 发票 and BUDGET budget"
	sp := MatchSpans(s, []string{"budget", "发票", "ÜNÏ"})
	var got []string
	for _, r := range sp {
		got = append(got, s[r[0]:r[1]])
	}
	if strings.Join(got, "|") != "Ünï|发票|BUDGET|budget" {
		t.Fatalf("spans %q", got)
	}
	long := strings.Repeat("前", 100) + " needle " + strings.Repeat("后", 100)
	sn := SearchSnippet(long, []string{"needle"}, 40)
	if !strings.Contains(sn, "needle") || !strings.HasPrefix(sn, "…") || !strings.HasSuffix(sn, "…") {
		t.Fatalf("snippet %q", sn)
	}
	if sn := SearchSnippet("a\n b", nil, 40); sn != "a b" {
		t.Fatalf("one line: %q", sn)
	}
}

func TestMediaItemsQuery(t *testing.T) {
	s, fileID := seedSearch(t)
	v, ctx := s.v, context.Background()
	alias := "Al"
	if err := v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []Attachment{{MessageID: fileID, SourceID: s.src.ID, Role: "file",
		Status: MediaMissing, Filename: "Q3_Report.pdf"}}); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		"report": 1, "q3_": 1, "q3%": 0, "al": 1, "alice": 1, "季度": 1, "report alice": 1, "report bob": 0, "": 1,
	} {
		got, err := v.MediaItems(ctx, MediaQuery{Query: q})
		if err != nil || len(got) != want {
			t.Errorf("%q: %d %v", q, len(got), err)
		}
	}
}
