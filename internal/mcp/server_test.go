package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

// base is when the seeded conversation starts: 2026-03-10 09:00 local.
var base = time.Date(2026, 3, 10, 9, 0, 0, 0, time.Local).Unix()

// fixture is a scratch vault with two WeChat accounts.
type fixture struct {
	dir     string
	outside string            // a directory next to the vault, never to be served
	msg     map[int64]int64   // server_id -> message id
	att     map[string]int64  // label -> attachment id
	files   map[string]string // label -> absolute path of a stored file
	src     vault.Source
	src2    vault.Source
}

func seed(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := &fixture{dir: filepath.Join(root, "vault"), outside: filepath.Join(root, "outside"),
		msg: map[int64]int64{}, att: map[string]int64{}, files: map[string]string{}}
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
	f.src, err = v.EnsureSource(ctx, "wechat", "acct", "me")
	must(err)
	run, err := v.BeginRun(ctx, f.src, "test")
	must(err)
	must(run.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Nickname: "Ali", Alias: "alice_wx", Raw: map[string]any{"username": "wxid_alice"}},
		{Username: "wxid_bob", Nickname: "BobNick", Raw: map[string]any{"username": "wxid_bob"}},
		{Username: "wxid_secret", Nickname: "Secret", Raw: map[string]any{"username": "wxid_secret"}},
		{Username: "room1@chatroom", Nickname: "WorkGroup", Raw: map[string]any{"username": "room1@chatroom"}},
	}))
	var alice []vault.Message
	for i := range 30 {
		sender, text := "wxid_alice", fmt.Sprintf("alice msg %d", i)
		if i%2 == 1 {
			sender = "me"
		}
		switch i {
		case 15:
			text = "请开发票 invoice please"
		case 20:
			text = strings.Repeat("长", 1000) + " keyword"
		}
		alice = append(alice, vault.Message{ServerID: int64(100 + i), LocalType: 1, Time: base + int64(i)*60, Sender: sender, Content: []byte(text)})
	}
	april := time.Date(2026, 4, 5, 12, 0, 0, 0, time.Local).Unix()
	alice = append(alice, vault.Message{ServerID: 199, LocalType: 1, Time: april, Sender: "wxid_alice", Content: []byte("april note")})
	must(run.Messages(ctx, "wxid_alice", alice))
	must(run.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 300, LocalType: 1, Time: base + 10, Sender: "wxid_bob", Content: []byte("wxid_bob:\nbudget 发票 for Q2")},
		{ServerID: 301, LocalType: 1, Time: base + 20, Sender: "wxid_carol", Content: []byte("wxid_carol:\ncarol speaks hello")},
		{ServerID: 302, LocalType: 1, Time: base + 30, Sender: "wxid_alice", Content: []byte("wxid_alice:\ng2 from alice")},
	}))
	must(run.Messages(ctx, "wxid_secret", []vault.Message{
		{ServerID: 400, LocalType: 1, Time: base + 40, Sender: "wxid_secret", Content: []byte("secret 发票 stuff")},
	}))
	must(run.Finish(ctx))

	f.src2, err = v.EnsureSource(ctx, "wechat", "acct2", "me2")
	must(err)
	run2, err := v.BeginRun(ctx, f.src2, "test")
	must(err)
	must(run2.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice2", Nickname: "Alice Two", Alias: "alice_wx", Raw: map[string]any{"username": "wxid_alice2"}},
	}))
	must(run2.Messages(ctx, "wxid_alice2", []vault.Message{
		{ServerID: 500, LocalType: 1, Time: base + 50, Sender: "wxid_alice2", Content: []byte("hi from the other account")},
	}))
	must(run2.Finish(ctx))
	_, err = v.Reparse(ctx, nil)
	must(err)

	alias, tags, note, hidden := "老张", "Work; friends", "met at conf", true
	must(v.SetPref(ctx, f.src.ID, "wxid_alice", vault.Pref{Alias: &alias, Tags: &tags, Note: &note}))
	must(v.SetPref(ctx, f.src.ID, "wxid_secret", vault.Pref{Hidden: &hidden}))
	folder := "work/team"
	must(v.SetPref(ctx, f.src.ID, "room1@chatroom", vault.Pref{Folder: &folder}))

	rows, err := v.DB.Query("SELECT server_id, id FROM messages")
	must(err)
	for rows.Next() {
		var sid, id int64
		must(rows.Scan(&sid, &id))
		f.msg[sid] = id
	}
	rows.Close()
	// The sender later recalled message 105.
	_, err = v.DB.Exec("UPDATE parsed SET recalled = 1 WHERE message_id = ?", f.msg[105])
	must(err)

	// Media: a good file, and records that try to escape media/.
	write := func(path, body string) {
		must(os.MkdirAll(filepath.Dir(path), 0o700))
		must(os.WriteFile(path, []byte(body), 0o600))
	}
	sum := sha256.Sum256([]byte("pdf body"))
	sha := hex.EncodeToString(sum[:])
	good := "media/" + sha[:2] + "/" + sha + ".pdf"
	write(filepath.Join(f.dir, filepath.FromSlash(good)), "pdf body")
	f.files["good"] = filepath.Join(f.dir, filepath.FromSlash(good))
	write(filepath.Join(f.outside, "secret.txt"), "outside the vault")
	must(os.MkdirAll(filepath.Join(f.dir, "media", "cd"), 0o700))
	must(os.Symlink(filepath.Join(f.outside, "secret.txt"), filepath.Join(f.dir, "media", "cd", "link.pdf")))
	must(os.Symlink(f.outside, filepath.Join(f.dir, "media", "ee")))
	must(os.MkdirAll(filepath.Join(f.dir, "media", "dd"), 0o700))
	atts := []struct {
		label, role, status, rel string
		msg                      int64
	}{
		{"good", "file", vault.MediaStored, good, 100},
		{"dotdot", "file", vault.MediaStored, "media/../vault.sqlite", 101},
		{"escape", "image", vault.MediaStored, "../outside/secret.txt", 101},
		{"symlink", "file", vault.MediaStored, "media/cd/link.pdf", 102},
		{"symdir", "file", vault.MediaStored, "media/ee/secret.txt", 103},
		{"abs", "image", vault.MediaStored, filepath.Join(f.outside, "secret.txt"), 103},
		{"dir", "video", vault.MediaStored, "media/dd", 103},
		{"gone", "voice", vault.MediaStored, "media/ff/ffff.mp3", 103},
		{"pending", "file", vault.MediaPending, "", 104},
		{"hidden", "file", vault.MediaStored, good, 400},
	}
	for _, a := range atts {
		_, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: f.msg[a.msg], SourceID: f.src.ID, Role: a.role,
			Status: a.status, Filename: a.label + ".bin", RelPath: a.rel, SHA256: sha, Ext: "pdf", Size: 8}})
		must(err)
		var id int64
		must(v.DB.QueryRow("SELECT id FROM attachments WHERE message_id = ? AND role = ?", f.msg[a.msg], a.role).Scan(&id))
		f.att[a.label] = id
	}
	return f
}

