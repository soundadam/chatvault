package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

// narrowScope excludes room1@chatroom from later syncs of the fixture's
// first account and leaves the second one untouched, on a writable handle
// before the server opens the vault.
func narrowScope(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if err := v.MarkChats(ctx, f.src.ID, vault.MarkExclude, []string{"room1@chatroom"}); err != nil {
		t.Fatal(err)
	}
}

// tinyPNG is a valid 2x2 PNG.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// seedContent stores files for include_content and records them as
// attachments, one message each (labels as in fixture.att), plus message
// 120 with four embeddable files.
func seedContent(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string, body []byte) string {
		p := filepath.Join(f.dir, filepath.FromSlash(rel))
		must(os.MkdirAll(filepath.Dir(p), 0o700))
		must(os.WriteFile(p, body, 0o600))
		return p
	}
	pngBody := tinyPNG(t)
	big := append(append([]byte{}, pngBody...), make([]byte, maxEmbedImage)...)
	gif := append([]byte("GIF89a"), make([]byte, 32)...)
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 32)...)
	f.files["png"] = write("media/c1/pic.png", pngBody)
	write("media/c1/big.png", big)
	write("media/c1/note.txt", []byte("hello 你好\nsecond line"))
	write("media/c1/nul.txt", []byte("a\x00b"))
	write("media/c1/latin1.txt", []byte("caf\xe9"))
	write("media/c1/fake.png", []byte("not an image at all"))
	write("media/c1/thumb.gif", gif)
	write("media/c1/clip.webp", webp)
	// An image outside the vault reached through a symlink in media/.
	must(os.WriteFile(filepath.Join(f.outside, "secret.png"), pngBody, 0o600))
	must(os.Symlink(filepath.Join(f.outside, "secret.png"), filepath.Join(f.dir, "media", "c1", "evil.png")))

	add := func(label string, msg int64, role, rel, ext string) {
		t.Helper()
		_, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: f.msg[msg], SourceID: f.src.ID, Role: role,
			Status: vault.MediaStored, Filename: filepath.Base(rel), RelPath: rel, SHA256: "00", Ext: ext, Size: 1}})
		must(err)
		var id int64
		must(v.DB.QueryRow("SELECT id FROM attachments WHERE message_id = ? AND role = ?", f.msg[msg], role).Scan(&id))
		f.att[label] = id
	}
	add("png", 110, "image", "media/c1/pic.png", "png")
	add("bigpng", 111, "image", "media/c1/big.png", "png")
	add("text", 112, "file", "media/c1/note.txt", "txt")
	add("nul", 113, "file", "media/c1/nul.txt", "txt")
	add("latin1", 114, "file", "media/c1/latin1.txt", "txt")
	add("fakepng", 115, "image", "media/c1/fake.png", "png")
	add("evilpng", 116, "image", "media/c1/evil.png", "png")
	add("m120image", 120, "image", "media/c1/pic.png", "png")
	add("m120thumb", 120, "thumb", "media/c1/thumb.gif", "gif")
	add("m120file", 120, "file", "media/c1/note.txt", "txt")
	add("m120video", 120, "video", "media/c1/clip.webp", "webp")
}

