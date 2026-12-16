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
	byKey := map[string]*vault.Chat{}
	for i := range chats {
		byKey[key(chats[i].SourceID, chats[i].Chat)] = &chats[i]
	}
	include, err := chatFilter(ctx, v, t.Config)
	if err != nil {
		return res, err
	}
	// Chats taken in that have no files yet, and whether any chat with files
	// is no longer taken in. The curated scope and tags change without
	// bumping runs or prefs_at, so only the files say what changed.
	var added map[string]bool
	dropped := false
	if !res.Full {
		if added, dropped, err = membership(ctx, v, t.Config, chats, byKey, include, old); err != nil {
			return res, err
		}
	}
	if !res.Full && t.RunID >= lastRun && t.PrefsAt >= prefsAt && t.MediaAt >= mediaAt && len(moved) == 0 && len(stale) == 0 &&
		len(added) == 0 && !dropped {
		return res, nil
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
		for k := range added {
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
				if t.Config.inMonths(m.Format(monthLayout)) {
					units = append(units, unit{chat: c, month: m})
				}
			}
		}
	}
	for k := range dirtyChats {
		c := byKey[k]
		if c == nil || !include(c) {
			continue
		}
		if units, err = appendMonths(ctx, v, t.Config, units, c); err != nil {
			return res, err
		}
	}

	as := newAssets(ctx, v, t)
	written, err := writeUnits(ctx, v, t, as, paths, units, t.Name, progress, func(rel string, u unit, n int) error {
		_, err := v.DB.ExecContext(ctx, `INSERT OR REPLACE INTO export_files (export, path, source_id, chat, month, messages)
			VALUES (?, ?, ?, ?, ?, ?)`, t.Name, rel, u.chat.SourceID, u.chat.Chat, u.month.Format(monthLayout), n)
		return err
	})
	res.Written = len(written)
	if err != nil {
		return res, err
	}

	// Remove what this target wrote before and would not write now.
	for p, f := range old {
		if written[p] {
			continue
		}
		stale := res.Full || dirtyChats[key(f.sourceID, f.chat)]
		if c := byKey[key(f.sourceID, f.chat)]; c == nil || !include(c) || !t.Config.inMonths(f.month) {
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
	if err := writeIndex(ctx, v, t, chats, paths, indexed(t.Config, include)); err != nil {
		return res, err
	}
	res.Chats = chatsOf(units)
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

// RunAdHoc writes the chats and months cfg takes in to dir once: their
// files, chats.json and, in clone mode, their attachments, laid out as a
// target would. It checks cfg as Save does but keeps no record: the exports
// and export_files tables are neither read nor written, and nothing already
// in dir is removed. Callers that want freshly parsed messages reparse
// first, as `chatvault export` does.
func RunAdHoc(ctx context.Context, v *vault.Vault, dir string, cfg Config, progress Progress) (Result, error) {
	start := time.Now()
	res := Result{Full: true}
	cfg, err := normalize(cfg)
	if err != nil {
		return res, err
	}
	if dir == "" {
		return res, errors.New("ad-hoc export: no directory")
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return res, err
	}
	t := Target{Dir: dir, Config: cfg}
	chats, err := v.Chats(ctx)
	if err != nil {
		return res, err
	}
	include, err := chatFilter(ctx, v, cfg)
	if err != nil {
		return res, err
	}
	var units []unit
	for i := range chats {
		if c := &chats[i]; include(c) {
			if units, err = appendMonths(ctx, v, cfg, units, c); err != nil {
				return res, err
			}
		}
	}
	paths := chatPaths(chats, cfg.Layout)
	as := newAssets(ctx, v, t)
	written, err := writeUnits(ctx, v, t, as, paths, units, filepath.Base(dir), progress, nil)
	res.Written = len(written)
	if err != nil {
		return res, err
	}
	if err := writeIndex(ctx, v, t, chats, paths, indexed(cfg, include)); err != nil {
		return res, err
	}
	res.Chats = chatsOf(units)
	res.Transcoded, res.VoiceFallback = as.Transcoded, as.VoiceFallback
	res.AssetsCloned, res.Unavailable, res.AssetErr = as.Cloned, as.Unavailable, as.firstErr
	res.Took = time.Since(start)
	return res, nil
}

// chatFilter is which chats cfg takes in, checked in order: hidden, the
// curated set, the chat list, accounts, platforms, kinds, folder and tags.
func chatFilter(ctx context.Context, v *vault.Vault, cfg Config) (func(*vault.Chat) bool, error) {
	accounts, err := sourcesOf(ctx, v, cfg.Accounts)
	if err != nil {
		return nil, err
	}
	var curated map[vault.PrefID]bool
	if cfg.CuratedOnly {
		if curated, err = v.CuratedChatKeys(ctx); err != nil {
			return nil, err
		}
	}
	var listed map[vault.PrefID]bool
	if len(cfg.Chats) > 0 {
		listed = map[vault.PrefID]bool{}
		for _, c := range cfg.Chats {
			listed[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}] = true
		}
	}
	var prefs map[vault.PrefID]vault.PrefRow
	if len(cfg.Tags) > 0 {
		if prefs, err = v.Prefs(ctx); err != nil {
			return nil, err
		}
	}
	return func(c *vault.Chat) bool {
		id := vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}
		if c.Hidden && !cfg.Hidden {
			return false
		}
		// Every chat with messages is in v_chat_scope, so a missing key is
		// out of scope.
		if cfg.CuratedOnly && !curated[id] {
			return false
		}
		if listed != nil && !listed[id] {
			return false
		}
		if accounts != nil && !accounts[c.SourceID] {
			return false
		}
		if len(cfg.Platforms) > 0 && !slices.Contains(cfg.Platforms, platformOf(c)) {
			return false
		}
		if len(cfg.Kinds) > 0 && !slices.Contains(cfg.Kinds, c.Kind) {
			return false
		}
		if cfg.Folder != "" {
			f := strings.Trim(c.Folder, "/")
			if f != cfg.Folder && !strings.HasPrefix(f, cfg.Folder+"/") {
				return false
			}
		}
		if len(cfg.Tags) > 0 {
			return slices.ContainsFunc(vault.SplitTags(prefs[id].Tags), func(t string) bool {
				return slices.ContainsFunc(cfg.Tags, func(w string) bool { return strings.EqualFold(t, w) })
			})
		}
		return true
	}, nil
}

