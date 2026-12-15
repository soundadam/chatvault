package vault

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Merge folds another vault (say, one a second Mac kept) into this one,
// append-only like a sync: nothing already here is deleted or overwritten
// except an attachment that becomes stored, and a contact the other vault
// saw more recently (whose current form is kept in contact_history first).

// MergeOptions tune Merge.
type MergeOptions struct {
	DryRun      bool   // count what would be merged; write nothing
	NoMedia     bool   // leave media/ files behind (their attachments stay pending)
	ToolVersion string // recorded on the merge runs
}

// MergeReport counts what Merge added (or, with DryRun, would add).
type MergeReport struct {
	Snapshot            string `json:"snapshot,omitempty"`
	SourcesAdded        int    `json:"sources_added"`
	MessagesAdded       int    `json:"messages_added"`
	RevisionsAdded      int    `json:"revisions_added"`
	ContactsAdded       int    `json:"contacts_added"`
	ContactsUpdated     int    `json:"contacts_updated"`
	ContactHistoryAdded int    `json:"contact_history_added"`
	AttachmentsAdded    int    `json:"attachments_added"`
	AttachmentsUpgraded int    `json:"attachments_upgraded"`
	MediaFilesCopied    int    `json:"media_files_copied"`
	MediaBytesCopied    int64  `json:"media_bytes_copied"`
	MediaUnavailable    int    `json:"media_unavailable"` // stored over there, but its file is missing or damaged
	PrefsAdded          int    `json:"prefs_added"`
}

// Total is how many rows and files the merge adds or changes.
func (r *MergeReport) Total() int {
	return r.SourcesAdded + r.MessagesAdded + r.RevisionsAdded + r.ContactsAdded + r.ContactsUpdated +
		r.ContactHistoryAdded + r.AttachmentsAdded + r.AttachmentsUpgraded + r.MediaFilesCopied + r.PrefsAdded
}

// ErrMergeSelf is returned when asked to merge a vault into itself.
var ErrMergeSelf = errors.New("cannot merge a vault into itself")

// Merge adds what the vault at fromDir holds and this one lacks: sources
// (matched by platform and account), messages (by chat and message key;
// a differing form becomes a revision), revisions, contacts and their
// history, attachments with their media files, and chat preferences where
// this vault has none. The other vault is opened read-only. Before writing,
// a snapshot is kept in .migrations; a merge with nothing to add writes
// nothing. Layer 2 is refreshed afterwards. Merging twice adds nothing.
func (v *Vault) Merge(ctx context.Context, fromDir string, opt MergeOptions) (*MergeReport, error) {
	if !Exists(fromDir) {
		return nil, fmt.Errorf("%s: %w", fromDir, ErrNoVault)
	}
	if sameDir(v.Dir, fromDir) {
		return nil, ErrMergeSelf
	}
	src, err := OpenReadOnly(fromDir)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	dry := &MergeReport{}
	if err := v.mergeFrom(ctx, src, opt, dry, true); err != nil {
		return dry, err
	}
	if opt.DryRun || dry.Total() == 0 {
		return dry, nil
	}
	rep := &MergeReport{}
	if rep.Snapshot, err = v.Snapshot(ctx, "pre-merge"); err != nil {
		return rep, fmt.Errorf("nothing merged: snapshot failed: %w", err)
	}
	if err := v.mergeFrom(ctx, src, opt, rep, false); err != nil {
		return rep, err
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		return rep, fmt.Errorf("reparse: %w", err)
	}
	if _, err := v.EnsureSearchIndex(ctx, nil); err != nil {
		return rep, fmt.Errorf("search index: %w", err)
	}
	return rep, nil
}

func (v *Vault) mergeFrom(ctx context.Context, src *Vault, opt MergeOptions, rep *MergeReport, dry bool) error {
	srcs, err := src.Sources(ctx)
	if err != nil {
		return err
	}
	p := &mergePass{ctx: ctx, v: v, src: src, opt: opt, rep: rep, dry: dry, planned: map[string]bool{}}
	if p.attCols, err = tableColumns(ctx, src.DB, "attachments"); err != nil {
		return err
	}
	if p.prefCols, err = tableColumns(ctx, src.DB, "chat_prefs"); err != nil {
		return err
	}
	for i, s := range srcs {
		if err := p.source(s, int64(-(i + 1))); err != nil {
			return fmt.Errorf("%s: %w", s.Ref(), err)
		}
	}
	return nil
}

