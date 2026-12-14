// Package export writes the vault out as files people and tools can read:
// one file per chat and month, under a folder per chat, filed by platform,
// account and chat kind. Each target remembers the newest run it took in, the
// parser version of each platform and the files it wrote, so a later export
// rewrites only the months that changed (or one platform's chats, when its
// parser moved) and removes files it no longer makes.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/parse"
	"github.com/soundadam/chatvault/internal/vault"
)

// Result says what one export did.
type Result struct {
	Target  string
	Full    bool
	Written int // files written
	Removed int // files removed
	Chats   int // chats with a written file
	// Transcoded counts playable voice copies made; VoiceFallback, voice
	// notes linked as recorded because no copy could be made.
	Transcoded    int
	VoiceFallback int
	// AssetsCloned and AssetsRemoved count files materialised under and
	// pruned from _assets/ (clone mode); Unavailable counts attachments not
	// linked because their archived file is gone, AssetErr says why.
	AssetsCloned  int
	AssetsRemoved int
	Unavailable   int
	AssetErr      error
	// Rebuilt lists the platforms whose chats were rewritten whole because
	// their parser version moved (empty on a full run).
	Rebuilt []string
	Took    time.Duration
}

// Progress reports files written so far, out of the planned total.
type Progress func(target string, done, total int)

type unit struct {
	chat  *vault.Chat
	month time.Time
}

type fileRow struct {
	sourceID int64
	chat     string
	month    string
}