func TestScopeReporting(t *testing.T) {
	f := seed(t)
	narrowScope(t, f)
	_, cs := connect(t, f.dir)
	ctx := context.Background()

	src := call[listSourcesOut](t, cs, "list_sources", nil)
	byID := map[int64]sourceOut{}
	for _, s := range src.Sources {
		byID[s.SourceID] = s
	}
	if s := byID[f.src.ID]; s.SyncScopeMode != "all" || s.ExcludedChats != 1 || s.PendingBackfill != 0 {
		t.Fatalf("narrowed source: %+v", s)
	}
	if s := byID[f.src2.ID]; s.SyncScopeMode != "all" || s.ExcludedChats != 0 || s.ColdArchiveChats != 0 || s.ActiveChats != 1 {
		t.Fatalf("untouched source: %+v", s)
	}
	if s := byID[f.src.ID]; s.ColdArchiveChats != 1 || s.ActiveChats != 2 || s.KindPolicies != nil {
		t.Fatalf("curation summary: %+v", s)
	}

	// The default view is the curated active context: room1 is left out.
	out := call[listChatsOut](t, cs, "list_chats", nil)
	for _, c := range out.Chats {
		if c.Chat == "room1@chatroom" || !c.InScope {
			t.Errorf("default list_chats has a cold-archive chat: %+v", c)
		}
	}
	if out.Total != 2 {
		t.Errorf("default list_chats total = %d, want 2", out.Total)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"include_out_of_scope": true})
	if out.Total != 3 {
		t.Errorf("include_out_of_scope total = %d, want 3", out.Total)
	}
	for _, c := range out.Chats {
		want := c.Chat != "room1@chatroom"
		if c.InScope != want {
			t.Errorf("%s in_scope = %v, want %v", c.Chat, c.InScope, want)
		}
		if c.Chat == "room1@chatroom" && c.ScopeMark != "exclude" {
			t.Errorf("room1 scope_mark = %q", c.ScopeMark)
		}
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"out_of_scope_only": true})
	if out.Total != 1 || out.Chats[0].Chat != "room1@chatroom" || out.Chats[0].InScope {
		t.Fatalf("out_of_scope_only: %+v", out)
	}

	// The wire format: in_scope always, scope_mark/skipped only when set.
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_chats", Arguments: map[string]any{"query": "alice"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"in_scope":true`) || strings.Contains(string(raw), "scope_mark") ||
		strings.Contains(string(raw), "skipped") || strings.Contains(string(raw), "period_messages") {
		t.Fatalf("list_chats JSON: %s", raw)
	}

	// An explicit cold-archive chat: nothing by default, with a pointer to
	// include_out_of_scope; its archived messages with it.
	so := call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "chat": "room1@chatroom"})
	if len(so.Messages) != 0 || so.Note != coldArchiveNote {
		t.Fatalf("default search in a cold-archive chat: %+v", so)
	}
	so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "chat": "room1@chatroom", "include_out_of_scope": true})
	if len(so.Messages) != 1 || !strings.Contains(so.Note, "excluded from sync scope") {
		t.Fatalf("search in an excluded chat: %+v", so)
	}
	so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "nothing-like-this", "chat": "room1@chatroom", "include_out_of_scope": true})
	if !strings.Contains(so.Note, "excluded from sync scope") || !strings.Contains(so.Note, "no matches") {
		t.Fatalf("no-match note in an excluded chat: %q", so.Note)
	}
	// Without a chat: the cold archive is left out, and an empty result says so.
	so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget"})
	if len(so.Messages) != 0 || !strings.Contains(so.Note, "include_out_of_scope: true") {
		t.Fatalf("default search reaches the cold archive: %+v", so)
	}
	so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "include_out_of_scope": true})
	if len(so.Messages) != 1 || so.Messages[0].Chat != "room1@chatroom" {
		t.Fatalf("include_out_of_scope search: %+v", so)
	}
	if so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "发票"}); len(so.Messages) != 1 || so.Messages[0].Chat != "wxid_alice" {
		t.Fatalf("default search, mixed chats: %+v", so.Messages)
	}

	// find_contacts: bob and carol only speak in room1, so they are cold.
	for _, q := range []string{"bob", "carol", "WorkGroup"} {
		if fc := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": q}); fc.Total != 0 {
			t.Errorf("default find_contacts(%s) reaches the cold archive: %+v", q, fc.Contacts)
		}
		fc := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": q, "include_out_of_scope": true})
		if fc.Total != 1 || fc.Contacts[0].InScope {
			t.Errorf("find_contacts(%s) include_out_of_scope: %+v", q, fc.Contacts)
		}
	}
	fc := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "老张"})
	if fc.Total != 1 || !fc.Contacts[0].InScope || len(fc.Contacts[0].SharedGroups) != 0 {
		t.Fatalf("alice by default (no cold shared groups): %+v", fc.Contacts)
	}
	fc = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "老张", "include_out_of_scope": true})
	if fc.Total != 1 || !fc.Contacts[0].InScope || len(fc.Contacts[0].SharedGroups) != 1 || fc.Contacts[0].SharedGroups[0].Chat != "room1@chatroom" {
		t.Fatalf("alice with include_out_of_scope: %+v", fc.Contacts)
	}
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "find_contacts", Arguments: map[string]any{"query": "老张"}})
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(res.StructuredContent); !strings.Contains(string(raw), `"in_scope":true`) {
		t.Fatalf("find_contacts JSON lacks in_scope: %s", raw)
	}
	if so = call[searchOut](t, cs, "search_messages", map[string]any{"query": "invoice", "chat": "wxid_alice"}); so.Note != "" {
		t.Fatalf("note for an in-scope chat: %q", so.Note)
	}
	gm := call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "WorkGroup"})
	if gm.InScope || !strings.Contains(gm.Note, "excluded from sync scope") {
		t.Fatalf("get_messages of an excluded chat: in_scope %v, note %q", gm.InScope, gm.Note)
	}
	if gm = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "limit": 1}); !gm.InScope || gm.Note != "" {
		t.Fatalf("get_messages of an in-scope chat: in_scope %v, note %q", gm.InScope, gm.Note)
	}

	r, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriOverview})
	if err != nil {
		t.Fatal(err)
	}
	md := r.Contents[0].Text
	for _, want := range []string{"| sync scope | out of scope | pending backfill |", "| 1 | wechat | acct |", "| all | 1 | 0 |",
		"sync scope is narrowed for wechat:acct", "in_scope: false", "## Curation", "| 1 | wechat:acct | 2 | 1 |",
		"Default retrieval covers only the user's curated active context", "include_out_of_scope: true"} {
		if !strings.Contains(md, want) {
			t.Errorf("overview lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "wechat:acct2 (") {
		t.Errorf("overview flags the untouched account:\n%s", md)
	}

	init := cs.InitializeResult()
	if !strings.Contains(init.Instructions, "in_scope: false") || !strings.Contains(init.Instructions, "may be incomplete") ||
		!strings.Contains(init.Instructions, "include_out_of_scope: true") {
		t.Fatalf("instructions lack the scope rule: %s", init.Instructions)
	}
	g, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriGuide})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"v_chat_scope", "in_scope: false", "`mixed`", "include_content", "sort: \"messages\"",
		"include_out_of_scope: true", "kind_policies", "kind_mode", "cold archive"} {
		if !strings.Contains(g.Contents[0].Text, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
}

func TestScopeSelectedMode(t *testing.T) {
	f := seed(t)
	v, err := vault.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := v.SetScopeMode(ctx, f.src2.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	v.Close()
	_, cs := connect(t, f.dir)
	src := call[listSourcesOut](t, cs, "list_sources", nil)
	for _, s := range src.Sources {
		if s.SourceID == f.src2.ID && (s.SyncScopeMode != "selected" || s.ExcludedChats != 1) {
			t.Fatalf("selected source: %+v", s)
		}
	}
	if out := call[listChatsOut](t, cs, "list_chats", map[string]any{"account": "acct2"}); out.Total != 0 {
		t.Fatalf("selected mode, nothing included, default view: %+v", out.Chats)
	}
	out := call[listChatsOut](t, cs, "list_chats", map[string]any{"account": "acct2", "include_out_of_scope": true})
	if out.Total != 1 || out.Chats[0].InScope || out.Chats[0].ScopeMark != "" {
		t.Fatalf("not included in selected mode: %+v", out.Chats)
	}

	// also_as leaves the cold wxid_alice2 out unless asked.
	alsoAs := func(args map[string]any) []string {
		t.Helper()
		fc := call[findContactsOut](t, cs, "find_contacts", args)
		var got []string
		for _, c := range fc.Contacts {
			if c.Username != "wxid_alice" {
				continue
			}
			for _, a := range c.AlsoAs {
				got = append(got, a.Username)
			}
		}
		return got
	}
	if got := alsoAs(map[string]any{"query": "alice_wx"}); slices.Contains(got, "wxid_alice2") {
		t.Fatalf("default also_as has a cold-archive identity: %v", got)
	}
	if got := alsoAs(map[string]any{"query": "alice_wx", "include_out_of_scope": true}); !slices.Contains(got, "wxid_alice2") {
		t.Fatalf("include_out_of_scope also_as: %v", got)
	}
	gm := call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice2", "source_id": f.src2.ID})
	if gm.InScope || len(gm.Messages) != 1 || !strings.Contains(gm.Note, "cold archive") {
		t.Fatalf("get_messages of a cold chat: %+v", gm)
	}
}

// TestScopeKindPolicy: groups of the first account follow "selected" with one
// group (room2) included; direct chats follow the account's "all". Every
// tool honours it by default and reaches the rest with include_out_of_scope.
func TestScopeKindPolicy(t *testing.T) {
	f := seed(t)
	ctx := context.Background()
	v, err := vault.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run, err := v.BeginRun(ctx, f.src, "test")
	must(err)
	must(run.Contacts(ctx, []vault.UpstreamContact{
		{Username: "room2@chatroom", Nickname: "TeamTwo", Raw: map[string]any{"username": "room2@chatroom"}},
	}))
	must(run.Messages(ctx, "room2@chatroom", []vault.Message{
		{ServerID: 600, LocalType: 1, Time: base + 15, Sender: "wxid_dave", Content: []byte("wxid_dave:\nbudget review from dave")},
		{ServerID: 601, LocalType: 1, Time: base + 25, Sender: "wxid_alice", Content: []byte("wxid_alice:\nteam two hello")},
	}))
	must(run.Finish(ctx))
	_, err = v.Reparse(ctx, nil)
	must(err)
	must(v.SetScopeKindMode(ctx, f.src.ID, "group", vault.ScopeSelected))
	must(v.MarkChats(ctx, f.src.ID, vault.MarkInclude, []string{"room2@chatroom"}))
	v.Close()
	_, cs := connect(t, f.dir)

	// list_sources and the overview report the policy.
	var s1 sourceOut
	for _, s := range call[listSourcesOut](t, cs, "list_sources", nil).Sources {
		if s.SourceID == f.src.ID {
			s1 = s
		}
	}
	if s1.SyncScopeMode != "all" || s1.KindPolicies["group"] != "selected" || len(s1.KindPolicies) != 1 ||
		s1.ActiveChats != 3 || s1.ColdArchiveChats != 1 {
		t.Fatalf("list_sources: %+v", s1)
	}
	r, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: uriOverview})
	must(err)
	for _, want := range []string{"| 1 | wechat:acct | 3 | 1 | group:selected |", "sync scope is narrowed for wechat:acct", "include_out_of_scope: true"} {
		if !strings.Contains(r.Contents[0].Text, want) {
			t.Errorf("overview lacks %q:\n%s", want, r.Contents[0].Text)
		}
	}

	chats := func(args map[string]any) map[string]bool {
		t.Helper()
		got := map[string]bool{}
		for _, c := range call[listChatsOut](t, cs, "list_chats", args).Chats {
			got[c.Chat] = c.InScope
		}
		return got
	}
	if got := chats(map[string]any{"account": "acct", "kind": "group"}); len(got) != 1 || !got["room2@chatroom"] {
		t.Fatalf("default groups: %v", got)
	}
	if got := chats(map[string]any{"account": "acct", "kind": "group", "include_out_of_scope": true}); len(got) != 2 || got["room1@chatroom"] || !got["room2@chatroom"] {
		t.Fatalf("groups with include_out_of_scope: %v", got)
	}
	if got := chats(map[string]any{"account": "acct", "kind": "direct"}); len(got) != 1 || !got["wxid_alice"] {
		t.Fatalf("direct chats follow the account's all: %v", got)
	}
	if got := chats(map[string]any{"out_of_scope_only": true}); len(got) != 1 || got["room1@chatroom"] {
		t.Fatalf("out_of_scope_only: %v", got)
	}

	// find_contacts: dave speaks in the included group, bob only in room1.
	if fc := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "dave"}); fc.Total != 1 || !fc.Contacts[0].InScope {
		t.Fatalf("dave: %+v", fc.Contacts)
	}
	if fc := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "bob"}); fc.Total != 0 {
		t.Fatalf("bob by default: %+v", fc.Contacts)
	}
	groups := func(args map[string]any) []string {
		t.Helper()
		fc := call[findContactsOut](t, cs, "find_contacts", args)
		if fc.Total != 1 {
			t.Fatalf("find_contacts(%v): %+v", args, fc.Contacts)
		}
		var got []string
		for _, g := range fc.Contacts[0].SharedGroups {
			got = append(got, g.Chat)
		}
		slices.Sort(got)
		return got
	}
	if got := groups(map[string]any{"query": "老张"}); !slices.Equal(got, []string{"room2@chatroom"}) {
		t.Fatalf("alice's shared groups by default: %v", got)
	}
	if got := groups(map[string]any{"query": "老张", "include_out_of_scope": true}); !slices.Equal(got, []string{"room1@chatroom", "room2@chatroom"}) {
		t.Fatalf("alice's shared groups with include_out_of_scope: %v", got)
	}

	// search_messages and get_messages.
	msgChats := func(so searchOut) []string {
		var got []string
		for _, m := range so.Messages {
			got = append(got, m.Chat)
		}
		slices.Sort(got)
		return got
	}
	if got := msgChats(call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget"})); !slices.Equal(got, []string{"room2@chatroom"}) {
		t.Fatalf("default search: %v", got)
	}
	if got := msgChats(call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "include_out_of_scope": true})); !slices.Equal(got, []string{"room1@chatroom", "room2@chatroom"}) {
		t.Fatalf("include_out_of_scope search: %v", got)
	}
	if so := call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "chat": "WorkGroup"}); len(so.Messages) != 0 || so.Note != coldArchiveNote {
		t.Fatalf("search in the cold group: %+v", so)
	}
	gm := call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "WorkGroup"})
	if gm.InScope || len(gm.Messages) != 3 || !strings.Contains(gm.Note, "may be incomplete") {
		t.Fatalf("get_messages of the cold group: in_scope %v, %d messages, note %q", gm.InScope, len(gm.Messages), gm.Note)
	}
	if gm = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "TeamTwo"}); !gm.InScope || len(gm.Messages) != 2 || gm.Note != "" {
		t.Fatalf("get_messages of the included group: %+v", gm)
	}
}

