package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

func storeMedia(t *testing.T, v *vault.Vault, data, ext string) string {
	t.Helper()
	_, rel, _, err := v.StoreMediaBytes([]byte(data), ext)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Base(rel)
}

func run(t *testing.T, v *vault.Vault, name string) Result {
	t.Helper()
	r, err := Run(context.Background(), v, target(t, v, name), false, nil)
	if err != nil {
		t.Fatalf("run %s: %v", name, err)
	}
	return r
}

func TestMediaBackupPlainIsIncremental(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	a := storeMedia(t, v, "photo-a", "jpg")
	b := storeMedia(t, v, "voice-b", "silk")
	os.WriteFile(filepath.Join(v.MediaDir(), a[:2], ".media-123.tmp"), []byte("x"), 0o600)
	if err := Save(ctx, v, "usb", dir, Config{IncludeMedia: true}); err != nil {
		t.Fatal(err)
	}

	r := run(t, v, "usb")
	if r.Skipped || !r.Media || r.MediaAdded != 2 || r.MediaBytes != int64(len("photo-a")+len("voice-b")) {
		t.Fatalf("first run: %+v", r)
	}
	for n, want := range map[string]string{a: "photo-a", b: "voice-b"} {
		got, err := os.ReadFile(filepath.Join(dir, "media", n[:2], n))
		if err != nil || string(got) != want {
			t.Fatalf("%s on target: %q %v", n, got, err)
		}
	}
	man, err := os.ReadFile(filepath.Join(dir, "media", manifestName))
	if err != nil || strings.Count(string(man), "\n") != 2 || !strings.Contains(string(man), a[:64]+"  "+a[:2]+"/"+a+"\n") {
		t.Fatalf("manifest:\n%s %v", man, err)
	}

	// Nothing new: the copy is skipped and no media file is written.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "media", a[:2], a), old, old)
	if r := run(t, v, "usb"); !r.Skipped || r.MediaAdded != 0 {
		t.Fatalf("second run: %+v", r)
	}
	// A new media file is added alone, though the vault copy is unchanged.
	c := storeMedia(t, v, "file-c", "pdf")
	if r := run(t, v, "usb"); !r.Skipped || r.MediaAdded != 1 || r.MediaBytes != int64(len("file-c")) {
		t.Fatalf("third run: %+v", r)
	}
	if st, _ := os.Stat(filepath.Join(dir, "media", a[:2], a)); !st.ModTime().Equal(old) {
		t.Fatal("an existing media file was written again")
	}
	if _, err := os.Stat(filepath.Join(dir, "media", c[:2], c)); err != nil {
		t.Fatal(err)
	}

	// A lost media folder is written again even though the copy is skipped.
	os.RemoveAll(filepath.Join(dir, "media"))
	if r := run(t, v, "usb"); !r.Skipped || r.MediaAdded != 3 {
		t.Fatalf("after losing media/: %+v", r)
	}
	// Files without a manifest are taken by size, not written again.
	os.Remove(filepath.Join(dir, "media", manifestName))
	if r := run(t, v, "usb"); r.MediaAdded != 0 {
		t.Fatalf("without a manifest: %+v", r)
	}
	if man, _ := os.ReadFile(filepath.Join(dir, "media", manifestName)); strings.Count(string(man), "\n") != 3 {
		t.Fatalf("manifest not rebuilt:\n%s", man)
	}
	rep, err := Verify(ctx, dir, nil)
	if err != nil || !rep.OK() || rep.Copies != 1 || rep.Media.Files != 3 {
		t.Fatalf("verify: %+v %v", rep, err)
	}
	filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".tmp") {
			t.Errorf("temporary file left on the target: %s", p)
		}
		return nil
	})

	// A vault file that does not match its name is reported, not copied.
	d := storeMedia(t, v, "video-d", "mp4")
	os.WriteFile(filepath.Join(v.MediaDir(), d[:2], d), []byte("video-X"), 0o600)
	if _, err := Run(ctx, v, target(t, v, "usb"), false, nil); err == nil || !strings.Contains(err.Error(), d) {
		t.Fatalf("damaged vault file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "media", d[:2], d)); err == nil {
		t.Fatal("a damaged file was backed up")
	}
}

