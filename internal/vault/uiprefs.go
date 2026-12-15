package vault

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// Keys of the ui_prefs rows the interactive screen keeps.
const (
	ViewChats    = "view.chats"    // the Chats list's saved filter (a ViewFilter)
	ViewContacts = "view.contacts" // the Contacts list's saved scope (a ViewFilter)
	UILang       = "ui.lang"       // the interactive screen's language, "en" or "zh"
	UIHints      = "ui.hints"      // how much help text the screen shows, "quiet" or "detailed"
)

// ViewFilter is a list screen's saved filter. Its zero value shows
// everything the screen shows by default.
//
// Off names the kinds left out rather than the ones shown, so a kind added
// later shows until the user turns it off. Hidden overrides the screen's own
// default for chats or contacts the user hid (nil keeps that default).
// MinMessages leaves out chats with fewer messages (0 keeps all).
type ViewFilter struct {
	Off         []string `json:"off,omitempty"`
	Hidden      *bool    `json:"hidden,omitempty"`
	MinMessages int      `json:"min_messages,omitempty"`
}

// Normalize lowercases, trims, dedupes and sorts Off and clamps MinMessages.
func (f ViewFilter) Normalize() ViewFilter {
	var off []string
	for _, k := range f.Off {
		if k = strings.ToLower(strings.TrimSpace(k)); k != "" {
			off = append(off, k)
		}
	}
	slices.Sort(off)
	f.Off = slices.Compact(off)
	if f.MinMessages < 0 {
		f.MinMessages = 0
	}
	return f
}

// UIPref returns the stored value for key and whether there was one.
// ui_prefs is layer 3 like chat_prefs but separate from it: nothing here
// touches exports or chat_prefs.updated_at.
func (v *Vault) UIPref(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := v.DB.QueryRowContext(ctx, `SELECT value FROM ui_prefs WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

// SetUIPref stores value for key.
func (v *Vault) SetUIPref(ctx context.Context, key, value string) error {
	_, err := v.DB.ExecContext(ctx, `INSERT INTO ui_prefs (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().Unix())
	return err
}

// DeleteUIPref forgets key; a missing key is not an error.
func (v *Vault) DeleteUIPref(ctx context.Context, key string) error {
	_, err := v.DB.ExecContext(ctx, `DELETE FROM ui_prefs WHERE key = ?`, key)
	return err
}

// ViewFilter returns the filter saved under key and whether there was one.
// A value that does not parse counts as none, so a bad row never locks a
// screen.
func (v *Vault) ViewFilter(ctx context.Context, key string) (ViewFilter, bool, error) {
	val, ok, err := v.UIPref(ctx, key)
	if err != nil || !ok {
		return ViewFilter{}, false, err
	}
	var f ViewFilter
	if json.Unmarshal([]byte(val), &f) != nil {
		return ViewFilter{}, false, nil
	}
	return f.Normalize(), true, nil
}

// SaveViewFilter stores f under key.
func (v *Vault) SaveViewFilter(ctx context.Context, key string, f ViewFilter) error {
	b, err := json.Marshal(f.Normalize())
	if err != nil {
		return err
	}
	return v.SetUIPref(ctx, key, string(b))
}
