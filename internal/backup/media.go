package backup

// Media backup. The vault's media/<xx>/<sha256>.<ext> files are named by
// their content and never change, so a target only ever gains files: a run
// writes the ones it does not have yet and reads none it already has.
//
// A plain target mirrors them under media/<xx>/<sha256>.<ext>, next to
// media/MANIFEST.sha256 (sha256sum format: `cd media && shasum -a 256 -c
// MANIFEST.sha256` checks it) listing the files the target is known to hold.
// A run reads the manifest and the directory listing; a file on the target
// but not in the manifest is taken if its size matches, else written again.
//
// An encrypted target keeps each file as media-age/<xx>/<tag>.age, where tag
// is HMAC-SHA256 of the file's name under the target's media key (in its
// config, so in the vault). The names say nothing about the content, not its
// hash nor its type, yet a run knows which files the target has from the
// listing alone, without an identity. An object decrypts to a header line
// naming the file, then the file, so it restores without any manifest.
//
// Every file's sha256 is checked against its name as it is written, and
// again by Verify and RestoreMedia.

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/soundadam/chatvault/internal/vault"
)

const (
	plainMediaDir  = "media"
	sealedMediaDir = "media-age"
	manifestName   = "MANIFEST.sha256"
	sealedHeader   = "chatvault-media/1 "
)

var (
	mediaName  = regexp.MustCompile(`^[0-9a-f]{64}(\.[a-z0-9]{1,12})?$`)
	sealedName = regexp.MustCompile(`^[0-9a-f]{64}\.age$`)
	shardName  = regexp.MustCompile(`^[0-9a-f]{2}$`)
)

// checkpoint is how often a long media run records its progress.
const checkpoint = 30 * time.Second

// mediaStore is one target's media folder.
type mediaStore interface {
	// missing returns the names in names the target does not hold.
	missing(src string, names map[string]bool) ([]string, error)
	// put writes the vault file src/<xx>/name to the target and returns its
	// size.
	put(src, name string) (int64, error)
	// commit records what the target holds.
	commit() error
}

// backupMedia writes the vault's media files the target lacks.
func backupMedia(ctx context.Context, v *vault.Vault, t Target, rs []age.Recipient, progress func(done, total int64), res *Result) error {
	src := v.MediaDir()
	names, err := listMedia(src, mediaName)
	if err != nil {
		return fmt.Errorf("media: %w", err)
	}
	var m mediaStore
	if len(rs) > 0 {
		key, err := hex.DecodeString(t.Config.MediaKey)
		if err != nil || len(key) != 32 {
			return errors.New("media: the target has no media key; run `chatvault backup add` for it again")
		}
		m = &sealedStore{root: filepath.Join(t.Dir, sealedMediaDir), key: key, rs: rs}
	} else {
		m = &plainStore{root: filepath.Join(t.Dir, plainMediaDir)}
	}
	todo, err := m.missing(src, names)
	if err != nil {
		return fmt.Errorf("media: %w", err)
	}
	var total int64
	for _, n := range todo {
		if st, err := os.Stat(mediaPath(src, n)); err == nil {
			total += st.Size()
		}
	}

	var damaged []string
	last := time.Now()
	for _, n := range todo {
		if err = ctx.Err(); err != nil {
			break
		}
		size, perr := m.put(src, n)
		if errors.Is(perr, errDamaged) {
			damaged = append(damaged, n)
			continue
		}
		if perr != nil {
			err = fmt.Errorf("media %s: %w", n, perr)
			break
		}
		res.MediaAdded++
		res.MediaBytes += size
		progress(res.MediaBytes, total)
		if time.Since(last) > checkpoint {
			if err = m.commit(); err != nil {
				break
			}
			last = time.Now()
		}
	}
	if cerr := m.commit(); err == nil {
		err = cerr
	}
	if err == nil && len(damaged) > 0 {
		err = fmt.Errorf("%d media files in the vault do not match their names and were not backed up: %s",
			len(damaged), strings.Join(damaged[:min(len(damaged), 3)], ", "))
	}
	return err
}

