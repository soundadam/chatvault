package vault

import (
	"context"
	"encoding/json"

	"github.com/soundadam/chatvault/internal/parse"
)

// Reparse fills `parsed` for every message that has no row there yet, or one
// written by an older parser for its source's platform, and refreshes recall
// flags from `revisions`. It returns how many messages it parsed.
func (v *Vault) Reparse(ctx context.Context, progress func(done, total int)) (int, error) {
	platforms, err := v.distinctPlatforms(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	pendingByPlatform := make(map[string]int, len(platforms))
	for _, platform := range platforms {
		ver := parse.PlatformVersion(platform)
		var n int
		if err := v.DB.QueryRowContext(ctx, `
			SELECT count(*)
			FROM messages m
			JOIN sources s ON s.id = m.source_id
			LEFT JOIN parsed p ON p.message_id = m.id
			WHERE s.platform = ? AND (p.message_id IS NULL OR p.parser < ?)`,
			platform, ver).Scan(&n); err != nil {
			return 0, err
		}
		pendingByPlatform[platform] = n
		total += n
	}

	done := 0
	type row struct {
		id, typ, sub int64
		chat         string
		content      []byte
	}
	for _, platform := range platforms {
		if pendingByPlatform[platform] == 0 {
			continue
		}
		pp := parse.For(platform)
		ver := pp.Version()
		last := int64(0)
		for {
			rows, err := v.DB.QueryContext(ctx, `
				SELECT m.id, m.type, m.subtype, m.chat, m.content
				FROM messages m
				JOIN sources s ON s.id = m.source_id
				LEFT JOIN parsed p ON p.message_id = m.id
				WHERE s.platform = ? AND (p.message_id IS NULL OR p.parser < ?) AND m.id > ?
				ORDER BY m.id LIMIT 5000`, platform, ver, last)
			if err != nil {
				return done, err
			}
			var batch []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.typ, &r.sub, &r.chat, &r.content); err != nil {
					rows.Close()
					return done, err
				}
				batch = append(batch, r)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return done, err
			}
			if len(batch) == 0 {
				break
			}
			tx, err := v.DB.BeginTx(ctx, nil)
			if err != nil {
				return done, err
			}
			up, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO parsed (message_id, parser, kind, text, data, sender, recalled)
				VALUES (?,?,?,?,?,?,0)`)
			if err != nil {
				tx.Rollback()
				return done, err
			}
			// The search index follows parsed in the same transaction.
			fts, err := tx.PrepareContext(ctx, ftsUpsert+"p.message_id = ?")
			if err != nil {
				up.Close()
				tx.Rollback()
				return done, err
			}
			for _, r := range batch {
				res := pp.Parse(r.typ, r.sub, r.content, ChatKindFor(platform, r.chat) == "group")
				var data any
				if len(res.Data) > 0 {
					b, err := json.Marshal(res.Data)
					if err != nil {
						up.Close()
						fts.Close()
						tx.Rollback()
						return done, err
					}
					data = string(b)
				}
				if _, err := up.ExecContext(ctx, r.id, ver, res.Kind, res.Text, data, nullStr(res.Sender)); err != nil {
					up.Close()
					fts.Close()
					tx.Rollback()
					return done, err
				}
				if _, err := fts.ExecContext(ctx, r.id); err != nil {
					up.Close()
					fts.Close()
					tx.Rollback()
					return done, err
				}
			}
			up.Close()
			fts.Close()
			if err := tx.Commit(); err != nil {
				return done, err
			}
			done += len(batch)
			last = batch[len(batch)-1].id
			if progress != nil {
				progress(done, total)
			}
		}
	}

	if err := v.refreshRecalled(ctx); err != nil {
		return done, err
	}
	return done, nil
}

func (v *Vault) distinctPlatforms(ctx context.Context) ([]string, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT DISTINCT platform FROM sources ORDER BY platform")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// refreshRecalled marks parsed rows recalled when any revision of the message
// satisfies its platform parser's recall rule. Because revisions are sparse,
// scanning only rows where parsed.recalled = 0 is fast and keeps Layer 2's
// single-writer invariant intact.
func (v *Vault) refreshRecalled(ctx context.Context) error {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT r.message_id, s.platform, r.type, r.subtype, r.content
		FROM revisions r
		JOIN messages m ON m.id = r.message_id
		JOIN sources s ON s.id = m.source_id
		JOIN parsed p ON p.message_id = m.id
		WHERE p.recalled = 0`)
	if err != nil {
		return err
	}
	var ids []int64
	seen := map[int64]bool{}
	for rows.Next() {
		var (
			id, typ, sub int64
			platform     string
			content      []byte
		)
		if err := rows.Scan(&id, &platform, &typ, &sub, &content); err != nil {
			rows.Close()
			return err
		}
		if seen[id] {
			continue
		}
		if parse.For(platform).IsRecallRevision(typ, sub, content) {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, "UPDATE parsed SET recalled = 1 WHERE message_id = ?")
	if err != nil {
		tx.Rollback()
		return err
	}
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, id); err != nil {
			stmt.Close()
			tx.Rollback()
			return err
		}
	}
	stmt.Close()
	return tx.Commit()
}
