package export

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// A group-only speaker has no chat of its own, but an alias set on it must
// still reach the groups it spoke in; tags, notes and reviews must not make
// the export rewrite anything.
func TestGroupOnlySpeakerAlias(t *testing.T) {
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
	sync(t, v, src, "room1@chatroom",
		vault.Message{ServerID: 1, LocalType: 1, Time: at("2026-09-10 11:00"), Content: []byte("wxid_lurker:\nhello all")},
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-10 11:00"), Sender: "me", Content: []byte("me:\nhi")},
	)
	exportAll(t, v)
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "export", "md", "wechat", "acct", "group", "room1@chatroom", "2026-09.md"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read(); !strings.Contains(got, "**wxid_lurker**: hello all") {
		t.Fatalf("before alias:\n%s", got)
	}

	tags, note := "work", "from the team chat"
	if err := v.SetPref(ctx, src.ID, "wxid_lurker", vault.Pref{Tags: &tags, Note: &note, Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Written != 0 {
		t.Fatalf("tags/note/review rewrote files: %+v", r)
	}

	alias := "Lurker Lu"
	if err := v.SetPref(ctx, src.ID, "wxid_lurker", vault.Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Full || r.Written != 2 {
		t.Fatalf("alias on a group-only speaker should rewrite the group, got %+v", r)
	}
	if got := read(); !strings.Contains(got, "**Lurker Lu**: hello all") {
		t.Fatalf("after alias:\n%s", got)
	}
}