// Run brings one target up to date.
func Run(ctx context.Context, v *vault.Vault, t Target, progress Progress) (Result, error) {
	start := time.Now()
	res := Result{Target: t.Name}
	var lastRun, prefsAt, mediaAt int64
	if err := v.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT max(id) FROM runs), 0),
		coalesce((SELECT max(updated_at) FROM chat_prefs), 0),
		coalesce((SELECT max(updated_at) FROM attachments WHERE status = 'stored'), 0)`).Scan(&lastRun, &prefsAt, &mediaAt); err != nil {
		return res, err
	}
	res.Full = t.RunID == 0
	// Attachments cloned before _assets/ was split by role are only found
	// again by rewriting every file.
	if !res.Full && t.Config.MediaMode == MediaClone && hasLegacyAssets(t.Dir) {
		res.Full = true
	}

	chats, err := v.Chats(ctx)
	if err != nil {
		return res, err
	}
	// Platforms whose parser moved since the target was last written: their
	// chats are rewritten whole; other platforms' files are left alone.
	versions := parserVersions(chats)
	stale := map[string]bool{}
	if !res.Full {
		recorded := t.ParserVersions
		if recorded == nil && t.Parser > 0 {
			// Written before per-platform versions, when parser was WeChat's.
			recorded = map[string]int{"wechat": t.Parser}
		}
		for p, ver := range versions {
			if len(t.Config.Platforms) > 0 && !slices.Contains(t.Config.Platforms, p) {
				continue // not exported here
			}
			if r, ok := recorded[p]; !ok || r != ver {
				stale[p] = true
			}
		}
	}
	paths := chatPaths(chats, t.Config.Layout)
	old, err := filesOf(ctx, v, t.Name)
	if err != nil {
		return res, err
	}
	// Chats whose files are not where they now belong, as after a change
	// of how folders are named or of the default layout.
	moved := map[string]bool{}
	for rel, f := range old {
		k := key(f.sourceID, f.chat)
		if p, ok := paths[k]; ok && filepath.Dir(rel) != p {
			moved[k] = true
		}
	}
	if !res.Full && t.RunID >= lastRun && t.PrefsAt >= prefsAt && t.MediaAt >= mediaAt && len(moved) == 0 && len(stale) == 0 {
		return res, nil
	}
	byKey := map[string]*vault.Chat{}
	for i := range chats {
		byKey[key(chats[i].SourceID, chats[i].Chat)] = &chats[i]
	}
	accounts, err := sourcesOf(ctx, v, t.Config.Accounts)
	if err != nil {
		return res, err
	}
	include := func(c *vault.Chat) bool {
		if c.Hidden && !t.Config.Hidden {
			return false
		}
		if accounts != nil && !accounts[c.SourceID] {
			return false
		}
		if len(t.Config.Platforms) > 0 && !slices.Contains(t.Config.Platforms, platformOf(c)) {
			return false
		}
		return len(t.Config.Kinds) == 0 || slices.Contains(t.Config.Kinds, c.Kind)
	}

	// What to write: everything on a full run; else the months with new or
	// revised messages, and all months of chats whose folder, visibility or
	// contacts changed, or whose files are not where they now belong.
	var units []unit
	dirtyChats := map[string]bool{} // chats whose stale files are to be found
	if res.Full {
		for i := range chats {
			c := &chats[i]
			dirtyChats[key(c.SourceID, c.Chat)] = true
		}
	} else {
		whole, err := changedChats(ctx, v, t)
		if err != nil {
			return res, err
		}
		for k := range moved {
			whole[k] = true
		}
		for i := range chats {
			if c := &chats[i]; stale[platformOf(c)] {
				whole[key(c.SourceID, c.Chat)] = true
			}
		}
		for p := range stale {
			res.Rebuilt = append(res.Rebuilt, p)
		}
		slices.Sort(res.Rebuilt)
		months, err := changedMonths(ctx, v, t.RunID, t.MediaAt)
		if err != nil {
			return res, err
		}
		for k := range whole {
			dirtyChats[k] = true
		}
		for k, ms := range months {
			if whole[k] {
				continue
			}
			c := byKey[k]
			if c == nil || !include(c) {
				continue
			}
			for m := range ms {
				units = append(units, unit{chat: c, month: m})
			}
		}
	}
	for k := range dirtyChats {
		c := byKey[k]
		if c == nil || !include(c) {
			continue
		}
		ms, err := v.Months(ctx, c.SourceID, c.Chat)
		if err != nil {
			return res, err
		}
		for _, m := range ms {
			units = append(units, unit{chat: c, month: m.Month})
		}
	}

	names := map[int64]map[string]string{}
	selves := map[int64]string{}
	written := map[string]bool{}
	as := newAssets(ctx, v, t)
	for i, u := range units {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		c := u.chat
		if names[c.SourceID] == nil {
			if names[c.SourceID], err = v.Names(ctx, c.SourceID); err != nil {
				return res, err
			}
			src, err := v.Source(ctx, c.SourceID)
			if err != nil {
				return res, err
			}
			selves[c.SourceID] = src.Self
		}
		rel := filepath.Join(paths[key(c.SourceID, c.Chat)], u.month.Format("2006-01")+"."+t.Config.Format)
		n, err := writeFile(ctx, v, as, filepath.Join(t.Dir, rel), t.Config.Format, c, u.month, names[c.SourceID], selves[c.SourceID])
		if err != nil {
			return res, err
		}
		if _, err := v.DB.ExecContext(ctx, `INSERT OR REPLACE INTO export_files (export, path, source_id, chat, month, messages)
			VALUES (?, ?, ?, ?, ?, ?)`, t.Name, rel, c.SourceID, c.Chat, u.month.Format("2006-01"), n); err != nil {
			return res, err
		}
		written[rel] = true
		res.Written++
		if progress != nil {
			progress(t.Name, i+1, len(units))
		}
	}

	// Remove what this target wrote before and would not write now.
	for p, f := range old {
		if written[p] {
			continue
		}
		stale := res.Full || dirtyChats[key(f.sourceID, f.chat)]
		if c := byKey[key(f.sourceID, f.chat)]; c == nil || !include(c) {
			stale = true
		}
		if !stale {
			continue
		}
		if err := os.Remove(filepath.Join(t.Dir, p)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
		if _, err := v.DB.ExecContext(ctx, "DELETE FROM export_files WHERE export = ? AND path = ?", t.Name, p); err != nil {
			return res, err
		}
		res.Removed++
	}
	// Attachments only ever leave a target with whole chats (hidden,
	// filtered out) or with a change of config, which rebuilds it.
	if res.Full || len(dirtyChats) > 0 || res.Removed > 0 {
		keep, err := keptAssets(ctx, v, t, as, byKey, include)
		if err != nil {
			return res, err
		}
		if res.AssetsRemoved, err = pruneAssets(t.Dir, keep); err != nil {
			return res, err
		}
	}
	if res.Removed > 0 {
		removeEmptyDirs(t.Dir)
	}
	if err := writeIndex(ctx, v, t, chats, paths, include); err != nil {
		return res, err
	}
	chatsWritten := map[*vault.Chat]bool{}
	for _, u := range units {
		chatsWritten[u.chat] = true
	}
	res.Chats = len(chatsWritten)
	res.Transcoded, res.VoiceFallback = as.Transcoded, as.VoiceFallback
	res.AssetsCloned, res.Unavailable, res.AssetErr = as.Cloned, as.Unavailable, as.firstErr
	seen := parse.Versions()
	maps.Copy(seen, versions)
	pv, _ := json.Marshal(seen)
	_, err = v.DB.ExecContext(ctx, `UPDATE exports SET run_id = ?, parser = ?, parser_versions = ?, prefs_at = ?, media_at = ?,
		updated_at = ? WHERE name = ?`, lastRun, parse.PlatformVersion("wechat"), string(pv), prefsAt, mediaAt, time.Now().Unix(), t.Name)
	res.Took = time.Since(start)
	return res, err
}

// File is one file a target wrote for a chat.
type File struct {
	Target string
	Format string
	Path   string // absolute
	Month  string // YYYY-MM
}

// ChatFiles lists the files the targets last wrote for one chat, by target
// then month, so a reader can find a chat on disk.
func ChatFiles(ctx context.Context, v *vault.Vault, sourceID int64, chat string) ([]File, error) {
	ts, err := Targets(ctx, v)
	if err != nil {
		return nil, err
	}
	byName := map[string]Target{}
	for _, t := range ts {
		byName[t.Name] = t
	}
	rows, err := v.DB.QueryContext(ctx, `SELECT export, path, month FROM export_files
		WHERE source_id = ? AND chat = ? ORDER BY export, month`, sourceID, chat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		var rel string
		if err := rows.Scan(&f.Target, &rel, &f.Month); err != nil {
			return nil, err
		}
		t, ok := byName[f.Target]
		if !ok {
			continue
		}
		f.Format, f.Path = t.Config.Format, filepath.Join(t.Dir, rel)
		out = append(out, f)
	}
	return out, rows.Err()
}

func key(sourceID int64, chat string) string { return fmt.Sprintf("%d\x00%s", sourceID, chat) }

func filesOf(ctx context.Context, v *vault.Vault, name string) (map[string]fileRow, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT path, source_id, chat, month FROM export_files WHERE export = ?", name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]fileRow{}
	for rows.Next() {
		var p string
		var f fileRow
		if err := rows.Scan(&p, &f.sourceID, &f.chat, &f.month); err != nil {
			return nil, err
		}
		out[p] = f
	}
	return out, rows.Err()
}

// changedChats are chats whose every file may need rewriting: their prefs
// or contact entry changed since the target's last export, or a sender who
// spoke in a group chat had their display name change.
func changedChats(ctx context.Context, v *vault.Vault, t Target) (map[string]bool, error) {
	out := map[string]bool{}
	sendersBySource := map[int64][]string{}
	addSender := func(sourceID int64, u string) {
		if u == "" || strings.HasSuffix(u, "@chatroom") {
			return
		}
		sendersBySource[sourceID] = append(sendersBySource[sourceID], u)
	}

	// User prefs changed (alias, folder, hidden): always dirty the chat itself;
	// if it is a person, also dirty group chats where they spoke.
	rows, err := v.DB.QueryContext(ctx, "SELECT source_id, chat FROM chat_prefs WHERE updated_at > ?", t.PrefsAt)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var chat string
		if err := rows.Scan(&id, &chat); err != nil {
			rows.Close()
			return nil, err
		}
		out[key(id, chat)] = true
		addSender(id, chat)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Upstream contacts changed: skip those locked by a user alias in
	// chat_prefs, because their display name did not change.
	rows, err = v.DB.QueryContext(ctx, `
		SELECT ct.source_id, ct.username
		FROM contacts ct
		LEFT JOIN chat_prefs p ON p.source_id = ct.source_id AND p.chat = ct.username
		WHERE ct.run_id > ? AND coalesce(p.alias, '') = ''`, t.RunID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var username string
		if err := rows.Scan(&id, &username); err != nil {
			rows.Close()
			return nil, err
		}
		out[key(id, username)] = true
		addSender(id, username)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Any group chat where a renamed sender spoke must be rewritten so all
	// months show the same display name.
	for sourceID, senders := range sendersBySource {
		slices.Sort(senders)
		senders = slices.Compact(senders)
		const chunk = 400
		for i := 0; i < len(senders); i += chunk {
			part := senders[i:min(i+chunk, len(senders))]
			ph := strings.Repeat("?,", len(part))
			ph = ph[:len(ph)-1]
			args := make([]any, 0, 1+2*len(part))
			args = append(args, sourceID)
			for _, s := range part {
				args = append(args, s)
			}
			for _, s := range part {
				args = append(args, s)
			}
			q := `SELECT DISTINCT m.chat
				FROM messages m
				JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat AND c.kind = 'group'
				LEFT JOIN parsed p ON p.message_id = m.id
				WHERE m.source_id = ? AND (m.sender IN (` + ph + `) OR (m.sender IS NULL AND p.sender IN (` + ph + `)))`
			grows, err := v.DB.QueryContext(ctx, q, args...)
			if err != nil {
				return nil, err
			}
			for grows.Next() {
				var chat string
				if err := grows.Scan(&chat); err != nil {
					grows.Close()
					return nil, err
				}
				out[key(sourceID, chat)] = true
			}
			grows.Close()
			if err := grows.Err(); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// changedMonths are the months with messages added or revised after run, or
// newly stored media attachments after mediaAt.
func changedMonths(ctx context.Context, v *vault.Vault, run, mediaAt int64) (map[string]map[time.Time]bool, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT source_id, chat, time FROM messages WHERE run_id > ?
		UNION
		SELECT m.source_id, m.chat, m.time FROM revisions r JOIN messages m ON m.id = r.message_id WHERE r.run_id > ?
		UNION
		SELECT m.source_id, m.chat, m.time FROM attachments a JOIN messages m ON m.id = a.message_id WHERE a.status = 'stored' AND a.updated_at > ?`,
		run, run, mediaAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[time.Time]bool{}
	for rows.Next() {
		var id, ts int64
		var chat string
		if err := rows.Scan(&id, &chat, &ts); err != nil {
			return nil, err
		}
		k := key(id, chat)
		if out[k] == nil {
			out[k] = map[time.Time]bool{}
		}
		out[k][vault.Month(ts)] = true
	}
	return out, rows.Err()
}

