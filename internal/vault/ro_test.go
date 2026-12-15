package vault

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
)

// seedReadOnly is seedContacts plus prefs, a chat with ties in time, an
// attachment, a recalled message, renamed contacts (WeChat and QQ), and the
// vault reopened with OpenReadOnly. ids maps (source, server_id) to message
// ids.
func seedReadOnly(t *testing.T) (*contactSeed, *Vault, map[[2]int64]int64) {
	t.Helper()
	ctx := context.Background()
	s := seedContacts(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// wxid_eve: 10 messages, two per second.
	var eve []Message
	for i := range 10 {
		eve = append(eve, txt(int64(20+i), 2000+int64(i/2), "wxid_eve", "eve "+string(rune('a'+i))))
	}
	s.run(t, []UpstreamContact{
		person("wxid_alice", "AliceR2", "AliceN2"),
		person("wxid_lurker", "", "Lurky2"),
		person("wxid_eve", "", "Eve"),
	}, map[string][]Message{"wxid_eve": eve})

	folder, tags, note, hidden := "work/team", "Work; friends", "met at conf", true
	must(s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Folder: &folder, Tags: &tags, Note: &note}))
	sub := "work"
	must(s.v.SetPref(ctx, s.src.ID, "room1@chatroom", Pref{Folder: &sub}))
	must(s.v.SetPref(ctx, s.src.ID, "wxid_dave", Pref{Hidden: &hidden}))

	// A QQ account whose friend changed nickname and group its name.
	qq, err := s.v.EnsureSource(ctx, "qq", "10001", "10001")
	must(err)
	q := &contactSeed{v: s.v, src: qq}
	qqPerson := func(nick string) UpstreamContact {
		return UpstreamContact{Username: "c2c:20002", Nickname: nick, Raw: map[string]any{"uin": "20002", "nick": nick}}
	}
	qqGroup := func(name string) UpstreamContact {
		return UpstreamContact{Username: "group:300", Nickname: name, Raw: map[string]any{"group_code": "300", "name": name}}
	}
	q.run(t, []UpstreamContact{qqPerson("小明"), qqGroup("老群名")}, nil)
	q.run(t, []UpstreamContact{qqPerson("明明"), qqGroup("新群名")}, nil)

	ids := map[[2]int64]int64{}
	rows, err := s.v.DB.Query("SELECT source_id, server_id, id FROM messages")
	must(err)
	for rows.Next() {
		var src, sid, id int64
		must(rows.Scan(&src, &sid, &id))
		ids[[2]int64{src, sid}] = id
	}
	rows.Close()
	_, err = s.v.DB.Exec("UPDATE parsed SET recalled = 1 WHERE message_id = ?", ids[[2]int64{s.src.ID, 2}])
	must(err)
	for _, a := range []Attachment{
		{MessageID: ids[[2]int64{s.src.ID, 1}], SourceID: s.src.ID, Role: "image", Status: MediaStored, Filename: "a.jpg", Ext: "jpg", Size: 3, RelPath: "media/aa/a.jpg", SHA256: "aa"},
		{MessageID: ids[[2]int64{s.src.ID, 1}], SourceID: s.src.ID, Role: "file", Status: MediaPending, Filename: "b.pdf"},
		{MessageID: ids[[2]int64{s.src.ID, 5}], SourceID: s.src.ID, Role: "file", Status: MediaStored, Filename: "d.pdf"},
	} {
		_, err := s.v.UpsertAttachments(ctx, []Attachment{a})
		must(err)
	}

	ro, err := OpenReadOnly(s.v.Dir)
	must(err)
	t.Cleanup(func() { ro.Close() })
	return s, ro, ids
}

func chatNames(cs []ChatView) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Chat.Chat)
	}
	return out
}

