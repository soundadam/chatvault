package export

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// Formats are the file formats a target can write: md and txt for people,
// jsonl and json for tools.
var Formats = []string{"md", "txt", "jsonl", "json"}

// Config is a target's settings; changing any of them rebuilds the target.
// Layout and MediaMode keep their defaults empty, so a config saved before
// either existed reads the same.
type Config struct {
	Format string `json:"format"`
	// Hidden includes chats the user hid.
	Hidden bool `json:"hidden,omitempty"`
	// Kinds limits chats to these kinds (direct, group, ...); empty is all.
	Kinds []string `json:"kinds,omitempty"`
	// Voice is what voice notes link to: empty or orig for the archived
	// recording, else a playable copy in that format (see VoiceFormats).
	Voice string `json:"voice,omitempty"`
	// MediaMode is how files link attachments: relative (empty), clone or
	// none; see MediaModes.
	MediaMode string `json:"media_mode,omitempty"`
	// Accounts limits chats to these accounts, each a source's account
	// directory ID or self username; empty is every account.
	Accounts []string `json:"accounts,omitempty"`
	// Platforms limits chats to these platforms (wechat, qq, ...); empty is
	// every platform.
	Platforms []string `json:"platforms,omitempty"`
	// Layout is how chat folders are filed: tiered (empty, the default),
	// <platform>/<account>/<kind>/<folder>/<chat>, or flat,
	// <folder>/<chat>; see Layouts.
	Layout string `json:"layout,omitempty"`
	// CuratedOnly limits chats to the active curated set: those
	// v_chat_scope has in scope (vault.CuratedChatKeys).
	CuratedOnly bool `json:"curated_only,omitempty"`
	// Chats limits the target to these chats; empty is every chat.
	Chats []ChatRef `json:"chats,omitempty"`
	// Tags limits chats to those with any of these tags (chat_prefs.tags,
	// compared without case); empty is every chat.
	Tags []string `json:"tags,omitempty"`
	// Folder limits chats to this folder and the folders under it; empty is
	// every chat, filed or not.
	Folder string `json:"folder,omitempty"`
	// SinceMonth and UntilMonth (YYYY-MM, both inclusive) limit the months
	// written; empty is unbounded.
	SinceMonth string `json:"since_month,omitempty"`
	UntilMonth string `json:"until_month,omitempty"`
}

// ChatRef names one chat of one source.
type ChatRef struct {
	SourceID int64  `json:"source_id"`
	Chat     string `json:"chat"`
}

// monthLayout is how SinceMonth and UntilMonth are written.
const monthLayout = "2006-01"

var platformName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Target is a named export.
type Target struct {
	Name   string
	Dir    string
	Config Config
	RunID  int64
	Parser int // the WeChat parser version, as before per-platform versions
	// ParserVersions is each platform's parser version when the target was
	// last written (exports.parser_versions); nil until a run records it.
	ParserVersions map[string]int
	PrefsAt        int64
	MediaAt        int64
	Updated        int64
}

