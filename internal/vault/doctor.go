package vault

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/parse"
)

// Doctor: a read-only health report of a vault, plus the two repairs that
// rebuild what can be rebuilt (RebuildDerived: layer 2 from layers 1 and 3)
// and copy out what can still be read (Salvage, below).

// CheckStatus is one check's verdict.
type CheckStatus string

const (
	CheckOK   CheckStatus = "ok"
	CheckWarn CheckStatus = "warn"
	CheckFail CheckStatus = "fail"
)

// DoctorCheck is the result of one check. Detail and Hint may name vault
// paths; ID, Name and Status never carry user data.
type DoctorCheck struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Status CheckStatus `json:"status"`
	Detail string      `json:"detail,omitempty"`
	Hint   string      `json:"hint,omitempty"`
}

// DoctorOptions picks the slower checks.
type DoctorOptions struct {
	Deep        bool // PRAGMA integrity_check instead of quick_check
	VerifyMedia bool // hash every stored media file
}

// DoctorCounts are aggregate numbers only: safe to share.
type DoctorCounts struct {
	Sources            int   `json:"sources"`
	Chats              int   `json:"chats"`
	Messages           int   `json:"messages"`
	Revisions          int   `json:"revisions"`
	Contacts           int   `json:"contacts"`
	Attachments        int   `json:"attachments"`
	MediaStored        int   `json:"media_stored"`
	MediaFiles         int   `json:"media_files"`
	MediaMissingFiles  int   `json:"media_missing_files"`
	MediaBadHash       int   `json:"media_bad_hash"`
	MediaOrphans       int   `json:"media_orphans"`
	ChatMismatches     int   `json:"chat_mismatches"`
	UnparsedMessages   int   `json:"unparsed_messages"`
	OutdatedParsed     int   `json:"outdated_parsed"`
	ForeignKeyErrors   int   `json:"foreign_key_errors"`
	MigrationSnapshots int   `json:"migration_snapshots"`
	BackupTargets      int   `json:"backup_targets"`
	DBBytes            int64 `json:"db_bytes"`
	WALBytes           int64 `json:"wal_bytes"`
}

// DoctorReport is the outcome of Doctor.
type DoctorReport struct {
	Schema    int           `json:"schema"`       // the vault's user_version
	Known     int           `json:"known_schema"` // SchemaVersion() of this build
	CloudSync string        `json:"cloud_sync,omitempty"`
	Checks    []DoctorCheck `json:"checks"`
	Counts    DoctorCounts  `json:"counts"`
}

// Worst is the most severe status among the checks.
func (r *DoctorReport) Worst() CheckStatus {
	w := CheckOK
	for _, c := range r.Checks {
		switch {
		case c.Status == CheckFail:
			return CheckFail
		case c.Status == CheckWarn:
			w = CheckWarn
		}
	}
	return w
}

// WALWarnBytes is the WAL size above which Doctor warns.
const WALWarnBytes = 64 << 20

// DoctorViews are the read-only contract views Doctor queries.
var DoctorViews = []string{"v_sources", "v_chats", "v_messages", "v_attachments", "v_chat_scope"}