// connect serves the fixture's vault over an in-memory transport.
func connect(t *testing.T, dir string) (*Server, *sdk.ClientSession) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(dir, Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := sdk.NewInMemoryTransports()
	ss, err := s.MCP().Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cs.Close()
		ss.Wait()
		s.Close()
	})
	return s, cs
}

// call calls a tool that must succeed and decodes its structured result.
func call[T any](t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s(%v): %v", name, args, err)
	}
	if res.IsError {
		t.Fatalf("%s(%v): tool error: %s", name, args, resultText(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, b)
	}
	return out
}

// callErr calls a tool that must fail and returns its error text.
func callErr(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		t.Fatalf("%s(%v) succeeded, want an error: %s", name, args, resultText(res))
	}
	return resultText(res)
}

func resultText(res *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func hashFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// entries lists a directory's names, leaving out SQLite's WAL side files.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, de := range des {
		if !strings.HasSuffix(de.Name(), "-wal") && !strings.HasSuffix(de.Name(), "-shm") {
			out = append(out, de.Name())
		}
	}
	return out
}

func TestOpenMissingVault(t *testing.T) {
	dir := t.TempDir()
	if _, err := Open(dir, Options{}); err == nil {
		t.Fatal("opened a directory without a vault")
	}
	if des, _ := os.ReadDir(dir); len(des) != 0 {
		t.Fatalf("Open created files: %v", des)
	}
}

