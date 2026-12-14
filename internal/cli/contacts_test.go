package cli

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// seedContactsVault is seedAliasVault plus wxid_lurker, who only speaks in
// room1@chatroom, with every message parsed.
func seedContactsVault(t *testing.T) (string, vault.Source) {
	t.Helper()
	dir, src := seedAliasVault(t)
	ctx := context.Background()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 20, LocalType: 1, Time: 1700000020, Content: []byte("wxid_lurker:\nfirst words")},
		{ServerID: 21, LocalType: 1, Time: 1700000021, Content: []byte("wxid_lurker:\nlatest words")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return dir, src
}

func mustRun(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	code, out, errOut := runCLI(dir, stdin, args...)
	if code != 0 {
		t.Fatalf("%v failed (%d): %s%s", args, code, out, errOut)
	}
	return out
}

func TestContactsAuditShowSet(t *testing.T) {
	dir, src := seedContactsVault(t)

	out := mustRun(t, dir, "", "contacts", "audit")
	for _, want := range []string{"3 unaliased chats, 0 drifted names, 0 name collisions, 1 unaliased group speakers",
		"Unaliased active chats", "Unaliased group speakers", "wxid_lurker"} {
		if !strings.Contains(out, want) {
			t.Fatalf("audit lacks %q:\n%s", want, out)
		}
	}

	out = mustRun(t, dir, "", "contacts", "set", "wxid_lurker", "--alias", "Lurker Lu", "--tags", "Work; work, quiet", "--note", " from the team ")
	if !strings.Contains(out, `tags "Work,quiet"`) || !strings.Contains(out, "exports follow on the next sync/export") {
		t.Fatalf("set lurker: %s", out)
	}
	out = mustRun(t, dir, "", "contacts", "show", "Lurker Lu")
	for _, want := range []string{"Lurker Lu (wxid_lurker)", "member (speaks only in groups)", "Work, quiet",
		"from the team", "WorkGroup (2, last", "WorkGroup: latest words", "reviewed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show lacks %q:\n%s", want, out)
		}
	}

	// Alice: alias set, then renamed upstream, then reviewed.
	mustRun(t, dir, "", "contacts", "set", "wxid_alice", "--alias", "Alice")
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	run, _ := v.BeginRun(context.Background(), src, "test")
	if err := run.Contacts(context.Background(), []vault.UpstreamContact{{Username: "wxid_alice", Remark: "Alice2",
		Raw: map[string]any{"remark": "Alice2"}}}); err != nil {
		t.Fatal(err)
	}
	run.Finish(context.Background())
	v.Close()
	out = mustRun(t, dir, "", "contacts", "audit", "--format", "json", "--top", "0")
	var a vault.Audit
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(a.Drifted) != 1 || a.Drifted[0].ReviewedName != "AliceR" || a.Drifted[0].UpstreamName != "Alice2" || len(a.Speakers) != 0 {
		t.Fatalf("audit json = %+v", a)
	}
	if out = mustRun(t, dir, "", "contacts", "audit"); !strings.Contains(out, "AliceR → Alice2") {
		t.Fatalf("drift table:\n%s", out)
	}
	out = mustRun(t, dir, "", "contacts", "set", "Alice", "--reviewed")
	if strings.Contains(out, "exports follow") {
		t.Fatalf("--reviewed alone should not mention exports: %s", out)
	}
	if out = mustRun(t, dir, "", "contacts", "audit"); !strings.Contains(out, "0 drifted names") {
		t.Fatalf("drift after review:\n%s", out)
	}

	for _, args := range [][]string{
		{"contacts", "set", "wxid_alice"},
		{"contacts", "set", "nobody-at-all", "--note", "x"},
		{"contacts", "show", "nobody-at-all"},
		{"contacts", "audit", "--format", "xml"},
		{"contacts", "set", "wxid_alice", "--hide", "--unhide"},
	} {
		if code, _, _ := runCLI(dir, "", args...); code == 0 {
			t.Fatalf("%v should fail", args)
		}
	}
}

func TestAliasCSVTagsNoteMembersContext(t *testing.T) {
	dir, src := seedContactsVault(t)

	out := mustRun(t, dir, "", "alias", "export", "--include-group-members", "--with-context")
	recs, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(recs[0], ","); got != "chat,kind,messages,alias,folder,hidden,tags,note,remark,nickname,history,source,shared_groups,last_active" {
		t.Fatalf("header = %s", got)
	}
	rows := map[string][]string{}
	for _, r := range recs[1:] {
		rows[r[0]] = r
	}
	if l := rows["wxid_lurker"]; l == nil || l[1] != "member" || l[2] != "2" || l[12] != "WorkGroup (2)" || l[13] == "" {
		t.Fatalf("lurker row = %v", l)
	}
	if a := rows["wxid_alice"]; a[12] != "WorkGroup (1)" || !strings.HasPrefix(a[13], "2023-11-1") {
		t.Fatalf("alice row = %v", a)
	}
	out = mustRun(t, dir, "", "alias", "export")
	if strings.Contains(out, "wxid_lurker") || strings.Contains(out, "shared_groups") {
		t.Fatalf("plain export has members or context:\n%s", out)
	}

	// Round trip: fill tags and notes, import, export again.
	csvPath := filepath.Join(t.TempDir(), "people.csv")
	body := "chat,kind,alias,tags,note,shared_groups,last_active,source\n" +
		"wxid_alice,direct,Alice,\"friends, college\",met at uni,WorkGroup (1),2023-11-14,1\n" +
		"wxid_lurker,member,Lurker,work,,WorkGroup (2),2023-11-14,1\n"
	if err := os.WriteFile(csvPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if out = mustRun(t, dir, "", "alias", "import", csvPath); !strings.Contains(out, "2 updated, 0 unchanged; run `chatvault export`") {
		t.Fatalf("import: %s", out)
	}
	if out = mustRun(t, dir, "", "alias", "import", csvPath); !strings.Contains(out, "0 updated, 2 unchanged") {
		t.Fatalf("re-import: %s", out)
	}
	out = mustRun(t, dir, "", "alias", "export", "--include-group-members")
	recs, _ = csv.NewReader(strings.NewReader(out)).ReadAll()
	for _, r := range recs[1:] {
		rows[r[0]] = r
	}
	if a := rows["wxid_alice"]; a[3] != "Alice" || a[6] != "friends,college" || a[7] != "met at uni" {
		t.Fatalf("alice after import = %v", a)
	}
	if l := rows["wxid_lurker"]; l[3] != "Lurker" || l[6] != "work" {
		t.Fatalf("lurker after import = %v", l)
	}

	// Only tags change: no export needed.
	if out = mustRun(t, dir, "chat,tags\nwxid_alice,friends\n", "alias", "import", "-"); strings.TrimSpace(out) != "1 updated, 0 unchanged" {
		t.Fatalf("tags-only import: %q", out)
	}

	// A legacy CSV without tags or note leaves them alone.
	mustRun(t, dir, "chat,alias,folder,hidden\nwxid_alice,Alice A,friends,false\n", "alias", "import", "-")
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	prefs, _ := v.Prefs(context.Background())
	p := prefs[vault.PrefID{SourceID: src.ID, Chat: "wxid_alice"}]
	if p.Alias != "Alice A" || p.Folder != "friends" || p.Tags != "friends" || p.Note != "met at uni" ||
		p.ReviewedName != "AliceR" || p.ReviewedAt == 0 {
		t.Fatalf("alice prefs after legacy import = %+v", p)
	}
}