// Doctor inspects the vault without writing to it: it works on a vault
// opened with OpenReadOnly, and never creates, moves or deletes a file.
func (v *Vault) Doctor(ctx context.Context, opt DoctorOptions) (*DoctorReport, error) {
	rep := &DoctorReport{Known: SchemaVersion()}
	add := func(c DoctorCheck) { rep.Checks = append(rep.Checks, c) }

	// 1. Where the vault lives.
	rep.CloudSync = CloudSyncProvider(v.Dir)
	if rep.CloudSync != "" {
		add(DoctorCheck{ID: "cloud-sync", Name: "vault location", Status: CheckWarn,
			Detail: "the vault is inside a " + rep.CloudSync + " folder: a sync client copying vault.sqlite " +
				"while its write-ahead log (vault.sqlite-wal) is in use can corrupt the database or roll back recent writes",
			Hint: "move the vault directory to a local, unsynced folder (then pass --vault or set " + EnvHome +
				") and use `chatvault backup` to keep copies in the cloud"})
	} else {
		add(DoctorCheck{ID: "cloud-sync", Name: "vault location", Status: CheckOK, Detail: "not in a known cloud-sync folder"})
	}

	// 2. SQLite integrity.
	if err := v.DB.QueryRowContext(ctx, "PRAGMA user_version").Scan(&rep.Schema); err != nil {
		add(DoctorCheck{ID: "integrity", Name: "database integrity", Status: CheckFail,
			Detail: "cannot read the database: " + err.Error(), Hint: salvageHint})
		return rep, nil
	}
	add(v.integrityCheck(ctx, opt.Deep))

	// 3. Foreign keys.
	add(v.foreignKeyCheck(ctx, rep))

	// 4. Schema and views.
	add(v.schemaCheck(ctx, rep.Schema))

	// Aggregate counts (best effort; a table an old schema lacks counts 0).
	v.doctorCounts(ctx, &rep.Counts)

	// 5. Layer 2 consistency.
	add(v.chatsCheck(ctx, rep))
	add(v.parsedCheck(ctx, rep))
	add(v.searchCheck(ctx))

	// 6. Media.
	add(v.mediaCheck(ctx, opt.VerifyMedia, &rep.Counts))

	// 7. WAL, snapshots, backups.
	add(v.walCheck(&rep.Counts))
	snaps, _ := v.ListSnapshots()
	rep.Counts.MigrationSnapshots = len(snaps)
	add(DoctorCheck{ID: "snapshots", Name: "safety snapshots", Status: CheckOK,
		Detail: fmt.Sprintf("%d in %s/ (the newest %d are kept)", len(snaps), MigrationsDirName, SnapshotKeep)})
	if v.tableExists(ctx, "backups") {
		v.DB.QueryRowContext(ctx, "SELECT count(*) FROM backups").Scan(&rep.Counts.BackupTargets)
	}
	if rep.Counts.BackupTargets == 0 {
		add(DoctorCheck{ID: "backups", Name: "backups", Status: CheckWarn,
			Detail: "no backup targets: the vault is the only copy of messages that are gone upstream",
			Hint:   "add one, e.g. `chatvault backup add usb --dir /Volumes/USB/ChatVault --plain`, then `chatvault backup`"})
	} else {
		add(DoctorCheck{ID: "backups", Name: "backups", Status: CheckOK,
			Detail: fmt.Sprintf("%d backup target%s", rep.Counts.BackupTargets, plural(rep.Counts.BackupTargets))})
	}
	return rep, nil
}

const salvageHint = "copy what is readable into a fresh vault with `chatvault doctor --salvage <new dir>`, " +
	"or restore from a backup (`chatvault backup restore`) or a snapshot in " + MigrationsDirName + "/"

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func (v *Vault) tableExists(ctx context.Context, name string) bool {
	var n int
	err := v.DB.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?", name).Scan(&n)
	return err == nil && n > 0
}

func (v *Vault) integrityCheck(ctx context.Context, deep bool) DoctorCheck {
	c := DoctorCheck{ID: "integrity", Name: "database integrity"}
	pragma := "PRAGMA quick_check(20)"
	if deep {
		c.Name += " (deep)"
		pragma = "PRAGMA integrity_check(20)"
	}
	rows, err := v.DB.QueryContext(ctx, pragma)
	var lines []string
	if err == nil {
		for rows.Next() {
			var s string
			if err = rows.Scan(&s); err != nil {
				break
			}
			lines = append(lines, s)
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
	}
	switch {
	case err != nil:
		c.Status, c.Detail, c.Hint = CheckFail, err.Error(), salvageHint
	case len(lines) == 1 && lines[0] == "ok":
		c.Status, c.Detail = CheckOK, "ok"
		if !deep {
			c.Detail = "quick_check ok (--deep runs the full integrity_check)"
		}
	default:
		if len(lines) > 5 {
			lines = append(lines[:5], "…")
		}
		c.Status, c.Detail, c.Hint = CheckFail, strings.Join(lines, "; "), salvageHint
	}
	return c
}

func (v *Vault) foreignKeyCheck(ctx context.Context, rep *DoctorReport) DoctorCheck {
	c := DoctorCheck{ID: "foreign-keys", Name: "foreign keys"}
	rows, err := v.DB.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		c.Status, c.Detail = CheckFail, err.Error()
		return c
	}
	defer rows.Close()
	byTable := map[string]int{}
	n := 0
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			c.Status, c.Detail = CheckFail, err.Error()
			return c
		}
		byTable[table+" → "+parent]++
		n++
	}
	if err := rows.Err(); err != nil {
		c.Status, c.Detail = CheckFail, err.Error()
		return c
	}
	rep.Counts.ForeignKeyErrors = n
	if n == 0 {
		c.Status, c.Detail = CheckOK, "no dangling references"
		return c
	}
	var parts []string
	for k, m := range byTable {
		parts = append(parts, fmt.Sprintf("%s: %d", k, m))
	}
	sort.Strings(parts)
	c.Status = CheckWarn
	c.Detail = fmt.Sprintf("%d row%s point at a missing parent (%s)", n, plural(n), strings.Join(parts, ", "))
	c.Hint = "reading still works; `chatvault doctor --salvage <new dir>` writes a fresh vault without them"
	return c
}

