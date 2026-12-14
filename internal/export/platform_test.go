package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/parse"
	"github.com/soundadam/chatvault/internal/vault"
)

// twoPlatforms is a vault with a WeChat account (one direct chat, two
// months) and a QQ account (one direct chat and one group, a month each).
func twoPlatforms(t *testing.T) (*vault.Vault, vault.Source, vault.Source) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	wx, err := v.EnsureSource(ctx, "wechat", "wxid_me_1a2b", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	qq, err := v.EnsureSource(ctx, "qq", "10001", "u_me")
	if err != nil {
		t.Fatal(err)
	}
	sync(t, v, wx, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-09-10 10:00"), Sender: "wxid_alice", Content: []byte("sep")},
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-10 10:00"), Sender: "wxid_alice", Content: []byte("oct")},
	)
	sync(t, v, qq, "c2c:u_bob",
		vault.Message{ServerID: 3, LocalType: 2, Time: at("2026-10-11 10:00"), Sender: "u_bob", Content: []byte("qq hi")})
	sync(t, v, qq, "group:777",
		vault.Message{ServerID: 4, LocalType: 2, Time: at("2026-10-12 10:00"), Sender: "u_bob", Content: []byte("qq group")})
	return v, wx, qq
}

func runTarget(t *testing.T, v *vault.Vault, name string) Result {
	t.Helper()
	ts, err := Targets(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range ts {
		if tg.Name == name {
			r, err := Run(context.Background(), v, tg, nil)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
	}
	t.Fatalf("no target %s", name)
	return Result{}
}

// written lists the files under dir, relative to it, but chats.json.
func written(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(p) != "chats.json" {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	slices.Sort(out)
	return out
}

func TestTieredLayoutAcrossPlatforms(t *testing.T) {
	v, _, _ := twoPlatforms(t)
	ctx := context.Background()
	if err := Save(ctx, v, "all", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	runTarget(t, v, "all")
	out := filepath.Join(v.Dir, "export", "all")
	want := []string{
		"qq/10001/direct/c2c_u_bob/2026-10.md",
		"qq/10001/group/group_777/2026-10.md",
		"wechat/wxid_me_1a2b/direct/wxid_alice/2026-09.md",
		"wechat/wxid_me_1a2b/direct/wxid_alice/2026-10.md",
	}
	if got := written(t, out); !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	b, err := os.ReadFile(filepath.Join(out, "chats.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx []indexEntry
	if err := json.Unmarshal(b, &idx); err != nil {
		t.Fatal(err)
	}
	for _, e := range idx {
		if e.Platform == "" || e.Account == "" {
			t.Fatalf("chats.json entry without platform or account: %+v", e)
		}
		if e.Chat == "group:777" && e.Path != "qq/10001/group/group_777" {
			t.Fatalf("chats.json path = %q", e.Path)
		}
	}
}

func TestPlatformsFilter(t *testing.T) {
	v, _, _ := twoPlatforms(t)
	ctx := context.Background()
	if err := Save(ctx, v, "qq", "", Config{Format: "jsonl", Platforms: []string{" QQ", "qq", ""}}); err != nil {
		t.Fatal(err)
	}
	ts, _ := Targets(ctx, v)
	if !slices.Equal(ts[0].Config.Platforms, []string{"qq"}) {
		t.Fatalf("platforms saved as %q", ts[0].Config.Platforms)
	}
	if r := runTarget(t, v, "qq"); r.Written != 2 || r.Chats != 2 {
		t.Fatalf("qq export = %+v", r)
	}
	want := []string{"qq/10001/direct/c2c_u_bob/2026-10.jsonl", "qq/10001/group/group_777/2026-10.jsonl"}
	if got := written(t, filepath.Join(v.Dir, "export", "qq")); !slices.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
	// Widening the filter rebuilds and adds WeChat; the QQ paths stay put.
	if err := Save(ctx, v, "qq", "", Config{Format: "jsonl", Platforms: []string{"qq", "wechat"}}); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "qq"); !r.Full || r.Written != 4 || r.Removed != 0 {
		t.Fatalf("widened export = %+v", r)
	}
	if err := Save(ctx, v, "bad", "", Config{Format: "md", Platforms: []string{"we/chat"}}); err == nil {
		t.Fatal("bad platform accepted")
	}
}

// bumped is a platform's parser with a newer version.
type bumped struct {
	parse.PlatformParser
	version int
}

func (b bumped) Version() int { return b.version }

func TestParserBumpRebuildsOnlyItsPlatform(t *testing.T) {
	v, _, _ := twoPlatforms(t)
	ctx := context.Background()
	if err := Save(ctx, v, "all", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "all"); !r.Full || r.Written != 4 {
		t.Fatalf("first export = %+v", r)
	}
	ts, _ := Targets(ctx, v)
	if pv := ts[0].ParserVersions; pv["wechat"] != parse.PlatformVersion("wechat") || pv["qq"] != parse.PlatformVersion("qq") {
		t.Fatalf("parser versions recorded = %v", pv)
	}
	if r := runTarget(t, v, "all"); r.Written != 0 || len(r.Rebuilt) != 0 {
		t.Fatalf("idle export = %+v", r)
	}
	wxFile := filepath.Join(v.Dir, "export", "all", "wechat", "wxid_me_1a2b", "direct", "wxid_alice", "2026-09.md")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(wxFile, old, old); err != nil {
		t.Fatal(err)
	}

	prev := parse.For("qq")
	parse.Register("qq", bumped{prev, prev.Version() + 1})
	t.Cleanup(func() { parse.Register("qq", prev) })
	r := runTarget(t, v, "all")
	if r.Full || r.Written != 2 || r.Removed != 0 || !slices.Equal(r.Rebuilt, []string{"qq"}) {
		t.Fatalf("export after qq parser bump = %+v", r)
	}
	if st, err := os.Stat(wxFile); err != nil || !st.ModTime().Equal(old) {
		t.Fatalf("WeChat file rewritten: %v", err)
	}
	ts, _ = Targets(ctx, v)
	if got := ts[0].ParserVersions["qq"]; got != prev.Version()+1 {
		t.Fatalf("qq parser version recorded = %d", got)
	}
	if r := runTarget(t, v, "all"); r.Written != 0 {
		t.Fatalf("export after rebuild = %+v", r)
	}

	// A target filtered to WeChat writes nothing for a QQ bump.
	if err := Save(ctx, v, "wx", "", Config{Format: "md", Platforms: []string{"wechat"}}); err != nil {
		t.Fatal(err)
	}
	runTarget(t, v, "wx")
	parse.Register("qq", bumped{prev, prev.Version() + 2})
	if r := runTarget(t, v, "wx"); r.Written != 0 || r.Removed != 0 {
		t.Fatalf("WeChat-only export after qq bump = %+v", r)
	}
}

// A target last written before per-platform versions has only its parser
// column: that was WeChat's version, so it is not rebuilt when it matches.
func TestLegacyParserColumn(t *testing.T) {
	v, _, _ := twoPlatforms(t)
	ctx := context.Background()
	if err := Save(ctx, v, "md", "", Config{Format: "md", Platforms: []string{"wechat"}}); err != nil {
		t.Fatal(err)
	}
	runTarget(t, v, "md")
	if _, err := v.DB.Exec("UPDATE exports SET parser_versions = '', parser = ?", parse.PlatformVersion("wechat")); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "md"); r.Written != 0 || len(r.Rebuilt) != 0 {
		t.Fatalf("legacy target with current parser = %+v", r)
	}
	if _, err := v.DB.Exec(`UPDATE exports SET parser_versions = '{"wechat": -1}'`); err != nil {
		t.Fatal(err)
	}
	if r := runTarget(t, v, "md"); r.Full || r.Written != 2 || !slices.Equal(r.Rebuilt, []string{"wechat"}) {
		t.Fatalf("target after WeChat bump = %+v", r)
	}
}
