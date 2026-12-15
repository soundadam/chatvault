package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

// scopeDriver is a platform whose databases are maps in memory. Like the
// real drivers it merges incrementally: state.json marks each database
// merged once read, and Merge reads only the unmerged ones.
type scopeDriver struct {
	dbs    map[string]map[string][]vault.Message // database → chat → messages
	failed map[string]bool                       // databases no key opens
	aux    map[string]bool                       // auxiliary databases Merge never reads
}

type scopeState struct {
	DBs map[string]*struct {
		Sig    string `json:"sig"`
		Plain  bool   `json:"plain"`
		Merged bool   `json:"merged"`
	} `json:"dbs"`
}

const scopePlatform = "fakescope"

func (d *scopeDriver) Platform() string    { return scopePlatform }
func (d *scopeDriver) DisplayName() string { return "Fake" }
func (d *scopeDriver) Root() string        { return "" }
func (d *scopeDriver) Discover() ([]source.Account, error) {
	return nil, os.ErrNotExist
}
func (d *scopeDriver) FindAccount(q string) (source.Account, error) {
	if q != "acct1" {
		return source.Account{}, os.ErrNotExist
	}
	return source.Account{Platform: scopePlatform, ID: "acct1", Self: "me"}, nil
}
func (d *scopeDriver) CheckLayout(source.Account) error             { return nil }
func (d *scopeDriver) KeyForms() string                             { return "" }
func (d *scopeDriver) KeysPath(*vault.Vault, source.Account) string { return "" }
func (d *scopeDriver) HasKeys(*vault.Vault, source.Account) bool    { return true }
func (d *scopeDriver) KeyHint(source.Account, bool) string          { return "" }
func (d *scopeDriver) EssentialDB(rel string) bool                  { return !d.aux[rel] }
func (d *scopeDriver) CheckKeys(*vault.Vault, source.Account) (source.KeyCoverage, error) {
	return source.KeyCoverage{}, nil
}
func (d *scopeDriver) ImportKeys(*vault.Vault, source.Account, string) (source.KeyCoverage, error) {
	return source.KeyCoverage{}, nil
}

func (d *scopeDriver) statePath(v *vault.Vault, a source.Account) string {
	return filepath.Join(v.SourceDir(scopePlatform, a.ID), "state.json")
}

func (d *scopeDriver) load(t interface{ Fatal(...any) }, path string) *scopeState {
	st := &scopeState{}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, st); err != nil {
			t.Fatal(err)
		}
	}
	if st.DBs == nil {
		st.DBs = map[string]*struct {
			Sig    string `json:"sig"`
			Plain  bool   `json:"plain"`
			Merged bool   `json:"merged"`
		}{}
	}
	return st
}

func (d *scopeDriver) save(path string, st *scopeState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	return os.WriteFile(path, b, 0o600)
}

// Prepare marks a database unmerged when its content changed.
func (d *scopeDriver) Prepare(_ context.Context, v *vault.Vault, a source.Account, _ func(source.Event)) (source.PrepareResult, error) {
	path := d.statePath(v, a)
	st := d.load(panicker{}, path)
	var changed, failed []string
	for name, db := range d.dbs {
		if d.failed[name] {
			if s := st.DBs[name]; s != nil {
				s.Plain = false
			}
			failed = append(failed, name)
			continue
		}
		b, _ := json.Marshal(db)
		sig := fmt.Sprintf("%x", sha256.Sum256(b))
		s := st.DBs[name]
		if s == nil || s.Sig != sig || !s.Plain {
			st.DBs[name] = &struct {
				Sig    string `json:"sig"`
				Plain  bool   `json:"plain"`
				Merged bool   `json:"merged"`
			}{Sig: sig, Plain: true}
			changed = append(changed, name)
		}
	}
	return source.PrepareResult{Changed: changed, Failed: failed, PlainDir: filepath.Dir(path)}, d.save(path, st)
}