func TestMediaOffByDefault(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	storeMedia(t, v, "photo", "jpg")
	if err := Save(ctx, v, "d", dir, Config{}); err != nil {
		t.Fatal(err)
	}
	if r := run(t, v, "d"); r.Media || r.MediaAdded != 0 {
		t.Fatalf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "media")); err == nil {
		t.Fatal("media backed up without include_media")
	}
}

func TestMediaBackupEncryptedRoundTrip(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	a := storeMedia(t, v, "photo-a", "jpg")
	b := storeMedia(t, v, strings.Repeat("long voice ", 20000), "silk")

	idFile := filepath.Join(t.TempDir(), "backup.key")
	rcpt, err := Keygen(idFile)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ReadIdentities(idFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Recipients: []string{rcpt}, IncludeMedia: true}
	if err := Save(ctx, v, "cloud", dir, cfg); err != nil {
		t.Fatal(err)
	}
	key := target(t, v, "cloud").Config.MediaKey
	if len(key) != 64 {
		t.Fatalf("media key %q", key)
	}
	if err := Save(ctx, v, "cloud", dir, Config{Recipients: []string{rcpt}, IncludeMedia: true, Keep: 3}); err != nil {
		t.Fatal(err)
	}
	if got := target(t, v, "cloud").Config.MediaKey; got != key {
		t.Fatal("saving the target again changed its media key")
	}

	r := run(t, v, "cloud")
	if r.MediaAdded != 2 {
		t.Fatalf("first run: %+v", r)
	}
	objs, _ := listMedia(filepath.Join(dir, sealedMediaDir), sealedName)
	if len(objs) != 2 {
		t.Fatalf("objects: %v", objs)
	}
	for o := range objs {
		if strings.HasPrefix(o, a[:64]) || strings.HasPrefix(o, b[:64]) {
			t.Fatalf("object name %s gives away the content hash", o)
		}
		raw, _ := os.ReadFile(filepath.Join(dir, sealedMediaDir, o[:2], o))
		if bytes.Contains(raw, []byte("photo-a")) || bytes.Contains(raw, []byte(".jpg")) {
			t.Fatal("object is not encrypted")
		}
	}
	if _, err := os.Stat(filepath.Join(dir, plainMediaDir)); err == nil {
		t.Fatal("an encrypted target got plain media")
	}
	if r := run(t, v, "cloud"); r.MediaAdded != 0 {
		t.Fatalf("second run encrypted again: %+v", r)
	}

	// Without the identity, verify counts the encrypted files; restore refuses.
	rep, err := Verify(ctx, dir, nil)
	if err != nil || rep.Media.Sealed != 2 || rep.Media.Files != 0 {
		t.Fatalf("verify without identity: %+v %v", rep, err)
	}
	to := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreMedia(ctx, dir, to, nil); err == nil {
		t.Fatal("restored encrypted media without an identity")
	}
	rep, err = Verify(ctx, dir, ids)
	if err != nil || !rep.OK() || rep.Media.Files != 2 {
		t.Fatalf("verify: %+v %v", rep, err)
	}

	if err := Restore(ctx, r.File, filepath.Join(to, "vault.sqlite"), ids); err != nil {
		t.Fatal(err)
	}
	mr, err := RestoreMedia(ctx, dir, to, ids)
	if err != nil || !mr.OK() || mr.Files != 2 {
		t.Fatalf("restore media: %+v %v", mr, err)
	}
	for _, n := range []string{a, b} {
		want, _ := os.ReadFile(filepath.Join(v.MediaDir(), n[:2], n))
		got, err := os.ReadFile(filepath.Join(to, "media", n[:2], n))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("restored %s differs: %v", n, err)
		}
	}
	// Restoring again leaves what is there alone.
	if mr, err := RestoreMedia(ctx, dir, to, ids); err != nil || mr.Existing != 2 || mr.Files != 0 {
		t.Fatalf("second restore: %+v %v", mr, err)
	}

	// The wrong identity is an error, not damage.
	other := filepath.Join(t.TempDir(), "other.key")
	Keygen(other)
	wrong, _ := ReadIdentities(other)
	if _, err := Verify(ctx, dir, wrong); err == nil || !strings.Contains(err.Error(), "identities") {
		t.Fatalf("wrong identity: %v", err)
	}
}

