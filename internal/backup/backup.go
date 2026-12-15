// Package backup copies the vault database to other places: a consistent
// snapshot of vault.sqlite (VACUUM INTO), zstd-compressed and, when the
// target has recipients, age-encrypted, written under a timestamped name next
// to a sha256 file. A target skips the copy when nothing in the vault changed
// since its last one, and keeps only its newest few.
//
// Only vault.sqlite is copied, and the archived media/ files when the target
// includes them (see media.go). The WeChat snapshots and decrypted copies can
// be made again from WeChat, exports can be rebuilt from the vault, and
// keys.json must not leave the machine.
package backup

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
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
	"github.com/klauspost/compress/zstd"

	"github.com/soundadam/chatvault/internal/vault"
)

// Identity is an age private key, for restoring encrypted copies.
type Identity = age.Identity

// DefaultKeep is how many copies a target keeps when not told otherwise.
const DefaultKeep = 10

// Config is a target's settings.
type Config struct {
	// Recipients are age public keys (age1…); the copies are encrypted to
	// all of them. Empty means the copies are not encrypted.
	Recipients []string `json:"recipients,omitempty"`
	// Keep is how many copies to keep; 0 keeps all.
	Keep int `json:"keep"`
	// IncludeMedia also backs up the vault's media/ files, incrementally.
	IncludeMedia bool `json:"include_media,omitempty"`
	// MediaKey (hex) names an encrypted target's media files; see media.go.
	// Save makes it and keeps it across changes to the target.
	MediaKey string `json:"media_key,omitempty"`
}

// Target is a named backup destination.
type Target struct {
	Name     string
	Dir      string
	Config   Config
	State    string // the vault's state at the last copy
	LastFile string
	Updated  int64
}

// Encrypted says whether the target's copies are encrypted.
func (t Target) Encrypted() bool { return len(t.Config.Recipients) > 0 }