func (d *scopeDriver) Merge(ctx context.Context, v *vault.Vault, src vault.Source, a source.Account, _, tv string, _ func(source.Event)) (source.MergeResult, error) {
	path := d.statePath(v, a)
	st := d.load(panicker{}, path)
	var pending []string
	for name, s := range st.DBs {
		if s.Plain && !s.Merged {
			pending = append(pending, name)
		}
	}
	if len(pending) == 0 {
		return source.MergeResult{}, nil
	}
	sort.Strings(pending)
	run, err := v.BeginRun(ctx, src, tv)
	if err != nil {
		return source.MergeResult{}, err
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{{Username: "team@chatroom", Nickname: "Team", Raw: map[string]any{"n": "Team"}}}); err != nil {
		return source.MergeResult{}, err
	}
	for _, name := range pending {
		for chat, msgs := range d.dbs[name] {
			if err := run.Messages(ctx, chat, msgs); err != nil {
				return source.MergeResult{}, err
			}
		}
		st.DBs[name].Merged = true
		if err := d.save(path, st); err != nil {
			return source.MergeResult{}, err
		}
	}
	return source.MergeResult{Added: run.Added, Revised: run.Revised}, run.Finish(ctx)
}

func (d *scopeDriver) SyncMedia(context.Context, *vault.Vault, vault.Source, source.Account, string, source.MediaOptions, func(source.Event)) (source.MediaResult, error) {
	return source.MediaResult{}, nil
}

type panicker struct{}

func (panicker) Fatal(a ...any) { panic(a) }

func msg(id int64, text string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 1, Time: 1700000000 + id, Content: []byte(text)}
}

func scopeCount(t *testing.T, v *vault.Vault, chat string) int {
	t.Helper()
	var n int
	if err := v.DB.QueryRow("SELECT count(*) FROM messages WHERE chat = ?", chat).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSyncScopeBackfill(t *testing.T) {
	d := &scopeDriver{dbs: map[string]map[string][]vault.Message{
		"a.db": {"alice": {msg(1, "a1"), msg(2, "a2")}, "team@chatroom": {msg(3, "t1")}},
		"b.db": {"team@chatroom": {msg(4, "t2")}, "bob": {msg(5, "b1")}},
	}}
	source.Register(d)
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	opt := Options{Platform: scopePlatform, Account: "acct1", NoMedia: true, NoExport: true, NoBackup: true}

	// Catalog first: contacts and the chat list, no messages.
	cat := opt
	cat.Catalog = true
	rep, err := Sync(ctx, v, cat, nil)
	if err != nil || rep.Added != 0 {
		t.Fatalf("catalog: %+v, %v", rep, err)
	}
	src, err := v.EnsureSource(ctx, scopePlatform, "acct1", "")
	if err != nil {
		t.Fatal(err)
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil || len(chats) != 3 {
		t.Fatalf("catalog chats %d, %v", len(chats), err)
	}

	// Only alice is selected: the first message sync stores alice alone,
	// though both databases had been marked merged by the catalog sync.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	var events []string
	rep, err = Sync(ctx, v, opt, func(e Event) { events = append(events, e.Item) })
	if err != nil || rep.Added != 2 || scopeCount(t, v, "alice") != 2 || scopeCount(t, v, "team@chatroom") != 0 {
		t.Fatalf("selected sync: added %d, %v", rep.Added, err)
	}
	if !strings.Contains(strings.Join(events, "\n"), "backfill: 1 chats") {
		t.Fatalf("no backfill event: %q", events)
	}

	// New messages arrive in b.db only; the group is still out of scope.
	d.dbs["b.db"]["team@chatroom"] = append(d.dbs["b.db"]["team@chatroom"], msg(6, "t3"))
	d.dbs["b.db"]["alice"] = []vault.Message{msg(7, "a3")}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "team@chatroom") != 0 {
		t.Fatalf("incremental: added %d, %v", rep.Added, err)
	}
	// Nothing changed and nothing pending: an incremental sync reads nothing.
	if rep, err = Sync(ctx, v, opt, nil); err != nil || rep.Added != 0 {
		t.Fatalf("idle: %+v, %v", rep, err)
	}

	// Including the group again backfills all of its history, including
	// what sits in a.db, which is unchanged and long marked merged.
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending = %d", n)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 3 || scopeCount(t, v, "team@chatroom") != 3 || scopeCount(t, v, "alice") != 3 {
		t.Fatalf("backfill: added %d, team %d, %v", rep.Added, scopeCount(t, v, "team@chatroom"), err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending after backfill = %d", n)
	}
	if rep, err = Sync(ctx, v, opt, nil); err != nil || rep.Added != 0 {
		t.Fatalf("after backfill: %+v, %v", rep, err)
	}

	// selected → all brings bob in too, still without duplicates.
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeAll); err != nil {
		t.Fatal(err)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "bob") != 1 {
		t.Fatalf("to all: added %d, %v", rep.Added, err)
	}
	var total, distinct int
	v.DB.QueryRow("SELECT count(*), count(DISTINCT chat || msg_key) FROM messages").Scan(&total, &distinct)
	if total != 7 || distinct != 7 {
		t.Fatalf("messages %d (%d distinct), want 7", total, distinct)
	}
}

