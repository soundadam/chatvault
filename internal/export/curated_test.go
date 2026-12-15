package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// curatedVault holds one WeChat account with a direct chat bob (Sept and
// Oct), a direct chat carol (Oct) and a group 123@chatroom (Oct).
func curatedVault(t *testing.T) (*vault.Vault, vault.Source) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	sync(t, v, src, "bob",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-09-10 10:00"), Sender: "bob", Content: []byte("sep")},
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-10 10:00"), Sender: "me", Content: []byte("oct")},
	)
	sync(t, v, src, "carol",
		vault.Message{ServerID: 3, LocalType: 1, Time: at("2026-10-11 10:00"), Sender: "carol", Content: []byte("hey")})
	sync(t, v, src, "123@chatroom",
		vault.Message{ServerID: 4, LocalType: 1, Time: at("2026-10-12 10:00"), Sender: "bob", Content: []byte("bob:\ngroup")})
	return v, src
}

func save(t *testing.T, v *vault.Vault, name string, cfg Config) string {
	t.Helper()
	if err := Save(context.Background(), v, name, "", cfg); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(v.Dir, "export", name)
}

func savedConfig(t *testing.T, v *vault.Vault, name string) Config {
	t.Helper()
	ts, err := Targets(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range ts {
		if tg.Name == name {
			return tg.Config
		}
	}
	t.Fatalf("no target %s", name)
	return Config{}
}

func indexChats(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "chats.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx []struct {
		Chat string `json:"chat"`
	}
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatalf("chats.json: %v\n%s", err, b)
	}
	var out []string
	for _, c := range idx {
		out = append(out, c.Chat)
	}
	slices.Sort(out)
	return out
}

func TestSaveNormalizesCuratedFilters(t *testing.T) {
	v, _ := curatedVault(t)
	save(t, v, "x", Config{
		Format:     "md",
		Tags:       []string{"Work", "family,work", " Family ", "ab"},
		Chats:      []ChatRef{{2, "z"}, {1, " b "}, {1, "a"}, {1, "b"}},
		Folder:     " /work/clients/ ",
		SinceMonth: " 2025-01", UntilMonth: "2025-01 ",
	})
	got := savedConfig(t, v, "x")
	if want := []string{"ab", "family", "Work"}; !slices.Equal(got.Tags, want) {
		t.Errorf("tags = %q, want %q", got.Tags, want)
	}
	if want := []ChatRef{{1, "a"}, {1, "b"}, {2, "z"}}; !slices.Equal(got.Chats, want) {
		t.Errorf("chats = %v, want %v", got.Chats, want)
	}
	if got.Folder != "work/clients" || got.SinceMonth != "2025-01" || got.UntilMonth != "2025-01" {
		t.Errorf("folder/months = %q %q %q", got.Folder, got.SinceMonth, got.UntilMonth)
	}

	for _, bad := range []Config{
		{Format: "md", SinceMonth: "2025-1"},
		{Format: "md", UntilMonth: "2025-13"},
		{Format: "md", SinceMonth: "2025-01-01"},
		{Format: "md", SinceMonth: "2025-03", UntilMonth: "2025-02"},
		{Format: "md", Chats: []ChatRef{{1, " "}}},
		{Format: "md", Chats: []ChatRef{{0, "bob"}}},
	} {
		if err := Save(context.Background(), v, "bad", "", bad); err == nil {
			t.Errorf("Save(%+v) accepted", bad)
		}
	}
	if ts, _ := Targets(context.Background(), v); len(ts) != 1 {
		t.Fatalf("a refused config was saved: %+v", ts)
	}
}