// plainStore keeps media as they are in the vault.
type plainStore struct {
	root    string
	held    map[string]bool // in the manifest and on disk
	existed bool            // the manifest was there
	dirty   bool
}

func (p *plainStore) missing(src string, names map[string]bool) ([]string, error) {
	have, err := listMedia(p.root, mediaName)
	if err != nil {
		return nil, err
	}
	listed, err := readManifest(filepath.Join(p.root, manifestName))
	switch {
	case errors.Is(err, os.ErrNotExist):
		p.dirty = len(have) > 0
	case err != nil:
		return nil, err
	default:
		p.existed = true
	}
	p.held = map[string]bool{}
	for n := range listed {
		if have[n] {
			p.held[n] = true
		} else {
			p.dirty = true // gone from the target; written again below
		}
	}
	var out []string
	for n := range names {
		if p.held[n] {
			continue
		}
		if have[n] && sameSize(mediaPath(src, n), mediaPath(p.root, n)) {
			p.held[n], p.dirty = true, true
			continue
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}

func (p *plainStore) put(src, name string) (int64, error) {
	n, err := writeMedia(mediaPath(src, name), mediaPath(p.root, name), name, nil)
	if err == nil {
		p.held[name], p.dirty = true, true
	}
	return n, err
}

func (p *plainStore) commit() error {
	if !p.dirty || (len(p.held) == 0 && !p.existed) {
		return nil
	}
	names := make([]string, 0, len(p.held))
	for n := range p.held {
		names = append(names, n)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s  %s/%s\n", n[:64], n[:2], n)
	}
	if err := os.MkdirAll(p.root, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(p.root, manifestName), []byte(b.String())); err != nil {
		return err
	}
	p.dirty, p.existed = false, true
	return nil
}

// sealedStore keeps media encrypted under keyed names.
type sealedStore struct {
	root string
	key  []byte
	rs   []age.Recipient
}

func (s *sealedStore) object(name string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(name))
	return hex.EncodeToString(mac.Sum(nil)) + ".age"
}

func (s *sealedStore) missing(_ string, names map[string]bool) ([]string, error) {
	have, err := listMedia(s.root, sealedName)
	if err != nil {
		return nil, err
	}
	var out []string
	for n := range names {
		if !have[s.object(n)] {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *sealedStore) put(src, name string) (int64, error) {
	return writeMedia(mediaPath(src, name), mediaPath(s.root, s.object(name)), name, func(w io.Writer) (io.WriteCloser, error) {
		enc, err := age.Encrypt(w, s.rs...)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(enc, sealedHeader+name+"\n"); err != nil {
			return nil, err
		}
		return enc, nil
	})
}

func (s *sealedStore) commit() error { return nil }

// writeMedia copies src to dst by way of a temporary name, through seal when
// given, and fails with errDamaged, writing nothing, if src's sha256 is not
// the one its name starts with. It returns the size of src.
func writeMedia(src, dst, name string, seal func(io.Writer) (io.WriteCloser, error)) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), ".media-*.tmp")
	if err != nil {
		return 0, err
	}
	tmp := out.Name()
	fail := func(err error) (int64, error) {
		out.Close()
		os.Remove(tmp)
		return 0, err
	}
	bw := bufio.NewWriterSize(out, 1<<20)
	var sink io.WriteCloser = nopCloser{bw}
	if seal != nil {
		if sink, err = seal(bw); err != nil {
			return fail(err)
		}
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(sink, h), in)
	if err != nil {
		return fail(err)
	}
	if hex.EncodeToString(h.Sum(nil)) != name[:64] {
		return fail(errDamaged)
	}
	if err := sink.Close(); err != nil {
		return fail(err)
	}
	if err := bw.Flush(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, nil
}

// MediaReport says what Verify or RestoreMedia found among a target's media.
type MediaReport struct {
	Files    int   // files restored, or checked and found good
	Bytes    int64 // their size
	Existing int   // already at the destination, left alone
	Sealed   int   // encrypted files not checked for want of an identity
	Damaged  []string
	Missing  []string // in the manifest but not on the target
}

// OK says whether nothing was damaged or missing.
func (r MediaReport) OK() bool { return len(r.Damaged) == 0 && len(r.Missing) == 0 }

// MediaIn says whether dir, a target's directory, holds plain or encrypted
// media.
func MediaIn(dir string) (plain, sealed bool) {
	p, _ := listMedia(filepath.Join(dir, plainMediaDir), mediaName)
	s, _ := listMedia(filepath.Join(dir, sealedMediaDir), sealedName)
	return len(p) > 0, len(s) > 0
}

// RestoreMedia copies the media backed up in dir (a target's directory) into
// vaultDir/media, checking each file's sha256 against its name. It never
// overwrites: a file already there is left alone. Damaged files are reported
// and not restored. Encrypted media need ids.
func RestoreMedia(ctx context.Context, dir, vaultDir string, ids []age.Identity) (MediaReport, error) {
	if _, sealed := MediaIn(dir); sealed && len(ids) == 0 {
		return MediaReport{}, errors.New("the media are encrypted; pass the identity file (--identity)")
	}
	return scanMedia(ctx, dir, filepath.Join(vaultDir, "media"), ids)
}

// Report says what Verify found in a target's directory.
type Report struct {
	Copies  int      // vault copies that match their sha256 file
	Damaged []string // vault copies that do not
	Media   MediaReport
}

// OK says whether nothing was damaged or missing.
func (r Report) OK() bool { return len(r.Damaged) == 0 && r.Media.OK() }

// Verify checks every vault copy in dir, a target's directory, against its
// sha256 file and every backed-up media file against its name. Encrypted
// media are only checked when ids are given; they are counted otherwise.
func Verify(ctx context.Context, dir string, ids []age.Identity) (Report, error) {
	var r Report
	cs, err := Copies(dir)
	if err != nil {
		return r, err
	}
	for _, c := range cs {
		switch err := verify(filepath.Join(dir, c)); {
		case errors.Is(err, errDamaged):
			r.Damaged = append(r.Damaged, c)
		case err != nil:
			return r, err
		default:
			r.Copies++
		}
	}
	r.Media, err = scanMedia(ctx, dir, "", ids)
	return r, err
}

// scanMedia reads every media file backed up in dir and checks it; with dst
// it also puts the good ones there.
func scanMedia(ctx context.Context, dir, dst string, ids []age.Identity) (MediaReport, error) {
	var r MediaReport
	root := filepath.Join(dir, plainMediaDir)
	names, err := listMedia(root, mediaName)
	if err != nil {
		return r, err
	}
	listed, err := readManifest(filepath.Join(root, manifestName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	for n := range listed {
		if !names[n] {
			r.Missing = append(r.Missing, plainMediaDir+"/"+n[:2]+"/"+n)
		}
	}
	slices.Sort(r.Missing)
	for _, n := range sorted(names) {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		f, err := os.Open(mediaPath(root, n))
		if err != nil {
			return r, err
		}
		bad, err := r.check(dst, n, f)
		f.Close()
		if err != nil {
			return r, err
		}
		if bad {
			r.Damaged = append(r.Damaged, plainMediaDir+"/"+n[:2]+"/"+n)
		}
	}

	root = filepath.Join(dir, sealedMediaDir)
	objs, err := listMedia(root, sealedName)
	if err != nil {
		return r, err
	}
	if len(ids) == 0 {
		r.Sealed = len(objs)
		return r, nil
	}
	for _, o := range sorted(objs) {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		f, err := os.Open(mediaPath(root, o))
		if err != nil {
			return r, err
		}
		name, in, err := openSealed(f, ids)
		bad := errors.Is(err, errDamaged)
		if err == nil {
			bad, err = r.check(dst, name, in)
		}
		f.Close()
		if bad {
			r.Damaged = append(r.Damaged, sealedMediaDir+"/"+o[:2]+"/"+o)
		} else if err != nil {
			return r, err
		}
	}
	return r, nil
}

// check reads one media file from in, compares its sha256 with its name and,
// with dst, puts it there unless a file of that name is there already. It
// says whether the file is damaged.
func (r *MediaReport) check(dst, name string, in io.Reader) (bool, error) {
	var target string
	if dst != "" {
		target = mediaPath(dst, name)
		if _, err := os.Lstat(target); err == nil {
			r.Existing++
			return false, nil
		}
	}
	src := &readErr{r: in}
	h := sha256.New()
	var w io.Writer = h
	var out *os.File
	if target != "" {
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return false, err
		}
		var err error
		if out, err = os.CreateTemp(filepath.Dir(target), ".media-*.tmp"); err != nil {
			return false, err
		}
		defer os.Remove(out.Name()) // a no-op once renamed
		defer out.Close()
		w = io.MultiWriter(out, h)
	}
	n, err := io.Copy(w, src)
	if src.err != nil || (err == nil && hex.EncodeToString(h.Sum(nil)) != name[:64]) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if out != nil {
		if err := out.Close(); err != nil {
			return false, err
		}
		if err := os.Rename(out.Name(), target); err != nil {
			return false, err
		}
	}
	r.Files++
	r.Bytes += n
	return false, nil
}

// openSealed reads an encrypted object's header and returns the name of the
// file in it and a reader for the file. A wrong identity is an error; an
// object that does not decrypt is errDamaged.
func openSealed(f *os.File, ids []age.Identity) (string, io.Reader, error) {
	dec, err := age.Decrypt(bufio.NewReader(f), ids...)
	var nomatch *age.NoIdentityMatchError
	if errors.As(err, &nomatch) {
		return "", nil, fmt.Errorf("%s: none of the identities can decrypt it; were the target's recipients changed?", filepath.Base(f.Name()))
	}
	if err != nil {
		return "", nil, errDamaged
	}
	br := bufio.NewReader(dec)
	line, err := br.ReadString('\n')
	name, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), sealedHeader)
	if err != nil || !ok || !mediaName.MatchString(name) {
		return "", nil, errDamaged
	}
	return name, br, nil
}

