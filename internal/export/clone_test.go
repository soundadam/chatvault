package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestAssetName(t *testing.T) {
	for _, c := range []struct{ name, ext, want string }{
		{"spec_v2.pdf", "pdf", "spec_v2.pdf"},
		{"Spec V2.PDF", "pdf", "Spec V2.pdf"},
		{"季度 报告（终版）[2].docx", "docx", "季度 报告（终版）_2_.docx"},
		{"../../etc/passwd", "", "passwd"},
		{`..\..\Windows\evil.exe`, "exe", "evil.exe"},
		{"..", "pdf", ""},
		{".hidden.pdf", "pdf", "hidden.pdf"},
		{"a:b*c?d\"e<f>g|h#i%j.txt", "txt", "a_b_c_d_e_f_g_h_i_j.txt"},
		{"notes", "md", "notes.md"},
		{"archive.tar.gz", "gz", "archive.tar.gz"},
		{"photo.jpeg", "pdf", "photo.jpeg.pdf"},
		{"line\nbreak.txt", "txt", "linebreak.txt"},
		{"", "pdf", ""},
		{"   ", "pdf", ""},
	} {
		if got := assetName(c.name, c.ext); got != c.want {
			t.Errorf("assetName(%q, %q) = %q, want %q", c.name, c.ext, got, c.want)
		}
	}
	long := assetName(strings.Repeat("长", 200)+".pdf", "pdf")
	if len(long) > maxAssetName || !utf8.ValidString(long) || !strings.HasSuffix(long, "长.pdf") {
		t.Errorf("long name = %q (%d bytes)", long, len(long))
	}
}

var mdLink = regexp.MustCompile(`\]\(<([^>]+)>\)`)