func TestReadOnlyChats(t *testing.T) {
	s, ro, _ := seedReadOnly(t)
	ctx := context.Background()
	list := func(f ChatFilter) ([]string, int) {
		t.Helper()
		cs, n, err := ro.ListChats(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return chatNames(cs), n
	}
	got, n := list(ChatFilter{})
	if want := []string{"wxid_eve", "room1@chatroom", "wxid_bob", "wxid_alice"}; !slices.Equal(got, want) || n != 4 {
		t.Fatalf("default list = %v (%d), want %v: newest first, hidden left out", got, n, want)
	}
	if got, n = list(ChatFilter{IncludeHidden: true, Limit: 2, Offset: 1}); !slices.Equal(got, []string{"room1@chatroom", "wxid_dave"}) || n != 5 {
		t.Fatalf("page = %v (%d)", got, n)
	}
	if got, _ = list(ChatFilter{Folder: "/work/"}); !slices.Equal(got, []string{"room1@chatroom", "wxid_alice"}) {
		t.Fatalf("folder work = %v, want the folder and its subfolders", got)
	}
	if got, _ = list(ChatFilter{Folder: "work/team"}); !slices.Equal(got, []string{"wxid_alice"}) {
		t.Fatalf("folder work/team = %v", got)
	}
	if got, _ = list(ChatFilter{Query: "FRIENDS"}); !slices.Equal(got, []string{"wxid_alice"}) {
		t.Fatalf("query by tag = %v", got)
	}
	if got, _ = list(ChatFilter{Query: "50%"}); len(got) != 0 {
		t.Fatalf("LIKE wildcards must be literal: %v", got)
	}
	if got, _ = list(ChatFilter{Platform: "WeChat", Kind: "group"}); !slices.Equal(got, []string{"room1@chatroom"}) {
		t.Fatalf("platform+kind = %v", got)
	}
	if _, n = list(ChatFilter{SourceID: s.src.ID + 100}); n != 0 {
		t.Fatalf("unknown source matched %d", n)
	}

	cs, _, err := ro.ListChats(ctx, ChatFilter{Query: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	a := cs[0]
	if a.Name() != "AliceR2" || a.ContactName != "AliceR2" || a.Note != "met at conf" || !slices.Equal(a.Tags, []string{"Work", "friends"}) ||
		a.Count != 3 || a.First != 1000 || a.Last != 1002 || a.Platform != "wechat" || a.Account != "acct" {
		t.Fatalf("alice = %+v", a)
	}

	find := func(src int64, arg string) []string {
		t.Helper()
		cs, err := ro.FindChats(ctx, src, arg)
		if err != nil {
			t.Fatal(err)
		}
		return chatNames(cs)
	}
	if got := find(0, "wxid_bob"); !slices.Equal(got, []string{"wxid_bob"}) {
		t.Fatalf("find by username = %v", got)
	}
	if got := find(s.src.ID, " aliceR2 "); !slices.Equal(got, []string{"wxid_alice"}) {
		t.Fatalf("find by name ignoring case = %v", got)
	}
	if got := find(0, "bob"); !slices.Equal(got, []string{"wxid_dave", "wxid_bob"}) {
		t.Fatalf("find by shared name = %v, want both, newest first (hidden included)", got)
	}
	if got := find(0, "nobody"); got != nil {
		t.Fatalf("find nobody = %v", got)
	}

	ver, err := ro.UserVersion(ctx)
	if err != nil || ver != SchemaVersion() {
		t.Fatalf("UserVersion = %d, %v", ver, err)
	}
}

func msgServerIDs(t *testing.T, ids map[[2]int64]int64, ms []MessageView) []int64 {
	t.Helper()
	back := map[int64]int64{}
	for k, id := range ids {
		back[id] = k[1]
	}
	var out []int64
	for _, m := range ms {
		out = append(out, back[m.ID])
	}
	return out
}

func TestReadOnlyMessages(t *testing.T) {
	s, ro, ids := seedReadOnly(t)
	ctx := context.Background()
	src := s.src.ID

	if _, err := ro.MessageByID(ctx, 1<<40); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing message: %v", err)
	}
	m, err := ro.MessageByID(ctx, ids[[2]int64{src, 2}])
	if err != nil {
		t.Fatal(err)
	}
	if m.Chat != "wxid_alice" || m.Sender != "me" || m.Time != 1001 || m.Kind != "text" || m.Text != "hi alice" ||
		!m.Recalled || m.Platform != "wechat" || m.ChatKind != "direct" {
		t.Fatalf("message = %+v", m)
	}
	if m, _ = ro.MessageByID(ctx, ids[[2]int64{src, 1}]); m.SenderName != "AliceR2" {
		t.Fatalf("sender name = %q", m.SenderName)
	}

	// Around message 24 (time 2002, the first of its second): ties broken by id.
	anchor, err := ro.MessageByID(ctx, ids[[2]int64{src, 24}])
	if err != nil {
		t.Fatal(err)
	}
	p, err := ro.MessagesAround(ctx, anchor, 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgServerIDs(t, ids, p.Messages); !slices.Equal(got, []int64{21, 22, 23, 24, 25, 26}) || !p.HasEarlier || !p.HasLater || p.NextOffset != 0 {
		t.Fatalf("around = %v %+v", got, p)
	}
	if p, _ = ro.MessagesAround(ctx, anchor, 10, 10); p.HasEarlier || p.HasLater || len(p.Messages) != 10 {
		t.Fatalf("around all = %+v", p)
	}
	if p, _ = ro.MessagesAround(ctx, anchor, 0, 0); len(p.Messages) != 1 || !p.HasEarlier || !p.HasLater {
		t.Fatalf("around anchor only = %+v", p)
	}

	// Period [2001, 2004): 22..27, paged by 4.
	p, err = ro.MessagesInPeriod(ctx, src, "wxid_eve", 2001, 2004, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgServerIDs(t, ids, p.Messages); !slices.Equal(got, []int64{22, 23, 24, 25}) || !p.HasEarlier || !p.HasLater || p.NextOffset != 4 {
		t.Fatalf("period page 1 = %v %+v", got, p)
	}
	p, _ = ro.MessagesInPeriod(ctx, src, "wxid_eve", 2001, 2004, 4, 4)
	if got := msgServerIDs(t, ids, p.Messages); !slices.Equal(got, []int64{26, 27}) || !p.HasEarlier || !p.HasLater || p.NextOffset != 0 {
		t.Fatalf("period page 2 = %v %+v: later messages exist past the period, but no next page", got, p)
	}
	if p, _ = ro.MessagesInPeriod(ctx, src, "wxid_eve", 0, 0, 0, 0); len(p.Messages) != 10 || p.HasEarlier || p.HasLater {
		t.Fatalf("open period = %+v", p)
	}

	// Latest, paging back.
	p, err = ro.LatestMessages(ctx, src, "wxid_eve", 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := msgServerIDs(t, ids, p.Messages); !slices.Equal(got, []int64{27, 28, 29}) || !p.HasEarlier || p.HasLater || p.NextOffset != 3 {
		t.Fatalf("latest = %v %+v", got, p)
	}
	p, _ = ro.LatestMessages(ctx, src, "wxid_eve", 8, 3)
	if got := msgServerIDs(t, ids, p.Messages); !slices.Equal(got, []int64{20, 21, 22, 23, 24, 25, 26}) || p.HasEarlier || !p.HasLater || p.NextOffset != 0 {
		t.Fatalf("latest page 2 = %v %+v", got, p)
	}

	rec, err := ro.RecalledMessages(ctx, []int64{ids[[2]int64{src, 1}], ids[[2]int64{src, 2}], 1 << 40})
	if err != nil || len(rec) != 1 || !rec[ids[[2]int64{src, 2}]] {
		t.Fatalf("recalled = %v, %v", rec, err)
	}
	if rec, err = ro.RecalledMessages(ctx, nil); err != nil || len(rec) != 0 {
		t.Fatalf("recalled of none = %v, %v", rec, err)
	}
}

func TestReadOnlyAttachments(t *testing.T) {
	s, ro, ids := seedReadOnly(t)
	ctx := context.Background()
	m1, m5 := ids[[2]int64{s.src.ID, 1}], ids[[2]int64{s.src.ID, 5}]

	atts, err := ro.AttachmentsForMessages(ctx, []int64{m1, m5, ids[[2]int64{s.src.ID, 2}]})
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 2 || len(atts[m1]) != 2 || atts[m1][0].Role != "image" || atts[m1][1].Status != MediaPending || atts[m5][0].Filename != "d.pdf" {
		t.Fatalf("attachments = %+v", atts)
	}
	if a := atts[m1][0]; a.RelPath != "media/aa/a.jpg" || a.SHA256 != "aa" || a.Size != 3 || a.Ext != "jpg" || a.SourceID != s.src.ID {
		t.Fatalf("image = %+v", a)
	}

	ds, err := ro.AttachmentDetails(ctx, AttachmentFilter{MessageID: m1})
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) != 2 || ds[0].Chat != "wxid_alice" || ds[0].ChatName != "AliceR2" || ds[0].Time != 1000 || ds[0].Sender != "wxid_alice" ||
		ds[0].Platform != "wechat" || ds[0].ChatHidden {
		t.Fatalf("details = %+v", ds)
	}
	if ds, _ = ro.AttachmentDetails(ctx, AttachmentFilter{MessageID: m1, Role: "file"}); len(ds) != 1 || ds[0].Filename != "b.pdf" {
		t.Fatalf("by role = %+v", ds)
	}
	if ds, _ = ro.AttachmentDetails(ctx, AttachmentFilter{ID: atts[m5][0].ID}); len(ds) != 1 || !ds[0].ChatHidden {
		t.Fatalf("by id in a hidden chat = %+v", ds)
	}
	if ds, _ = ro.AttachmentDetails(ctx, AttachmentFilter{}); ds != nil {
		t.Fatalf("empty filter = %+v", ds)
	}
}

func TestReadOnlyFormerNames(t *testing.T) {
	s, ro, _ := seedReadOnly(t)
	ctx := context.Background()
	qq, err := ro.Sources(ctx)
	if err != nil || len(qq) != 2 {
		t.Fatalf("sources = %v, %v", qq, err)
	}
	for _, c := range []struct {
		src  int64
		user string
		want []string
	}{
		{s.src.ID, "wxid_alice", []string{"AliceR", "AliceNick"}},
		{s.src.ID, "wxid_lurker", []string{"Lurky"}},
		{s.src.ID, "wxid_bob", nil},
		{s.src.ID, "nobody", nil},
		{qq[1].ID, "c2c:20002", []string{"小明"}},
		{qq[1].ID, "group:300", []string{"老群名"}},
	} {
		got, err := ro.FormerNames(ctx, c.src, c.user)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("FormerNames(%s) = %q, want %q", c.user, got, c.want)
		}
	}
	all, err := ro.NameHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := all[PrefID{s.src.ID, "wxid_alice"}]; !slices.Equal(got, []string{"AliceR", "AliceNick"}) {
		t.Fatalf("NameHistory alice = %q", got)
	}
}

func TestReadOnlyChatsPeriodAndSort(t *testing.T) {
	_, ro, _ := seedReadOnly(t)
	ctx := context.Background()
	list := func(f ChatFilter) ([]ChatView, []string, int) {
		t.Helper()
		cs, n, err := ro.ListChats(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return cs, chatNames(cs), n
	}
	// alice 1000-1002 (3), bob 1003, dave (hidden) 1004, room1 1005-1010,
	// eve 2000-2004 (10).
	cs, got, n := list(ChatFilter{Since: 1000, Until: 1004})
	if want := []string{"wxid_bob", "wxid_alice"}; !slices.Equal(got, want) || n != 2 {
		t.Fatalf("period list = %v (%d), want %v", got, n, want)
	}
	if cs[1].PeriodCount != 3 || cs[1].PeriodLast != 1002 || cs[0].PeriodCount != 1 {
		t.Fatalf("period counts = %+v", cs)
	}
	if _, got, _ = list(ChatFilter{Since: 1000, Until: 1004, Sort: ChatSortMessages}); !slices.Equal(got, []string{"wxid_alice", "wxid_bob"}) {
		t.Fatalf("period by messages = %v", got)
	}
	if _, got, _ = list(ChatFilter{Since: 1003}); !slices.Equal(got, []string{"wxid_eve", "room1@chatroom", "wxid_bob"}) {
		t.Fatalf("since only = %v (hidden dave left out)", got)
	}
	if _, got, _ = list(ChatFilter{Until: 1001, IncludeHidden: true}); !slices.Equal(got, []string{"wxid_alice"}) {
		t.Fatalf("until only = %v", got)
	}
	cs, got, _ = list(ChatFilter{Sort: ChatSortMessages})
	if got[0] != "wxid_eve" || got[len(got)-1] != "wxid_bob" || cs[0].PeriodCount != 0 {
		t.Fatalf("all-time by messages = %v", got)
	}
	for i := 1; i < len(cs); i++ {
		if cs[i].Count > cs[i-1].Count {
			t.Fatalf("not by message count: %v", got)
		}
	}
	if _, got, _ = list(ChatFilter{Sort: ChatSortLastActive}); !slices.Equal(got, []string{"wxid_eve", "room1@chatroom", "wxid_bob", "wxid_alice"}) {
		t.Fatalf("last_active = %v", got)
	}
	if _, _, err := ro.ListChats(ctx, ChatFilter{Sort: "name"}); err == nil {
		t.Fatal("unknown sort accepted")
	}
	if _, _, err := ro.ListChats(ctx, ChatFilter{Since: 2000, Until: 1000}); err == nil {
		t.Fatal("until before since accepted")
	}
}

func TestReadOnlyScope(t *testing.T) {
	s, ro, _ := seedReadOnly(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sums, err := ro.ScopeSummaries(ctx)
	must(err)
	if got := sums[s.src.ID]; got.Mode != ScopeAll || got.Excluded != 0 || got.PendingBackfill != 0 || got.Narrowed() {
		t.Fatalf("default summary = %+v", got)
	}
	if len(sums) != 2 {
		t.Fatalf("summaries for %d sources, want 2 (incl. the QQ one)", len(sums))
	}

	// Narrow it on the writable handle; the read-only one sees it.
	must(s.v.SetScopeMode(ctx, s.src.ID, ScopeSelected))
	must(s.v.MarkChats(ctx, s.src.ID, MarkInclude, []string{"wxid_alice", "wxid_new"}))
	must(s.v.MarkChats(ctx, s.src.ID, MarkExclude, []string{"wxid_bob"}))
	_, err = s.v.DB.Exec(`INSERT INTO chat_catalog (source_id, chat, kind, seen, skipped, run_id) VALUES
		(?, 'wxid_new', 'private', 4, 1, 1), (?, 'wxid_off', 'private', 2, 1, 1)`, s.src.ID, s.src.ID)
	must(err)

	sums, err = ro.ScopeSummaries(ctx)
	must(err)
	// In scope: alice, wxid_new. Out: bob, dave, eve, room1, wxid_off.
	if got := sums[s.src.ID]; got.Mode != ScopeSelected || got.Excluded != 5 || got.PendingBackfill != 1 || !got.Narrowed() {
		t.Fatalf("narrowed summary = %+v", got)
	}
	scopes, err := ro.ChatScopes(ctx, []PrefID{{s.src.ID, "wxid_alice"}, {s.src.ID, "wxid_bob"}, {s.src.ID, "wxid_new"}, {s.src.ID, "nobody"}})
	must(err)
	if a := scopes[PrefID{s.src.ID, "wxid_alice"}]; !a.InScope || a.Mark != MarkInclude || a.Mode != ScopeSelected {
		t.Fatalf("alice scope = %+v", a)
	}
	if b := scopes[PrefID{s.src.ID, "wxid_bob"}]; b.InScope || b.Mark != MarkExclude {
		t.Fatalf("bob scope = %+v", b)
	}
	if n := scopes[PrefID{s.src.ID, "wxid_new"}]; !n.InScope || !n.Skipped {
		t.Fatalf("new scope = %+v", n)
	}
	if _, ok := scopes[PrefID{s.src.ID, "nobody"}]; ok || len(scopes) != 3 {
		t.Fatalf("scopes = %+v", scopes)
	}

	cs, n, err := ro.ListChats(ctx, ChatFilter{OutOfScope: true})
	must(err)
	if got := chatNames(cs); !slices.Equal(got, []string{"wxid_eve", "room1@chatroom", "wxid_bob"}) || n != 3 {
		t.Fatalf("out of scope = %v (%d): archived, not hidden, excluded", got, n)
	}
	if _, err := ro.DB.Exec("DELETE FROM sync_scope"); err == nil {
		t.Fatal("read-only vault accepted a write")
	}

	// Per-kind modes show in the summary and per chat.
	if got := sums[s.src.ID]; got.Active != 1 || got.ColdArchive != 4 || len(got.KindModes) != 0 {
		t.Fatalf("active/cold = %+v: alice active; bob, dave, eve, room1 cold", got)
	}
	must(s.v.SetScopeKindMode(ctx, s.src.ID, "group", ScopeAll))
	sums, err = ro.ScopeSummaries(ctx)
	must(err)
	if got := sums[s.src.ID]; got.Active != 2 || got.ColdArchive != 3 || got.KindModes["group"] != ScopeAll {
		t.Fatalf("group=all summary = %+v", got)
	}
	scopes, err = ro.ChatScopes(ctx, []PrefID{{s.src.ID, "room1@chatroom"}, {s.src.ID, "wxid_eve"}})
	must(err)
	if r := scopes[PrefID{s.src.ID, "room1@chatroom"}]; !r.InScope || r.KindMode != ScopeAll {
		t.Fatalf("room1 scope = %+v", r)
	}
	if e := scopes[PrefID{s.src.ID, "wxid_eve"}]; e.InScope || e.KindMode != "" {
		t.Fatalf("eve scope = %+v", e)
	}
	must(s.v.SetScopeKindMode(ctx, s.src.ID, "group", ""))
	all := ScopeSummary{Mode: ScopeAll, KindModes: map[string]string{"official": ScopeSelected}}
	if !all.Narrowed() {
		t.Fatal("a selected kind should narrow the summary")
	}
}

// TestInScopeOnly: each query's InScopeOnly drops exactly the chats
// v_chat_scope has out of scope, and nothing when the flag is off.
func TestInScopeOnly(t *testing.T) {
	s, ro, _ := seedReadOnly(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.v.SetScopeMode(ctx, s.src.ID, ScopeSelected))
	must(s.v.MarkChats(ctx, s.src.ID, MarkInclude, []string{"wxid_alice"}))
	cold := func(src int64, chat string) bool { return src == s.src.ID && chat != "wxid_alice" }

	cs, _, err := ro.ListChats(ctx, ChatFilter{IncludeHidden: true})
	must(err)
	in, n, err := ro.ListChats(ctx, ChatFilter{IncludeHidden: true, InScopeOnly: true})
	must(err)
	var want []string
	for _, c := range cs {
		if !cold(c.Chat.SourceID, c.Chat.Chat) {
			want = append(want, c.Chat.Chat)
		}
	}
	if got := chatNames(in); !slices.Equal(got, want) || n != len(want) || !slices.Contains(got, "wxid_alice") || len(cs) == len(in) {
		t.Fatalf("in-scope chats = %v (%d), want %v", got, n, want)
	}

	hits, err := ro.Search(ctx, SearchQuery{HasMedia: true, IncludeHidden: true})
	must(err)
	inHits, err := ro.Search(ctx, SearchQuery{HasMedia: true, IncludeHidden: true, InScopeOnly: true})
	must(err)
	var wantHits []int64
	for _, h := range hits {
		if !cold(h.SourceID, h.Chat) {
			wantHits = append(wantHits, h.MessageID)
		}
	}
	var gotHits []int64
	for _, h := range inHits {
		gotHits = append(gotHits, h.MessageID)
	}
	if !slices.Equal(gotHits, wantHits) || len(gotHits) == 0 || len(hits) == len(inHits) {
		t.Fatalf("in-scope hits = %v, want %v of %d", gotHits, wantHits, len(hits))
	}

	media, err := ro.MediaItems(ctx, MediaQuery{})
	must(err)
	inMedia, err := ro.MediaItems(ctx, MediaQuery{InScopeOnly: true})
	must(err)
	var wantMedia, gotMedia []string
	for _, m := range media {
		if !cold(m.SourceID, m.Chat) {
			wantMedia = append(wantMedia, m.Filename)
		}
	}
	for _, m := range inMedia {
		gotMedia = append(gotMedia, m.Filename)
	}
	if !slices.Equal(gotMedia, wantMedia) || len(gotMedia) == 0 || len(media) == len(inMedia) {
		t.Fatalf("in-scope media = %v, want %v", gotMedia, wantMedia)
	}

	contacts, err := ro.ContactList(ctx, ContactQuery{IncludeGroupMembers: true})
	must(err)
	inContacts, err := ro.ContactList(ctx, ContactQuery{IncludeGroupMembers: true, InScopeOnly: true})
	must(err)
	byName := map[string]Contact{}
	for _, c := range inContacts {
		if c.SourceID == s.src.ID {
			byName[c.Username] = c
		}
		if cold(c.SourceID, c.Username) && !c.GroupOnly {
			t.Errorf("cold chat %s listed", c.Username)
		}
	}
	if len(inContacts) >= len(contacts) {
		t.Fatalf("in-scope contacts %d of %d", len(inContacts), len(contacts))
	}
	a, ok := byName["wxid_alice"]
	if !ok || a.GroupMessages != 0 {
		t.Fatalf("alice = %+v: her room1 messages are cold", a)
	}
	if _, ok := byName["wxid_lurker"]; ok {
		t.Fatal("lurker only spoke in a cold group")
	}
}