func (v *Vault) schemaCheck(ctx context.Context, cur int) DoctorCheck {
	c := DoctorCheck{ID: "schema", Name: "schema and views"}
	known := SchemaVersion()
	switch {
	case cur > known:
		c.Status = CheckFail
		c.Detail = fmt.Sprintf("schema v%d is newer than this chatvault knows (v%d)", cur, known)
		c.Hint = "upgrade chatvault (`chatvault update`)"
		return c
	case cur < known:
		c.Status = CheckWarn
		c.Detail = fmt.Sprintf("schema v%d; this chatvault writes v%d", cur, known)
		c.Hint = "the next command that writes (e.g. `chatvault sync`) upgrades it, keeping a snapshot in " + MigrationsDirName + "/ first"
		return c
	}
	var bad []string
	for _, view := range DoctorViews {
		rows, err := v.DB.QueryContext(ctx, "SELECT * FROM "+view+" LIMIT 1")
		if err == nil {
			for rows.Next() {
			}
			err = rows.Err()
			rows.Close()
		}
		if err != nil {
			bad = append(bad, view+": "+err.Error())
		}
	}
	if len(bad) > 0 {
		c.Status, c.Detail, c.Hint = CheckFail, strings.Join(bad, "; "), salvageHint
		return c
	}
	c.Status = CheckOK
	c.Detail = fmt.Sprintf("v%d, %d contract views query cleanly", cur, len(DoctorViews))
	return c
}

func (v *Vault) doctorCounts(ctx context.Context, n *DoctorCounts) {
	count := func(table, where string, dst *int) {
		if v.tableExists(ctx, table) {
			v.DB.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" "+where).Scan(dst)
		}
	}
	count("sources", "", &n.Sources)
	count("chats", "", &n.Chats)
	count("messages", "", &n.Messages)
	count("revisions", "", &n.Revisions)
	count("contacts", "", &n.Contacts)
	count("attachments", "", &n.Attachments)
	count("attachments", "WHERE status = 'stored'", &n.MediaStored)
}

const rebuildHint = "`chatvault doctor --rebuild-derived` recomputes chat summaries, parsed text and the search index " +
	"from the stored messages (a snapshot is kept first)"

func (v *Vault) chatsCheck(ctx context.Context, rep *DoctorReport) DoctorCheck {
	c := DoctorCheck{ID: "chat-summaries", Name: "chat summaries"}
	var wrong, stale int
	err := v.DB.QueryRowContext(ctx, `
		SELECT count(*) FROM (
			SELECT source_id, chat, count(*) AS n, min(time) AS f, max(time) AS l
			FROM messages GROUP BY source_id, chat) m
		LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
		WHERE c.chat IS NULL OR c.message_count != m.n
		   OR c.first_time IS NOT m.f OR c.last_time IS NOT m.l`).Scan(&wrong)
	if err == nil {
		err = v.DB.QueryRowContext(ctx, `
			SELECT count(*) FROM chats c WHERE c.message_count != 0
			   AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.source_id = c.source_id AND m.chat = c.chat)`).Scan(&stale)
	}
	if err != nil {
		c.Status, c.Detail, c.Hint = CheckFail, err.Error(), rebuildHint
		return c
	}
	rep.Counts.ChatMismatches = wrong + stale
	if wrong+stale == 0 {
		c.Status, c.Detail = CheckOK, "message counts and time ranges match the messages"
		return c
	}
	c.Status = CheckWarn
	c.Detail = fmt.Sprintf("%d chat%s disagree with their messages (count or time range)", wrong+stale, plural(wrong+stale))
	c.Hint = rebuildHint
	return c
}

func (v *Vault) parsedCheck(ctx context.Context, rep *DoctorReport) DoctorCheck {
	c := DoctorCheck{ID: "parsed", Name: "parsed messages"}
	if err := v.DB.QueryRowContext(ctx, `SELECT count(*) FROM messages m
		WHERE NOT EXISTS (SELECT 1 FROM parsed p WHERE p.message_id = m.id)`).Scan(&rep.Counts.UnparsedMessages); err != nil {
		c.Status, c.Detail, c.Hint = CheckFail, err.Error(), rebuildHint
		return c
	}
	platforms, err := v.distinctPlatforms(ctx)
	if err != nil {
		c.Status, c.Detail, c.Hint = CheckFail, err.Error(), rebuildHint
		return c
	}
	for _, p := range platforms {
		var n int
		if err := v.DB.QueryRowContext(ctx, `SELECT count(*) FROM parsed p
			JOIN messages m ON m.id = p.message_id JOIN sources s ON s.id = m.source_id
			WHERE s.platform = ? AND p.parser < ?`, p, parse.PlatformVersion(p)).Scan(&n); err != nil {
			c.Status, c.Detail, c.Hint = CheckFail, err.Error(), rebuildHint
			return c
		}
		rep.Counts.OutdatedParsed += n
	}
	un, old := rep.Counts.UnparsedMessages, rep.Counts.OutdatedParsed
	if un+old == 0 {
		c.Status, c.Detail = CheckOK, "every message is parsed by the current parser"
		return c
	}
	c.Status = CheckWarn
	c.Detail = fmt.Sprintf("%d message%s not parsed, %d parsed by an older parser", un, plural(un), old)
	c.Hint = "the next `chatvault sync` reparses them; or " + rebuildHint
	return c
}