// TestSyncCuratedPreset: the curated preset syncs direct chats and the
// groups marked include; a direct chat marked exclude stays out, and turning
// the group track to all backfills the groups it skipped.
func TestSyncCuratedPreset(t *testing.T) {
	d := &scopeDriver{dbs: map[string]map[string][]vault.Message{
		"a.db": {
			"alice":         {msg(1, "a1")},
			"bob":           {msg(2, "b1")},
			"team@chatroom": {msg(3, "t1"), msg(4, "t2")},
			"club@chatroom": {msg(5, "c1")},
			"gh_news":       {msg(6, "n1")},
		},
	}}
	source.Register(d)
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, scopePlatform, "acct1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"bob"}); err != nil {
		t.Fatal(err)
	}
	opt := Options{Platform: scopePlatform, Account: "acct1", NoMedia: true, NoExport: true, NoBackup: true}
	rep, err := Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 3 {
		t.Fatalf("curated sync: %+v, %v", rep, err)
	}
	for chat, want := range map[string]int{"alice": 1, "bob": 0, "team@chatroom": 2, "club@chatroom": 0, "gh_news": 0} {
		if got := scopeCount(t, v, chat); got != want {
			t.Errorf("%s: %d messages, want %d", chat, got, want)
		}
	}
	keys, err := v.CuratedChatKeys(ctx)
	if err != nil || len(keys) != 2 || !keys[vault.PrefID{SourceID: src.ID, Chat: "alice"}] ||
		!keys[vault.PrefID{SourceID: src.ID, Chat: "team@chatroom"}] {
		t.Fatalf("curated keys = %v, %v", keys, err)
	}

	if err := v.SetScopeKindMode(ctx, src.ID, "group", vault.ScopeAll); err != nil {
		t.Fatal(err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending after group=all = %d", n)
	}
	rep, err = Sync(ctx, v, opt, nil)
	if err != nil || rep.Added != 1 || scopeCount(t, v, "club@chatroom") != 1 || scopeCount(t, v, "bob") != 0 {
		t.Fatalf("group backfill: %+v, %v", rep, err)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending after backfill = %d", n)
	}
}

