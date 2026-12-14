package vault

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// historyForm is one recorded form of a contact: contact_history rows and,
// last, the current contacts row, oldest first.
type historyForm struct {
	run      int64
	started  int64 // runs.started_at, unix seconds
	name     string
	remark   string
	nickname string
}

// formOf reads a contact's raw JSON: WeChat's remark, nick_name and alias;
// QQ people's nick and QQ groups' name stand in for nick_name.
func formOf(raw string) (historyForm, bool) {
	var m struct {
		Remark   string `json:"remark"`
		Nickname string `json:"nick_name"`
		Alias    string `json:"alias"`
		Nick     any    `json:"nick"` // QQ person; any, so an odd type never spoils the form
		Name     any    `json:"name"` // QQ group
	}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return historyForm{}, false
	}
	str := func(x any) string { s, _ := x.(string); return strings.TrimSpace(s) }
	nick := firstNonEmpty(strings.TrimSpace(m.Nickname), str(m.Nick), str(m.Name))
	f := historyForm{remark: strings.TrimSpace(m.Remark), nickname: nick}
	f.name = firstNonEmpty(f.remark, f.nickname, strings.TrimSpace(m.Alias))
	return f, true
}

// forms loads the recorded forms of contacts, oldest first, the current
// one last. where filters them; the rows are named h.
func (v *Vault) forms(ctx context.Context, where string, args ...any) (map[PrefID][]historyForm, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT h.source_id, h.username, h.run_id, coalesce(r.started_at, 0), h.raw FROM (
			SELECT source_id, username, run_id, raw, 0 AS cur FROM contact_history
			UNION ALL
			SELECT source_id, username, run_id, raw, 1 FROM contacts
		) h LEFT JOIN runs r ON r.id = h.run_id
		WHERE `+where+`
		ORDER BY h.source_id, h.username, h.run_id, h.cur`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[PrefID][]historyForm{}
	for rows.Next() {
		var id PrefID
		var run, started int64
		var raw string
		if err := rows.Scan(&id.SourceID, &id.Chat, &run, &started, &raw); err != nil {
			return nil, err
		}
		f, ok := formOf(raw)
		if !ok {
			continue
		}
		f.run, f.started = run, started
		out[id] = append(out[id], f)
	}
	return out, rows.Err()
}

// legacyDrift finds contacts aliased before reviews were recorded (alias
// set, reviewed_at NULL) whose upstream name changed in a run that started
// after the alias was last set. chat_prefs.updated_at is UnixNano, while
// runs.started_at is unix seconds, so the baseline is updated_at / 1e9 (a
// value too small to be nanoseconds is taken as seconds already). username
// "" checks every contact.
func (v *Vault) legacyDrift(ctx context.Context, username string) (map[PrefID]bool, error) {
	where := `EXISTS (SELECT 1 FROM chat_prefs p WHERE p.source_id = h.source_id AND p.chat = h.username
		AND coalesce(p.alias, '') != '' AND p.reviewed_at IS NULL)
		AND EXISTS (SELECT 1 FROM contact_history x WHERE x.source_id = h.source_id AND x.username = h.username)`
	var args []any
	if username != "" {
		where += " AND h.username = ?"
		args = append(args, username)
	}
	forms, err := v.forms(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	if len(forms) == 0 {
		return nil, nil
	}
	base := map[PrefID]int64{}
	rows, err := v.DB.QueryContext(ctx, `SELECT source_id, chat, updated_at FROM chat_prefs
		WHERE coalesce(alias, '') != '' AND reviewed_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id PrefID
		var at int64
		if err := rows.Scan(&id.SourceID, &id.Chat, &at); err != nil {
			return nil, err
		}
		if at > 1e11 {
			at /= 1e9
		}
		base[id] = at
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[PrefID]bool{}
	for id, fs := range forms {
		for i := 1; i < len(fs); i++ {
			// fs[i] replaced fs[i-1] in run fs[i].run.
			if fs[i].name != fs[i-1].name && fs[i].started > base[id] {
				out[id] = true
				break
			}
		}
	}
	return out, nil
}

// NameHistory maps contacts to their earlier remarks and nicknames from
// contact_history, newest first, leaving out the ones they have now.
func (v *Vault) NameHistory(ctx context.Context) (map[PrefID][]string, error) {
	return v.nameHistory(ctx, "1")
}

func (v *Vault) nameHistory(ctx context.Context, where string, args ...any) (map[PrefID][]string, error) {
	forms, err := v.forms(ctx, where+` AND EXISTS (SELECT 1 FROM contact_history x
		WHERE x.source_id = h.source_id AND x.username = h.username)`, args...)
	if err != nil {
		return nil, err
	}
	out := map[PrefID][]string{}
	for id, fs := range forms {
		cur := fs[len(fs)-1]
		var names []string
		for i := len(fs) - 2; i >= 0; i-- {
			for _, n := range []string{fs[i].remark, fs[i].nickname} {
				if n != "" && n != cur.remark && n != cur.nickname && !slices.Contains(names, n) {
					names = append(names, n)
				}
			}
		}
		if len(names) > 0 {
			out[id] = names
		}
	}
	return out, nil
}