func TestInitializeAndListings(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	ctx := context.Background()

	init := cs.InitializeResult()
	if init.ServerInfo.Name != "chatvault" || !strings.Contains(init.Instructions, "find_contacts") ||
		!strings.Contains(init.Instructions, "[recalled]") || init.Capabilities.Logging != nil {
		t.Fatalf("initialize: %+v", init)
	}

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if a := tool.Annotations; a == nil || !a.ReadOnlyHint || a.DestructiveHint == nil || *a.DestructiveHint {
			t.Errorf("%s is not annotated read-only: %+v", tool.Name, a)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s has no output schema", tool.Name)
		}
	}
	slices.Sort(names)
	if want := []string{"find_contacts", "get_attachment", "get_messages", "list_chats", "list_sources", "search_messages"}; !slices.Equal(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}

	res, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var uris []string
	for _, r := range res.Resources {
		uris = append(uris, r.URI)
	}
	slices.Sort(uris)
	if want := []string{uriGuide, uriOverview, uriSources}; !slices.Equal(uris, want) {
		t.Fatalf("resources %v", uris)
	}

	ps, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var pnames []string
	for _, p := range ps.Prompts {
		pnames = append(pnames, p.Name)
	}
	slices.Sort(pnames)
	if want := []string{"find_decision", "find_files", "person_brief", "summarize_chat"}; !slices.Equal(pnames, want) {
		t.Fatalf("prompts %v", pnames)
	}
}

func TestListSources(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	out := call[listSourcesOut](t, cs, "list_sources", nil)
	if len(out.Sources) != 2 || out.SchemaVersion != vault.SchemaVersion() {
		t.Fatalf("%+v", out)
	}
	s := out.Sources[0]
	if s.SourceID != f.src.ID || s.Platform != "wechat" || s.Account != "acct" || s.Self != "me" ||
		s.Chats != 3 || s.Messages != 35 || s.LastSync == "" {
		t.Fatalf("source %+v", s)
	}
}

func TestFindContacts(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)

	out := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "alice"})
	if out.Total < 2 {
		t.Fatalf("alice: %+v", out)
	}
	a := out.Contacts[0]
	if a.Username != "wxid_alice" && a.Username != "wxid_alice2" {
		t.Fatalf("first %+v", a)
	}
	var alice contactOut
	for _, c := range out.Contacts {
		if c.Username == "wxid_alice" {
			alice = c
		}
	}
	if alice.Name != "老张" || alice.Remark != "AliceR" || alice.PlatformID != "alice_wx" || alice.Platform != "wechat" ||
		!slices.Equal(alice.Tags, []string{"Work", "friends"}) || alice.Note != "met at conf" ||
		alice.DirectMessages != 31 || alice.GroupMessages != 1 || alice.SharedGroupCount != 1 ||
		len(alice.SharedGroups) != 1 || alice.SharedGroups[0].Name != "WorkGroup" ||
		!slices.Contains(alice.MatchedFields, "platform_id") {
		t.Fatalf("alice %+v", alice)
	}
	if len(alice.AlsoAs) != 1 || alice.AlsoAs[0].Username != "wxid_alice2" || alice.AlsoAs[0].Why != "same_platform_id" {
		t.Fatalf("also_as %+v", alice.AlsoAs)
	}

	// By alias, exactly: first.
	out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "老张"})
	if out.Total != 1 || out.Contacts[0].Username != "wxid_alice" || !slices.Contains(out.Contacts[0].MatchedFields, "alias") {
		t.Fatalf("老张: %+v", out)
	}
	// By tag and note.
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "friends"}); out.Total != 1 {
		t.Fatalf("tag: %+v", out)
	}
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "conf"}); out.Total != 1 {
		t.Fatalf("note: %+v", out)
	}
	// A group-only speaker, found by username, with the group they speak in.
	out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "carol"})
	if out.Total != 1 || out.Contacts[0].Kind != "member" || !out.Contacts[0].GroupOnly ||
		len(out.Contacts[0].SharedGroups) != 1 || out.Contacts[0].SharedGroups[0].Chat != "room1@chatroom" {
		t.Fatalf("carol: %+v", out)
	}
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "carol", "exclude_group_members": true}); out.Total != 0 {
		t.Fatalf("carol without members: %+v", out)
	}
	// Hidden chats only on request.
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "secret"}); out.Total != 0 {
		t.Fatalf("hidden: %+v", out)
	}
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "secret", "include_hidden": true}); out.Total != 1 {
		t.Fatalf("include hidden: %+v", out)
	}
	// Filters and paging.
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "alice", "source_id": f.src2.ID}); out.Total != 1 || out.Contacts[0].Account != "acct2" {
		t.Fatalf("source filter: %+v", out)
	}
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"kind": "group"}); out.Total != 1 {
		t.Fatalf("kind filter: %+v", out)
	}
	out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"limit": 2})
	if len(out.Contacts) != 2 || !out.HasMore || out.NextOffset != 2 {
		t.Fatalf("page 1: %+v", out)
	}
	next := call[findContactsOut](t, cs, "find_contacts", map[string]any{"limit": 2, "offset": 2})
	if len(next.Contacts) == 0 || next.Contacts[0].Username == out.Contacts[0].Username {
		t.Fatalf("page 2: %+v", next)
	}
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"limit": 1000}); len(out.Contacts) > maxLimit {
		t.Fatalf("limit not capped: %d", len(out.Contacts))
	}
}

