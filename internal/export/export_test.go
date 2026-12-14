package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

func at(s string) int64 {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

func sync(t *testing.T, v *vault.Vault, src vault.Source, chat string, msgs ...vault.Message) {
	t.Helper()
	ctx := context.Background()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, chat, msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

func exportAll(t *testing.T, v *vault.Vault) Result {
	t.Helper()
	ts, err := Targets(context.Background(), v)
	if err != nil || len(ts) != 1 {
		t.Fatalf("targets: %v %v", ts, err)
	}
	r, err := Run(context.Background(), v, ts[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// wx is where a tiered target files a WeChat chat of account acct, then
// whatever rest adds.
func wx(acct, kind string, rest ...string) string {
	return filepath.Join(append([]string{"wechat", acct, kind}, rest...)...)
}

func TestIncrementalExport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "export", "md")
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(out, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	sync(t, v, src, "bob",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-09-30 10:00"), Sender: "bob", Content: []byte("hi")},
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-01 09:00"), Sender: "me", Content: []byte("hello")},
	)
	r := exportAll(t, v)
	if !r.Full || r.Written != 2 {
		t.Fatalf("first export = %+v", r)
	}
	if got := read(wx("acct", "direct", "bob", "2026-10.md")); !strings.Contains(got, "**我**: hello") {
		t.Fatalf("2026-10.md:\n%s", got)
	}

	// Nothing new: nothing written.
	if r := exportAll(t, v); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("idle export = %+v", r)
	}

	// A new message rewrites only its month; a recall marks the original.
	sync(t, v, src, "bob",
		vault.Message{ServerID: 1, LocalType: 10000, Time: at("2026-09-30 10:00"), Content: []byte(`<sysmsg type="revokemsg"><revokemsg><content>"bob" 撤回了一条消息</content></revokemsg></sysmsg>`)},
		vault.Message{ServerID: 3, LocalType: 1, Time: at("2026-10-02 09:00"), Sender: "bob", Content: []byte("again")},
	)
	if r := exportAll(t, v); r.Full || r.Written != 2 {
		t.Fatalf("incremental export = %+v", r)
	}
	if got := read(wx("acct", "direct", "bob", "2026-09.md")); !strings.Contains(got, "已撤回") || !strings.Contains(got, "hi") {
		t.Fatalf("recalled message lost:\n%s", got)
	}

	// Renaming rewrites the files in place: the folder is the username.
	alias := "Bobby"
	if err := v.SetPref(ctx, src.ID, "bob", vault.Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Written != 2 || r.Removed != 0 {
		t.Fatalf("rename export = %+v", r)
	}
	if got := read(wx("acct", "direct", "bob", "2026-10.md")); !strings.HasPrefix(got, "# Bobby") {
		t.Fatalf("renamed title:\n%s", got)
	}

	// Refiling moves the chat's files and removes the old ones.
	folder := "friends"
	if err := v.SetPref(ctx, src.ID, "bob", vault.Pref{Folder: &folder}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Written != 2 || r.Removed != 2 {
		t.Fatalf("refile export = %+v", r)
	}
	read(wx("acct", "direct", "friends", "bob", "2026-10.md"))
	files, err := ChatFiles(ctx, v, src.ID, "bob")
	if err != nil || len(files) != 2 || files[1].Month != "2026-10" || files[1].Format != "md" ||
		files[1].Path != filepath.Join(out, wx("acct", "direct", "friends", "bob", "2026-10.md")) {
		t.Fatalf("ChatFiles = %+v, %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(out, wx("acct", "direct", "bob"))); !os.IsNotExist(err) {
		t.Fatalf("old folder still there: %v", err)
	}

	// Hiding removes it from the export.
	hide := true
	if err := v.SetPref(ctx, src.ID, "bob", vault.Pref{Hidden: &hide}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Removed != 2 {
		t.Fatalf("hide export = %+v", r)
	}
}

func TestChatPaths(t *testing.T) {
	chats := []vault.Chat{
		{SourceID: 1, Platform: "wechat", Account: "a_1", Kind: "group", Chat: "1234@chatroom", ContactName: "Sam"},
		{SourceID: 1, Platform: "wechat", Account: "a_1", Kind: "direct", Chat: "wxid_b", ContactName: "Sam"},
		{SourceID: 2, Platform: "wechat", Account: "b_2", Kind: "group", Chat: "1234@chatroom", ContactName: "Sam"},
		{SourceID: 1, Platform: "wechat", Account: "a_1", Kind: "direct", Chat: "c", Folder: "a/b:c/"},
		{SourceID: 3, Platform: "qq", Account: "10001", Kind: "system", Chat: "system:notice"},
		{SourceID: 3, Platform: "qq", Account: "10001", Kind: "", Chat: "weird:1"},
	}
	tiered := chatPaths(chats, "")
	for k, want := range map[string]string{
		key(1, "1234@chatroom"): filepath.Join("wechat", "a_1", "group", "1234@chatroom"),
		key(2, "1234@chatroom"): filepath.Join("wechat", "b_2", "group", "1234@chatroom"),
		key(1, "wxid_b"):        filepath.Join("wechat", "a_1", "direct", "wxid_b"),
		key(1, "c"):             filepath.Join("wechat", "a_1", "direct", "a", "b_c", "c"),
		key(3, "system:notice"): filepath.Join("qq", "10001", "system", "system_notice"),
		key(3, "weird:1"):       filepath.Join("qq", "10001", "other", "weird_1"),
	} {
		if tiered[k] != want {
			t.Errorf("tiered path = %q, want %q", tiered[k], want)
		}
	}
	flat := chatPaths(chats, LayoutFlat)
	for k, want := range map[string]string{
		key(1, "1234@chatroom"): "1234@chatroom (1)",
		key(2, "1234@chatroom"): "1234@chatroom (2)",
		key(1, "wxid_b"):        "wxid_b",
		key(1, "c"):             filepath.Join("a", "b_c", "c"),
	} {
		if flat[k] != want {
			t.Errorf("flat path = %q, want %q", flat[k], want)
		}
	}
	if t.Failed() {
		t.Logf("tiered: %v\nflat: %v", tiered, flat)
	}
}

// A target written before tiered layouts (files at <chat>/<month>) moves its
// files to the tiered layout on the next export, without a full rebuild,
// and leaves no empty folders behind.
func TestExportMovesOldLayout(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	folder := "family"
	sync(t, v, src, "123@chatroom",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-10-01 10:00"), Sender: "bob", Content: []byte("bob:\nhi")})
	sync(t, v, src, "wxid_mum",
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-09-01 10:00"), Sender: "wxid_mum", Content: []byte("dinner")})
	if err := v.SetPref(ctx, src.ID, "wxid_mum", vault.Pref{Folder: &folder}); err != nil {
		t.Fatal(err)
	}
	exportAll(t, v)
	out := filepath.Join(dir, "export", "md")
	// Make it look as an older chatvault left it.
	for from, to := range map[string]string{
		wx("acct", "group", "123@chatroom"):        "123@chatroom",
		wx("acct", "direct", "family", "wxid_mum"): filepath.Join("family", "wxid_mum"),
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(out, to)), 0o755)
		if err := os.Rename(filepath.Join(out, from), filepath.Join(out, to)); err != nil {
			t.Fatal(err)
		}
	}
	os.RemoveAll(filepath.Join(out, "wechat"))
	if _, err := v.DB.Exec(`UPDATE export_files SET path = CASE chat WHEN '123@chatroom' THEN '123@chatroom/2026-10.md'
		ELSE 'family/wxid_mum/2026-09.md' END`); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Full || r.Written != 2 || r.Removed != 2 {
		t.Fatalf("export = %+v", r)
	}
	for _, p := range []string{wx("acct", "group", "123@chatroom", "2026-10.md"), wx("acct", "direct", "family", "wxid_mum", "2026-09.md")} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"123@chatroom", "family"} {
		if _, err := os.Stat(filepath.Join(out, p)); !os.IsNotExist(err) {
			t.Fatalf("old folder %s still there: %v", p, err)
		}
	}
	// Choosing flat moves them back: a change of config rebuilds.
	if err := Save(ctx, v, "md", "", Config{Format: "md", Layout: LayoutFlat}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); !r.Full || r.Written != 2 || r.Removed != 2 {
		t.Fatalf("flat export = %+v", r)
	}
	if _, err := os.Stat(filepath.Join(out, "family", "wxid_mum", "2026-09.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "wechat")); !os.IsNotExist(err) {
		t.Fatalf("tiered folders still there: %v", err)
	}
	// Saving "tiered" is saving the default.
	if err := Save(ctx, v, "md", "", Config{Format: "md", Layout: LayoutTiered}); err != nil {
		t.Fatal(err)
	}
	if ts, _ := Targets(ctx, v); ts[0].Config.Layout != "" {
		t.Fatalf("layout saved as %q", ts[0].Config.Layout)
	}
	if err := Save(ctx, v, "bad", "", Config{Format: "md", Layout: "nested"}); err == nil {
		t.Fatal("unknown layout accepted")
	}
}
func TestVaultMoves(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	v, err := vault.Open(filepath.Join(root, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	v.Close()
	if err := os.Rename(filepath.Join(root, "a"), filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	v, err = vault.Open(filepath.Join(root, "b"))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ts, err := Targets(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(v.Dir, "export", "md"); ts[0].Dir != want {
		t.Fatalf("dir = %q, want %q", ts[0].Dir, want)
	}
}

func TestFormats(t *testing.T) {
	ctx := context.Background()
	for _, f := range Formats {
		t.Run(f, func(t *testing.T) {
			dir := t.TempDir()
			v, err := vault.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
			if err != nil {
				t.Fatal(err)
			}
			if err := Save(ctx, v, f, "", Config{Format: f}); err != nil {
				t.Fatal(err)
			}
			sync(t, v, src, "bob",
				vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-10-01 10:00"), Sender: "bob", Content: []byte("hi\nthere")},
				vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-01 10:01"), Sender: "me", Content: []byte("hello")},
			)
			exportAll(t, v)
			b, err := os.ReadFile(filepath.Join(dir, "export", f, wx("acct", "direct", "bob", "2026-10."+f)))
			if err != nil {
				t.Fatal(err)
			}
			got := string(b)
			switch f {
			case "json":
				var msgs []line
				if err := json.Unmarshal(b, &msgs); err != nil || len(msgs) != 2 || msgs[0].Text != "hi\nthere" || !msgs[1].FromMe {
					t.Fatalf("json = %v %+v\n%s", err, msgs, got)
				}
			case "jsonl":
				if n := strings.Count(got, "\n"); n != 2 {
					t.Fatalf("jsonl has %d lines:\n%s", n, got)
				}
			case "txt":
				if !strings.Contains(got, "10:00 bob: hi\n  there\n") || !strings.Contains(got, "10:01 我: hello") || strings.ContainsAny(got, "#*") {
					t.Fatalf("txt:\n%s", got)
				}
			case "md":
				if !strings.Contains(got, "- 10:01 **我**: hello") {
					t.Fatalf("md:\n%s", got)
				}
			}
		})
	}
}

func TestGroupAliasAndUpstreamRenameStability(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "export", "md")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(out, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	syncContacts := func(cs ...vault.UpstreamContact) {
		t.Helper()
		run, err := v.BeginRun(ctx, src, "test")
		if err != nil {
			t.Fatal(err)
		}
		if err := run.Contacts(ctx, cs); err != nil {
			t.Fatal(err)
		}
		if err := run.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}

	syncContacts(
		vault.UpstreamContact{Username: "wxid_alice", Nickname: "AliceOld", Raw: map[string]any{"username": "wxid_alice", "nick_name": "AliceOld"}},
		vault.UpstreamContact{Username: "wxid_bob", Nickname: "BobOld", Raw: map[string]any{"username": "wxid_bob", "nick_name": "BobOld"}},
		vault.UpstreamContact{Username: "room1@chatroom", Nickname: "Team", Raw: map[string]any{"username": "room1@chatroom", "nick_name": "Team"}},
	)
	sync(t, v, src, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-09-10 10:00"), Sender: "wxid_alice", Content: []byte("dm")},
	)
	// Group chat with one message having explicit sender and another relying on
	// the parsed "<sender>:\n" prefix in content.
	sync(t, v, src, "room1@chatroom",
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-09-10 11:00"), Sender: "wxid_alice", Content: []byte("wxid_alice:\nhi from sep")},
		vault.Message{ServerID: 3, LocalType: 1, Time: at("2026-10-10 11:00"), Content: []byte("wxid_bob:\nhi from oct")},
	)
	exportAll(t, v)
	if got := read(wx("acct", "group", "room1@chatroom", "2026-09.md")); !strings.Contains(got, "**AliceOld**: hi from sep") {
		t.Fatalf("initial sep group:\n%s", got)
	}
	if got := read(wx("acct", "group", "room1@chatroom", "2026-10.md")); !strings.Contains(got, "**BobOld**: hi from oct") {
		t.Fatalf("initial oct group:\n%s", got)
	}

	// 1. Upstream rename of unlocked contact rewrites their group chat too.
	syncContacts(
		vault.UpstreamContact{Username: "wxid_bob", Nickname: "BobNew", Raw: map[string]any{"username": "wxid_bob", "nick_name": "BobNew"}},
	)
	if r := exportAll(t, v); r.Full || r.Written != 2 {
		t.Fatalf("upstream rename of bob should rewrite both group months, got %+v", r)
	}
	if got := read(wx("acct", "group", "room1@chatroom", "2026-10.md")); !strings.Contains(got, "**BobNew**: hi from oct") {
		t.Fatalf("group did not reflect bob upstream rename:\n%s", got)
	}

	// 2. Setting a user alias on Alice applies to BOTH her DM and group chats.
	aliceAlias := "AliceCanonical"
	if err := v.SetPref(ctx, src.ID, "wxid_alice", vault.Pref{Alias: &aliceAlias}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Full || r.Written != 3 {
		t.Fatalf("setting alias on alice should rewrite DM + 2 group months, got %+v", r)
	}
	if got := read(wx("acct", "direct", "wxid_alice", "2026-09.md")); !strings.HasPrefix(got, "# AliceCanonical") || !strings.Contains(got, "**AliceCanonical**: dm") {
		t.Fatalf("alice DM after alias:\n%s", got)
	}
	if got := read(wx("acct", "group", "room1@chatroom", "2026-09.md")); !strings.Contains(got, "**AliceCanonical**: hi from sep") {
		t.Fatalf("group did not use alice alias:\n%s", got)
	}

	// 3. Subsequent upstream rename of locked Alice does NOT rewrite anything
	//    and keeps her canonical alias intact everywhere.
	syncContacts(
		vault.UpstreamContact{Username: "wxid_alice", Nickname: "AliceChaoticEmoji", Raw: map[string]any{"username": "wxid_alice", "nick_name": "AliceChaoticEmoji"}},
	)
	if r := exportAll(t, v); r.Full || r.Written != 0 || r.Removed != 0 {
		t.Fatalf("upstream rename of aliased contact should not rewrite exports, got %+v", r)
	}
	if got := read(wx("acct", "group", "room1@chatroom", "2026-09.md")); !strings.Contains(got, "**AliceCanonical**: hi from sep") {
		t.Fatalf("alice alias lost after upstream rename:\n%s", got)
	}
}

func TestExportAttachmentsAndIncrementalMediaUpdate(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "wechat", "me_0001", "wxid_me")

	sync(t, v, src, "wxid_alice",
		vault.Message{
			ServerID: 1, LocalType: 49 | (6 << 32), Time: at("2026-09-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>plan.pdf</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`),
		},
		vault.Message{
			ServerID: 2, LocalType: 1, Time: at("2026-10-10 10:00"), Sender: "wxid_alice",
			Content: []byte("plain october message"),
		},
	)
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "jsonl", "", Config{Format: "jsonl"}); err != nil {
		t.Fatal(err)
	}

	ts, _ := Targets(ctx, v)
	for _, tgt := range ts {
		if _, err := Run(ctx, v, tgt, nil); err != nil {
			t.Fatal(err)
		}
	}

	// Store an attachment for the September file message only.
	var msgID int64
	if err := v.DB.QueryRowContext(ctx, "SELECT id FROM messages WHERE server_id = 1").Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	shaHex, relPath, size, err := v.StoreMediaBytes([]byte("pdf-payload"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{
		MessageID: msgID, SourceID: src.ID, Role: "file", Variant: "orig",
		Status: vault.MediaStored, SHA256: shaHex, Ext: "pdf", Filename: "plan.pdf",
		Size: size, RelPath: relPath,
	}}); err != nil {
		t.Fatal(err)
	}

	// Incremental export should rewrite ONLY September (1 file), leaving October untouched.
	ts, _ = Targets(ctx, v)
	for _, tgt := range ts {
		r, err := Run(ctx, v, tgt, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Full || r.Written != 1 {
			t.Fatalf("target %s incremental media export = %+v, want Written=1 Full=false", tgt.Name, r)
		}
	}

	// Running again with no new attachments does nothing.
	ts, _ = Targets(ctx, v)
	for _, tgt := range ts {
		r, err := Run(ctx, v, tgt, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Written != 0 || r.Removed != 0 {
			t.Fatalf("target %s second export = %+v, want 0 changes", tgt.Name, r)
		}
	}

	// Check Markdown link resolves to the actual stored file in vault/media/.
	mdPath := filepath.Join(v.Dir, "export", "md", wx("me_0001", "direct", "wxid_alice", "2026-09.md"))
	mdData, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatal(err)
	}
	wantRel := "../../../../../../" + relPath
	if !strings.Contains(string(mdData), "[plan.pdf](<"+wantRel+">)") {
		t.Fatalf("markdown missing expected attachment link %q:\n%s", wantRel, mdData)
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(mdPath), filepath.FromSlash(wantRel)))
	if _, err := os.Stat(resolved); err != nil {
		t.Fatalf("relative markdown link does not resolve on disk (%s): %v", resolved, err)
	}

	// Check JSONL includes structured attachment metadata.
	jsonlPath := filepath.Join(v.Dir, "export", "jsonl", wx("me_0001", "direct", "wxid_alice", "2026-09.jsonl"))
	jsonlData, err := os.ReadFile(jsonlPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Attachments []struct {
			Role      string `json:"role"`
			Filename  string `json:"filename"`
			Path      string `json:"path"`
			VaultPath string `json:"vault_path"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(jsonlData))), &rec); err != nil {
		t.Fatalf("unmarshal jsonl: %v\n%s", err, jsonlData)
	}
	if len(rec.Attachments) != 1 || rec.Attachments[0].Role != "file" ||
		rec.Attachments[0].Filename != "plan.pdf" || rec.Attachments[0].Path != wantRel ||
		rec.Attachments[0].VaultPath != relPath {
		t.Fatalf("jsonl attachments = %+v", rec.Attachments)
	}
}
