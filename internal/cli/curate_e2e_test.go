package cli

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/export"
	vaultmcp "github.com/soundadam/chatvault/internal/mcp"
	"github.com/soundadam/chatvault/internal/tui"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
)

// e2eMsg is a text message of chat sent by sender at t.
func e2eMsg(id int64, t time.Time, sender, text string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 1, Time: t.Unix(), Sender: sender, Content: []byte(text)}
}

// e2eFile is a file message, as WeChat stores one.
func e2eFile(id int64, t time.Time, sender, name string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 49 | (6 << 32), Time: t.Unix(), Sender: sender,
		Content: []byte("<msg><appmsg><title>" + name + "</title><type>6</type></appmsg></msg>")}
}

// e2eCount is how many messages the vault stores of chat.
func e2eCount(t *testing.T, v *vault.Vault, chat string) int {
	t.Helper()
	var n int
	if err := v.DB.QueryRow("SELECT count(*) FROM messages WHERE chat = ?", chat).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// e2eCounts checks the messages stored per chat.
func e2eCounts(t *testing.T, v *vault.Vault, step string, want map[string]int) {
	t.Helper()
	for chat, n := range want {
		if got := e2eCount(t, v, chat); got != n {
			t.Errorf("%s: %s has %d messages, want %d", step, chat, got, n)
		}
	}
}

// e2eSync syncs acct1 from the TUI, as C or s does with that account
// chosen, and waits for it. The account is always named, so the sync never
// discovers this machine's own archives.
func e2eSync(t *testing.T, m *tui.TestModel, catalog bool) {
	t.Helper()
	m.Sync("wechat", e2eAccount, catalog)
	if m.Syncing() {
		t.Fatal("the sync did not finish")
	}
	if strings.HasPrefix(m.Status(), "sync: ") {
		t.Fatalf("sync failed: %s", m.Status())
	}
}

// e2eCall calls an MCP tool that must succeed and decodes its result.
func e2eCall[T any](t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s(%v): %v", name, args, err)
	}
	if res.IsError {
		t.Fatalf("%s(%v): tool error: %+v", name, args, res.Content)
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

// e2eFiles is the text of every file below dir, by path.
func e2eFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[p] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// e2eHas reports which files hold s.
func e2eHas(files map[string]string, s string) []string {
	var out []string
	for p, text := range files {
		if strings.Contains(text, s) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// TestCurateE2E walks the curated lifecycle end to end on a scratch vault:
// catalog → curated preset → curation on the desk → scoped syncs → MCP and
// every screen showing the active set, the cold archive on request → copy,
// one-off and saved exports → doctor and backup.
func TestCurateE2E(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	oct := func(day, hour int) time.Time { return time.Date(2026, 10, day, hour, 0, 0, 0, time.Local) }

	d := &e2eDriver{
		dbs: map[string]map[string][]vault.Message{"a.db": {
			"wxid_alice": {
				e2eMsg(101, oct(1, 9), "wxid_alice", "hello alice one"),
				e2eMsg(102, oct(1, 10), "wxid_me", "hello alice two"),
				e2eFile(103, oct(2, 9), "wxid_alice", "report.pdf"),
			},
			"wxid_bob": {
				e2eMsg(201, oct(3, 9), "wxid_bob", "bob sends the invoice"),
				e2eMsg(202, oct(3, 10), "wxid_me", "bob hi"),
				e2eFile(203, oct(4, 9), "wxid_bob", "bob.pdf"),
			},
			"team@chatroom": {
				e2eMsg(301, oct(5, 9), "wxid_alice", "team standup notes"),
				e2eMsg(302, oct(5, 10), "wxid_bob", "team lunch plan"),
			},
			"club@chatroom": {
				e2eMsg(401, oct(6, 9), "wxid_carol", "club meets friday"),
			},
		}},
		contacts: []vault.UpstreamContact{
			{Username: "wxid_alice", Nickname: "AliceNick", Raw: map[string]any{"n": "AliceNick"}},
			{Username: "wxid_bob", Nickname: "BobNick", Raw: map[string]any{"n": "BobNick"}},
			{Username: "team@chatroom", Nickname: "Team", Raw: map[string]any{"n": "Team"}},
			{Username: "club@chatroom", Nickname: "Club", Raw: map[string]any{"n": "Club"}},
		},
	}
	e2eRegister(t, d)
	all := []string{"wxid_alice", "wxid_bob", "team@chatroom", "club@chatroom"}

	// 1. Catalog ingest: the chat list and contacts, no messages.
	if code, out, errOut := runCLI(dir, "", "sync", "--catalog", "--platform", "wechat", "--account", e2eAccount); code != 0 {
		t.Fatalf("sync --catalog failed (%d): %s%s", code, out, errOut)
	}
	v := openVault(t, dir)
	srcs, err := v.Sources(ctx)
	if err != nil || len(srcs) != 1 {
		t.Fatalf("sources after the catalog: %+v, %v", srcs, err)
	}
	src := srcs[0]
	if src.Platform != "wechat" || src.Account != e2eAccount {
		t.Fatalf("catalog source: %+v", src)
	}
	e2eCounts(t, v, "catalog", map[string]int{"wxid_alice": 0, "wxid_bob": 0, "team@chatroom": 0, "club@chatroom": 0})
	sc, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, c := range sc {
		listed = append(listed, c.Chat.Chat)
	}
	slices.Sort(listed)
	if want := slices.Sorted(slices.Values(all)); !slices.Equal(listed, want) {
		t.Fatalf("catalog lists %v, want %v", listed, want)
	}

	// 2. The curated preset, from the desk (the shell opens on Curate).
	m := e2eModel(t, ctx, v)
	if m.Screen() != 1 {
		t.Fatalf("the shell opened on screen %d, want 1 Curate", m.Screen())
	}
	desk := m.Desk()
	if desk.Source.ID != src.ID || len(desk.Chats) != len(all) {
		t.Fatalf("desk: source %d, %d chats", desk.Source.ID, len(desk.Chats))
	}
	if desk.Curated {
		t.Fatal("a new account starts on the curated preset already")
	}
	// P cycles manual → direct all → all chats; a new account is on none
	// of them or on all chats, so at most two presses reach direct all.
	for range 2 {
		if !m.Desk().Curated {
			m.Keys("P")
		}
	}
	ss, err := v.SyncScope(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss.Mode != vault.ScopeSelected || !m.Desk().Curated || !strings.Contains(m.Status(), "preset direct all") {
		t.Fatalf("P: mode %q, status %q", ss.Mode, m.Status())
	}

	// The first sync stores the direct chats only: groups wait to be picked.
	e2eSync(t, m, false)
	e2eCounts(t, v, "sync 1", map[string]int{"wxid_alice": 3, "wxid_bob": 3, "team@chatroom": 0, "club@chatroom": 0})

	// Archive the two attachments, as a media sync would.
	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	stored := 0
	for _, c := range cands {
		name := map[string]string{"wxid_alice": "report.pdf", "wxid_bob": "bob.pdf"}[c.Chat]
		if name == "" {
			continue
		}
		sha, rel, size, err := v.StoreMediaBytes([]byte("%PDF "+name), "pdf")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: c.MessageID, SourceID: src.ID, Role: "file", Variant: "orig",
			Status: vault.MediaStored, SHA256: sha, Ext: "pdf", Filename: name, Size: size, RelPath: rel}}); err != nil {
			t.Fatal(err)
		}
		stored++
	}
	if stored != 2 {
		t.Fatalf("archived %d attachments, want 2 (candidates %+v)", stored, cands)
	}

	// 3. Curate: exclude a direct chat, include a group, name and tag one.
	m.DeskReload()
	m.DeskSelect("wxid_bob")
	m.Keys("x")
	if !strings.Contains(m.Status(), "turned off 1 chat") || !strings.Contains(m.Status(), "3 local messages kept") {
		t.Errorf("x: status %q", m.Status())
	}
	m.DeskSelect("team@chatroom")
	m.Keys("i")
	if !strings.Contains(m.Status(), "turned on 1 chat") || !strings.Contains(m.Status(), "1 to sync (press s)") {
		t.Errorf("i: status %q", m.Status())
	}
	m.DeskSelect("wxid_alice")
	m.Keys("a")
	if m.Desk().EditFor != "alias" || !m.Typing() {
		t.Fatal("a did not start the alias edit")
	}
	m.Press(e2eCtrl('u')) // clear the prefilled name
	m.Type("Ally")
	m.Keys("enter")
	if !strings.Contains(m.Status(), "saved for") {
		t.Errorf("alias: status %q", m.Status())
	}
	m.DeskSelect("wxid_alice")
	m.Keys("t")
	m.Press(e2eCtrl('u'))
	m.Type("work, vip")
	m.Keys("enter")
	m.DeskSelect("wxid_alice")
	m.Keys("N")
	m.Press(e2eCtrl('u'))
	m.Type("met at conf")
	m.Keys("enter")
	if m.Typing() {
		t.Fatal("an edit is still open")
	}
	if ss, err = v.SyncScope(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if !ss.Exclude["wxid_bob"] || !ss.Include["team@chatroom"] || ss.Mode != vault.ScopeSelected {
		t.Fatalf("scope after the desk: %+v", ss)
	}
	alice := m.Desk().Chat("wxid_alice")
	if alice == nil || alice.Alias != "Ally" || strings.Join(alice.Tags, ",") != "work,vip" || alice.Note != "met at conf" {
		t.Fatalf("alice after the edits: %+v", alice)
	}
	for _, c := range []struct {
		chat string
		in   bool
	}{{"wxid_alice", true}, {"wxid_bob", false}, {"team@chatroom", true}, {"club@chatroom", false}} {
		if got := m.Desk().Chat(c.chat); got == nil || got.InScope != c.in {
			t.Errorf("%s: in scope %+v, want %v", c.chat, got, c.in)
		}
	}
	chats, err := v.Chats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if c.Hidden {
			t.Errorf("curation hid %s", c.Chat)
		}
	}

	// 4. The second sync backfills the included group and stores nothing
	// new of the excluded chat; what it had stays.
	d.add("b.db", "wxid_bob", e2eMsg(204, oct(7, 9), "wxid_bob", "bob after the exclusion"))
	e2eSync(t, m, false)
	e2eCounts(t, v, "sync 2", map[string]int{"wxid_alice": 3, "wxid_bob": 3, "team@chatroom": 2, "club@chatroom": 0})
	keys, err := v.CuratedChatKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantKeys := map[vault.PrefID]bool{{SourceID: src.ID, Chat: "wxid_alice"}: true, {SourceID: src.ID, Chat: "team@chatroom"}: true}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("curated set %v, want %v", keys, wantKeys)
	}
	if n, err := v.PendingBackfill(ctx, src.ID); err != nil || n != 0 {
		t.Fatalf("backfill left after sync 2: %d, %v", n, err)
	}

	// 5. MCP: the active set by default, the cold archive on request.
	t.Run("mcp", func(t *testing.T) {
		srv, err := vaultmcp.Open(dir, vaultmcp.Options{Version: "test"})
		if err != nil {
			t.Fatal(err)
		}
		st, ct := sdk.NewInMemoryTransports()
		ssn, err := srv.MCP().Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			cs.Close()
			ssn.Wait()
			srv.Close()
		}()

		type chat struct {
			Chat         string   `json:"chat"`
			Alias        string   `json:"alias"`
			Tags         []string `json:"tags"`
			Note         string   `json:"note"`
			MessageCount int      `json:"message_count"`
			InScope      bool     `json:"in_scope"`
		}
		type chatList struct {
			Chats []chat `json:"chats"`
		}
		byChat := func(l chatList) map[string]chat {
			out := map[string]chat{}
			for _, c := range l.Chats {
				out[c.Chat] = c
			}
			return out
		}
		def := byChat(e2eCall[chatList](t, cs, "list_chats", map[string]any{}))
		if len(def) != 2 || !def["wxid_alice"].InScope || !def["team@chatroom"].InScope {
			t.Fatalf("list_chats lists %+v, want alice and team", def)
		}
		if a := def["wxid_alice"]; a.Alias != "Ally" || strings.Join(a.Tags, ",") != "work,vip" || a.Note != "met at conf" || a.MessageCount != 3 {
			t.Errorf("list_chats alice: %+v", a)
		}
		cold := byChat(e2eCall[chatList](t, cs, "list_chats", map[string]any{"include_out_of_scope": true}))
		if b, ok := cold["wxid_bob"]; !ok || b.InScope || b.MessageCount != 3 {
			t.Errorf("list_chats with the cold archive: bob %+v (%v)", b, ok)
		}
		if _, ok := cold["wxid_alice"]; !ok {
			t.Errorf("list_chats with the cold archive lost alice: %+v", cold)
		}

		type search struct {
			Messages []struct {
				Chat string `json:"chat"`
				Text string `json:"text"`
			} `json:"messages"`
			Note string `json:"note"`
		}
		got := e2eCall[search](t, cs, "search_messages", map[string]any{"query": "invoice"})
		if len(got.Messages) != 0 || !strings.Contains(got.Note, "include_out_of_scope") {
			t.Errorf("search_messages invoice reached the cold archive by default: %+v", got)
		}
		got = e2eCall[search](t, cs, "search_messages", map[string]any{"query": "invoice", "include_out_of_scope": true})
		if len(got.Messages) != 1 || got.Messages[0].Chat != "wxid_bob" || !strings.Contains(got.Messages[0].Text, "invoice") {
			t.Errorf("search_messages invoice with the cold archive: %+v", got)
		}
		got = e2eCall[search](t, cs, "search_messages", map[string]any{"query": "standup"})
		if len(got.Messages) != 1 || got.Messages[0].Chat != "team@chatroom" {
			t.Errorf("search_messages standup (backfilled group): %+v", got)
		}

		type sources struct {
			Sources []struct {
				Mode   string `json:"sync_scope_mode"`
				Excl   int    `json:"excluded_chats"`
				Active int    `json:"active_chats"`
				Cold   int    `json:"cold_archive_chats"`
			} `json:"sources"`
		}
		ls := e2eCall[sources](t, cs, "list_sources", map[string]any{})
		if len(ls.Sources) != 1 || ls.Sources[0].Mode != vault.ScopeSelected || ls.Sources[0].Active != 2 || ls.Sources[0].Cold < 1 {
			t.Errorf("list_sources: %+v", ls)
		}
	})

	// 6. Chats, Contacts, Media and Search: the active set; V adds the cold archive.
	t.Run("chats", func(t *testing.T) {
		m.Keys("2")
		if m.Screen() != 2 {
			t.Fatalf("2 opened screen %d", m.Screen())
		}
		shown, _ := m.Chats()
		if !slices.Contains(shown, "wxid_alice") || !slices.Contains(shown, "team@chatroom") || slices.Contains(shown, "wxid_bob") {
			t.Fatalf("curated Chats: %v", shown)
		}
		m.Keys("V")
		shown, paused := m.Chats()
		if !paused || !slices.Contains(shown, "wxid_bob") || !strings.Contains(m.Status(), "including paused") {
			t.Fatalf("V: paused %v, chats %v, status %q", paused, shown, m.Status())
		}
		if title := strings.Split(m.Text(), "\n")[kit.NavHeight]; !strings.Contains(title, "+paused") {
			t.Errorf("V: panel title %q", title)
		}
		m.Keys("V")
		if shown, paused = m.Chats(); paused || slices.Contains(shown, "wxid_bob") {
			t.Fatalf("V again: paused %v, chats %v", paused, shown)
		}
	})
	t.Run("contacts", func(t *testing.T) {
		m.Keys("3")
		if got, _ := m.Contacts(); !slices.Contains(got, "wxid_alice") || slices.Contains(got, "wxid_bob") {
			t.Fatalf("curated Contacts: %v", got)
		}
		m.Keys("V")
		if got, paused := m.Contacts(); !paused || !slices.Contains(got, "wxid_bob") || !strings.Contains(m.Text(), "V hide paused") {
			t.Fatalf("V: paused %v, contacts %v\n%s", paused, got, m.Text())
		}
		m.Keys("V")
		if got, paused := m.Contacts(); paused || slices.Contains(got, "wxid_bob") {
			t.Fatalf("V again: paused %v, contacts %v", paused, got)
		}
	})
	t.Run("media", func(t *testing.T) {
		m.Keys("4")
		if got, _ := m.MediaChats(); !slices.Equal(got, []string{"wxid_alice"}) {
			t.Fatalf("curated Media: %v", got)
		}
		m.Keys("V")
		if got, paused := m.MediaChats(); !paused || !slices.Equal(got, []string{"wxid_alice", "wxid_bob"}) {
			t.Fatalf("V: paused %v, media %v", paused, got)
		}
		m.Keys("V")
		if got, paused := m.MediaChats(); paused || len(got) != 1 {
			t.Fatalf("V again: paused %v, media %v", paused, got)
		}
	})
	t.Run("search", func(t *testing.T) {
		m.Keys("5")
		m.Type("invoice")
		if got := m.Search(); len(got.Hits) != 0 || !got.PausedOnly {
			t.Fatalf("curated search: %+v", got)
		}
		m.Keys("esc")
		m.Keys("V")
		if got := m.Search(); !got.Paused || len(got.Hits) != 1 || got.Hits[0].Chat != "wxid_bob" {
			t.Fatalf("V: %+v", got)
		}
		m.Keys("V")
		if got := m.Search(); got.Paused || len(got.Hits) != 0 {
			t.Fatalf("V again: %+v", got)
		}
	})

	// 7. The reader's y copies the month shown.
	t.Run("copy", func(t *testing.T) {
		m.Keys("2")
		m.SelectChat("wxid_alice")
		m.Keys("enter")
		if reading, months := m.Reading(); !reading || months == 0 {
			t.Fatalf("alice not open: reading %v, %d months", reading, months)
		}
		cmd := m.Send(tui.TestKey("y"))
		if cmd == nil {
			t.Fatal("y gave no command")
		}
		batch, ok := cmd().(tea.BatchMsg)
		if !ok || len(batch) != 2 {
			t.Fatalf("y: %T", batch)
		}
		clip := reflect.ValueOf(batch[0]())
		if clip.Kind() != reflect.String || !strings.Contains(clip.String(), "hello alice one") || !strings.Contains(clip.String(), "hello alice two") {
			t.Fatalf("clipboard: %v", clip)
		}
		m.Drive(m.Send(batch[1]()))
		if want := "copied 3 messages (2026-10) to clipboard"; m.Status() != want {
			t.Errorf("status %q, want %q", m.Status(), want)
		}
		m.Keys("esc")
	})

	// 8. The export drawer: a one-off export of the picked chat, then a
	// saved curated target that every sync keeps up to date.
	t.Run("export", func(t *testing.T) {
		m.Keys("1")
		if m.Screen() != 1 {
			t.Fatalf("1 opened screen %d", m.Screen())
		}
		// Search for alice, then ctrl+a picks what is listed.
		m.Keys("/")
		m.Type("alice")
		m.Keys("enter")
		m.Press(e2eCtrl('a'))
		if got := m.Desk().Picked; !slices.Equal(got, []string{"wxid_alice"}) {
			t.Fatalf("ctrl+a picked %v", got)
		}
		m.Keys("E")
		if xd := m.Export(); !xd.Open || xd.Scope != "picked" {
			t.Fatalf("E: drawer %+v", xd)
		}
		m.Keys("enter")
		xd := m.Export()
		if xd.OutDir == "" || !strings.Contains(m.Status(), "wrote") {
			t.Fatalf("enter: status %q, note %q", m.Status(), xd.Note)
		}
		files := e2eFiles(t, xd.OutDir)
		if len(e2eHas(files, "hello alice one")) == 0 || len(e2eHas(files, "team standup")) != 0 {
			t.Fatalf("one-off export of alice: %v", files)
		}

		if !xd.OnScope {
			t.Fatal("the drawer's cursor is not on the scope")
		}
		for range xd.Scopes {
			if m.Export().Scope == "curated" {
				break
			}
			m.Press(tea.KeyPressMsg{Code: tea.KeyRight})
		}
		if got := m.Export(); got.Scope != "curated" {
			t.Fatalf("curated not reached in %d scopes: on %s", got.Scopes, got.Scope)
		}
		m.Keys("S")
		if !strings.Contains(m.Status(), "every sync") {
			t.Fatalf("S: status %q, note %q", m.Status(), m.Export().Note)
		}
		m.Keys("esc")
		if m.Export().Open {
			t.Fatal("esc left the drawer open")
		}
		ts, err := export.Targets(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		if len(ts) != 1 || !ts[0].Config.CuratedOnly || ts[0].Config.Chats != nil || ts[0].Config.Hidden {
			t.Fatalf("saved targets: %+v", ts)
		}
		target := ts[0].Dir

		// A new month of alice and a new message of the cold chat: the
		// next sync exports the first and leaves the second out.
		nov := time.Date(2026, 11, 2, 9, 0, 0, 0, time.Local)
		d.add("c.db", "wxid_alice", e2eMsg(105, nov, "wxid_alice", "alice in november"))
		d.add("c.db", "wxid_bob", e2eMsg(205, nov, "wxid_bob", "bob in november"))
		e2eSync(t, m, false)
		e2eCounts(t, v, "sync 3", map[string]int{"wxid_alice": 4, "wxid_bob": 3, "team@chatroom": 2, "club@chatroom": 0})
		files = e2eFiles(t, target)
		for _, want := range []string{"alice in november", "hello alice one", "team standup"} {
			if len(e2eHas(files, want)) == 0 {
				t.Errorf("target %s lacks %q: %v", target, want, files)
			}
		}
		for _, out := range []string{"invoice", "bob hi", "club meets"} {
			if got := e2eHas(files, out); len(got) != 0 {
				t.Errorf("target holds the cold %q in %v", out, got)
			}
		}

		// Incremental: a sync with nothing new leaves the files as they are.
		stamp := map[string]time.Time{}
		for p := range files {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			stamp[p] = fi.ModTime()
		}
		e2eSync(t, m, false)
		for p, mt := range stamp {
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatalf("a sync with nothing new removed %s: %v", p, err)
			}
			if !fi.ModTime().Equal(mt) {
				t.Errorf("a sync with nothing new rewrote %s", p)
			}
		}
	})

	// 9. doctor and backup on the curated vault.
	t.Run("doctor and backup", func(t *testing.T) {
		code, out, errOut := runCLI(dir, "", "doctor", "--json")
		var rep doctorJSON
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("doctor --json (%d): %v\n%s%s", code, err, out, errOut)
		}
		if rep.Status == "fail" || code != 0 {
			t.Fatalf("doctor (%d): %+v\n%s", code, rep, errOut)
		}
		var total int64
		if err := v.DB.QueryRow("SELECT count(*) FROM messages").Scan(&total); err != nil {
			t.Fatal(err)
		}
		if n := rep.Counts["messages"]; n != total || total != 9 {
			t.Errorf("doctor counts %d messages, the vault has %d", n, total)
		}

		drive := t.TempDir()
		mustRun(t, dir, "", "backup", "add", "usb", "--dir", filepath.Join(drive, "usb"), "--plain", "--include-media")
		mustRun(t, dir, "", "backup")
		if out := mustRun(t, dir, "", "backup", "verify", "usb"); !strings.Contains(out, "is intact") {
			t.Fatalf("backup verify:\n%s", out)
		}
	})
}