func TestListChatsPeriodAndSort(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	names := func(out listChatsOut) []string {
		var n []string
		for _, c := range out.Chats {
			n = append(n, c.Chat)
		}
		return n
	}
	day := map[string]any{"since": "2026-03-10", "until": "2026-03-10"}
	out := call[listChatsOut](t, cs, "list_chats", day)
	if got := names(out); !slices.Equal(got, []string{"wxid_alice", "wxid_alice2", "room1@chatroom"}) || out.Total != 3 {
		t.Fatalf("period, last active within it: %v (%d)", got, out.Total)
	}
	if out.Chats[0].PeriodMessages != 30 || out.Chats[0].MessageCount != 31 || out.Chats[0].PeriodLast == "" {
		t.Fatalf("period counts: %+v", out.Chats[0])
	}
	day["sort"] = "messages"
	out = call[listChatsOut](t, cs, "list_chats", day)
	if got := names(out); !slices.Equal(got, []string{"wxid_alice", "room1@chatroom", "wxid_alice2"}) {
		t.Fatalf("period by messages: %v", got)
	}
	if out.Chats[1].PeriodMessages != 3 {
		t.Fatalf("room1 period_messages: %+v", out.Chats[1])
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"since": "2026-04"})
	if out.Total != 1 || out.Chats[0].Chat != "wxid_alice" || out.Chats[0].PeriodMessages != 1 {
		t.Fatalf("since April: %+v", out)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"since": float64(base + 40), "include_hidden": true, "sort": "messages", "limit": 1})
	if out.Total != 3 || !out.HasMore || out.Chats[0].Chat != "wxid_alice" {
		t.Fatalf("since unix seconds, paged: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"since": "2027"}); out.Total != 0 || len(out.Chats) != 0 {
		t.Fatalf("empty period: %+v", out)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"sort": "messages"})
	if got := names(out); !slices.Equal(got, []string{"wxid_alice", "room1@chatroom", "wxid_alice2"}) || out.Chats[0].PeriodMessages != 0 {
		t.Fatalf("all time by messages: %v", got)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"sort": "last_active"}); out.Chats[0].Chat != "wxid_alice" {
		t.Fatalf("last_active: %v", names(out))
	}
	for _, args := range []map[string]any{
		{"sort": "name"},
		{"since": "tomorrow"},
		{"since": "2026-04", "until": "2026-03"},
	} {
		if msg := callErr(t, cs, "list_chats", args); msg == "" {
			t.Errorf("list_chats(%v): no error text", args)
		}
	}
}

