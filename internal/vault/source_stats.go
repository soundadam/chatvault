package vault

import "context"

// SourceStat is one account's share of the vault.
type SourceStat struct {
	Source
	Chats, Messages int
	LastRun         int64 // unix seconds the account's latest finished sync ended; 0 if none
}

// SourceStats summarises the vault per source, ordered by id.
func (v *Vault) SourceStats(ctx context.Context) ([]SourceStat, error) {
	rows, err := v.DB.QueryContext(ctx, `
		SELECT s.id, s.platform, s.account, coalesce(s.self, ''),
		       (SELECT count(*) FROM chats c WHERE c.source_id = s.id),
		       (SELECT coalesce(sum(message_count), 0) FROM chats c WHERE c.source_id = s.id),
		       (SELECT coalesce(max(finished_at), 0) FROM runs r WHERE r.source_id = s.id)
		FROM sources s ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceStat
	for rows.Next() {
		var s SourceStat
		if err := rows.Scan(&s.ID, &s.Platform, &s.Account, &s.Self, &s.Chats, &s.Messages, &s.LastRun); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