func TestIncludeFilters(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	work, sub, team := "work", "work/clients", "workshop"
	tags := "Family,urgent"
	for chat, p := range map[string]vault.Pref{
		"bob":          {Folder: &work},
		"carol":        {Folder: &sub, Tags: &tags},
		"123@chatroom": {Folder: &team},
	} {
		if err := v.SetPref(ctx, src.ID, chat, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{"folder", Config{Folder: "work"}, []string{"bob", "carol"}},
		{"subfolder", Config{Folder: "/work/clients/"}, []string{"carol"}},
		{"tag", Config{Tags: []string{"FAMILY", "nope"}}, []string{"carol"}},
		{"chats", Config{Chats: []ChatRef{{src.ID, "123@chatroom"}, {src.ID, "carol"}}}, []string{"123@chatroom", "carol"}},
		{"chats and kind", Config{Chats: []ChatRef{{src.ID, "123@chatroom"}, {src.ID, "carol"}}, Kinds: []string{"direct"}}, []string{"carol"}},
		{"other account", Config{Chats: []ChatRef{{src.ID + 1, "bob"}}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.Format = "md"
			dir := save(t, v, strings.ReplaceAll(tc.name, " ", "_"), tc.cfg)
			runTarget(t, v, strings.ReplaceAll(tc.name, " ", "_"))
			if got := indexChats(t, dir); !slices.Equal(got, tc.want) {
				t.Fatalf("chats = %q, want %q", got, tc.want)
			}
		})
	}

	// Hidden chats stay out of a curated target unless it takes them in.
	hidden := true
	if err := v.SetPref(ctx, src.ID, "carol", vault.Pref{Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	dir := save(t, v, "hid", Config{Format: "md", Folder: "work"})
	runTarget(t, v, "hid")
	if got := indexChats(t, dir); !slices.Equal(got, []string{"bob"}) {
		t.Fatalf("hidden chat exported: %q", got)
	}
	save(t, v, "hid", Config{Format: "md", Folder: "work", Hidden: true})
	runTarget(t, v, "hid")
	if got := indexChats(t, dir); !slices.Equal(got, []string{"bob", "carol"}) {
		t.Fatalf("--hidden lost a chat: %q", got)
	}
}

// A curated target follows the sync scope: a chat that comes into scope is
// exported on the next run, one that leaves has its files removed, without
// waiting for new messages.
func TestCuratedFollowsScope(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	dir := save(t, v, "cur", Config{Format: "md", CuratedOnly: true})
	bob := []string{wx("acct", "direct", "bob", "2026-09.md"), wx("acct", "direct", "bob", "2026-10.md")}
	carol := []string{wx("acct", "direct", "carol", "2026-10.md")}
	group := []string{wx("acct", "group", "123@chatroom", "2026-10.md")}
	all := slices.Sorted(slices.Values(slices.Concat(bob, carol, group)))

	// No scope rows: everything is in scope.
	if r := runTarget(t, v, "cur"); !r.Full || r.Written != 4 {
		t.Fatalf("first run = %+v", r)
	}
	if got := written(t, dir); !slices.Equal(got, all) {
		t.Fatalf("files = %q", got)
	}

	// The curated preset keeps direct chats and drops the group.
	if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Full || r.Written != 0 || r.Removed != 1 {
		t.Fatalf("preset run = %+v", r)
	}
	if got, want := written(t, dir), slices.Concat(bob, carol); !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	if got := indexChats(t, dir); !slices.Equal(got, []string{"bob", "carol"}) {
		t.Fatalf("chats.json = %q", got)
	}

	// Picking the group brings it back; excluding carol drops her.
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"123@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Full || r.Written != 1 || r.Removed != 1 || r.Chats != 1 {
		t.Fatalf("mark run = %+v", r)
	}
	if got, want := written(t, dir), slices.Concat(bob, group); !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}

	// Nothing changed: nothing to do.
	if r := runTarget(t, v, "cur"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("idle run = %+v", r)
	}

	// A kind mode change counts too.
	if err := v.SetScopeKindMode(ctx, src.ID, "direct", vault.ScopeSelected); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Written != 0 || r.Removed != 2 {
		t.Fatalf("kind run = %+v", r)
	}
	if got := written(t, dir); !slices.Equal(got, group) {
		t.Fatalf("files = %q", got)
	}

	// Back to full: all in again. Excluded chats' messages were never deleted.
	if err := v.MarkChats(ctx, src.ID, "", []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetFull); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Written != 3 || r.Removed != 0 {
		t.Fatalf("full run = %+v", r)
	}
	if got := written(t, dir); !slices.Equal(got, all) {
		t.Fatalf("files = %q", got)
	}
}

// Tags do not touch a chat's export stamp, so a tag target diffs what it
// takes in against what it wrote.
func TestTagTargetFollowsTags(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	dir := save(t, v, "fam", Config{Format: "md", Tags: []string{"family"}})
	setTags := func(chat, tags string) {
		t.Helper()
		if err := v.SetPref(ctx, src.ID, chat, vault.Pref{Tags: &tags}); err != nil {
			t.Fatal(err)
		}
	}
	if r := runTarget(t, v, "fam"); r.Written != 0 {
		t.Fatalf("untagged run = %+v", r)
	}
	setTags("bob", "Family")
	if r := runTarget(t, v, "fam"); r.Full || r.Written != 2 || r.Chats != 1 {
		t.Fatalf("tag run = %+v", r)
	}
	setTags("123@chatroom", "work,family")
	setTags("bob", "work")
	if r := runTarget(t, v, "fam"); r.Written != 1 || r.Removed != 2 {
		t.Fatalf("retag run = %+v", r)
	}
	if got, want := written(t, dir), []string{wx("acct", "group", "123@chatroom", "2026-10.md")}; !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	if got := indexChats(t, dir); !slices.Equal(got, []string{"123@chatroom"}) {
		t.Fatalf("chats.json = %q", got)
	}
	if r := runTarget(t, v, "fam"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("idle run = %+v", r)
	}
	// New messages still flow incrementally into a tagged chat.
	sync(t, v, src, "123@chatroom",
		vault.Message{ServerID: 5, LocalType: 1, Time: at("2026-11-01 10:00"), Sender: "bob", Content: []byte("bob:\nnov")})
	if r := runTarget(t, v, "fam"); r.Full || r.Written != 1 {
		t.Fatalf("new message run = %+v", r)
	}
}

func TestMonthWindow(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	dir := save(t, v, "oct", Config{Format: "md", SinceMonth: "2026-10", UntilMonth: "2026-10"})
	if r := runTarget(t, v, "oct"); r.Written != 3 {
		t.Fatalf("first run = %+v", r)
	}
	want := []string{
		wx("acct", "direct", "bob", "2026-10.md"),
		wx("acct", "direct", "carol", "2026-10.md"),
		wx("acct", "group", "123@chatroom", "2026-10.md"),
	}
	if got := written(t, dir); !slices.Equal(got, want) {
		t.Fatalf("files = %q", got)
	}

	// Messages outside the window are not exported.
	sync(t, v, src, "bob",
		vault.Message{ServerID: 9, LocalType: 1, Time: at("2026-11-02 10:00"), Sender: "bob", Content: []byte("nov")})
	sync(t, v, src, "dave",
		vault.Message{ServerID: 10, LocalType: 1, Time: at("2026-11-03 10:00"), Sender: "dave", Content: []byte("nov")})
	if r := runTarget(t, v, "oct"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("out of window run = %+v", r)
	}
	if got := indexChats(t, dir); slices.Contains(got, "dave") {
		t.Fatalf("chats.json lists a chat with nothing in the window: %q", got)
	}

	// Narrowing the window removes the files that fall outside it.
	save(t, v, "oct", Config{Format: "md", SinceMonth: "2026-11"})
	if r := runTarget(t, v, "oct"); !r.Full || r.Written != 2 || r.Removed != 3 {
		t.Fatalf("narrowed run = %+v", r)
	}
	want = []string{wx("acct", "direct", "bob", "2026-11.md"), wx("acct", "direct", "dave", "2026-11.md")}
	if got := written(t, dir); !slices.Equal(got, want) {
		t.Fatalf("files = %q", got)
	}
	if got := indexChats(t, dir); !slices.Equal(got, []string{"bob", "dave"}) {
		t.Fatalf("chats.json = %q", got)
	}

	// A chat coming into a windowed curated target with nothing in the
	// window is not written.
	save(t, v, "cur", Config{Format: "md", CuratedOnly: true, UntilMonth: "2026-09"})
	if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetCurated); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Written != 1 {
		t.Fatalf("curated run = %+v", r)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"123@chatroom"}); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "cur"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("include run = %+v", r)
	}

	// A chat whose messages straddle the window but miss it is not taken
	// in; one with a message in it is.
	sync(t, v, src, "gap",
		vault.Message{ServerID: 30, LocalType: 1, Time: at("2026-08-10 10:00"), Sender: "gap", Content: []byte("aug")},
		vault.Message{ServerID: 31, LocalType: 1, Time: at("2026-10-10 10:00"), Sender: "gap", Content: []byte("oct")})
	sync(t, v, src, "frank",
		vault.Message{ServerID: 32, LocalType: 1, Time: at("2026-09-10 10:00"), Sender: "frank", Content: []byte("sep")})
	if err := v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"gap", "frank"}); err != nil {
		t.Fatal(err)
	}
	sepDir := save(t, v, "sep", Config{Format: "md", CuratedOnly: true, SinceMonth: "2026-09", UntilMonth: "2026-09"})
	if r := runTarget(t, v, "sep"); !r.Full || r.Written != 1 {
		t.Fatalf("sep run = %+v", r)
	}
	if err := v.MarkChats(ctx, src.ID, vault.MarkInclude, []string{"gap", "frank"}); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "sep"); r.Full || r.Written != 1 || r.Removed != 0 {
		t.Fatalf("sep include run = %+v", r)
	}
	want = []string{wx("acct", "direct", "bob", "2026-09.md"), wx("acct", "direct", "frank", "2026-09.md")}
	if got := written(t, sepDir); !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	if r := runTarget(t, v, "sep"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("sep idle run = %+v", r)
	}
}