func TestGetAttachmentContent(t *testing.T) {
	f := seed(t)
	seedContent(t, f)
	_, cs := connect(t, f.dir)
	ctx := context.Background()
	get := func(args map[string]any) (*sdk.CallToolResult, getAttachmentOut) {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "get_attachment", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("get_attachment(%v): %v %s", args, err, resultText(res))
		}
		var out getAttachmentOut
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return res, out
	}
	images := func(res *sdk.CallToolResult) []*sdk.ImageContent {
		var out []*sdk.ImageContent
		for _, c := range res.Content {
			if ic, ok := c.(*sdk.ImageContent); ok {
				out = append(out, ic)
			}
		}
		return out
	}

	// Without include_content: paths only, as before.
	res, out := get(map[string]any{"attachment_id": f.att["png"]})
	if len(images(res)) != 0 || out.Attachments[0].ContentNote != "" || out.Attachments[0].LocalPath == "" {
		t.Fatalf("default: %+v", out)
	}

	res, out = get(map[string]any{"attachment_id": f.att["png"], "include_content": true})
	imgs := images(res)
	if len(imgs) != 1 || imgs[0].MIMEType != "image/png" || !bytes.Equal(imgs[0].Data, tinyPNG(t)) {
		t.Fatalf("png: %d images %+v", len(imgs), out)
	}
	if out.Attachments[0].ContentType != "image/png" || out.Attachments[0].LocalPath == "" {
		t.Fatalf("png fields: %+v", out.Attachments[0])
	}
	// Clients without structured content still get the fields as text.
	if tc, ok := res.Content[0].(*sdk.TextContent); !ok || !strings.Contains(tc.Text, `"local_path"`) {
		t.Fatalf("first content is not the JSON text: %#v", res.Content[0])
	}

	refused := func(label, note string) {
		t.Helper()
		res, out := get(map[string]any{"attachment_id": f.att[label], "include_content": true})
		a := out.Attachments[0]
		if len(images(res)) != 0 || a.TextPreview != "" || a.ContentType != "" || !strings.Contains(a.ContentNote, note) {
			t.Errorf("%s: %+v", label, a)
		}
	}
	refused("bigpng", "over the 2048 KiB limit")
	refused("fakepng", "not a png, jpeg, gif or webp")
	refused("evilpng", "not available")
	refused("symlink", "not available")
	refused("escape", "not available")
	refused("nul", "not plain UTF-8")
	refused("latin1", "not plain UTF-8")
	refused("good", "only images")
	if _, out = get(map[string]any{"attachment_id": f.att["bigpng"], "include_content": true}); out.Attachments[0].LocalPath == "" {
		t.Error("an oversized image lost its local_path")
	}
	if _, out = get(map[string]any{"attachment_id": f.att["evilpng"], "include_content": true}); out.Attachments[0].LocalPath != "" {
		t.Error("a symlink out of media/ got a local_path")
	}

	res, out = get(map[string]any{"attachment_id": f.att["text"], "include_content": true})
	if a := out.Attachments[0]; a.TextPreview != "hello 你好\nsecond line" || !strings.HasPrefix(a.ContentType, "text/plain") || len(images(res)) != 0 {
		t.Fatalf("text: %+v", a)
	}

	// Four embeddable files in one message: three are returned.
	res, out = get(map[string]any{"message_id": f.msg[120], "include_content": true})
	embedded, capped := 0, 0
	for _, a := range out.Attachments {
		switch {
		case a.ContentType != "":
			embedded++
		case strings.Contains(a.ContentNote, "at most 3"):
			capped++
		}
	}
	if len(out.Attachments) != 4 || embedded != 3 || capped != 1 {
		t.Fatalf("per-call cap: %+v", out.Attachments)
	}
	for _, ic := range images(res) {
		if !embedImageMIME[ic.MIMEType] {
			t.Errorf("image content type %q", ic.MIMEType)
		}
	}
}