func TestListChats(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)

	out := call[listChatsOut](t, cs, "list_chats", nil)
	if out.Total != 3 || len(out.Chats) != 3 || out.HasMore {
		t.Fatalf("all: %+v", out)
	}
	if out.Chats[0].Chat != "wxid_alice" || out.Chats[0].Name != "老张" { // the April message is the latest
		t.Fatalf("order: %+v", out.Chats)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"include_hidden": true})
	if out.Total != 4 {
		t.Fatalf("hidden: %+v", out)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"folder": "work"})
	if out.Total != 1 || out.Chats[0].Chat != "room1@chatroom" || out.Chats[0].Folder != "work/team" {
		t.Fatalf("folder: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"folder": "wor"}); out.Total != 0 {
		t.Fatalf("folder prefix matched a partial name: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"kind": "group"}); out.Total != 1 {
		t.Fatalf("kind: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"query": "workgr"}); out.Total != 1 {
		t.Fatalf("query: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"query": "100%_"}); out.Total != 0 {
		t.Fatalf("LIKE wildcards are not literal: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"account": "acct2"}); out.Total != 1 {
		t.Fatalf("account: %+v", out)
	}
	if out = call[listChatsOut](t, cs, "list_chats", map[string]any{"platform": "qq"}); out.Total != 0 {
		t.Fatalf("platform: %+v", out)
	}
	out = call[listChatsOut](t, cs, "list_chats", map[string]any{"limit": 1, "offset": 1})
	if len(out.Chats) != 1 || !out.HasMore || out.NextOffset != 2 {
		t.Fatalf("paging: %+v", out)
	}
}

func TestSearchMessages(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)

	out := call[searchOut](t, cs, "search_messages", map[string]any{"query": "发票"})
	if len(out.Messages) != 2 || out.HasMore {
		t.Fatalf("发票: %+v", out)
	}
	m := out.Messages[0] // newest first: alice's at +15min
	if m.ID != f.msg[115] || m.ChatName != "老张" || m.Platform != "wechat" || !m.Self || m.Time == "" {
		t.Fatalf("hit %+v", m)
	}
	// Hidden chats only on request.
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "发票", "include_hidden": true}); len(out.Messages) != 3 {
		t.Fatalf("include hidden: %+v", out)
	}
	// Truncation.
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "keyword", "max_chars": 50})
	if len(out.Messages) != 1 || !out.Messages[0].Truncated || len([]rune(out.Messages[0].Text)) != 51 ||
		!strings.HasSuffix(out.Messages[0].Text, "…") || !strings.Contains(out.Messages[0].Snippet, "keyword") {
		t.Fatalf("truncated: %+v", out)
	}
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "keyword"})
	if got := len([]rune(out.Messages[0].Text)); got != defaultMaxChars+1 {
		t.Fatalf("default max_chars: %d runes", got)
	}
	// Recalled and attachments.
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "msg 5"}) // also matches "msg 25"
	if len(out.Messages) != 2 || out.Messages[1].ID != f.msg[105] || !out.Messages[1].Recalled || !out.Messages[1].Self || out.Messages[0].Recalled {
		t.Fatalf("recalled: %+v", out)
	}
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "good.bin"})
	if len(out.Messages) != 1 || len(out.Messages[0].Attach) != 1 || out.Messages[0].Attach[0].ID != f.att["good"] ||
		out.Messages[0].Attach[0].Status != vault.MediaStored {
		t.Fatalf("attachment: %+v", out)
	}
	// Filters: chat by name, sender, times as ISO and unix, role.
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "发票", "chat": "WorkGroup"}); len(out.Messages) != 1 || out.Messages[0].Chat != "room1@chatroom" {
		t.Fatalf("chat: %+v", out)
	}
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "alice msg", "sender": "me", "limit": 100}); len(out.Messages) != 14 {
		t.Fatalf("sender me: %d", len(out.Messages))
	}
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "alice msg", "since": "2026-03-10T09:10:00", "until": base + 13*60})
	if len(out.Messages) != 3 {
		t.Fatalf("since/until: %+v", out)
	}
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "april", "until": "2026-04-05"}); len(out.Messages) != 1 {
		t.Fatalf("date-only until includes the day: %+v", out)
	}
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"role": "video", "include_hidden": true}); len(out.Messages) != 1 {
		t.Fatalf("role: %+v", out)
	}
	// Paging.
	out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "alice msg", "limit": 5})
	if len(out.Messages) != 5 || !out.HasMore || out.NextOffset != 5 {
		t.Fatalf("page: %+v", out)
	}
	// Errors.
	for _, args := range []map[string]any{
		{},
		{"query": "x", "since": "yesterday"},
		{"query": "x", "chat": "nobody"},
	} {
		callErr(t, cs, "search_messages", args)
	}
	if out = call[searchOut](t, cs, "search_messages", map[string]any{"query": "zzznothing"}); len(out.Messages) != 0 || out.Note == "" {
		t.Fatalf("no hits: %+v", out)
	}
}

