package vault

import "context"

// FormerNames is one contact's earlier remarks and nicknames, as
// contact_history recorded them, newest first, leaving out the ones it has
// now; nil if it never had others. NameHistory gives them for every
// contact at once. It only reads, so it works on a vault opened with
// OpenReadOnly (there is no v_* view of contact_history).
func (v *Vault) FormerNames(ctx context.Context, sourceID int64, username string) ([]string, error) {
	hist, err := v.nameHistory(ctx, "h.source_id = ? AND h.username = ?", sourceID, username)
	if err != nil {
		return nil, err
	}
	return hist[PrefID{SourceID: sourceID, Chat: username}], nil
}