// Targets lists the vault's backup targets.
func Targets(ctx context.Context, v *vault.Vault) ([]Target, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT name, dir, config, state, coalesce(last_file, ''), coalesce(updated_at, 0) FROM backups ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Target
	for rows.Next() {
		var t Target
		var cfg string
		if err := rows.Scan(&t.Name, &t.Dir, &cfg, &t.State, &t.LastFile, &t.Updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &t.Config); err != nil {
			return nil, fmt.Errorf("backup %s: %w", t.Name, err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Save creates or changes a target. The directory is created now, while the
// user is there to see it; a later run never creates it, so an unmounted
// drive is reported instead of filled in on the local disk.
func Save(ctx context.Context, v *vault.Vault, name, dir string, cfg Config) error {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("bad backup name %q", name)
	}
	if dir == "" {
		return errors.New("a backup needs a directory (--dir)")
	}
	if cfg.Keep < 0 {
		return fmt.Errorf("keep must be 0 (all) or more, not %d", cfg.Keep)
	}
	if _, err := recipients(cfg.Recipients); err != nil {
		return err
	}
	if err := mediaKey(ctx, v, name, &cfg); err != nil {
		return err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if inside(v.Dir, dir) {
		return fmt.Errorf("%s is inside the vault; a backup belongs somewhere else", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(cfg)
	// A changed config takes effect at the next run, not when the vault
	// next changes.
	_, err = v.DB.ExecContext(ctx, `INSERT INTO backups (name, dir, config) VALUES (?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET dir = excluded.dir, config = excluded.config,
		state = CASE WHEN dir = excluded.dir AND config = excluded.config THEN state ELSE '' END`,
		name, dir, string(b))
	return err
}

// mediaKey gives an encrypted target the media key it had before, or a new
// one when it starts including media. A new key would mean encrypting every
// media file again under new names.
func mediaKey(ctx context.Context, v *vault.Vault, name string, cfg *Config) error {
	if len(cfg.Recipients) == 0 || cfg.MediaKey != "" {
		return nil
	}
	var old string
	err := v.DB.QueryRowContext(ctx, "SELECT config FROM backups WHERE name = ?", name).Scan(&old)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var prev Config
	if old != "" {
		json.Unmarshal([]byte(old), &prev)
	}
	switch {
	case prev.MediaKey != "":
		cfg.MediaKey = prev.MediaKey
	case cfg.IncludeMedia:
		var k [32]byte
		rand.Read(k[:])
		cfg.MediaKey = hex.EncodeToString(k[:])
	}
	return nil
}

// Remove forgets a target. Its copies stay where they are.
func Remove(ctx context.Context, v *vault.Vault, name string) error {
	res, err := v.DB.ExecContext(ctx, "DELETE FROM backups WHERE name = ?", name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no backup named %q", name)
	}
	return nil
}

// Result says what one backup run did.
type Result struct {
	Target  string
	File    string // the copy written, empty when skipped
	Size    int64
	Skipped bool // nothing changed since the last copy
	Pruned  int  // older copies removed
	Took    time.Duration

	Media      bool  // the target includes media/
	MediaAdded int   // media files written this run
	MediaBytes int64 // their size (before encryption)
}

// Progress reports bytes of the snapshot compressed so far.
type Progress func(target string, done, total int64)

// now is the clock copies are named by; tests move it.
var now = time.Now

// Run brings one target up to date: a new copy if the vault changed since the
// last one (or force), then old copies beyond Keep removed, then, when the
// target includes media, the media files it does not have yet. Media are
// checked on every run, even when the copy is skipped: they are not part of
// the vault's state, and a target's media folder can lose files on its own.
func Run(ctx context.Context, v *vault.Vault, t Target, force bool, progress Progress) (Result, error) {
	start := time.Now()
	res := Result{Target: t.Name, Media: t.Config.IncludeMedia}
	if st, err := os.Stat(t.Dir); err != nil || !st.IsDir() {
		return res, fmt.Errorf("%s is not there (is the drive mounted?)", t.Dir)
	}
	rs, err := recipients(t.Config.Recipients)
	if err != nil {
		return res, err
	}
	report := func(done, total int64) {
		if progress != nil {
			progress(t.Name, done, total)
		}
	}
	err = copyVault(ctx, v, t, rs, force, report, &res)
	if err == nil && t.Config.IncludeMedia {
		err = backupMedia(ctx, v, t, rs, report, &res)
	}
	res.Took = time.Since(start)
	return res, err
}

// copyVault writes a new copy of vault.sqlite unless the target's last one
// still holds everything, and prunes old copies.
func copyVault(ctx context.Context, v *vault.Vault, t Target, rs []age.Recipient, force bool, progress func(done, total int64), res *Result) error {
	state, err := vaultState(ctx, v)
	if err != nil {
		return err
	}
	if !force && state == t.State && t.LastFile != "" {
		if _, err := os.Stat(filepath.Join(t.Dir, t.LastFile)); err == nil {
			res.Skipped = true
			return nil
		}
	}

	snap, err := snapshot(ctx, v)
	if err != nil {
		return err
	}
	defer os.Remove(snap)

	name := "vault-" + now().UTC().Format("20060102T150405Z") + ".sqlite.zst"
	if len(rs) > 0 {
		name += ".age"
	}
	dst := filepath.Join(t.Dir, name)
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s already exists", dst)
	}
	sum, size, err := write(snap, dst, rs, progress)
	if err != nil {
		return err
	}
	line := hex.EncodeToString(sum) + "  " + name + "\n"
	if err := writeAtomic(dst+".sha256", []byte(line)); err != nil {
		return err
	}
	res.File, res.Size = dst, size

	if _, err := v.DB.ExecContext(ctx, "UPDATE backups SET state = ?, last_file = ?, updated_at = ? WHERE name = ?",
		state, name, time.Now().Unix(), t.Name); err != nil {
		return err
	}
	res.Pruned, err = prune(t.Dir, t.Config.Keep)
	return err
}

// vaultState sums up what a copy would hold: the runs (every import), archived
// attachment records, the user's chat prefs (tags and notes included), saved
// view filters (ui_prefs), sync scope settings, and the export and backup
// settings. Parsed rows are not in it; they are rebuilt from the runs.
func vaultState(ctx context.Context, v *vault.Vault) (string, error) {
	var runID, runEnd, prefsAt, prefs, mediaAt, mediaStored int64
	var exports, backups, notes, ui, scopeModes, scopeChats, scopeKinds string
	err := v.DB.QueryRowContext(ctx, `SELECT
		(SELECT coalesce(max(id), 0) FROM runs),
		(SELECT coalesce(max(finished_at), 0) FROM runs),
		(SELECT coalesce(max(updated_at), 0) FROM chat_prefs),
		(SELECT count(*) FROM chat_prefs),
		(SELECT coalesce(max(updated_at), 0) FROM attachments WHERE status = 'stored'),
		(SELECT count(*) FROM attachments WHERE status = 'stored'),
		(SELECT coalesce(group_concat(name || '|' || dir || '|' || config, ';'), '') FROM (SELECT * FROM exports ORDER BY name)),
		(SELECT coalesce(group_concat(name || '|' || dir || '|' || config, ';'), '') FROM (SELECT * FROM backups ORDER BY name)),
		(SELECT coalesce(group_concat(source_id || '|' || chat || '|' || coalesce(tags, '') || '|' || coalesce(note, '') || '|' ||
			coalesce(reviewed_at, ''), ';'), '') FROM (SELECT * FROM chat_prefs ORDER BY source_id, chat)),
		(SELECT coalesce(group_concat(key || '|' || value, ';'), '') FROM (SELECT * FROM ui_prefs ORDER BY key)),
		(SELECT coalesce(group_concat(source_id || '|' || mode, ';'), '') FROM (SELECT * FROM sync_scope ORDER BY source_id)),
		(SELECT coalesce(group_concat(source_id || '|' || chat || '|' || mark, ';'), '') FROM (SELECT * FROM sync_scope_chats ORDER BY source_id, chat)),
		(SELECT coalesce(group_concat(source_id || '|' || kind || '|' || mode, ';'), '') FROM (SELECT * FROM sync_scope_kinds ORDER BY source_id, kind))`,
	).Scan(&runID, &runEnd, &prefsAt, &prefs, &mediaAt, &mediaStored, &exports, &backups, &notes, &ui, &scopeModes, &scopeChats, &scopeKinds)
	if err != nil {
		return "", err
	}
	// Tags, notes, reviews, view filters and sync scope leave
	// chat_prefs.updated_at alone, so they are summed up here instead.
	h := sha256.Sum256([]byte(exports + "\n" + backups + "\n" + notes + "\n" + ui + "\n" + scopeModes + "\n" + scopeChats + "\n" + scopeKinds))
	return fmt.Sprintf("v%d r%d/%d m%d/%d p%d/%d %x", vault.SchemaVersion(), runID, runEnd, mediaAt, mediaStored, prefsAt, prefs, h[:8]), nil
}

// snapshot writes a consistent copy of the vault next to it and returns its
// path. VACUUM INTO reads in one transaction, so a sync running alongside is
// either wholly in the copy or not at all.
func snapshot(ctx context.Context, v *vault.Vault) (string, error) {
	var b [8]byte
	rand.Read(b[:])
	p := filepath.Join(v.Dir, ".backup-"+hex.EncodeToString(b[:])+".sqlite")
	if _, err := v.DB.ExecContext(ctx, "VACUUM INTO ?", p); err != nil {
		os.Remove(p)
		return "", fmt.Errorf("snapshot: %w", err)
	}
	return p, nil
}

// write compresses (and encrypts) src into dst by way of a temporary name,
// returning the sha256 and size of what it wrote.
func write(src, dst string, rs []age.Recipient, progress func(done, total int64)) ([]byte, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return nil, 0, err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return nil, 0, err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, 0, err
	}
	fail := func(err error) ([]byte, int64, error) {
		out.Close()
		os.Remove(tmp)
		return nil, 0, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(out, h)}
	bw := bufio.NewWriterSize(cw, 1<<20)
	var sink io.Writer = bw
	var enc io.WriteCloser
	if len(rs) > 0 {
		if enc, err = age.Encrypt(bw, rs...); err != nil {
			return fail(err)
		}
		sink = enc
	}
	zw, err := zstd.NewWriter(sink)
	if err != nil {
		return fail(err)
	}
	total := st.Size()
	pr := &progressReader{r: in, total: total, report: progress}
	if _, err := zw.ReadFrom(pr); err != nil {
		zw.Close()
		return fail(err)
	}
	if err := zw.Close(); err != nil {
		return fail(err)
	}
	if enc != nil {
		if err := enc.Close(); err != nil {
			return fail(err)
		}
	}
	if err := bw.Flush(); err != nil {
		return fail(err)
	}
	if err := out.Sync(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return nil, 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return nil, 0, err
	}
	return h.Sum(nil), cw.n, nil
}

// copyName matches the copies Run writes; prune touches nothing else.
var copyName = regexp.MustCompile(`^vault-\d{8}T\d{6}Z\.sqlite\.zst(\.age)?$`)

// Copies lists the copies in dir, oldest first.
func Copies(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.Type().IsRegular() && copyName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out) // the names start with a UTC timestamp
	return out, nil
}

// prune removes all but the newest keep copies, with their sha256 files.
func prune(dir string, keep int) (int, error) {
	if keep <= 0 {
		return 0, nil
	}
	cs, err := Copies(dir)
	if err != nil || len(cs) <= keep {
		return 0, err
	}
	n := 0
	for _, c := range cs[:len(cs)-keep] {
		if err := os.Remove(filepath.Join(dir, c)); err != nil {
			return n, err
		}
		os.Remove(filepath.Join(dir, c+".sha256"))
		n++
	}
	return n, nil
}

// Restore turns a copy back into a vault database at dst, which must not
// exist yet. It checks the copy against its sha256 file when there is one,
// and the database's integrity before putting it in place.
func Restore(ctx context.Context, src, dst string, ids []age.Identity) error {
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("%s already exists; restore to a new place", dst)
	}
	if err := verify(src); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	var r io.Reader = bufio.NewReaderSize(in, 1<<20)
	if strings.HasSuffix(src, ".age") {
		if len(ids) == 0 {
			return errors.New("this copy is encrypted; pass the identity file (--identity)")
		}
		if r, err = age.Decrypt(r, ids...); err != nil {
			return err
		}
	}
	zr, err := zstd.NewReader(r)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, zr)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = check(ctx, tmp)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// errDamaged marks a file whose content does not match its checksum.
var errDamaged = errors.New("damaged")

// verify compares a copy with the sha256 file written beside it.
func verify(src string) error {
	b, err := os.ReadFile(src + ".sha256")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	want, _, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s does not match its sha256 file; the copy is %w", filepath.Base(src), errDamaged)
	}
	return nil
}

// check runs SQLite's quick_check on a restored database.
func check(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&res); err != nil {
		return fmt.Errorf("restored database: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("restored database fails its check: %s", res)
	}
	return nil
}

// Keygen makes a new age identity, writes it to path (readable only by the
// user; the file must not exist yet) and returns its public recipient.
func Keygen(path string) (string, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return "", err
	}
	rcpt := id.Recipient().String()
	data := fmt.Sprintf("# created: %s\n# public key: %s\n%s\n", time.Now().Format(time.RFC3339), rcpt, id)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(data); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	return rcpt, f.Close()
}

// ReadIdentities reads an age identity file.
func ReadIdentities(path string) ([]age.Identity, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return age.ParseIdentities(f)
}

// ReadRecipients reads an age recipients file (or an identity file's
// "# public key:" lines), one key per line.
func ReadRecipients(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		l = strings.TrimSpace(strings.TrimPrefix(l, "# public key:"))
		if strings.HasPrefix(l, "age1") {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no age1… public keys in %s", path)
	}
	return out, nil
}

func recipients(ss []string) ([]age.Recipient, error) {
	if len(ss) == 0 {
		return nil, nil
	}
	rs, err := age.ParseRecipients(strings.NewReader(strings.Join(ss, "\n")))
	if err != nil {
		return nil, fmt.Errorf("recipients: %w", err)
	}
	return rs, nil
}

func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && filepath.IsLocal(rel)
}

func writeAtomic(path string, b []byte) error {
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type progressReader struct {
	r      io.Reader
	done   int64
	total  int64
	last   time.Time
	report func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.report != nil && (err == io.EOF || time.Since(p.last) > 100*time.Millisecond) {
		p.last = time.Now()
		p.report(p.done, p.total)
	}
	return n, err
}