func TestMediaDamageIsDetected(t *testing.T) {
	ctx := context.Background()
	tick(t)
	v, src, dir := setup(t)
	addRun(t, v, src, 1)
	a := storeMedia(t, v, "photo-a", "jpg")
	b := storeMedia(t, v, "photo-b", "jpg")
	c := storeMedia(t, v, "photo-c", "png")

	idFile := filepath.Join(t.TempDir(), "backup.key")
	rcpt, _ := Keygen(idFile)
	ids, _ := ReadIdentities(idFile)
	plain, sealed := filepath.Join(dir, "plain"), filepath.Join(dir, "sealed")
	if err := Save(ctx, v, "plain", plain, Config{IncludeMedia: true}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "sealed", sealed, Config{Recipients: []string{rcpt}, IncludeMedia: true}); err != nil {
		t.Fatal(err)
	}
	run(t, v, "plain")
	run(t, v, "sealed")

	// Plain: one file changed, one gone.
	os.WriteFile(filepath.Join(plain, "media", a[:2], a), []byte("photo-X"), 0o600)
	os.Remove(filepath.Join(plain, "media", b[:2], b))
	rep, err := Verify(ctx, plain, nil)
	if err != nil || rep.OK() || len(rep.Media.Damaged) != 1 || rep.Media.Damaged[0] != "media/"+a[:2]+"/"+a ||
		len(rep.Media.Missing) != 1 || !strings.HasSuffix(rep.Media.Missing[0], b) || rep.Media.Files != 1 {
		t.Fatalf("verify plain: %+v %v", rep, err)
	}
	to := t.TempDir()
	mr, err := RestoreMedia(ctx, plain, to, nil)
	if err != nil || mr.Files != 1 || len(mr.Damaged) != 1 {
		t.Fatalf("restore plain: %+v %v", mr, err)
	}
	if _, err := os.Stat(filepath.Join(to, "media", a[:2], a)); err == nil {
		t.Fatal("a damaged file was restored")
	}
	if _, err := os.Stat(filepath.Join(to, "media", c[:2], c)); err != nil {
		t.Fatal(err)
	}
	// The next run puts back the missing file; the damaged one has the right
	// size, so only verify finds it.
	if r := run(t, v, "plain"); r.MediaAdded != 1 {
		t.Fatalf("repair run: %+v", r)
	}

	// Encrypted: flip a byte in one object.
	objs, _ := listMedia(filepath.Join(sealed, sealedMediaDir), sealedName)
	o := sorted(objs)[0]
	p := filepath.Join(sealed, sealedMediaDir, o[:2], o)
	raw, _ := os.ReadFile(p)
	raw[len(raw)-5] ^= 0xff
	os.WriteFile(p, raw, 0o600)
	rep, err = Verify(ctx, sealed, ids)
	if err != nil || rep.OK() || len(rep.Media.Damaged) != 1 || rep.Media.Files != 2 {
		t.Fatalf("verify sealed: %+v %v", rep, err)
	}
	mr, err = RestoreMedia(ctx, sealed, t.TempDir(), ids)
	if err != nil || mr.Files != 2 || len(mr.Damaged) != 1 {
		t.Fatalf("restore sealed: %+v %v", mr, err)
	}

	// A damaged vault copy is reported too.
	cs, _ := Copies(sealed)
	cp := filepath.Join(sealed, cs[0])
	raw, _ = os.ReadFile(cp)
	raw[len(raw)/2] ^= 0xff
	os.WriteFile(cp, raw, 0o600)
	if rep, err := Verify(ctx, sealed, ids); err != nil || len(rep.Damaged) != 1 || rep.Copies != 0 {
		t.Fatalf("verify damaged copy: %+v %v", rep, err)
	}
}
