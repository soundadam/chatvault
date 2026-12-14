package vault

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"
)

// Pref changes the user's settings for one chat or contact; nil fields stay
// as they are.
//
// Alias, Folder and Hidden change what exports show, so setting any of them
// bumps chat_prefs.updated_at (UnixNano), which makes the next export rewrite
// the chat. Tags, Note and Reviewed do not touch exports and leave
// updated_at alone; a row created for them alone starts at updated_at 0.
//
// Reviewed, or a non-nil Alias, snapshots the contact's current upstream
// name (contacts.name) into reviewed_name and the time (unix seconds) into
// reviewed_at, which is what upstream name drift is measured against.
type Pref struct {
	Alias    *string
	Folder   *string
	Hidden   *bool
	Tags     *string // normalised with NormalizeTags; "" clears
	Note     *string // trimmed; "" clears
	Reviewed bool
}

func (p *Pref) touchesExports() bool { return p.Alias != nil || p.Folder != nil || p.Hidden != nil }

// PrefUpdate is one row of a bulk preference update.
type PrefUpdate struct {
	SourceID int64
	Chat     string
	Pref     Pref
}

// SetPref stores p for a chat or contact.
func (v *Vault) SetPref(ctx context.Context, sourceID int64, chat string, p Pref) error {
	return v.SetPrefs(ctx, []PrefUpdate{{SourceID: sourceID, Chat: chat, Pref: p}})
}

// SetPrefs stores multiple preference updates in one transaction.
func (v *Vault) SetPrefs(ctx context.Context, updates []PrefUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	for _, u := range updates {
		if err := setPref(ctx, tx, now, u); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func setPref(ctx context.Context, tx *sql.Tx, now time.Time, u PrefUpdate) error {
	p := u.Pref
	var created int64 // tags, note or review alone: no export needs redoing
	if p.touchesExports() {
		created = now.UnixNano()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO chat_prefs (source_id, chat, updated_at) VALUES (?, ?, ?)
		ON CONFLICT DO NOTHING`, u.SourceID, u.Chat, created); err != nil {
		return err
	}
	var cols []string
	var args []any
	set := func(col string, val any) {
		cols = append(cols, col+" = ?")
		args = append(args, val)
	}
	if p.Alias != nil {
		set("alias", nullStr(strings.TrimSpace(*p.Alias)))
	}
	if p.Folder != nil {
		set("folder", nullStr(strings.Trim(strings.TrimSpace(*p.Folder), "/")))
	}
	if p.Hidden != nil {
		set("hidden", *p.Hidden)
	}
	if p.Tags != nil {
		set("tags", nullStr(NormalizeTags(*p.Tags)))
	}
	if p.Note != nil {
		set("note", nullStr(strings.TrimSpace(*p.Note)))
	}
	if p.touchesExports() {
		set("updated_at", now.UnixNano())
	}
	if p.Reviewed || p.Alias != nil {
		cols = append(cols, "reviewed_name = (SELECT name FROM contacts WHERE source_id = ? AND username = ?)")
		args = append(args, u.SourceID, u.Chat)
		set("reviewed_at", now.Unix())
	}
	if len(cols) == 0 {
		return nil
	}
	args = append(args, u.SourceID, u.Chat)
	_, err := tx.ExecContext(ctx, "UPDATE chat_prefs SET "+strings.Join(cols, ", ")+
		" WHERE source_id = ? AND chat = ?", args...)
	return err
}

// NormalizeTags turns "Work; audio, work ,," into "Work,audio": tags split
// on commas, semicolons and line breaks, trimmed, empties and repeats
// (compared without case) dropped, first spelling and order kept.
func NormalizeTags(s string) string {
	var out []string
	var seen []string
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '，' || r == '；' }) {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || slices.Contains(seen, strings.ToLower(t)) {
			continue
		}
		seen = append(seen, strings.ToLower(t))
		out = append(out, t)
	}
	return strings.Join(out, ",")
}

// SplitTags is the list form of a stored tags value.
func SplitTags(s string) []string {
	if s = NormalizeTags(s); s == "" {
		return nil
	}
	return strings.Split(s, ",")
}

// PrefID identifies one chat_prefs row.
type PrefID struct {
	SourceID int64
	Chat     string
}

// PrefRow is one stored chat_prefs row.
type PrefRow struct {
	SourceID     int64
	Chat         string
	Alias        string
	Folder       string
	Hidden       bool
	Tags         string
	Note         string
	ReviewedName string
	ReviewedAt   int64 // unix seconds; 0 if never reviewed
	UpdatedAt    int64 // UnixNano of the last alias/folder/hidden change; 0 if none
}

// Prefs returns every stored chat_prefs row, keyed by (source_id, chat).
func (v *Vault) Prefs(ctx context.Context) (map[PrefID]PrefRow, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT source_id, chat, coalesce(alias, ''), coalesce(folder, ''), hidden, coalesce(tags, ''),
		       coalesce(note, ''), coalesce(reviewed_name, ''), coalesce(reviewed_at, 0), updated_at
		FROM chat_prefs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[PrefID]PrefRow{}
	for rows.Next() {
		var r PrefRow
		if err := rows.Scan(&r.SourceID, &r.Chat, &r.Alias, &r.Folder, &r.Hidden, &r.Tags, &r.Note,
			&r.ReviewedName, &r.ReviewedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out[PrefID{SourceID: r.SourceID, Chat: r.Chat}] = r
	}
	return out, rows.Err()
}

// Folders lists the distinct non-empty folders in use, sorted.
func (v *Vault) Folders(ctx context.Context) ([]string, error) {
	rows, err := v.DB.QueryContext(ctx, `SELECT DISTINCT folder FROM chat_prefs
		WHERE folder IS NOT NULL AND folder != '' ORDER BY folder`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
