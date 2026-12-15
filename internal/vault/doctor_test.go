package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedDoctor is seedContacts plus one stored attachment, an alias and a
// complete search index.
func seedDoctor(t *testing.T) (*contactSeed, string) {
	t.Helper()
	ctx := context.Background()
	s := seedContacts(t)
	var mid int64
	if err := s.v.DB.QueryRow("SELECT id FROM messages WHERE server_id = 1").Scan(&mid); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := s.v.StoreMediaBytes([]byte("%PDF-1.4 doctor"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.UpsertAttachments(ctx, []Attachment{{MessageID: mid, SourceID: s.src.ID, Role: "file",
		Status: MediaStored, SHA256: sha, Ext: "pdf", Size: size, RelPath: rel, Filename: "a.pdf"}}); err != nil {
		t.Fatal(err)
	}
	alias := "Ally"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.EnsureSearchIndex(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return s, rel
}

func checkOf(t *testing.T, rep *DoctorReport, id string) DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no %q check in %+v", id, rep.Checks)
	return DoctorCheck{}
}

func runDoctor(t *testing.T, dir string, opt DoctorOptions) *DoctorReport {
	t.Helper()
	ro, err := OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	rep, err := ro.Doctor(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// layer1 fingerprints the tables doctor and rebuild must never change.
func layer1(t *testing.T, v *Vault) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		"SELECT count(*) || ':' || coalesce(group_concat(hex(hash), ','), '') FROM (SELECT hash FROM messages ORDER BY id)",
		"SELECT count(*) FROM revisions",
		"SELECT count(*) || ':' || coalesce(group_concat(username || '=' || raw, ','), '') FROM (SELECT username, raw FROM contacts ORDER BY username)",
		"SELECT count(*) FROM contact_history",
		"SELECT count(*) || ':' || coalesce(group_concat(status || sha256, ','), '') FROM (SELECT status, coalesce(sha256, '') sha256 FROM attachments ORDER BY id)",
		"SELECT count(*) FROM runs",
		"SELECT count(*) FROM sources",
		"SELECT count(*) || ':' || coalesce(group_concat(chat || '=' || coalesce(alias, ''), ','), '') FROM chat_prefs",
	} {
		var s string
		if err := v.DB.QueryRow(q).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		b.WriteString(s + "\n")
	}
	return b.String()
}

func TestDoctorHealthyVaultIsReadOnly(t *testing.T) {
	s, _ := seedDoctor(t)
	dir := s.v.Dir
	if err := s.v.Close(); err != nil {
		t.Fatal(err)
	}
	rep := runDoctor(t, dir, DoctorOptions{Deep: true, VerifyMedia: true})
	for _, id := range []string{"cloud-sync", "integrity", "foreign-keys", "schema", "chat-summaries", "parsed", "search-index", "media", "wal", "snapshots"} {
		if c := checkOf(t, rep, id); c.Status != CheckOK {
			t.Errorf("%s = %s (%s)", id, c.Status, c.Detail)
		}
	}
	if c := checkOf(t, rep, "backups"); c.Status != CheckWarn || c.Hint == "" {
		t.Errorf("no backup targets should warn with a hint: %+v", c)
	}
	if rep.Worst() != CheckWarn {
		t.Errorf("worst = %s", rep.Worst())
	}
	if rep.Schema != SchemaVersion() || rep.Known != SchemaVersion() {
		t.Errorf("schema %d / %d", rep.Schema, rep.Known)
	}
	c := rep.Counts
	if c.Sources != 1 || c.Messages != 11 || c.Chats != 4 || c.MediaStored != 1 || c.MediaFiles != 1 || c.MediaOrphans != 0 {
		t.Errorf("counts %+v", c)
	}
	if _, err := os.Lstat(filepath.Join(dir, MigrationsDirName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("doctor made %s: %v", MigrationsDirName, err)
	}
}

func TestDoctorFindsDamage(t *testing.T) {
	s, rel := seedDoctor(t)
	v, dir := s.v, s.v.Dir
	for _, q := range []string{
		"UPDATE chats SET message_count = message_count + 5 WHERE chat = 'wxid_alice'",
		"DELETE FROM parsed WHERE message_id = (SELECT id FROM messages WHERE server_id = 2)",
	} {
		if _, err := v.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// A damaged copy of the stored file, and a file nothing refers to.
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(dir, "media", "ff", strings.Repeat("f", 64)+".bin")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep := runDoctor(t, dir, DoctorOptions{})
	if c := checkOf(t, rep, "chat-summaries"); c.Status == CheckOK || rep.Counts.ChatMismatches != 1 {
		t.Errorf("chat summaries: %+v, mismatches %d", c, rep.Counts.ChatMismatches)
	}
	if c := checkOf(t, rep, "parsed"); c.Status == CheckOK || rep.Counts.UnparsedMessages != 1 {
		t.Errorf("parsed: %+v, unparsed %d", c, rep.Counts.UnparsedMessages)
	}
	if rep.Counts.MediaOrphans != 1 || rep.Counts.MediaBadHash != 0 {
		t.Errorf("without --verify-media: orphans %d, bad %d", rep.Counts.MediaOrphans, rep.Counts.MediaBadHash)
	}
	if c := checkOf(t, rep, "media"); c.Status != CheckWarn {
		t.Errorf("an orphan alone warns: %+v", c)
	}

	rep = runDoctor(t, dir, DoctorOptions{VerifyMedia: true})
	if c := checkOf(t, rep, "media"); c.Status != CheckFail || rep.Counts.MediaBadHash != 1 || c.Hint == "" {
		t.Errorf("a bad hash fails with a hint: %+v, bad %d", c, rep.Counts.MediaBadHash)
	}

	if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
		t.Fatal(err)
	}
	rep = runDoctor(t, dir, DoctorOptions{})
	if c := checkOf(t, rep, "media"); c.Status != CheckFail || rep.Counts.MediaMissingFiles != 1 {
		t.Errorf("a missing file fails: %+v, missing %d", c, rep.Counts.MediaMissingFiles)
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Errorf("doctor must never delete an orphan: %v", err)
	}
	if rep.Worst() != CheckFail {
		t.Errorf("worst = %s", rep.Worst())
	}
}

func TestRebuildDerivedRepairsLayer2Only(t *testing.T) {
	s, _ := seedDoctor(t)
	v := s.v
	ctx := context.Background()
	before := layer1(t, v)
	var chatsBefore string
	if err := v.DB.QueryRow(`SELECT group_concat(chat || first_time || last_time || message_count || kind, ',')
		FROM (SELECT * FROM chats ORDER BY source_id, chat)`).Scan(&chatsBefore); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"UPDATE chats SET message_count = 0, first_time = 0",
		"DELETE FROM chats WHERE chat = 'wxid_bob'",
		"DELETE FROM parsed WHERE message_id % 2 = 0",
		"UPDATE search_state SET upto = 0, complete = 0",
	} {
		if _, err := v.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	var stages []string
	rep, err := v.RebuildDerived(ctx, func(stage string, _, _ int) {
		if len(stages) == 0 || stages[len(stages)-1] != stage {
			stages = append(stages, stage)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Chats != 4 || rep.Parsed != 11 {
		t.Errorf("rebuild report %+v", rep)
	}
	if !strings.HasPrefix(filepath.Base(rep.Snapshot), "pre-rebuild-") || filepath.Dir(rep.Snapshot) != v.MigrationsDir() {
		t.Errorf("snapshot %q", rep.Snapshot)
	}
	if _, err := os.Stat(rep.Snapshot); err != nil {
		t.Error(err)
	}
	if got := layer1(t, v); got != before {
		t.Errorf("layer 1 / 3 changed:\n%s\nvs\n%s", before, got)
	}
	var chatsAfter string
	if err := v.DB.QueryRow(`SELECT group_concat(chat || first_time || last_time || message_count || kind, ',')
		FROM (SELECT * FROM chats ORDER BY source_id, chat)`).Scan(&chatsAfter); err != nil {
		t.Fatal(err)
	}
	if chatsAfter != chatsBefore {
		t.Errorf("chats not restored:\n%s\nvs\n%s", chatsBefore, chatsAfter)
	}
	hits, err := v.Search(ctx, SearchQuery{Query: "alice in group"})
	if err != nil || len(hits) != 1 {
		t.Errorf("search after rebuild: %d %v", len(hits), err)
	}
	for _, id := range []string{"chat-summaries", "parsed", "search-index", "integrity", "foreign-keys"} {
		if c := checkOf(t, runDoctor(t, v.Dir, DoctorOptions{}), id); c.Status != CheckOK {
			t.Errorf("after rebuild %s = %s (%s)", id, c.Status, c.Detail)
		}
	}
	if st, err := os.Stat(filepath.Join(v.Dir, "vault.sqlite-wal")); err == nil && st.Size() > WALWarnBytes {
		t.Errorf("wal not truncated: %d", st.Size())
	}
}

func TestCloudSyncProvider(t *testing.T) {
	home := "/Users/someone"
	for path, want := range map[string]string{
		home + "/Documents/ChatVault":                                         "",
		home + "/Library/Mobile Documents/com~apple~CloudDocs/ChatVault":      "iCloud Drive",
		home + "/Library/CloudStorage/Dropbox/ChatVault":                      "Dropbox",
		home + "/Library/CloudStorage/OneDrive-Personal/ChatVault":            "OneDrive",
		home + "/Library/CloudStorage/GoogleDrive-a@example.com/My Drive/CV":  "Google Drive",
		home + "/Dropbox/ChatVault":                                           "Dropbox",
		home + "/OneDrive/ChatVault":                                          "OneDrive",
		home + "/Google Drive/ChatVault":                                      "Google Drive",
		home + "/Nutstore Files/ChatVault":                                    "Nutstore",
		home + "/Sync/ChatVault":                                              "",
		home + "/Documents/DropboxNotes/ChatVault":                            "",
		home + "/Library/Mobile Documents/iCloud~md~obsidian/Documents/Vault": "iCloud Drive",
	} {
		got := CloudSyncProvider(path)
		if (got == "") != (want == "") || (want != "" && !strings.Contains(got, want)) {
			t.Errorf("CloudSyncProvider(%q) = %q, want %q", path, got, want)
		}
	}
	// Syncthing marks the folders it shares with .stfolder.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".stfolder"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := CloudSyncProvider(filepath.Join(root, "nested", "ChatVault")); got != "Syncthing" {
		t.Errorf("syncthing folder: %q", got)
	}
}

func TestSalvageCopiesIntoFreshVault(t *testing.T) {
	s, rel := seedDoctor(t)
	src := s.v.Dir
	ctx := context.Background()
	if err := s.v.ApplyScopePreset(ctx, s.src.ID, ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	before := layer1(t, s.v)
	if err := s.v.Close(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "salvaged")
	rep, err := Salvage(ctx, src, dest)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]SalvageTable{}
	for _, tb := range rep.Tables {
		byName[tb.Name] = tb
		if tb.Error != "" || tb.Unreadable != 0 {
			t.Errorf("%s: %+v", tb.Name, tb)
		}
	}
	if m := byName["messages"]; m.Copied != 11 || m.Skipped != 0 {
		t.Errorf("messages %+v", m)
	}
	if byName["sources"].Copied != 1 || byName["attachments"].Copied != 1 || byName["chat_prefs"].Copied != 1 {
		t.Errorf("tables %+v", rep.Tables)
	}
	if rep.MediaFiles != 1 || rep.Chats != 4 || rep.Parsed != 11 {
		t.Errorf("report %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(rel))); err != nil {
		t.Error(err)
	}
	d, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := layer1(t, d); got != before {
		t.Errorf("salvaged vault differs:\n%s\nvs\n%s", before, got)
	}
	if byName["sync_scope_kinds"].Copied != 1 {
		t.Errorf("sync_scope_kinds %+v", byName["sync_scope_kinds"])
	}
	if sc, err := d.SyncScope(ctx, s.src.ID); err != nil || sc.Mode != ScopeSelected || sc.KindModes["direct"] != ScopeAll {
		t.Errorf("salvaged scope = %+v, %v", sc, err)
	}
	d.Close()
	rep2 := runDoctor(t, dest, DoctorOptions{Deep: true, VerifyMedia: true})
	for _, id := range []string{"integrity", "foreign-keys", "chat-summaries", "parsed", "search-index", "media"} {
		if c := checkOf(t, rep2, id); c.Status != CheckOK {
			t.Errorf("salvaged %s = %s (%s)", id, c.Status, c.Detail)
		}
	}

	// Refusals: a non-empty destination, the vault itself, a newer schema.
	if _, err := Salvage(ctx, src, dest); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("non-empty dest: %v", err)
	}
	if _, err := Salvage(ctx, src, src+string(filepath.Separator)+"."); err == nil {
		t.Error("salvage into itself must fail")
	}
	if _, err := Salvage(ctx, filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "x")); !errors.Is(err, ErrNoVault) {
		t.Errorf("missing source: %v", err)
	}
	newer, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newer.DB.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	newer.Close()
	var tooNew *SchemaTooNewError
	if _, err := Salvage(ctx, newer.Dir, filepath.Join(t.TempDir(), "y")); !errors.As(err, &tooNew) {
		t.Errorf("newer schema: %v", err)
	}
}

// A vault with a damaged page still gives up what can be read.
func TestSalvageToleratesDamagedPages(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	r, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	const n = 3000
	msgs := make([]Message, n)
	for i := range msgs {
		msgs[i] = txt(int64(i+1), int64(1000+i), "wxid_a", strings.Repeat("x", 200)+string(rune('a'+i%26)))
	}
	if err := r.Messages(ctx, "wxid_a", msgs); err != nil {
		t.Fatal(err)
	}
	if err := r.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	var pageSize, pages int64
	v.DB.QueryRow("PRAGMA page_size").Scan(&pageSize)
	v.DB.QueryRow("PRAGMA page_count").Scan(&pages)
	dir := v.Dir
	v.Close()

	// Overwrite a run of pages in the middle of the file with garbage.
	f, err := os.OpenFile(filepath.Join(dir, "vault.sqlite"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	junk := []byte(strings.Repeat("\xde\xad\xbe\xef", int(pageSize)))
	if _, err := f.WriteAt(junk, (pages/2)*pageSize); err != nil {
		t.Fatal(err)
	}
	f.Close()

	rep, err := Salvage(ctx, dir, filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatalf("salvage of a damaged vault: %v (%+v)", err, rep)
	}
	var msgsTable SalvageTable
	for _, tb := range rep.Tables {
		if tb.Name == "messages" {
			msgsTable = tb
		}
	}
	if msgsTable.Copied == 0 || msgsTable.Copied > n {
		t.Errorf("messages %+v", msgsTable)
	}
	t.Logf("messages: %+v", msgsTable)
}