func TestGetMessages(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)

	// Around an anchor, without naming the chat.
	out := call[getMessagesOut](t, cs, "get_messages", map[string]any{"around_message_id": f.msg[115], "before": 3, "after": 2})
	if out.Mode != "around" || out.Chat != "wxid_alice" || out.ChatName != "老张" || len(out.Messages) != 6 ||
		out.Messages[3].ID != f.msg[115] || out.Messages[0].ID != f.msg[112] || out.Messages[5].ID != f.msg[117] ||
		!out.HasEarlier || !out.HasLater {
		t.Fatalf("around: %+v", out)
	}
	if out.Messages[0].Self != (out.Messages[0].Sender == "me") {
		t.Fatalf("self: %+v", out.Messages[0])
	}
	// Recalled, attachments and data.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"around_message_id": f.msg[105], "before": 5, "after": 0, "include_data": true})
	if len(out.Messages) != 6 || out.HasEarlier || !out.HasLater {
		t.Fatalf("around start: %+v", out)
	}
	last := out.Messages[5]
	if !last.Recalled || out.Messages[0].Attach[0].ID != f.att["good"] || len(out.Messages[3].Attach) != 4 {
		t.Fatalf("recalled/attachments: %+v", out.Messages)
	}
	// Window capped at 100.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"around_message_id": f.msg[115], "before": 500, "after": 500})
	if len(out.Messages) != 31 {
		t.Fatalf("whole chat: %d", len(out.Messages))
	}
	// A month.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "老张", "month": "2026-04"})
	if out.Mode != "period" || len(out.Messages) != 1 || out.Messages[0].Text != "april note" || !out.HasEarlier || out.HasLater {
		t.Fatalf("month: %+v", out)
	}
	// since/until with paging.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "since": "2026-03-10", "until": "2026-03-10", "limit": 10})
	if len(out.Messages) != 10 || !out.HasLater || out.NextOffset != 10 || out.HasEarlier || out.Messages[0].ID != f.msg[100] {
		t.Fatalf("period page 1: %+v", out)
	}
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "since": "2026-03-10", "until": "2026-03-10", "limit": 10, "offset": 20})
	if len(out.Messages) != 10 || !out.HasLater || out.Messages[9].ID != f.msg[129] {
		t.Fatalf("period page 3: %+v", out) // the April message is still later
	}
	// Latest, oldest first, with truncation.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "limit": 11, "max_chars": 10})
	if out.Mode != "latest" || len(out.Messages) != 11 || out.Messages[10].Text != "april note" || out.Messages[0].ID != f.msg[120] ||
		!out.Messages[0].Truncated || !out.HasEarlier || out.HasLater || out.NextOffset != 11 {
		t.Fatalf("latest: %+v", out)
	}
	if out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "limit": 1000}); len(out.Messages) != 31 {
		t.Fatalf("latest all: %d", len(out.Messages))
	}
	// Group senders are named.
	out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "room1@chatroom", "source_id": f.src.ID})
	if len(out.Messages) != 3 || out.Messages[0].SenderName != "BobNick" || out.Messages[2].SenderName != "老张" || out.ChatKind != "group" {
		t.Fatalf("group: %+v", out)
	}
	// Hidden chats only on request.
	if msg := callErr(t, cs, "get_messages", map[string]any{"chat": "wxid_secret"}); !strings.Contains(msg, "hidden") {
		t.Fatalf("hidden: %s", msg)
	}
	if out = call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_secret", "include_hidden": true}); len(out.Messages) != 1 {
		t.Fatalf("include hidden: %+v", out)
	}
	// Errors.
	for _, args := range []map[string]any{
		{},
		{"chat": "nobody"},
		{"chat": "wxid_alice", "month": "2026-04", "since": "2026-01-01"},
		{"around_message_id": f.msg[115], "month": "2026-03"},
		{"chat": "wxid_alice", "before": 3},
		{"chat": "wxid_alice", "month": "April"},
		{"around_message_id": 999999},
		{"around_message_id": f.msg[115], "chat": "WorkGroup"},
		{"around_message_id": f.msg[115], "source_id": f.src2.ID},
	} {
		callErr(t, cs, "get_messages", args)
	}
}