func countRows(t *testing.T, v *vault.Vault) (exports, files int, runIDs string) {
	t.Helper()
	if err := v.DB.QueryRow(`SELECT count(*), coalesce(group_concat(name || ':' || run_id || ':' || prefs_at), '') FROM exports`).
		Scan(&exports, &runIDs); err != nil {
		t.Fatal(err)
	}
	if err := v.DB.QueryRow(`SELECT count(*) FROM export_files`).Scan(&files); err != nil {
		t.Fatal(err)
	}
	return
}

func TestRunAdHocLeavesTargetsAlone(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	save(t, v, "md", Config{Format: "md"})
	runTarget(t, v, "md")
	e0, f0, r0 := countRows(t, v)
	if e0 != 1 || f0 != 4 {
		t.Fatalf("before: %d exports, %d files", e0, f0)
	}

	if err := v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "adhoc")
	r, err := RunAdHoc(ctx, v, dir, Config{Format: "txt", CuratedOnly: true, Kinds: []string{"direct"}, SinceMonth: "2026-10"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Full || r.Written != 1 || r.Chats != 1 || r.Target != "" {
		t.Fatalf("ad-hoc = %+v", r)
	}
	if got, want := written(t, dir), []string{wx("acct", "direct", "bob", "2026-10.txt")}; !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	if got := indexChats(t, dir); !slices.Equal(got, []string{"bob"}) {
		t.Fatalf("chats.json = %q", got)
	}
	if e, f, rs := countRows(t, v); e != e0 || f != f0 || rs != r0 {
		t.Fatalf("ad-hoc touched the targets: %d %d %q, was %d %d %q", e, f, rs, e0, f0, r0)
	}

	// Running again rewrites in place.
	if r, err := RunAdHoc(ctx, v, dir, Config{Format: "txt", CuratedOnly: true, Kinds: []string{"direct"}, SinceMonth: "2026-10"}, nil); err != nil || r.Written != 1 {
		t.Fatalf("again = %+v, %v", r, err)
	}

	// Its own target still runs incrementally: the ad-hoc run cleared nothing.
	if r := runTarget(t, v, "md"); r.Full {
		t.Fatalf("target rebuilt after ad-hoc run: %+v", r)
	}

	for _, bad := range []Config{{Format: "pdf"}, {Format: "md", SinceMonth: "26-10"}} {
		if _, err := RunAdHoc(ctx, v, filepath.Join(t.TempDir(), "x"), bad, nil); err == nil {
			t.Errorf("RunAdHoc(%+v) accepted", bad)
		}
	}
	if _, err := RunAdHoc(ctx, v, "", Config{Format: "md"}, nil); err == nil {
		t.Error("RunAdHoc with no dir accepted")
	}
}

func TestFormatMonthPlain(t *testing.T) {
	ctx := context.Background()
	v, src := curatedVault(t)
	sync(t, v, src, "bob",
		vault.Message{ServerID: 20, LocalType: 1, Time: at("2026-10-20 10:00"), Sender: "bob", Content: []byte("red \x1b[31mtext\x1b[0m\x07 here")})
	chats, err := v.Chats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(chats, func(c vault.Chat) bool { return c.Chat == "bob" })
	if i < 0 {
		t.Fatal("no bob")
	}
	oct := time.Date(2026, 10, 15, 0, 0, 0, 0, time.Local)
	text, n, err := FormatMonthPlain(ctx, v, chats[i], oct)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("count = %d, want 2", n)
	}
	if !strings.Contains(text, "oct") || !strings.Contains(text, "red text here") || strings.Contains(text, "sep") {
		t.Errorf("text:\n%s", text)
	}
	if strings.ContainsFunc(text, func(r rune) bool { return r == 0x1b || r == 0x07 || (r < 0x20 && r != '\n' && r != '\t') }) {
		t.Errorf("control characters left: %q", text)
	}
	if text, n, err := FormatMonthPlain(ctx, v, chats[i], time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)); err != nil || n != 0 || strings.Contains(text, "oct") {
		t.Errorf("empty month = %q, %d, %v", text, n, err)
	}
}