// Targets lists the vault's export targets.
func Targets(ctx context.Context, v *vault.Vault) ([]Target, error) {
	rows, err := v.DB.QueryContext(ctx, `SELECT name, dir, config, run_id, parser, coalesce(parser_versions, ''),
		prefs_at, media_at, coalesce(updated_at, 0) FROM exports ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Target
	for rows.Next() {
		var t Target
		var cfg, pv string
		if err := rows.Scan(&t.Name, &t.Dir, &cfg, &t.RunID, &t.Parser, &pv, &t.PrefsAt, &t.MediaAt, &t.Updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &t.Config); err != nil {
			return nil, fmt.Errorf("export %s: %w", t.Name, err)
		}
		if pv != "" {
			if err := json.Unmarshal([]byte(pv), &t.ParserVersions); err != nil {
				return nil, fmt.Errorf("export %s: parser versions: %w", t.Name, err)
			}
		}
		if !filepath.IsAbs(t.Dir) {
			t.Dir = filepath.Join(v.Dir, t.Dir)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Save creates or changes a target. A change of directory or config resets
// it, so the next export rebuilds it whole. A directory inside the vault is
// stored relative to it, so the vault can be moved.
func Save(ctx context.Context, v *vault.Vault, name, dir string, cfg Config) error {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("bad export name %q", name)
	}
	cfg, err := normalize(cfg)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = filepath.Join(v.Dir, "export", name)
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(v.Dir, dir); err == nil && filepath.IsLocal(rel) {
		dir = rel
	}
	b, _ := json.Marshal(cfg)
	_, err = v.DB.ExecContext(ctx, `INSERT INTO exports (name, format, dir, config) VALUES (?, ?, ?, ?)
		ON CONFLICT (name) DO UPDATE SET format = excluded.format, dir = excluded.dir, config = excluded.config,
		run_id = CASE WHEN dir = excluded.dir AND config = excluded.config THEN run_id ELSE 0 END`,
		name, cfg.Format, dir, string(b))
	return err
}

// normalize checks cfg and puts it in its canonical form, so equal settings
// save equal and a saved target is not rebuilt for nothing.
func normalize(cfg Config) (Config, error) {
	if !slices.Contains(Formats, cfg.Format) {
		return cfg, fmt.Errorf("unknown format %q (have %s)", cfg.Format, strings.Join(Formats, ", "))
	}
	if cfg.Voice == "orig" {
		cfg.Voice = ""
	}
	if cfg.Voice != "" && !slices.Contains(VoiceFormats, cfg.Voice) {
		return cfg, fmt.Errorf("unknown voice format %q (have %s)", cfg.Voice, strings.Join(VoiceFormats, ", "))
	}
	if cfg.MediaMode == MediaRelative {
		cfg.MediaMode = "" // the default, so older configs stay equal
	}
	if cfg.MediaMode != "" && !slices.Contains(MediaModes, cfg.MediaMode) {
		return cfg, fmt.Errorf("unknown media mode %q (have %s)", cfg.MediaMode, strings.Join(MediaModes, ", "))
	}
	if cfg.Layout == LayoutTiered {
		cfg.Layout = "" // the default, so older configs stay equal
	}
	if cfg.Layout != "" && !slices.Contains(Layouts, cfg.Layout) {
		return cfg, fmt.Errorf("unknown layout %q (have %s)", cfg.Layout, strings.Join(Layouts, ", "))
	}
	var platforms []string
	for _, p := range cfg.Platforms {
		if p = strings.ToLower(strings.TrimSpace(p)); p == "" {
			continue
		}
		if !platformName.MatchString(p) {
			return cfg, fmt.Errorf("bad platform %q", p)
		}
		platforms = append(platforms, p)
	}
	slices.Sort(platforms)
	cfg.Platforms = slices.Compact(platforms)
	slices.Sort(cfg.Kinds)
	slices.Sort(cfg.Accounts)
	cfg.Accounts = slices.Compact(cfg.Accounts)

	// Tags: trimmed, compared without case, sorted; the first spelling of
	// each is kept.
	var tags []string
	for _, t := range cfg.Tags {
		for _, t := range vault.SplitTags(t) {
			if !slices.ContainsFunc(tags, func(o string) bool { return strings.EqualFold(o, t) }) {
				tags = append(tags, t)
			}
		}
	}
	slices.SortFunc(tags, func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
	})
	cfg.Tags = tags

	var chats []ChatRef
	for _, c := range cfg.Chats {
		if c.Chat = strings.TrimSpace(c.Chat); c.Chat == "" || c.SourceID <= 0 {
			return cfg, fmt.Errorf("bad chat %d:%q", c.SourceID, c.Chat)
		}
		chats = append(chats, c)
	}
	slices.SortFunc(chats, func(a, b ChatRef) int {
		return cmp.Or(cmp.Compare(a.SourceID, b.SourceID), cmp.Compare(a.Chat, b.Chat))
	})
	cfg.Chats = slices.Compact(chats)

	cfg.Folder = strings.Trim(strings.TrimSpace(cfg.Folder), "/")

	for _, m := range []*string{&cfg.SinceMonth, &cfg.UntilMonth} {
		if *m = strings.TrimSpace(*m); *m == "" {
			continue
		}
		t, err := time.Parse(monthLayout, *m)
		if err != nil || t.Format(monthLayout) != *m {
			return cfg, fmt.Errorf("bad month %q: want YYYY-MM", *m)
		}
	}
	if cfg.SinceMonth != "" && cfg.UntilMonth != "" && cfg.SinceMonth > cfg.UntilMonth {
		return cfg, fmt.Errorf("since month %s is after until month %s", cfg.SinceMonth, cfg.UntilMonth)
	}
	return cfg, nil
}

// inMonths says whether month (YYYY-MM) is within the config's window.
func (c *Config) inMonths(month string) bool {
	return (c.SinceMonth == "" || month >= c.SinceMonth) && (c.UntilMonth == "" || month <= c.UntilMonth)
}

// Rebuild makes the next run of target name rewrite every file, as after
// installing the tools a playable voice copy needs.
func Rebuild(ctx context.Context, v *vault.Vault, name string) error {
	res, err := v.DB.ExecContext(ctx, "UPDATE exports SET run_id = 0 WHERE name = ?", name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no export named %q", name)
	}
	return nil
}

// Remove forgets a target, and deletes its files if asked.
func Remove(ctx context.Context, v *vault.Vault, name string, files bool) error {
	ts, err := Targets(ctx, v)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ts, func(t Target) bool { return t.Name == name })
	if i < 0 {
		return fmt.Errorf("no export named %q", name)
	}
	if files {
		paths, err := filesOf(ctx, v, name)
		if err != nil {
			return err
		}
		for p := range paths {
			os.Remove(filepath.Join(ts[i].Dir, p))
		}
		if _, err := pruneAssets(ts[i].Dir, nil); err != nil {
			return err
		}
		removeEmptyDirs(ts[i].Dir)
	}
	if _, err := v.DB.ExecContext(ctx, "DELETE FROM export_files WHERE export = ?", name); err != nil {
		return err
	}
	_, err = v.DB.ExecContext(ctx, "DELETE FROM exports WHERE name = ?", name)
	return err
}
