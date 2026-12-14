package export

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// An image archived as a thumbnail and later upgraded to HD rewrites only
// its month; nothing ever moves it back down.
func TestImageUpgradeIsMonotonicAndIncremental(t *testing.T) {
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, _ := v.EnsureSource(ctx, "wechat", "me_0001", "wxid_me")
	sync(t, v, src, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 3, Time: at("2026-09-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`)},
		vault.Message{ServerID: 2, LocalType: 1, Time: at("2026-10-10 10:00"), Sender: "wxid_alice",
			Content: []byte("october")},
	)
	var msgID int64
	if err := v.DB.QueryRowContext(ctx, "SELECT id FROM messages WHERE server_id = 1").Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	store := func(variant, payload string) (vault.Attachment, int) {
		t.Helper()
		sha, rel, size, err := v.StoreMediaBytes([]byte(payload), "jpg")
		if err != nil {
			t.Fatal(err)
		}
		a := vault.Attachment{MessageID: msgID, SourceID: src.ID, Role: "image", Variant: variant,
			Status: vault.MediaStored, SHA256: sha, Ext: "jpg", Size: size, RelPath: rel}
		n, err := v.UpsertAttachments(ctx, []vault.Attachment{a})
		if err != nil {
			t.Fatal(err)
		}
		return a, n
	}
	thumb, _ := store("thumb", "thumb-bytes")
	if err := Save(ctx, v, "md", "", Config{Format: "md"}); err != nil {
		t.Fatal(err)
	}
	exportAll(t, v)

	ups, err := v.UpgradableImages(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 1 || ups[0].MessageID != msgID || ups[0].StoredVariant != "thumb" {
		t.Fatalf("UpgradableImages = %+v", ups)
	}

	// Another thumbnail is no upgrade.
	if _, n := store("thumb", "other-thumb-bytes"); n != 0 {
		t.Fatalf("thumb -> thumb changed %d rows", n)
	}
	if r := exportAll(t, v); r.Written != 0 {
		t.Fatalf("export after no-op upgrade = %+v", r)
	}

	hd, n := store("hd", "hd-bytes")
	if n != 1 {
		t.Fatalf("thumb -> hd changed %d rows", n)
	}
	if r := exportAll(t, v); r.Full || r.Written != 1 {
		t.Fatalf("export after upgrade = %+v, want only September", r)
	}
	md, err := os.ReadFile(filepath.Join(v.Dir, "export", "md", "wechat", "me_0001", "direct", "wxid_alice", "2026-09.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(md), hd.RelPath) || strings.Contains(string(md), thumb.RelPath) {
		t.Fatalf("September does not link the HD image:\n%s", md)
	}
	if _, err := os.Stat(filepath.Join(v.Dir, filepath.FromSlash(thumb.RelPath))); err != nil {
		t.Fatalf("thumbnail blob gone after upgrade: %v", err)
	}

	// Down, sideways and out of stored are all refused.
	if _, n := store("std", "std-bytes"); n != 0 {
		t.Fatalf("hd -> std changed %d rows", n)
	}
	if _, n := store("thumb", "thumb-bytes"); n != 0 {
		t.Fatalf("hd -> thumb changed %d rows", n)
	}
	if n, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: msgID, SourceID: src.ID, Role: "image",
		Variant: "hd", Status: vault.MediaPending}}); err != nil || n != 0 {
		t.Fatalf("stored -> pending changed %d rows (%v)", n, err)
	}
	if r := exportAll(t, v); r.Written != 0 {
		t.Fatalf("export after refused changes = %+v", r)
	}
	if ups, _ := v.UpgradableImages(ctx, src.ID); len(ups) != 0 {
		t.Fatalf("HD image still offered for upgrade: %+v", ups)
	}
}