// The state files of the real drivers keep every other field when
// unmergeState marks their databases unmerged.
func TestUnmergeDriverStates(t *testing.T) {
	dir := t.TempDir()

	wp := filepath.Join(dir, "wechat.json")
	ws := &wechat.State{DBs: map[string]*wechat.DBState{
		"message/message_0.db": {Plain: true, Merged: true},
		"contact/contact.db":   {Plain: true, Merged: false},
	}}
	if err := ws.Save(wp); err != nil {
		t.Fatal(err)
	}
	if n, err := unmergeState(wp); err != nil || n != 1 {
		t.Fatalf("wechat: %d, %v", n, err)
	}
	ws2, err := wechat.LoadState(wp)
	if err != nil {
		t.Fatal(err)
	}
	if db := ws2.DBs["message/message_0.db"]; db == nil || db.Merged || !db.Plain {
		t.Fatalf("wechat after: %+v", db)
	}

	qp := filepath.Join(dir, "qq.json")
	qs := &qq.State{DBs: map[string]*qq.DBState{
		"nt_msg.db": {Sig: "sig-1", Profile: "p", Plain: true, Merged: true},
	}}
	if err := qs.Save(qp); err != nil {
		t.Fatal(err)
	}
	if n, err := unmergeState(qp); err != nil || n != 1 {
		t.Fatalf("qq: %d, %v", n, err)
	}
	qs2, err := qq.LoadState(qp)
	if err != nil {
		t.Fatal(err)
	}
	if db := qs2.DBs["nt_msg.db"]; db == nil || db.Merged || !db.Plain || db.Sig != "sig-1" || db.Profile != "p" {
		t.Fatalf("qq after: %+v", db)
	}
	if fi, err := os.Stat(qp); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("qq state mode: %v, %v", fi, err)
	}

	if n, err := unmergeState(filepath.Join(dir, "missing.json")); err != nil || n != 0 {
		t.Fatalf("missing: %d, %v", n, err)
	}
}

// A database no key opened in the backfill run was not re-read, so the
// backfill stays pending until a sync reads every database again.
func TestSyncScopeBackfillWaitsForFailedDB(t *testing.T) {
	d := &scopeDriver{dbs: map[string]map[string][]vault.Message{
		"a.db": {"alice": {msg(1, "a1")}, "team@chatroom": {msg(2, "t1")}},
		"b.db": {"team@chatroom": {msg(3, "t2")}},
	}}
	source.Register(d)
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	opt := Options{Platform: scopePlatform, Account: "acct1", NoMedia: true, NoExport: true, NoBackup: true}
	src, err := v.EnsureSource(ctx, scopePlatform, "acct1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(ctx, v, opt, nil); err != nil || scopeCount(t, v, "team@chatroom") != 0 {
		t.Fatalf("selected sync: %v", err)
	}

	// The group comes back while b.db cannot be opened: only a.db is read.
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	d.failed = map[string]bool{"b.db": true}
	if _, err := Sync(ctx, v, opt, nil); err != nil {
		t.Fatal(err)
	}
	if got := scopeCount(t, v, "team@chatroom"); got != 1 {
		t.Fatalf("team after partial backfill = %d", got)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 1 {
		t.Fatalf("pending after partial backfill = %d, want 1", n)
	}

	// Once b.db opens again, the next sync finishes the backfill.
	d.failed = nil
	if _, err := Sync(ctx, v, opt, nil); err != nil {
		t.Fatal(err)
	}
	if got := scopeCount(t, v, "team@chatroom"); got != 2 {
		t.Fatalf("team after backfill = %d", got)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending after backfill = %d", n)
	}
}

// Auxiliary databases that Merge never reads (such as WeChat's sns.db) must
// not keep a backfill stuck pending forever when no key opens them.
func TestSyncScopeBackfillIgnoresAuxiliaryFailedDB(t *testing.T) {
	d := &scopeDriver{
		dbs: map[string]map[string][]vault.Message{
			"a.db":   {"alice": {msg(1, "a1")}, "team@chatroom": {msg(2, "t1")}},
			"sns.db": {},
		},
		failed: map[string]bool{"sns.db": true},
		aux:    map[string]bool{"sns.db": true},
	}
	source.Register(d)
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	opt := Options{Platform: scopePlatform, Account: "acct1", NoMedia: true, NoExport: true, NoBackup: true}
	src, err := v.EnsureSource(ctx, scopePlatform, "acct1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := v.SetScopeMode(ctx, src.ID, vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(ctx, v, opt, nil); err != nil || scopeCount(t, v, "team@chatroom") != 0 {
		t.Fatalf("selected sync: %v", err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"team@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(ctx, v, opt, nil); err != nil {
		t.Fatal(err)
	}
	if got := scopeCount(t, v, "team@chatroom"); got != 1 {
		t.Fatalf("team after backfill = %d, want 1", got)
	}
	if n, _ := v.PendingBackfill(ctx, src.ID); n != 0 {
		t.Fatalf("pending after backfill with failed auxiliary DB = %d, want 0", n)
	}
}