func (v *Vault) searchCheck(ctx context.Context) DoctorCheck {
	c := DoctorCheck{ID: "search-index", Name: "search index"}
	if !v.tableExists(ctx, "messages_fts") || !v.tableExists(ctx, "search_state") {
		c.Status, c.Detail = CheckWarn, "no search index yet (older schema)"
		c.Hint = "the next command that writes upgrades the vault and builds it"
		return c
	}
	var complete bool
	if err := v.DB.QueryRowContext(ctx, "SELECT complete FROM search_state WHERE id = 1").Scan(&complete); err != nil {
		c.Status, c.Detail, c.Hint = CheckFail, "search_state: "+err.Error(), rebuildHint
		return c
	}
	// A light query through the index: a damaged FTS b-tree fails here.
	var hits, rows, parsedRows int
	err := v.DB.QueryRowContext(ctx,
		"SELECT count(*) FROM (SELECT rowid FROM messages_fts WHERE messages_fts MATCH '\"the\"' LIMIT 1)").Scan(&hits)
	if err == nil {
		err = v.DB.QueryRowContext(ctx, "SELECT count(*) FROM messages_fts").Scan(&rows)
	}
	if err == nil {
		err = v.DB.QueryRowContext(ctx, "SELECT count(*) FROM parsed").Scan(&parsedRows)
	}
	if err != nil {
		c.Status, c.Detail, c.Hint = CheckFail, "messages_fts: "+err.Error(), rebuildHint
		return c
	}
	switch {
	case !complete:
		c.Status = CheckWarn
		c.Detail = fmt.Sprintf("being built: %d of %d parsed messages indexed; search scans meanwhile", rows, parsedRows)
		c.Hint = "the next `chatvault sync` (or opening the interactive screen) finishes it"
	case rows != parsedRows:
		c.Status = CheckWarn
		c.Detail = fmt.Sprintf("%d index rows for %d parsed messages", rows, parsedRows)
		c.Hint = rebuildHint
	default:
		c.Status, c.Detail = CheckOK, fmt.Sprintf("complete (%d messages)", rows)
	}
	return c
}

