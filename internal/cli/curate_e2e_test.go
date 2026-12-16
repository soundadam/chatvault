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

	appkit "github.com/soundadam/appkit/go"
	"github.com/soundadam/chatvault/internal/export"
	vaultmcp "github.com/soundadam/chatvault/internal/mcp"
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
func e2eSync(t *testing.T, m *uiModel, catalog bool) {
	t.Helper()
	e2eDrive(m, m.startSyncFor("wechat", e2eAccount, catalog))
	if m.syncing {
		t.Fatal("the sync did not finish")
	}
	if strings.HasPrefix(m.status, "sync: ") {
		t.Fatalf("sync failed: %s", m.status)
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
	fastSearch(t)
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
	app := &App{Identity: appkit.App{Name: "chatvault", Version: "test"}}
	m := newUIModel(ctx, app, v)
	resize(m, 120, 30)
	e2eDrive(m, m.Init())
	if m.active != scrCurate {
		t.Fatalf("the shell opened on screen %d, want Curate", m.active)
	}
	s := m.curate()
	if !s.has() || s.src.ID != src.ID || len(s.chats) != len(all) {
		t.Fatalf("desk: has %v, source %d, %d chats", s.has(), s.src.ID, len(s.chats))
	}
	if s.curatedPreset() {
		t.Fatalf("a new account starts on the curated preset already: %+v", s.ss)
	}
	// P cycles manual → direct all → all chats; a new account is on none
	// of them or on all chats, so at most two presses reach direct all.
	for range 2 {
		if !s.curatedPreset() {
			e2eKeys(m, "P")
		}
	}
	ss, err := v.SyncScope(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ss.Mode != vault.ScopeSelected || !s.curatedPreset() || !strings.Contains(m.status, "preset direct all") {
		t.Fatalf("P: mode %q, status %q", ss.Mode, m.status)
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
	e2eDrive(m, s.reload(m))
	curateCursorTo(t, m, s, "wxid_bob")
	e2eKeys(m, "x")
	if !strings.Contains(m.status, "turned off 1 chat") || !strings.Contains(m.status, "3 local messages kept") {
		t.Errorf("x: status %q", m.status)
	}
	curateCursorTo(t, m, s, "team@chatroom")
	e2eKeys(m, "i")
	if !strings.Contains(m.status, "turned on 1 chat") || !strings.Contains(m.status, "1 to sync (press s)") {
		t.Errorf("i: status %q", m.status)
	}
	curateCursorTo(t, m, s, "wxid_alice")
	e2eKeys(m, "a")
	if s.editFor != "alias" || !m.typing() {
		t.Fatal("a did not start the alias edit")
	}
	e2ePress(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}) // clear the prefilled name
	e2eType(m, "Ally")
	e2eKeys(m, "enter")
	if !strings.Contains(m.status, "saved for") {
		t.Errorf("alias: status %q", m.status)
	}
	curateCursorTo(t, m, s, "wxid_alice")
	e2eKeys(m, "t")
	e2ePress(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	e2eType(m, "work, vip")
	e2eKeys(m, "enter")
	curateCursorTo(t, m, s, "wxid_alice")
	e2eKeys(m, "N")
	e2ePress(m, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	e2eType(m, "met at conf")
	e2eKeys(m, "enter")
	if m.typing() {
		t.Fatal("an edit is still open")
	}
	if ss, err = v.SyncScope(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if !ss.Exclude["wxid_bob"] || !ss.Include["team@chatroom"] || ss.Mode != vault.ScopeSelected {
		t.Fatalf("scope after the desk: %+v", ss)
	}
	alice := curateFind(s, "wxid_alice")
	if alice == nil || alice.Alias != "Ally" || strings.Join(alice.Tags, ",") != "work,vip" || alice.Note != "met at conf" {
		t.Fatalf("alice after the edits: %+v", alice)
	}
	for _, c := range []struct {
		chat string
		in   bool
	}{{"wxid_alice", true}, {"wxid_bob", false}, {"team@chatroom", true}, {"club@chatroom", false}} {
		if got := curateFind(s, c.chat); got == nil || got.InScope != c.in {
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
		e2eKeys(m, "2")
		if m.active != scrChats {
			t.Fatalf("2 opened screen %d", m.active)
		}
		shown := shownChats(m)
		if !strings.Contains(shown, "wxid_alice") || !strings.Contains(shown, "team@chatroom") || strings.Contains(shown, "wxid_bob") {
			t.Fatalf("curated Chats: %s", shown)
		}
		e2eKeys(m, "V")
		if !m.view.showCold || !strings.Contains(shownChats(m), "wxid_bob") || !strings.Contains(m.status, "including paused") {
			t.Fatalf("V: showCold %v, chats %s, status %q", m.view.showCold, shownChats(m), m.status)
		}
		if !strings.Contains(panelTitle(m), "+paused") {
			t.Errorf("V: panel title %q", panelTitle(m))
		}
		e2eKeys(m, "V")
		if m.view.showCold || strings.Contains(shownChats(m), "wxid_bob") {
			t.Fatalf("V again: showCold %v, chats %s", m.view.showCold, shownChats(m))
		}
	})
	t.Run("contacts", func(t *testing.T) {
		e2eKeys(m, "3")
		cs := m.screens[scrContacts].(*contactsScreen)
		names := func() string {
			var out []string
			for _, i := range cs.shown {
				out = append(out, cs.all[i].Username)
			}
			return strings.Join(out, ",")
		}
		if got := names(); !strings.Contains(got, "wxid_alice") || strings.Contains(got, "wxid_bob") {
			t.Fatalf("curated Contacts: %s", got)
		}
		e2eKeys(m, "V")
		if got := names(); !cs.showCold || !strings.Contains(got, "wxid_bob") || !strings.Contains(plain(m), "V hide paused") {
			t.Fatalf("V: showCold %v, contacts %s\n%s", cs.showCold, got, plain(m))
		}
		e2eKeys(m, "V")
		if got := names(); cs.showCold || strings.Contains(got, "wxid_bob") {
			t.Fatalf("V again: showCold %v, contacts %s", cs.showCold, got)
		}
	})
	t.Run("media", func(t *testing.T) {
		e2eKeys(m, "4")
		ms := m.screens[scrMedia].(*mediaScreen)
		chatsOf := func() []string {
			var out []string
			for _, it := range ms.items {
				out = append(out, it.Chat)
			}
			slices.Sort(out)
			return out
		}
		if got := chatsOf(); !slices.Equal(got, []string{"wxid_alice"}) {
			t.Fatalf("curated Media: %v", got)
		}
		e2eKeys(m, "V")
		if got := chatsOf(); !ms.showCold || !slices.Equal(got, []string{"wxid_alice", "wxid_bob"}) {
			t.Fatalf("V: showCold %v, media %v", ms.showCold, got)
		}
		e2eKeys(m, "V")
		if got := chatsOf(); ms.showCold || len(got) != 1 {
			t.Fatalf("V again: showCold %v, media %v", ms.showCold, got)
		}
	})
	t.Run("search", func(t *testing.T) {
		e2eKeys(m, "5")
		ss := searchOf(m)
		e2eType(m, "invoice")
		if len(ss.hits) != 0 || !ss.coldHas {
			t.Fatalf("curated search: %d hits, coldHas %v", len(ss.hits), ss.coldHas)
		}
		e2eKeys(m, "esc")
		e2eKeys(m, "V")
		if !ss.showCold || len(ss.hits) != 1 || ss.hits[0].Chat != "wxid_bob" {
			t.Fatalf("V: showCold %v, hits %+v", ss.showCold, ss.hits)
		}
		e2eKeys(m, "V")
		if ss.showCold || len(ss.hits) != 0 {
			t.Fatalf("V again: showCold %v, %d hits", ss.showCold, len(ss.hits))
		}
	})

	// 7. The reader's y copies the month shown.
	t.Run("copy", func(t *testing.T) {
		e2eKeys(m, "2")
		selectChat(t, m, "wxid_alice")
		e2eKeys(m, "enter")
		if m.mode != modeChat || len(m.months) == 0 {
			t.Fatalf("alice not open: mode %v, %d months", m.mode, len(m.months))
		}
		_, cmd := m.Update(key("y"))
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
		_, next := m.Update(batch[1]())
		e2eDrive(m, next)
		if want := "copied 3 messages (2026-10) to clipboard"; m.status != want {
			t.Errorf("status %q, want %q", m.status, want)
		}
		e2eKeys(m, "esc")
	})

	// 8. The export drawer: a one-off export of the picked chat, then a
	// saved curated target that every sync keeps up to date.
	t.Run("export", func(t *testing.T) {
		e2eKeys(m, "1")
		if m.active != scrCurate {
			t.Fatalf("1 opened screen %d", m.active)
		}
		// Search for alice, then ctrl+a picks what is listed.
		e2eKeys(m, "/")
		e2eType(m, "alice")
		e2eKeys(m, "enter")
		e2ePress(m, tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
		if len(s.picked) != 1 || !s.picked["wxid_alice"] {
			t.Fatalf("ctrl+a picked %v", s.picked)
		}
		e2eKeys(m, "E")
		xd := &m.xd
		if !xd.active() || xd.curScope() != xdScopePicked {
			t.Fatalf("E: drawer active %v", xd.active())
		}
		e2eKeys(m, "enter")
		if xd.lastOutDir == "" || !strings.Contains(m.status, "wrote") {
			t.Fatalf("enter: status %q, note %q", m.status, xd.note)
		}
		files := e2eFiles(t, xd.lastOutDir)
		if len(e2eHas(files, "hello alice one")) == 0 || len(e2eHas(files, "team standup")) != 0 {
			t.Fatalf("one-off export of alice: %v", files)
		}

		if xd.cursor != xdFieldScope {
			t.Fatalf("drawer cursor at %d, want the scope", xd.cursor)
		}
		for range len(xd.scopes) {
			if xd.curScope() == xdScopeCurated {
				break
			}
			e2ePress(m, tea.KeyPressMsg{Code: tea.KeyRight})
		}
		if xd.curScope() != xdScopeCurated {
			t.Fatalf("scopes %v: curated not reached", xd.scopes)
		}
		e2eKeys(m, "S")
		if !strings.Contains(m.status, "every sync") {
			t.Fatalf("S: status %q, note %q", m.status, xd.note)
		}
		e2eKeys(m, "esc")
		if xd.active() {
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