func TestGetAttachmentPaths(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)

	out := call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"attachment_id": f.att["good"]})
	want, err := filepath.EvalSymlinks(f.files["good"])
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Attachments) != 1 || out.Attachments[0].LocalPath != want || out.Attachments[0].PathNote != "" ||
		out.Attachments[0].ChatName != "老张" || out.Attachments[0].Status != vault.MediaStored || out.Attachments[0].Time == "" {
		t.Fatalf("good: %+v", out)
	}
	for _, label := range []string{"dotdot", "escape", "symlink", "symdir", "abs", "dir", "gone", "pending"} {
		out := call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"attachment_id": f.att[label]})
		if len(out.Attachments) != 1 || out.Attachments[0].LocalPath != "" || out.Attachments[0].PathNote == "" {
			t.Errorf("%s: %+v", label, out)
		}
	}
	// By message, all roles or one.
	out = call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"message_id": f.msg[103]})
	if len(out.Attachments) != 4 {
		t.Fatalf("by message: %+v", out)
	}
	out = call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"message_id": f.msg[103], "role": "video"})
	if len(out.Attachments) != 1 || out.Attachments[0].ID != f.att["dir"] {
		t.Fatalf("by role: %+v", out)
	}
	// Hidden chats only on request.
	callErr(t, cs, "get_attachment", map[string]any{"attachment_id": f.att["hidden"]})
	if out = call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"attachment_id": f.att["hidden"], "include_hidden": true}); out.Attachments[0].LocalPath != want {
		t.Fatalf("hidden: %+v", out)
	}
	callErr(t, cs, "get_attachment", map[string]any{})
	callErr(t, cs, "get_attachment", map[string]any{"attachment_id": 999999})
	callErr(t, cs, "get_attachment", map[string]any{"attachment_id": f.att["good"], "message_id": f.msg[100]})
}