// listMedia returns the names of the files under root/<xx>/ that match re
// and are in their own shard. A missing root holds nothing.
func listMedia(root string, re *regexp.Regexp) (map[string]bool, error) {
	out := map[string]bool{}
	shards, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, s := range shards {
		if !s.IsDir() || !shardName.MatchString(s.Name()) {
			continue
		}
		ents, err := os.ReadDir(filepath.Join(root, s.Name()))
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if n := e.Name(); e.Type().IsRegular() && re.MatchString(n) && n[:2] == s.Name() {
				out[n] = true
			}
		}
	}
	return out, nil
}

// readManifest reads a plain target's MANIFEST.sha256; lines that do not
// name a media file by its own hash are ignored.
func readManifest(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		sum, p, ok := strings.Cut(l, "  ")
		n := filepath.Base(filepath.FromSlash(p))
		if ok && mediaName.MatchString(n) && n[:64] == sum && p == n[:2]+"/"+n {
			out[n] = true
		}
	}
	return out, nil
}

func mediaPath(root, name string) string { return filepath.Join(root, name[:2], name) }

func sameSize(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && sa.Size() == sb.Size()
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// readErr remembers a read error, to tell a damaged source from a failed
// destination.
type readErr struct {
	r   io.Reader
	err error
}

func (e *readErr) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF {
		e.err = err
	}
	return n, err
}