func TestCloneModeExport(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "wechat", "me_0001", "wxid_me")
	sync(t, v, src, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 49 | (6 << 32), Time: at("2026-09-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>../季度 报告 [终版].pdf</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`)},
		vault.Message{ServerID: 2, LocalType: 3, Time: at("2026-10-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`)},
	)
	sync(t, v, src, "wxid_bob",
		vault.Message{ServerID: 3, LocalType: 3, Time: at("2026-10-11 10:00"), Sender: "wxid_bob",
			Content: []byte(`<msg><img md5="def" length="10"/></msg>`)},
	)
	attach := func(serverID int64, role, filename, ext, payload string) vault.Attachment {
		t.Helper()
		var id int64
		if err := v.DB.QueryRowContext(ctx, "SELECT id FROM messages WHERE server_id = ?", serverID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		sha, rel, size, err := v.StoreMediaBytes([]byte(payload), ext)
		if err != nil {
			t.Fatal(err)
		}
		a := vault.Attachment{MessageID: id, SourceID: src.ID, Role: role, Variant: "orig", Status: vault.MediaStored,
			SHA256: sha, Ext: ext, Filename: filename, Size: size, RelPath: rel}
		if _, err := v.UpsertAttachments(ctx, []vault.Attachment{a}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	pdf := attach(1, "file", "../季度 报告 [终版].pdf", "pdf", "pdf-bytes")
	img := attach(2, "image", "", "jpg", "alice-jpg")
	attach(3, "image", "", "jpg", "bob-jpg")

	out := filepath.Join(t.TempDir(), "Obsidian", "WeChat") // outside the vault
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "obs", out, Config{Format: "md", MediaMode: MediaClone}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "obsj", filepath.Join(out, "..", "jsonl"), Config{Format: "jsonl", MediaMode: MediaClone}); err != nil {
		t.Fatal(err)
	}
	run := func(name string) Result {
		t.Helper()
		ts, _ := Targets(ctx, v)
		for _, tgt := range ts {
			if tgt.Name == name {
				r, err := Run(ctx, v, tgt, nil)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
		}
		t.Fatalf("no target %s", name)
		return Result{}
	}
	r := run("obs")
	if r.AssetsCloned != 3 || r.Unavailable != 0 {
		t.Fatalf("first clone export = %+v", r)
	}
	wantPDF := filepath.Join(out, AssetsDir, "files", pdf.SHA256[:8]+"-季度 报告 _终版_.pdf")
	if b, err := os.ReadFile(wantPDF); err != nil || string(b) != "pdf-bytes" {
		t.Fatalf("readable pdf clone: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(out, AssetsDir, "images", img.SHA256[:2], img.SHA256+".jpg")); err != nil {
		t.Fatalf("hashed image clone: %v", err)
	}
	// Every link resolves inside the export directory.
	err = filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(p, ".md") {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, m := range mdLink.FindAllStringSubmatch(string(b), -1) {
			target := filepath.Clean(filepath.Join(filepath.Dir(p), filepath.FromSlash(m[1])))
			if rel, err := filepath.Rel(out, target); err != nil || !filepath.IsLocal(rel) {
				t.Errorf("%s links outside the export: %s", p, m[1])
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: broken link %s", p, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	jr := run("obsj")
	if jr.AssetsCloned != 3 {
		t.Fatalf("jsonl clone export = %+v", jr)
	}
	jl, _ := os.ReadFile(filepath.Join(out, "..", "jsonl", "wechat", "me_0001", "direct", "wxid_alice", "2026-09.jsonl"))
	var rec struct {
		Attachments []exportAttachment `json:"attachments"`
	}
	json.Unmarshal(jl, &rec)
	if len(rec.Attachments) != 1 || !strings.HasPrefix(rec.Attachments[0].Path, "../../../../"+AssetsDir+"/files/") || rec.Attachments[0].VaultPath != pdf.RelPath {
		t.Fatalf("jsonl attachment = %+v", rec.Attachments)
	}

	// Nothing new: nothing copied again.
	before, _ := os.Stat(wantPDF)
	if r := run("obs"); r.Written != 0 || r.AssetsCloned != 0 {
		t.Fatalf("second export = %+v", r)
	}
	// A new message rewrites its month but copies no asset again.
	sync(t, v, src, "wxid_alice", vault.Message{ServerID: 9, LocalType: 1, Time: at("2026-09-11 10:00"), Sender: "wxid_alice", Content: []byte("more")})
	if r := run("obs"); r.Written != 1 || r.AssetsCloned != 0 || r.AssetsRemoved != 0 {
		t.Fatalf("incremental export = %+v", r)
	}
	if after, _ := os.Stat(wantPDF); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("unchanged asset rewritten")
	}

	// Hiding bob prunes his image, and only it.
	hide := true
	if err := v.SetPref(ctx, src.ID, "wxid_bob", vault.Pref{Hidden: &hide}); err != nil {
		t.Fatal(err)
	}
	if r := run("obs"); r.AssetsRemoved != 1 {
		t.Fatalf("export after hiding = %+v", r)
	}
	if _, err := os.Stat(wantPDF); err != nil {
		t.Fatal("alice's asset pruned")
	}
	// Something the user put in _assets is left alone.
	mine := filepath.Join(out, AssetsDir, "my notes.txt")
	os.WriteFile(mine, []byte("x"), 0o644)

	// none: no links and no _assets left behind.
	if err := Save(ctx, v, "obs", out, Config{Format: "md", MediaMode: MediaNone}); err != nil {
		t.Fatal(err)
	}
	if r := run("obs"); !r.Full || r.AssetsRemoved != 2 {
		t.Fatalf("switch to none = %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(out, "wechat", "me_0001", "direct", "wxid_alice", "2026-09.md"))
	if strings.Contains(string(b), "](") || !strings.Contains(string(b), "[文件]") {
		t.Fatalf("none mode still links:\n%s", b)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("user's file in _assets removed")
	}
	if err := Save(ctx, v, "bad", "", Config{Format: "md", MediaMode: "symlink"}); err == nil {
		t.Fatal("unknown media mode accepted")
	}
}

func TestChatDirAvoidsAssets(t *testing.T) {
	c := vault.Chat{Platform: "wechat", Account: "acct", Kind: "direct", Chat: "wxid_a", Folder: "_Assets/x"}
	if got := chatDir(&c, LayoutFlat); got != filepath.Join("_Assets_", "x", "wxid_a") {
		t.Fatalf("flat chatDir = %q", got)
	}
	// A tiered layout starts with the platform, so a folder can be called
	// anything.
	if got := chatDir(&c, ""); got != filepath.Join("wechat", "acct", "direct", "_Assets", "x", "wxid_a") {
		t.Fatalf("tiered chatDir = %q", got)
	}
}

func TestCloneRelBuckets(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	for _, c := range []struct {
		a    vault.Attachment
		want string
	}{
		{vault.Attachment{Role: "image", SHA256: sha, Ext: "jpg"}, "_assets/images/ab/" + sha + ".jpg"},
		{vault.Attachment{Role: "thumb", SHA256: sha, Ext: "jpg"}, "_assets/images/ab/" + sha + ".jpg"},
		{vault.Attachment{Role: "video", SHA256: sha, Ext: "mp4"}, "_assets/videos/ab/" + sha + ".mp4"},
		{vault.Attachment{Role: "voice", SHA256: sha, Ext: "silk"}, "_assets/voice/ab/" + sha + ".silk"},
		{vault.Attachment{Role: "file", SHA256: sha, Ext: "pdf", Filename: "plan.pdf"}, "_assets/files/abababab-plan.pdf"},
		{vault.Attachment{Role: "file", SHA256: sha, Ext: "pdf"}, "_assets/files/ab/" + sha + ".pdf"},
		{vault.Attachment{Role: "sticker", SHA256: sha, Ext: "gif"}, "_assets/other/ab/" + sha + ".gif"},
	} {
		if got := cloneRel(c.a); got != c.want {
			t.Errorf("cloneRel(%s) = %q, want %q", c.a.Role, got, c.want)
		}
		if !assetPattern.MatchString(strings.TrimPrefix(cloneRel(c.a), AssetsDir+"/")) {
			t.Errorf("pruneAssets would not recognise %q", cloneRel(c.a))
		}
	}
	if got := playableRel(sha, "m4a"); got != "_assets/voice/ab/"+sha+".m4a" {
		t.Errorf("playableRel = %q", got)
	}
}

// A clone target written before _assets/ had buckets is rewritten whole on
// its next run: links move to the buckets and the old flat clones go.
func TestCloneMigratesFlatAssets(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "wechat", "me_0001", "wxid_me")
	sync(t, v, src, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 3, Time: at("2026-10-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`)})
	var id int64
	if err := v.DB.QueryRowContext(ctx, "SELECT id FROM messages WHERE server_id = 1").Scan(&id); err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := v.StoreMediaBytes([]byte("jpg-bytes"), "jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: id, SourceID: src.ID, Role: "image", Variant: "orig",
		Status: vault.MediaStored, SHA256: sha, Ext: "jpg", Size: size, RelPath: rel}}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := Save(ctx, v, "obs", out, Config{Format: "md", MediaMode: MediaClone}); err != nil {
		t.Fatal(err)
	}
	exportAll(t, v)
	// Make it look as an older chatvault left it: the clone at the top of
	// _assets/, and a stray named clone nothing links.
	legacy := filepath.Join(out, AssetsDir, sha[:2], sha+".jpg")
	os.MkdirAll(filepath.Dir(legacy), 0o755)
	os.WriteFile(legacy, []byte("jpg-bytes"), 0o644)
	stray := filepath.Join(out, AssetsDir, "0123abcd-old.pdf")
	os.WriteFile(stray, []byte("x"), 0o644)
	if !hasLegacyAssets(out) {
		t.Fatal("legacy assets not found")
	}
	r := exportAll(t, v)
	if !r.Full || r.AssetsRemoved != 2 {
		t.Fatalf("migrating export = %+v", r)
	}
	for _, p := range []string{legacy, filepath.Dir(legacy), stray} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still there: %v", p, err)
		}
	}
	md, _ := os.ReadFile(filepath.Join(out, "wechat", "me_0001", "direct", "wxid_alice", "2026-10.md"))
	if want := "../../../../_assets/images/" + sha[:2] + "/" + sha + ".jpg"; !strings.Contains(string(md), want) {
		t.Fatalf("md does not link %s:\n%s", want, md)
	}
	if r := exportAll(t, v); r.Full || r.Written != 0 {
		t.Fatalf("export after migration = %+v", r)
	}
}