func TestLocalPathRules(t *testing.T) {
	f := seed(t)
	s, _ := connect(t, f.dir)
	for _, c := range []struct {
		status, rel string
		ok          bool
	}{
		{vault.MediaStored, strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(f.files["good"], f.dir)), "/"), true},
		{vault.MediaPending, "media/x", false},
		{vault.MediaStored, "", false},
		{vault.MediaStored, "media", false},
		{vault.MediaStored, "media/", false},
		{vault.MediaStored, "media/..", false},
		{vault.MediaStored, "media/../media/../vault.sqlite", false},
		{vault.MediaStored, "../../../../../../etc/passwd", false},
		{vault.MediaStored, "/etc/passwd", false},
		{vault.MediaStored, "sources/wechat/acct/keys.json", false},
		{vault.MediaStored, "media/cd/link.pdf", false},
		{vault.MediaStored, "media/ee/secret.txt", false},
		{vault.MediaStored, "media/dd", false},
		{vault.MediaStored, "media/a\x00b", false},
	} {
		p, note := s.localPath(c.status, c.rel)
		if (p != "") != c.ok || (note == "") != c.ok {
			t.Errorf("localPath(%q, %q) = %q, %q", c.status, c.rel, p, note)
		}
	}
	if !within("/a/media", "/a/media/x") || within("/a/media", "/a/media") || within("/a/media", "/a/mediax/y") ||
		within("/a/media", "/a/media/../b") || within("/a/media", "/a") {
		t.Fatal("within")
	}
}

func TestResources(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	ctx := context.Background()
	read := func(uri string) *sdk.ResourceContents {
		t.Helper()
		res, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: uri})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("%s: %v %+v", uri, err, res)
		}
		return res.Contents[0]
	}
	ov := read(uriOverview)
	for _, want := range []string{"2 accounts, 4 chats, 36 messages", "| 1 | wechat | acct |", "| group | 1 |", "files archived"} {
		if !strings.Contains(ov.Text, want) {
			t.Errorf("overview lacks %q:\n%s", want, ov.Text)
		}
	}
	src := read(uriSources)
	var body struct{ Sources []sourceOut }
	if err := json.Unmarshal([]byte(src.Text), &body); err != nil || len(body.Sources) != 2 || src.MIMEType != "application/json" {
		t.Fatalf("sources: %v %s", err, src.Text)
	}
	g := read(uriGuide)
	for _, want := range []string{"find_contacts", "v_messages", "[recalled]", "sources/"} {
		if !strings.Contains(g.Text, want) {
			t.Errorf("guide lacks %q", want)
		}
	}
	if _, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "chatvault://../vault.sqlite"}); err == nil {
		t.Fatal("read an unknown resource")
	}
	if _, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: "file://" + filepath.Join(f.dir, "vault.sqlite")}); err == nil {
		t.Fatal("read a file resource")
	}
}

func TestPrompts(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	ctx := context.Background()
	for _, c := range []struct {
		name string
		args map[string]string
		want []string
	}{
		{"summarize_chat", map[string]string{"chat": "WorkGroup", "period": "2026-03", "focus": "budget"}, []string{`"WorkGroup"`, "2026-03", "budget", "get_messages"}},
		{"find_decision", map[string]string{"topic": "office move", "since": "2026-01-01"}, []string{"office move", "search_messages", "around_message_id", "2026-01-01"}},
		{"person_brief", map[string]string{"person": "老张"}, []string{"老张", "find_contacts", "shared_groups"}},
		{"find_files", map[string]string{"query": "contract", "type": "file"}, []string{"contract", "get_attachment", `role "file"`}},
		{"find_files", nil, []string{"file attachments"}},
	} {
		res, err := cs.GetPrompt(ctx, &sdk.GetPromptParams{Name: c.name, Arguments: c.args})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		text := res.Messages[0].Content.(*sdk.TextContent).Text
		for _, w := range append(c.want, "[recalled]") {
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q:\n%s", c.name, w, text)
			}
		}
	}
	for _, name := range []string{"summarize_chat", "find_decision", "person_brief"} {
		if _, err := cs.GetPrompt(ctx, &sdk.GetPromptParams{Name: name}); err == nil {
			t.Errorf("%s without its required argument succeeded", name)
		}
	}
}