// validMediaRel reports whether rel is a media/ path inside the vault.
func validMediaRel(rel string) bool {
	if rel == "" || strings.Contains(rel, "\\") {
		return false
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	return clean == rel && strings.HasPrefix(rel, "media/")
}

func (v *Vault) mediaCheck(ctx context.Context, verify bool, n *DoctorCounts) DoctorCheck {
	c := DoctorCheck{ID: "media", Name: "media files"}
	if verify {
		c.Name += " (verified)"
	}
	referenced := map[string]bool{}
	type stored struct{ rel, sha string }
	var want []stored
	if v.tableExists(ctx, "attachments") {
		rows, err := v.DB.QueryContext(ctx, `SELECT DISTINCT coalesce(rel_path, ''), coalesce(sha256, ''), status = 'stored'
			FROM attachments WHERE coalesce(rel_path, '') != '' OR status = 'stored'`)
		if err != nil {
			c.Status, c.Detail = CheckFail, err.Error()
			return c
		}
		seen := map[string]bool{}
		for rows.Next() {
			var s stored
			var isStored bool
			if err := rows.Scan(&s.rel, &s.sha, &isStored); err != nil {
				rows.Close()
				c.Status, c.Detail = CheckFail, err.Error()
				return c
			}
			referenced[s.rel] = true
			if isStored && !seen[s.rel] {
				seen[s.rel] = true
				want = append(want, s)
			}
		}
		rows.Close()
	}
	var missing, bad []string
	for _, s := range want {
		if !validMediaRel(s.rel) {
			missing = append(missing, s.rel)
			continue
		}
		p := filepath.Join(v.Dir, filepath.FromSlash(s.rel))
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			missing = append(missing, s.rel)
			continue
		}
		if verify && s.sha != "" {
			if got, err := fileSHA256(p); err != nil || got != s.sha {
				bad = append(bad, s.rel)
			}
		}
	}
	n.MediaMissingFiles, n.MediaBadHash = len(missing), len(bad)

	// Files in media/ nothing refers to: reported, never deleted.
	filepath.WalkDir(v.MediaDir(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		n.MediaFiles++
		rel, rerr := filepath.Rel(v.Dir, p)
		if rerr != nil || !referenced[filepath.ToSlash(rel)] {
			n.MediaOrphans++
		}
		return nil
	})

	example := func(list []string) string {
		if len(list) == 0 {
			return ""
		}
		return " (e.g. " + list[0] + ")"
	}
	switch {
	case len(missing)+len(bad) > 0:
		c.Status = CheckFail
		var parts []string
		if len(missing) > 0 {
			parts = append(parts, fmt.Sprintf("%d stored file%s missing from media/%s", len(missing), plural(len(missing)), example(missing)))
		}
		if len(bad) > 0 {
			parts = append(parts, fmt.Sprintf("%d file%s with the wrong SHA-256%s", len(bad), plural(len(bad)), example(bad)))
		}
		c.Detail = strings.Join(parts, "; ")
		c.Hint = "restore media/ from a backup (`chatvault backup restore`), or re-archive what WeChat/QQ still has with `chatvault media sync --rescan`"
	case n.MediaOrphans > 0:
		c.Status = CheckWarn
		c.Detail = fmt.Sprintf("%d stored file%s present; %d file%s in media/ no attachment refers to",
			len(want), plural(len(want)), n.MediaOrphans, plural(n.MediaOrphans))
		c.Hint = "harmless; chatvault never deletes them on its own"
	default:
		c.Status = CheckOK
		c.Detail = fmt.Sprintf("%d stored file%s present", len(want), plural(len(want)))
		if !verify && len(want) > 0 {
			c.Detail += " (--verify-media checks their SHA-256)"
		}
	}
	return c
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (v *Vault) walCheck(n *DoctorCounts) DoctorCheck {
	c := DoctorCheck{ID: "wal", Name: "write-ahead log"}
	if fi, err := os.Stat(filepath.Join(v.Dir, "vault.sqlite")); err == nil {
		n.DBBytes = fi.Size()
	}
	if fi, err := os.Stat(filepath.Join(v.Dir, "vault.sqlite-wal")); err == nil {
		n.WALBytes = fi.Size()
	}
	if n.WALBytes > WALWarnBytes {
		c.Status = CheckWarn
		c.Detail = fmt.Sprintf("vault.sqlite-wal is %d MiB", n.WALBytes>>20)
		c.Hint = "a long-running reader (an MCP client, another chatvault) keeps it from shrinking: close it, then run any " +
			"writing command such as `chatvault sync`; `chatvault doctor --rebuild-derived` also truncates it"
		return c
	}
	c.Status = CheckOK
	c.Detail = fmt.Sprintf("%d KiB", n.WALBytes>>10)
	return c
}

// CloudSyncProvider names the file-sync service whose folder holds dir
// (iCloud Drive, Dropbox, OneDrive, Google Drive, Nutstore, Syncthing, or a
// macOS File Provider folder), or "" for a local folder. It only looks at the
// path and, for Syncthing, at .stfolder markers in dir's ancestors.
func CloudSyncProvider(dir string) string {
	paths := []string{dir}
	if abs, err := filepath.Abs(dir); err == nil {
		paths[0] = abs
		if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
			paths = append(paths, real)
		}
	}
	for _, p := range paths {
		if name := cloudByPath(p); name != "" {
			return name
		}
	}
	for _, p := range paths {
		for d := p; ; {
			if fi, err := os.Stat(filepath.Join(d, ".stfolder")); err == nil && fi.IsDir() {
				return "Syncthing"
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	return ""
}

func cloudByPath(p string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for i, part := range parts {
		low := strings.ToLower(part)
		if i > 0 && strings.EqualFold(parts[i-1], "Library") {
			switch low {
			case "mobile documents":
				return "iCloud Drive"
			case "cloudstorage":
				if i+1 < len(parts) {
					if name := providerByName(strings.ToLower(parts[i+1])); name != "" {
						return name
					}
				}
				return "cloud storage (File Provider)"
			}
		}
		if name := providerByName(low); name != "" {
			return name
		}
	}
	return ""
}

func providerByName(low string) string {
	switch {
	case low == "icloud drive" || low == "icloud drive (archive)" || low == "icloud" || strings.HasPrefix(low, "iclouddrive"):
		return "iCloud Drive"
	case low == "dropbox" || strings.HasPrefix(low, "dropbox ") || strings.HasPrefix(low, "dropbox-"):
		return "Dropbox"
	case low == "onedrive" || strings.HasPrefix(low, "onedrive ") || strings.HasPrefix(low, "onedrive-"):
		return "OneDrive"
	case low == "google drive" || low == "googledrive" || strings.HasPrefix(low, "googledrive-") ||
		low == "my drive" || strings.HasPrefix(low, "google drive "):
		return "Google Drive"
	case low == "nutstore" || low == "nutstore files" || strings.HasPrefix(low, "nutstore-") || low == "坚果云" ||
		strings.HasPrefix(low, "我的坚果云"):
		return "Nutstore"
	case strings.HasPrefix(low, "syncthing"):
		return "Syncthing" // a plain "Sync" folder is decided by its .stfolder marker
	}
	return ""
}

// RebuildReport is what RebuildDerived did.
type RebuildReport struct {
	Snapshot string `json:"snapshot"`
	Chats    int    `json:"chats"`
	Parsed   int    `json:"parsed"`
	Indexed  int    `json:"indexed"`
}

// RebuildDerived recomputes layer 2 from layers 1 and 3: the chat summaries,
// every parsed row (with the current parsers) and the search index, then
// truncates the WAL. It keeps a snapshot in .migrations first and touches no
// layer 1 (messages, revisions, contacts, attachments, runs, sources) or
// layer 3 (prefs, scope, exports, backups) table. chat_catalog's skipped
// flags are sync bookkeeping that cannot be recomputed, so it is left too.
func (v *Vault) RebuildDerived(ctx context.Context, progress func(stage string, done, total int)) (*RebuildReport, error) {
	snap, err := v.Snapshot(ctx, "pre-rebuild")
	if err != nil {
		return nil, fmt.Errorf("not rebuilt: snapshot failed: %w", err)
	}
	rep := &RebuildReport{Snapshot: snap}
	if rep.Chats, err = v.rebuildChats(ctx); err != nil {
		return rep, fmt.Errorf("chat summaries: %w", err)
	}
	if err := v.resetParsed(ctx); err != nil {
		return rep, fmt.Errorf("clear parsed: %w", err)
	}
	var pp func(done, total int)
	if progress != nil {
		pp = func(done, total int) { progress("parse", done, total) }
	}
	if rep.Parsed, err = v.Reparse(ctx, pp); err != nil {
		return rep, fmt.Errorf("reparse: %w", err)
	}
	// Reparse indexed every row it wrote; the backfill only has to confirm.
	if _, err := v.DB.ExecContext(ctx,
		"UPDATE search_state SET upto = (SELECT coalesce(max(message_id), 0) FROM parsed) WHERE id = 1"); err != nil {
		return rep, err
	}
	if progress != nil {
		pp = func(done, total int) { progress("index", done, total) }
	}
	if _, err := v.EnsureSearchIndex(ctx, pp); err != nil {
		return rep, fmt.Errorf("search index: %w", err)
	}
	v.DB.QueryRowContext(ctx, "SELECT count(*) FROM messages_fts").Scan(&rep.Indexed)
	if _, err := v.DB.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return rep, fmt.Errorf("checkpoint: %w", err)
	}
	return rep, nil
}

// rebuildChats replaces the chats table with summaries recomputed from
// messages and returns how many chats there are.
func (v *Vault) rebuildChats(ctx context.Context) (int, error) {
	type chatRow struct {
		source         int64
		platform, chat string
		first, last    int64
		count          int
	}
	rows, err := v.DB.QueryContext(ctx, `SELECT m.source_id, s.platform, m.chat, min(m.time), max(m.time), count(*)
		FROM messages m JOIN sources s ON s.id = m.source_id GROUP BY m.source_id, m.chat`)
	if err != nil {
		return 0, err
	}
	var all []chatRow
	for rows.Next() {
		var r chatRow
		if err := rows.Scan(&r.source, &r.platform, &r.chat, &r.first, &r.last, &r.count); err != nil {
			rows.Close()
			return 0, err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM chats"); err != nil {
		return 0, err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO chats (source_id, chat, kind, first_time, last_time, message_count)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	for _, r := range all {
		if _, err := ins.ExecContext(ctx, r.source, r.chat, ChatKindFor(r.platform, r.chat), r.first, r.last, r.count); err != nil {
			return 0, err
		}
	}
	return len(all), tx.Commit()
}

// resetParsed empties parsed and the search index, so Reparse rewrites both.
func (v *Vault) resetParsed(ctx context.Context) error {
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		"DELETE FROM parsed",
		"INSERT INTO messages_fts (messages_fts) VALUES ('delete-all')",
		"UPDATE search_state SET upto = 0, complete = 0 WHERE id = 1",
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// errSameVault is returned when two vault paths name the same directory.
var errSameVault = errors.New("both paths are the same vault")

// sameDir reports whether a and b name the same directory.
func sameDir(a, b string) bool {
	ra, err1 := filepath.Abs(a)
	rb, err2 := filepath.Abs(b)
	if err1 != nil || err2 != nil {
		return false
	}
	if x, err := filepath.EvalSymlinks(ra); err == nil {
		ra = x
	}
	if x, err := filepath.EvalSymlinks(rb); err == nil {
		rb = x
	}
	if ra == rb {
		return true
	}
	fa, err1 := os.Stat(ra)
	fb, err2 := os.Stat(rb)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// SalvageTable is how one table fared in Salvage.
type SalvageTable struct {
	Name       string `json:"name"`
	Copied     int    `json:"copied"`
	Skipped    int    `json:"skipped"`            // read, but refused by the new vault (e.g. a dangling reference)
	Unreadable int    `json:"unreadable"`         // failed reads stepped over (each skips at least one row)
	Error      string `json:"error,omitempty"`    // the table could not be read at all
	Missing    bool   `json:"missing,omitempty"`  // the old vault's schema has no such table
	Remapped   int    `json:"remapped,omitempty"` // rows whose run was lost, filed under a salvage run
}

// SalvageReport is the outcome of Salvage.
type SalvageReport struct {
	Tables     []SalvageTable `json:"tables"`
	MediaFiles int            `json:"media_files"`
	MediaBytes int64          `json:"media_bytes"`
	MediaSkip  int            `json:"media_skipped"`
	Chats      int            `json:"chats"`
	Parsed     int            `json:"parsed"`
}

// salvageTables are copied in this order (parents before children). Layer 1
// and layer 3, plus export_files (an export target's bookkeeping) and
// chat_catalog (sync bookkeeping whose skipped flags cannot be recomputed).
var salvageTables = []string{
	"sources", "runs", "messages", "revisions", "contacts", "contact_history", "attachments",
	"chat_prefs", "sync_scope", "sync_scope_kinds", "sync_scope_chats", "chat_catalog", "ui_prefs",
	"exports", "export_files", "backups",
}

const salvageBatch = 500

// salvageMaxFailures is how many failed reads in a row salvageTable steps
// over (each doubling its skip) before it gives the table up.
const salvageMaxFailures = 64

// Salvage copies everything still readable from the vault at srcDir into a
// new vault at destDir (which must not exist or be empty), then rebuilds
// layer 2 there. The old vault is opened read-only (mode=ro) and read table
// by table, a batch of rows at a time, stepping over rows a damaged file
// cannot return. media/ files are cloned (copy-on-write where the volume
// can), never moved.
func Salvage(ctx context.Context, srcDir, destDir string) (*SalvageReport, error) {
	if !Exists(srcDir) {
		return nil, fmt.Errorf("%s: %w", srcDir, ErrNoVault)
	}
	if sameDir(srcDir, destDir) {
		return nil, errSameVault
	}
	if ents, err := os.ReadDir(destDir); err == nil && len(ents) > 0 {
		return nil, fmt.Errorf("%s is not empty: salvage writes a new vault into an empty or new directory", destDir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	srcAbs, err := filepath.Abs(srcDir)
	if err != nil {
		return nil, err
	}
	src, err := sql.Open("sqlite", "file:"+filepath.Join(srcAbs, "vault.sqlite")+
		"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer src.Close()
	// A vault from a newer chatvault has tables this build does not know;
	// refuse rather than silently drop them. An unreadable header is what
	// salvage is for, so that alone does not stop it.
	var cur int
	if src.QueryRowContext(ctx, "PRAGMA user_version").Scan(&cur) == nil && cur > SchemaVersion() {
		return nil, &SchemaTooNewError{Vault: cur, Known: SchemaVersion()}
	}
	dst, err := Open(destDir)
	if err != nil {
		return nil, err
	}
	defer dst.Close()

	rep := &SalvageReport{}
	salvageRuns := map[int64]int64{} // source_id -> run made for rows whose run was lost
	for _, t := range salvageTables {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		rep.Tables = append(rep.Tables, dst.salvageTable(ctx, src, t, salvageRuns))
	}
	if err := dst.salvageMedia(ctx, srcAbs, rep); err != nil {
		return rep, err
	}
	if rep.Chats, err = dst.rebuildChats(ctx); err != nil {
		return rep, fmt.Errorf("chat summaries: %w", err)
	}
	if rep.Parsed, err = dst.Reparse(ctx, nil); err != nil {
		return rep, fmt.Errorf("reparse: %w", err)
	}
	if _, err := dst.EnsureSearchIndex(ctx, nil); err != nil {
		return rep, fmt.Errorf("search index: %w", err)
	}
	return rep, nil
}

func tableColumns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func (v *Vault) salvageTable(ctx context.Context, src *sql.DB, table string, salvageRuns map[int64]int64) SalvageTable {
	st := SalvageTable{Name: table}
	srcCols, err := tableColumns(ctx, src, table)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	if len(srcCols) == 0 {
		st.Missing = true
		return st
	}
	dstCols, err := tableColumns(ctx, v.DB, table)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	have := map[string]bool{}
	for _, c := range srcCols {
		have[c] = true
	}
	var cols []string
	runCol, sourceCol, msgCol := -1, -1, -1
	for _, c := range dstCols {
		if !have[c] {
			continue // a column newer than the old vault: its default applies
		}
		switch c {
		case "run_id":
			runCol = len(cols)
		case "source_id":
			sourceCol = len(cols)
		case "message_id":
			msgCol = len(cols)
		}
		cols = append(cols, c)
	}
	// contact_history.run_id has no foreign key; the others must exist.
	remap := runCol >= 0 && (table == "messages" || table == "revisions" || table == "contacts")
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = `"` + c + `"`
	}
	sel := "SELECT rowid, " + strings.Join(quoted, ", ") + " FROM " + table + " WHERE rowid > ? ORDER BY rowid LIMIT ?"
	ins := "INSERT OR IGNORE INTO " + table + " (" + strings.Join(quoted, ", ") + ") VALUES (?" +
		strings.Repeat(", ?", len(cols)-1) + ")"

	runOK := map[int64]bool{}
	runExists := func(id int64) bool {
		if ok, seen := runOK[id]; seen {
			return ok
		}
		var n int
		v.DB.QueryRowContext(ctx, "SELECT count(*) FROM runs WHERE id = ?", id).Scan(&n)
		runOK[id] = n > 0
		return n > 0
	}
	sourceOf := func(vals []any) (int64, bool) {
		if sourceCol >= 0 {
			id, ok := vals[sourceCol].(int64)
			return id, ok
		}
		if msgCol >= 0 {
			mid, ok := vals[msgCol].(int64)
			if !ok {
				return 0, false
			}
			var sid int64
			if err := v.DB.QueryRowContext(ctx, "SELECT source_id FROM messages WHERE id = ?", mid).Scan(&sid); err != nil {
				return 0, false
			}
			return sid, true
		}
		return 0, false
	}
	salvageRun := func(sid int64) (int64, error) {
		if id, ok := salvageRuns[sid]; ok {
			return id, nil
		}
		var id int64
		now := time.Now().Unix()
		err := v.DB.QueryRowContext(ctx, `INSERT INTO runs (source_id, started_at, finished_at, tool_version)
			VALUES (?, ?, ?, 'salvage') RETURNING id`, sid, now, now).Scan(&id)
		if err == nil {
			salvageRuns[sid] = id
			runOK[id] = true
		}
		return id, err
	}

	last := int64(-1 << 62)
	batch := salvageBatch
	failures := 0
	for {
		if ctx.Err() != nil {
			return st
		}
		rows, err := src.QueryContext(ctx, sel, last, batch)
		var got [][]any
		var lastRow int64
		if err == nil {
			for rows.Next() {
				vals := make([]any, len(cols)+1)
				ptrs := make([]any, len(vals))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err = rows.Scan(ptrs...); err != nil {
					break
				}
				lastRow, _ = vals[0].(int64)
				got = append(got, vals[1:])
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
		}
		if err != nil && batch > 1 && len(got) == 0 {
			batch = 1 // narrow down to the damaged row
			continue
		}
		if err != nil && len(got) == 0 {
			// The next row cannot be read: step over it. Damage usually
			// spans a whole page of rows and rowids may be sparse, so each
			// consecutive failure doubles the step; a good read resets it.
			st.Unreadable++
			if failures++; failures > salvageMaxFailures {
				st.Error = fmt.Sprintf("gave up after %d failed reads in a row: %v", salvageMaxFailures, err)
				return st
			}
			last += int64(1) << min(failures-1, 40)
			continue
		}
		failures = 0
		if len(got) == 0 {
			return st
		}
		tx, terr := v.DB.BeginTx(ctx, nil)
		if terr != nil {
			st.Error = terr.Error()
			return st
		}
		for _, vals := range got {
			if remap {
				if rid, ok := vals[runCol].(int64); !ok || !runExists(rid) {
					if sid, ok := sourceOf(vals); ok {
						if nid, err := salvageRun(sid); err == nil {
							vals[runCol] = nid
							st.Remapped++
						}
					}
				}
			}
			if res, err := tx.ExecContext(ctx, ins, vals...); err != nil {
				st.Skipped++
			} else if n, _ := res.RowsAffected(); n == 0 {
				st.Skipped++
			} else {
				st.Copied++
			}
		}
		if err := tx.Commit(); err != nil {
			st.Error = err.Error()
			return st
		}
		last = lastRow
		if err != nil {
			// The batch ended early on a damaged row: go on one row at a time.
			batch = 1
		} else {
			batch = salvageBatch
		}
	}
}

// salvageMedia clones every regular file under src/media into the new vault.
func (v *Vault) salvageMedia(ctx context.Context, srcDir string, rep *SalvageReport) error {
	root := filepath.Join(srcDir, "media")
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != root {
				rep.MediaSkip++
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Type().IsRegular() {
			if !d.IsDir() {
				rep.MediaSkip++ // symlinks and the like are not followed
			}
			return nil
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			rep.MediaSkip++
			return nil
		}
		dst := filepath.Join(v.Dir, rel)
		if _, err := os.Lstat(dst); err == nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			rep.MediaSkip++
			return nil
		}
		if err := CloneFile(p, dst, 0o600); err != nil {
			rep.MediaSkip++
			return nil
		}
		if fi, err := d.Info(); err == nil {
			rep.MediaBytes += fi.Size()
		}
		rep.MediaFiles++
		return nil
	})
}