// mergePass merges one vault in; with dry set it only reads and counts.
type mergePass struct {
	ctx      context.Context
	v        *Vault
	src      *Vault
	opt      MergeOptions
	rep      *MergeReport
	dry      bool
	attCols  []string
	prefCols []string
	planned  map[string]bool // media files copied (or to be) in this pass

	// per source
	tx      *sql.Tx
	from    Source // in the other vault
	to      Source // here; ID < 0 for a source a dry run would add
	run     *Run   // the merge run, made on the first write
	mirrors map[int64]int64
}

func (p *mergePass) q(query string, args ...any) *sql.Row {
	if p.tx != nil {
		return p.tx.QueryRowContext(p.ctx, query, args...)
	}
	return p.v.DB.QueryRowContext(p.ctx, query, args...)
}

func (p *mergePass) exec(query string, args ...any) (sql.Result, error) {
	return p.tx.ExecContext(p.ctx, query, args...)
}

func (p *mergePass) source(s Source, dryID int64) error {
	p.from, p.run, p.mirrors = s, nil, map[int64]int64{}
	p.to = Source{Platform: s.Platform, Account: s.Account, Self: s.Self}
	err := p.q("SELECT id, coalesce(self, '') FROM sources WHERE platform = ? AND account = ?",
		s.Platform, s.Account).Scan(&p.to.ID, &p.to.Self)
	isNew := errors.Is(err, sql.ErrNoRows)
	if err != nil && !isNew {
		return err
	}
	if isNew {
		p.rep.SourcesAdded++
		p.to.ID = dryID
	}
	if !p.dry {
		if p.tx, err = p.v.DB.BeginTx(p.ctx, nil); err != nil {
			return err
		}
		defer func() {
			if p.tx != nil {
				p.tx.Rollback()
				p.tx = nil
			}
		}()
		if isNew {
			if err := p.tx.QueryRowContext(p.ctx,
				"INSERT INTO sources (platform, account, self) VALUES (?, ?, ?) RETURNING id",
				s.Platform, s.Account, nullStr(s.Self)).Scan(&p.to.ID); err != nil {
				return err
			}
		} else if p.to.Self == "" && s.Self != "" {
			if _, err := p.exec("UPDATE sources SET self = ? WHERE id = ?", s.Self, p.to.ID); err != nil {
				return err
			}
		}
	}
	for _, step := range []func() error{p.messages, p.revisions, p.contacts, p.contactHistory, p.attachments, p.prefs} {
		if err := step(); err != nil {
			return err
		}
	}
	if p.dry {
		return nil
	}
	if err := p.tx.Commit(); err != nil {
		return err
	}
	p.tx = nil
	if p.run != nil {
		// Chat summaries of the chats that gained messages, and the run's totals.
		return p.run.Finish(p.ctx)
	}
	return nil
}

// mergeRun is the run the merged rows are filed under, made on first use.
func (p *mergePass) mergeRun() (int64, error) {
	if p.run != nil {
		return p.run.ID, nil
	}
	tool := "merge"
	if p.opt.ToolVersion != "" {
		tool += " " + p.opt.ToolVersion
	}
	r := &Run{Source: p.to, v: p.v, touched: map[string]bool{}, scope: runScope{off: true}}
	if err := p.tx.QueryRowContext(p.ctx,
		"INSERT INTO runs (source_id, started_at, tool_version) VALUES (?, ?, ?) RETURNING id",
		p.to.ID, time.Now().Unix(), tool).Scan(&r.ID); err != nil {
		return 0, err
	}
	p.run = r
	return r.ID, nil
}

// mirrorRun files a contact form under a run carrying the time the other
// vault saw it, so contact history keeps its order.
func (p *mergePass) mirrorRun(srcRun int64) (int64, error) {
	if id, ok := p.mirrors[srcRun]; ok {
		return id, nil
	}
	var started, finished sql.NullInt64
	var tool sql.NullString
	if err := p.src.DB.QueryRowContext(p.ctx, "SELECT started_at, finished_at, tool_version FROM runs WHERE id = ?",
		srcRun).Scan(&started, &finished, &tool); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if !started.Valid {
		return p.mergeRun()
	}
	label := "merge: " + tool.String
	var id int64
	if err := p.tx.QueryRowContext(p.ctx,
		"INSERT INTO runs (source_id, started_at, finished_at, tool_version) VALUES (?, ?, ?, ?) RETURNING id",
		p.to.ID, started.Int64, finished, label).Scan(&id); err != nil {
		return 0, err
	}
	p.mirrors[srcRun] = id
	return id, nil
}