func TestReadOnly(t *testing.T) {
	f := seed(t)
	narrowScope(t, f)
	seedContent(t, f)
	db := filepath.Join(f.dir, "vault.sqlite")
	mediaBefore := hashFile(t, f.files["png"])
	before, dirBefore := hashFile(t, db), entries(t, f.dir)
	s, cs := connect(t, f.dir)

	// Exercise every tool, resource and prompt.
	call[listSourcesOut](t, cs, "list_sources", nil)
	call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "a"})
	call[listChatsOut](t, cs, "list_chats", map[string]any{"include_hidden": true})
	call[searchOut](t, cs, "search_messages", map[string]any{"query": "发票", "include_hidden": true})
	call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "wxid_alice", "include_data": true})
	call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"message_id": f.msg[103]})
	// ... and every new option: scope, periods, sorting, file content.
	call[listChatsOut](t, cs, "list_chats", map[string]any{"since": "2026-03", "until": "2026-04", "sort": "messages", "include_hidden": true})
	call[listChatsOut](t, cs, "list_chats", map[string]any{"out_of_scope_only": true})
	call[searchOut](t, cs, "search_messages", map[string]any{"query": "budget", "chat": "room1@chatroom"})
	call[getMessagesOut](t, cs, "get_messages", map[string]any{"chat": "room1@chatroom", "since": "2026-03-10"})
	call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"message_id": f.msg[120], "include_content": true})
	call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"attachment_id": f.att["text"], "include_content": true})
	call[getAttachmentOut](t, cs, "get_attachment", map[string]any{"attachment_id": f.att["evilpng"], "include_content": true})
	for _, uri := range []string{uriOverview, uriSources, uriGuide} {
		if _, err := cs.ReadResource(context.Background(), &sdk.ReadResourceParams{URI: uri}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cs.GetPrompt(context.Background(), &sdk.GetPromptParams{Name: "person_brief", Arguments: map[string]string{"person": "x"}}); err != nil {
		t.Fatal(err)
	}

	// The connection itself refuses writes.
	for _, stmt := range []string{
		"INSERT INTO sources (platform, account) VALUES ('x', 'y')",
		"UPDATE parsed SET recalled = 0",
		"DELETE FROM messages",
		"CREATE TABLE evil (x)",
		"PRAGMA user_version = 99",
	} {
		if _, err := s.v.DB.Exec(stmt); err == nil {
			t.Errorf("%s succeeded on the server's connection", stmt)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if after := hashFile(t, db); after != before {
		t.Fatal("vault.sqlite changed")
	}
	if after := hashFile(t, f.files["png"]); after != mediaBefore {
		t.Fatal("an embedded media file changed")
	}
	if dirAfter := entries(t, f.dir); !slices.Equal(dirAfter, dirBefore) {
		t.Fatalf("vault directory changed: %v -> %v", dirBefore, dirAfter)
	}
	for _, d := range []string{"cache", "sources", "export"} {
		if _, err := os.Stat(filepath.Join(f.dir, d)); err == nil {
			t.Errorf("%s/ was created", d)
		}
	}
}

func TestParseTime(t *testing.T) {
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.Local)
	for _, c := range []struct {
		in    any
		upper bool
		want  int64
	}{
		{nil, false, 0},
		{"", true, 0},
		{float64(1700000000), false, 1700000000},
		{float64(1700000000123), false, 1700000000},
		{"1700000000", false, 1700000000},
		{"2026-03-10", false, day.Unix()},
		{"2026-03-10", true, day.AddDate(0, 0, 1).Unix()},
		{"2026-03", true, day.AddDate(0, 1, -9).Unix()},
		{"2026", false, time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local).Unix()},
		{"2026-03-10T09:00:00+08:00", false, time.Date(2026, 3, 10, 1, 0, 0, 0, time.UTC).Unix()},
		{"2026-03-10T09:00:00Z", true, time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC).Unix()},
		{"2026-03-10 09:30", false, day.Add(9*time.Hour + 30*time.Minute).Unix()},
	} {
		got, err := parseTime(c.in, c.upper)
		if err != nil || got != c.want {
			t.Errorf("parseTime(%v, %v) = %d, %v; want %d", c.in, c.upper, got, err, c.want)
		}
	}
	for _, bad := range []any{"tomorrow", "2026-13-01", float64(-1), true} {
		if _, err := parseTime(bad, false); err == nil {
			t.Errorf("parseTime(%v) succeeded", bad)
		}
	}
	if s, cut := clip("你好世界", 2); s != "你好…" || !cut {
		t.Fatalf("clip %q", s)
	}
	if s, cut := clip("abc", 3); s != "abc" || cut {
		t.Fatalf("clip %q", s)
	}
}