// monthBounds is cfg's month window as unix seconds, [since, until); zero
// for an open end.
func monthBounds(cfg Config) (since, until int64) {
	if t, err := time.ParseInLocation(monthLayout, cfg.SinceMonth, time.Local); err == nil {
		since = t.Unix()
	}
	if t, err := time.ParseInLocation(monthLayout, cfg.UntilMonth, time.Local); err == nil {
		until = t.AddDate(0, 1, 0).Unix()
	}
	return since, until
}

// overlaps says whether a chat's messages may reach into cfg's months.
func overlaps(cfg Config, c *vault.Chat) bool {
	if c.Count == 0 {
		return false
	}
	if cfg.SinceMonth == "" && cfg.UntilMonth == "" {
		return true
	}
	since, until := monthBounds(cfg)
	return (since == 0 || c.Last >= since) && (until == 0 || c.First < until)
}

// indexed is which chats chats.json lists: those taken in with messages in
// the target's months.
func indexed(cfg Config, include func(*vault.Chat) bool) func(*vault.Chat) bool {
	if cfg.SinceMonth == "" && cfg.UntilMonth == "" {
		return include
	}
	return func(c *vault.Chat) bool { return include(c) && overlaps(cfg, c) }
}

// membership compares the chats cfg takes in with the chats old has files
// for: added are those taken in, with messages in its months, and no file
// yet; dropped says whether a chat with files is no longer taken in.
func membership(ctx context.Context, v *vault.Vault, cfg Config, chats []vault.Chat, byKey map[string]*vault.Chat,
	include func(*vault.Chat) bool, old map[string]fileRow) (added map[string]bool, dropped bool, err error) {
	have := map[string]bool{}
	for _, f := range old {
		have[key(f.sourceID, f.chat)] = true
	}
	for k := range have {
		if c := byKey[k]; c == nil || !include(c) {
			dropped = true
			break
		}
	}
	added = map[string]bool{}
	windowed := cfg.SinceMonth != "" || cfg.UntilMonth != ""
	since, until := monthBounds(cfg)
	if until == 0 {
		until = 1<<63 - 1
	}
	for i := range chats {
		c := &chats[i]
		k := key(c.SourceID, c.Chat)
		if have[k] || !include(c) || !overlaps(cfg, c) {
			continue
		}
		if windowed {
			var n int
			if err := v.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM messages
				WHERE source_id = ? AND chat = ? AND time >= ? AND time < ?)`, c.SourceID, c.Chat, since, until).Scan(&n); err != nil {
				return nil, false, err
			}
			if n == 0 {
				continue
			}
		}
		added[k] = true
	}
	return added, dropped, nil
}

// appendMonths adds a unit for each month of c in cfg's window.
func appendMonths(ctx context.Context, v *vault.Vault, cfg Config, units []unit, c *vault.Chat) ([]unit, error) {
	ms, err := v.Months(ctx, c.SourceID, c.Chat)
	if err != nil {
		return units, err
	}
	for _, m := range ms {
		if cfg.inMonths(m.Month.Format(monthLayout)) {
			units = append(units, unit{chat: c, month: m.Month})
		}
	}
	return units, nil
}

// writeUnits writes each unit's file under t.Dir, calling record (if any)
// after each, and returns the target-relative paths written.
func writeUnits(ctx context.Context, v *vault.Vault, t Target, as *assets, paths map[string]string, units []unit,
	name string, progress Progress, record func(rel string, u unit, n int) error) (map[string]bool, error) {
	names := map[int64]map[string]string{}
	selves := map[int64]string{}
	written := map[string]bool{}
	for i, u := range units {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		c := u.chat
		if names[c.SourceID] == nil {
			var err error
			if names[c.SourceID], err = v.Names(ctx, c.SourceID); err != nil {
				return written, err
			}
			src, err := v.Source(ctx, c.SourceID)
			if err != nil {
				return written, err
			}
			selves[c.SourceID] = src.Self
		}
		rel := filepath.Join(paths[key(c.SourceID, c.Chat)], u.month.Format(monthLayout)+"."+t.Config.Format)
		n, err := writeFile(ctx, v, as, filepath.Join(t.Dir, rel), t.Config.Format, c, u.month, names[c.SourceID], selves[c.SourceID])
		if err != nil {
			return written, err
		}
		if record != nil {
			if err := record(rel, u, n); err != nil {
				return written, err
			}
		}
		written[rel] = true
		if progress != nil {
			progress(name, i+1, len(units))
		}
	}
	return written, nil
}

// chatsOf counts the chats units write.
func chatsOf(units []unit) int {
	seen := map[*vault.Chat]bool{}
	for _, u := range units {
		seen[u.chat] = true
	}
	return len(seen)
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
		SELECT m.source_id, m.chat, m.time, a.role, a.sha256, coalesce(a.ext, ''), coalesce(a.filename, '')
		FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE a.status = 'stored' AND a.sha256 IS NOT NULL AND a.rel_path IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, ts int64
		var chat string
		var a vault.Attachment
		if err := rows.Scan(&id, &chat, &ts, &a.Role, &a.SHA256, &a.Ext, &a.Filename); err != nil {
			return nil, err
		}
		if c := byKey[key(id, chat)]; c == nil || !include(c) || len(a.SHA256) < 8 ||
			!t.Config.inMonths(vault.Month(ts).Format(monthLayout)) {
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