// target finds a message here by its identity; ok is false when absent.
func (p *mergePass) target(chat, key string) (id int64, hash []byte, ok bool, err error) {
	err = p.q("SELECT id, hash FROM messages WHERE source_id = ? AND chat = ? AND msg_key = ?",
		p.to.ID, chat, key).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, false, nil
	}
	return id, hash, err == nil, err
}

func (p *mergePass) messages() error {
	rows, err := p.src.DB.QueryContext(p.ctx, `SELECT chat, msg_key, server_id, local_id, sort_seq, type, subtype,
		time, sender, content, source_xml, packed_info, origin, hash
		FROM messages WHERE source_id = ? ORDER BY id`, p.from.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			chat, key                  string
			serverID, localID, sortSeq sql.NullInt64
			typ, sub, t                int64
			sender, origin             sql.NullString
			content, xml, packed, hash []byte
		)
		if err := rows.Scan(&chat, &key, &serverID, &localID, &sortSeq, &typ, &sub, &t, &sender,
			&content, &xml, &packed, &origin, &hash); err != nil {
			return err
		}
		id, have, ok, err := p.target(chat, key)
		if err != nil {
			return err
		}
		if !ok {
			p.rep.MessagesAdded++
			if p.dry {
				continue
			}
			run, err := p.mergeRun()
			if err != nil {
				return err
			}
			if _, err := p.exec(`INSERT INTO messages
				(source_id, chat, msg_key, server_id, local_id, sort_seq, type, subtype, time, sender,
				 content, source_xml, packed_info, origin, hash, run_id)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				p.to.ID, chat, key, serverID, localID, sortSeq, typ, sub, t, sender,
				content, xml, packed, origin, hash, run); err != nil {
				return err
			}
			p.run.Added++
			p.run.touched[chat] = true
			continue
		}
		if bytes.Equal(have, hash) {
			continue
		}
		// The same message in another form: keep the other vault's as a revision.
		if err := p.addRevision(id, have, typ, sub, content, xml, hash); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (p *mergePass) addRevision(id int64, msgHash []byte, typ, sub int64, content, xml, hash []byte) error {
	if bytes.Equal(msgHash, hash) {
		return nil
	}
	var n int
	if err := p.q("SELECT count(*) FROM revisions WHERE message_id = ? AND hash = ?", id, hash).Scan(&n); err != nil || n > 0 {
		return err
	}
	if p.dry {
		// Nothing is written, so remember what was counted: the same form
		// met twice (as a message and as a revision) is added once.
		k := fmt.Sprintf("rev|%d|%x", id, hash)
		if p.planned[k] {
			return nil
		}
		p.planned[k] = true
		p.rep.RevisionsAdded++
		return nil
	}
	p.rep.RevisionsAdded++
	run, err := p.mergeRun()
	if err != nil {
		return err
	}
	if _, err := p.exec(`INSERT INTO revisions (message_id, run_id, type, subtype, content, source_xml, hash)
		VALUES (?,?,?,?,?,?,?)`, id, run, typ, sub, content, xml, hash); err != nil {
		return err
	}
	p.run.Revised++
	return nil
}

func (p *mergePass) revisions() error {
	rows, err := p.src.DB.QueryContext(p.ctx, `SELECT m.chat, m.msg_key, r.type, r.subtype, r.content, r.source_xml, r.hash
		FROM revisions r JOIN messages m ON m.id = r.message_id WHERE m.source_id = ? ORDER BY r.rowid`, p.from.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var chat, key string
		var typ, sub int64
		var content, xml, hash []byte
		if err := rows.Scan(&chat, &key, &typ, &sub, &content, &xml, &hash); err != nil {
			return err
		}
		id, have, ok, err := p.target(chat, key)
		if err != nil {
			return err
		}
		if !ok {
			if p.dry {
				p.rep.RevisionsAdded++ // its message is new too
				continue
			}
			return fmt.Errorf("revision of a message that was not merged (%s)", key)
		}
		if err := p.addRevision(id, have, typ, sub, content, xml, hash); err != nil {
			return err
		}
	}
	return rows.Err()
}

type mergeContact struct {
	username, raw                 string
	name, remark, nickname, alias sql.NullString
	run, started                  int64
}

// knownRaws are the forms of one contact this vault has (current and
// history), plus those this pass added.
func (p *mergePass) knownRaw(added map[string]map[string]bool, username, raw string) (bool, error) {
	if added[username][raw] {
		return true, nil
	}
	var n int
	err := p.q(`SELECT (SELECT count(*) FROM contacts WHERE source_id = ?1 AND username = ?2 AND raw = ?3) +
		(SELECT count(*) FROM contact_history WHERE source_id = ?1 AND username = ?2 AND raw = ?3)`,
		p.to.ID, username, raw).Scan(&n)
	return n > 0, err
}

func (p *mergePass) contacts() error {
	rows, err := p.src.DB.QueryContext(p.ctx, `SELECT c.username, c.name, c.remark, c.nickname, c.alias, c.raw,
		c.run_id, coalesce(r.started_at, 0)
		FROM contacts c LEFT JOIN runs r ON r.id = c.run_id WHERE c.source_id = ? ORDER BY c.username`, p.from.ID)
	if err != nil {
		return err
	}
	var all []mergeContact
	for rows.Next() {
		var c mergeContact
		if err := rows.Scan(&c.username, &c.name, &c.remark, &c.nickname, &c.alias, &c.raw, &c.run, &c.started); err != nil {
			rows.Close()
			return err
		}
		all = append(all, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range all {
		var raw string
		var started int64
		err := p.q(`SELECT c.raw, coalesce(r.started_at, 0) FROM contacts c LEFT JOIN runs r ON r.id = c.run_id
			WHERE c.source_id = ? AND c.username = ?`, p.to.ID, c.username).Scan(&raw, &started)
		missing := errors.Is(err, sql.ErrNoRows)
		if err != nil && !missing {
			return err
		}
		switch {
		case missing:
			p.rep.ContactsAdded++
			if p.dry {
				continue
			}
			run, err := p.mirrorRun(c.run)
			if err != nil {
				return err
			}
			if _, err := p.exec(`INSERT INTO contacts (source_id, username, name, remark, nickname, alias, raw, run_id)
				VALUES (?,?,?,?,?,?,?,?)`, p.to.ID, c.username, c.name, c.remark, c.nickname, c.alias, c.raw, run); err != nil {
				return err
			}
		case raw == c.raw:
		case c.started > started:
			// The other vault saw it later: it becomes current, ours goes to history.
			p.rep.ContactsUpdated++
			if p.dry {
				continue
			}
			run, err := p.mirrorRun(c.run)
			if err != nil {
				return err
			}
			if _, err := p.exec(`INSERT OR IGNORE INTO contact_history (source_id, username, run_id, raw)
				SELECT source_id, username, run_id, raw FROM contacts WHERE source_id = ? AND username = ?`,
				p.to.ID, c.username); err != nil {
				return err
			}
			if _, err := p.exec(`UPDATE contacts SET name = ?, remark = ?, nickname = ?, alias = ?, raw = ?, run_id = ?
				WHERE source_id = ? AND username = ?`, c.name, c.remark, c.nickname, c.alias, c.raw, run,
				p.to.ID, c.username); err != nil {
				return err
			}
		default:
			// An older form: history, unless it is there already.
			if err := p.addHistory(nil, c.username, c.raw, c.run); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *mergePass) addHistory(added map[string]map[string]bool, username, raw string, srcRun int64) error {
	known, err := p.knownRaw(added, username, raw)
	if err != nil || known {
		return err
	}
	if added != nil {
		if added[username] == nil {
			added[username] = map[string]bool{}
		}
		added[username][raw] = true
	}
	p.rep.ContactHistoryAdded++
	if p.dry {
		return nil
	}
	run, err := p.mirrorRun(srcRun)
	if err != nil {
		return err
	}
	_, err = p.exec(`INSERT OR IGNORE INTO contact_history (source_id, username, run_id, raw) VALUES (?,?,?,?)`,
		p.to.ID, username, run, raw)
	return err
}

func (p *mergePass) contactHistory() error {
	rows, err := p.src.DB.QueryContext(p.ctx, `SELECT username, run_id, raw FROM contact_history
		WHERE source_id = ? ORDER BY username, run_id`, p.from.ID)
	if err != nil {
		return err
	}
	type hist struct {
		username, raw string
		run           int64
	}
	var all []hist
	for rows.Next() {
		var h hist
		if err := rows.Scan(&h.username, &h.run, &h.raw); err != nil {
			rows.Close()
			return err
		}
		all = append(all, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// A contact the other vault has as current (merged above) and whose
	// earlier form is in its history: in a dry run the current form is not
	// here yet, so it is remembered as added.
	added := map[string]map[string]bool{}
	if p.dry {
		crow, err := p.src.DB.QueryContext(p.ctx, "SELECT username, raw FROM contacts WHERE source_id = ?", p.from.ID)
		if err != nil {
			return err
		}
		for crow.Next() {
			var u, raw string
			if err := crow.Scan(&u, &raw); err != nil {
				crow.Close()
				return err
			}
			if added[u] == nil {
				added[u] = map[string]bool{}
			}
			added[u][raw] = true
		}
		crow.Close()
		if err := crow.Err(); err != nil {
			return err
		}
	}
	for _, h := range all {
		if err := p.addHistory(added, h.username, h.raw, h.run); err != nil {
			return err
		}
	}
	return nil
}

var shaHexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// mediaFile checks the other vault's copy of a stored asset: a regular
// file (no symlink) under its media/ whose SHA-256 matches. It returns the
// file's path and size, or ok false.
func (p *mergePass) mediaFile(sha, ext string) (path string, size int64, ok bool) {
	if !shaHexRE.MatchString(sha) {
		return "", 0, false
	}
	path = filepath.Join(p.src.Dir, filepath.FromSlash(mediaRelPath(sha, ext)))
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", 0, false
	}
	for d := filepath.Dir(path); d != p.src.Dir; d = filepath.Dir(d) {
		if di, err := os.Lstat(d); err != nil || !di.IsDir() {
			return "", 0, false // a symlinked media/ or media/xx
		}
	}
	if got, err := fileSHA256(path); err != nil || got != sha {
		return "", 0, false
	}
	return path, fi.Size(), true
}

// place makes sure media/<sha2>/<sha>.<ext> is here, copying it from the
// other vault when it is not; an existing file is never overwritten. ok is
// false when the file cannot be had (or NoMedia leaves it behind).
func (p *mergePass) place(sha, ext string) (rel string, ok bool, err error) {
	if !shaHexRE.MatchString(sha) {
		return "", false, nil
	}
	rel = mediaRelPath(sha, ext)
	dst := filepath.Join(p.v.Dir, filepath.FromSlash(rel))
	if p.planned[rel] {
		return rel, true, nil
	}
	if fi, err := os.Lstat(dst); err == nil && fi.Mode().IsRegular() {
		return rel, true, nil
	}
	if p.opt.NoMedia {
		return "", false, nil
	}
	srcPath, size, ok := p.mediaFile(sha, ext)
	if !ok {
		p.rep.MediaUnavailable++
		return "", false, nil
	}
	if _, err := os.Lstat(dst); err == nil {
		return "", false, fmt.Errorf("%s exists and is not a regular file", rel)
	}
	p.planned[rel] = true
	p.rep.MediaFilesCopied++
	p.rep.MediaBytesCopied += size
	if p.dry {
		return rel, true, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", false, err
	}
	return rel, true, CloneFile(srcPath, dst, 0o600)
}

func (p *mergePass) attachments() error {
	if len(p.attCols) == 0 {
		return nil // the other vault predates attachments
	}
	rows, err := p.src.DB.QueryContext(p.ctx, `SELECT m.chat, m.msg_key, a.role, a.variant, a.status,
		coalesce(a.sha256, ''), coalesce(a.ext, ''), a.filename, a.size, a.source_path
		FROM attachments a JOIN messages m ON m.id = a.message_id WHERE m.source_id = ? ORDER BY a.id`, p.from.ID)
	if err != nil {
		return err
	}
	type att struct {
		chat, key, role, variant, status, sha, ext string
		filename, sourcePath                       sql.NullString
		size                                       int64
	}
	var all []att
	for rows.Next() {
		var a att
		if err := rows.Scan(&a.chat, &a.key, &a.role, &a.variant, &a.status, &a.sha, &a.ext,
			&a.filename, &a.size, &a.sourcePath); err != nil {
			rows.Close()
			return err
		}
		all = append(all, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UnixNano()
	for _, a := range all {
		id, _, ok, err := p.target(a.chat, a.key)
		if err != nil {
			return err
		}
		var curStatus, curVariant string
		exists := false
		if ok {
			err := p.q("SELECT status, variant FROM attachments WHERE message_id = ? AND role = ?", id, a.role).
				Scan(&curStatus, &curVariant)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			exists = err == nil
		} else if !p.dry {
			return fmt.Errorf("attachment of a message that was not merged (%s)", a.key)
		}
		srcStored := a.status == MediaStored && a.sha != ""
		switch {
		case !exists:
		case curStatus == MediaStored:
			if !srcStored || VariantRank(a.variant) <= VariantRank(curVariant) {
				continue
			}
		default: // pending or missing here
			if !srcStored {
				continue
			}
		}
		status, sha, rel := a.status, a.sha, ""
		if srcStored {
			r, have, err := p.place(a.sha, a.ext)
			if err != nil {
				return err
			}
			if have {
				rel = r
			} else {
				if exists {
					continue // nothing better to offer than what is here
				}
				status, sha = MediaPending, ""
			}
		} else {
			sha = ""
		}
		if exists {
			p.rep.AttachmentsUpgraded++
		} else {
			p.rep.AttachmentsAdded++
		}
		if p.dry {
			continue
		}
		if _, err := p.exec(`INSERT INTO attachments
			(message_id, source_id, role, variant, status, sha256, ext, filename, size, rel_path, source_path, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT (message_id, role) DO UPDATE SET
				variant = excluded.variant, status = excluded.status, sha256 = excluded.sha256,
				ext = excluded.ext, filename = coalesce(excluded.filename, attachments.filename),
				size = excluded.size, rel_path = excluded.rel_path,
				source_path = coalesce(excluded.source_path, attachments.source_path),
				updated_at = excluded.updated_at`,
			id, p.to.ID, a.role, a.variant, status, nullStr(sha), nullStr(CleanExt(a.ext)), a.filename,
			a.size, nullStr(rel), a.sourcePath, now); err != nil {
			return err
		}
		if err := indexMessage(p.ctx, p.tx, id); err != nil {
			return err
		}
	}
	return nil
}

func (p *mergePass) prefs() error {
	has := map[string]bool{}
	for _, c := range p.prefCols {
		has[c] = true
	}
	extra := []string{"tags", "note", "reviewed_name", "reviewed_at"}
	cols := "chat, alias, folder, hidden"
	for _, c := range extra {
		if has[c] {
			cols += ", " + c
		} else {
			cols += ", NULL"
		}
	}
	rows, err := p.src.DB.QueryContext(p.ctx, "SELECT "+cols+" FROM chat_prefs WHERE source_id = ? ORDER BY chat", p.from.ID)
	if err != nil {
		return err
	}
	type pref struct {
		chat                             string
		alias, folder, tags, note, rname sql.NullString
		hidden                           int64
		rat                              sql.NullInt64
	}
	var all []pref
	for rows.Next() {
		var x pref
		if err := rows.Scan(&x.chat, &x.alias, &x.folder, &x.hidden, &x.tags, &x.note, &x.rname, &x.rat); err != nil {
			rows.Close()
			return err
		}
		all = append(all, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UnixNano()
	for _, x := range all {
		var n int
		if err := p.q("SELECT count(*) FROM chat_prefs WHERE source_id = ? AND chat = ?", p.to.ID, x.chat).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue // this vault's own settings win
		}
		p.rep.PrefsAdded++
		if p.dry {
			continue
		}
		// updated_at moves, so exports pick up merged aliases and folders.
		if _, err := p.exec(`INSERT INTO chat_prefs (source_id, chat, alias, folder, hidden, updated_at,
			tags, note, reviewed_name, reviewed_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			p.to.ID, x.chat, x.alias, x.folder, x.hidden, now, x.tags, x.note, x.rname, x.rat); err != nil {
			return err
		}
	}
	return nil
}