// parserVersions is the current parser version of each platform with chats.
func parserVersions(chats []vault.Chat) map[string]int {
	out := map[string]int{}
	for i := range chats {
		p := platformOf(&chats[i])
		if _, ok := out[p]; !ok {
			out[p] = parse.PlatformVersion(p)
		}
	}
	return out
}

// writeFile writes one chat-month and returns how many messages it holds.
func writeFile(ctx context.Context, v *vault.Vault, as *assets, path, format string, c *vault.Chat, month time.Time,
	names map[string]string, self string) (int, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	w := newWriter(f, format, c, as, path)
	n := 0
	err = v.Entries(ctx, c.SourceID, c.Chat, month.Unix(), month.AddDate(0, 1, 0).Unix(), func(e *vault.Entry) error {
		n++
		return w.entry(e, senderName(e.Sender, names, self, c), e.Sender != "" && e.Sender == self)
	})
	if err == nil {
		err = w.close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, os.Rename(tmp, path)
}

func senderName(sender string, names map[string]string, self string, c *vault.Chat) string {
	switch {
	case sender == "":
		return ""
	case sender == self:
		return "我"
	case sender == c.Chat:
		return c.Name()
	case names[sender] != "":
		return names[sender]
	}
	return sender
}

// keptAssets lists what a clone-mode target links under _assets/: every
// stored attachment of the chats it includes, and their playable voice
// copies. Any other mode keeps nothing there.
func keptAssets(ctx context.Context, v *vault.Vault, t Target, as *assets,
	byKey map[string]*vault.Chat, include func(*vault.Chat) bool) (map[string]bool, error) {
	keep := map[string]bool{}
	if as.mode != MediaClone {
		return keep, nil
	}
	rows, err := v.DB.QueryContext(ctx, `
		SELECT m.source_id, m.chat, a.role, a.sha256, coalesce(a.ext, ''), coalesce(a.filename, '')
		FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE a.status = 'stored' AND a.sha256 IS NOT NULL AND a.rel_path IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var chat string
		var a vault.Attachment
		if err := rows.Scan(&id, &chat, &a.Role, &a.SHA256, &a.Ext, &a.Filename); err != nil {
			return nil, err
		}
		if c := byKey[key(id, chat)]; c == nil || !include(c) || len(a.SHA256) < 8 {
			continue
		}
		keep[cloneRel(a)] = true
		if a.Role == "voice" && as.voice != "" {
			keep[playableRel(a.SHA256, as.voice)] = true
		}
	}
	return keep, rows.Err()
}

// sourcesOf is the set of sources whose account directory ID or self
// username is one of accounts; nil when accounts is empty (every source).
func sourcesOf(ctx context.Context, v *vault.Vault, accounts []string) (map[int64]bool, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	srcs, err := v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, s := range srcs {
		if slices.Contains(accounts, s.Account) || (s.Self != "" && slices.Contains(accounts, s.Self)) {
			out[s.ID] = true
		}
	}
	return out, nil
}
