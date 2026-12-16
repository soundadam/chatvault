package vault

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Sync scope modes.
const (
	// ScopeAll syncs every chat but the excluded ones: the default, and what
	// a source with no sync_scope row does.
	ScopeAll = "all"
	// ScopeSelected syncs only the included chats (a whitelist), and still
	// not the excluded ones.
	ScopeSelected = "selected"
)

// Per-chat scope marks.
const (
	MarkInclude = "include"
	MarkExclude = "exclude"
)

// ScopeKinds are the chat kinds a source's scope can set a mode for
// (sync_scope_kinds), in display order.
var ScopeKinds = []string{"direct", "group", "openim", "official", "system", "other"}

// IsScopeKind reports whether kind is one of ScopeKinds.
func IsScopeKind(kind string) bool { return slices.Contains(ScopeKinds, kind) }

// Scope presets, as ApplyScopePreset takes them.
const (
	// ScopePresetPick is a pure whitelist: the source is ScopeSelected with
	// no kind overrides, so every kind of chat waits to be picked one by one
	// and only the chats marked include sync.
	ScopePresetPick = "pick"
	// ScopePresetCurated is a whitelist with one-to-one chats in: the source
	// is ScopeSelected and only "direct" is ScopeAll, so groups, openim,
	// official accounts and system chats wait to be picked one by one.
	ScopePresetCurated = "curated"
	// ScopePresetFull syncs everything: ScopeAll with no kind overrides.
	// Per-chat marks are kept by every preset.
	ScopePresetFull = "full"
)

// ScopePresets are the presets ApplyScopePreset takes, from the narrowest.
var ScopePresets = []string{ScopePresetPick, ScopePresetCurated, ScopePresetFull}

// Why a chat is in or out of scope, as SyncScope.Reason reports it.
const (
	ScopeReasonChatExclude    = "chat_exclude"    // the chat is marked exclude
	ScopeReasonChatInclude    = "chat_include"    // the chat is marked include
	ScopeReasonKindAll        = "kind_all"        // its kind's mode is all
	ScopeReasonKindSelected   = "kind_selected"   // its kind's mode is selected
	ScopeReasonSourceAll      = "source_all"      // the source's mode is all
	ScopeReasonSourceSelected = "source_selected" // the source's mode is selected
)

// SyncScope is which of a source's chats a sync stores messages of.
type SyncScope struct {
	SourceID int64
	Mode     string // ScopeAll or ScopeSelected
	// KindModes overrides Mode for a chat kind: only the kinds with a row in
	// sync_scope_kinds, each ScopeAll or ScopeSelected.
	KindModes map[string]string
	Include   map[string]bool
	Exclude   map[string]bool
}

// EffectiveKindMode is the mode chats of kind follow when they carry no
// mark: the kind's own, else the source's, else ScopeAll.
func (s *SyncScope) EffectiveKindMode(kind string) string {
	if s == nil {
		return ScopeAll
	}
	return firstNonEmpty(s.KindModes[kind], s.Mode, ScopeAll)
}

// InScope reports whether a sync stores the messages of chat, of the given
// kind: never for an excluded chat, always for an included one, and
// otherwise as its kind's mode (EffectiveKindMode) says.
func (s *SyncScope) InScope(chat, kind string) bool {
	in, _ := s.Reason(chat, kind)
	return in
}

// Reason is InScope with why: one of the ScopeReason constants.
func (s *SyncScope) Reason(chat, kind string) (in bool, reason string) {
	if s == nil {
		return true, ScopeReasonSourceAll
	}
	switch {
	case s.Exclude[chat]:
		return false, ScopeReasonChatExclude
	case s.Include[chat]:
		return true, ScopeReasonChatInclude
	}
	all := s.EffectiveKindMode(kind) == ScopeAll
	switch {
	case s.KindModes[kind] != "" && all:
		return true, ScopeReasonKindAll
	case s.KindModes[kind] != "":
		return false, ScopeReasonKindSelected
	case all:
		return true, ScopeReasonSourceAll
	}
	return false, ScopeReasonSourceSelected
}

// Narrowed reports whether the scope leaves anything out.
func (s *SyncScope) Narrowed() bool {
	if s == nil {
		return false
	}
	if s.Mode == ScopeSelected || len(s.Exclude) > 0 {
		return true
	}
	for _, m := range s.KindModes {
		if m == ScopeSelected {
			return true
		}
	}
	return false
}

// SyncScope reads a source's scope; a source never configured is ScopeAll
// with no kind modes and no marks.
func (v *Vault) SyncScope(ctx context.Context, sourceID int64) (*SyncScope, error) {
	s := &SyncScope{SourceID: sourceID, Mode: ScopeAll, KindModes: map[string]string{},
		Include: map[string]bool{}, Exclude: map[string]bool{}}
	err := v.DB.QueryRowContext(ctx, "SELECT mode FROM sync_scope WHERE source_id = ?", sourceID).Scan(&s.Mode)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if s.KindModes, err = v.scopeKindModes(ctx, sourceID); err != nil {
		return nil, err
	}
	rows, err := v.DB.QueryContext(ctx, "SELECT chat, mark FROM sync_scope_chats WHERE source_id = ?", sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var chat, mark string
		if err := rows.Scan(&chat, &mark); err != nil {
			return nil, err
		}
		if mark == MarkInclude {
			s.Include[chat] = true
		} else {
			s.Exclude[chat] = true
		}
	}
	return s, rows.Err()
}

// SetScopeMode sets a source's mode, ScopeAll or ScopeSelected.
func (v *Vault) SetScopeMode(ctx context.Context, sourceID int64, mode string) error {
	if mode != ScopeAll && mode != ScopeSelected {
		return fmt.Errorf("scope mode %q: want %q or %q", mode, ScopeAll, ScopeSelected)
	}
	_, err := v.DB.ExecContext(ctx, `INSERT INTO sync_scope (source_id, mode, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (source_id) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`,
		sourceID, mode, time.Now().Unix())
	return err
}

// SetScopeKindMode sets the mode chats of kind follow in a source, ScopeAll
// or ScopeSelected; "" clears it, so they follow the source's mode again.
func (v *Vault) SetScopeKindMode(ctx context.Context, sourceID int64, kind, mode string) error {
	if !IsScopeKind(kind) {
		return fmt.Errorf("scope kind %q: want one of %s", kind, strings.Join(ScopeKinds, ", "))
	}
	switch mode {
	case "":
		_, err := v.DB.ExecContext(ctx, "DELETE FROM sync_scope_kinds WHERE source_id = ? AND kind = ?", sourceID, kind)
		return err
	case ScopeAll, ScopeSelected:
	default:
		return fmt.Errorf("scope mode %q for %s: want %q, %q or none", mode, kind, ScopeAll, ScopeSelected)
	}
	_, err := v.DB.ExecContext(ctx, `INSERT INTO sync_scope_kinds (source_id, kind, mode, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (source_id, kind) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`,
		sourceID, kind, mode, time.Now().Unix())
	return err
}

// ScopeKindModes returns a source's kind overrides (sync_scope_kinds), kind
// to ScopeAll or ScopeSelected; kinds that follow the source are absent.
func (v *Vault) ScopeKindModes(ctx context.Context, sourceID int64) (map[string]string, error) {
	return v.scopeKindModes(ctx, sourceID)
}

func (v *Vault) scopeKindModes(ctx context.Context, sourceID int64) (map[string]string, error) {
	out := map[string]string{}
	ok, err := v.hasTable(ctx, "sync_scope_kinds")
	if err != nil || !ok {
		return out, err
	}
	rows, err := v.DB.QueryContext(ctx, "SELECT kind, mode FROM sync_scope_kinds WHERE source_id = ?", sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, m string
		if err := rows.Scan(&k, &m); err != nil {
			return nil, err
		}
		out[k] = m
	}
	return out, rows.Err()
}

// hasTable reports whether the vault's schema has table name (tests open
// vaults at older versions).
func (v *Vault) hasTable(ctx context.Context, name string) (bool, error) {
	var n int
	err := v.DB.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&n)
	return n > 0, err
}

// ApplyScopePreset sets a source's mode and kind modes to a preset in one
// transaction: ScopePresetPick (selected, no kind overrides),
// ScopePresetCurated (selected, with direct: all) or ScopePresetFull (all,
// no kind overrides). Per-chat marks stay as they are.
func (v *Vault) ApplyScopePreset(ctx context.Context, sourceID int64, preset string) error {
	mode := ScopeAll
	switch preset {
	case ScopePresetPick, ScopePresetCurated:
		mode = ScopeSelected
	case ScopePresetFull:
	default:
		return fmt.Errorf("scope preset %q: want %q, %q or %q", preset, ScopePresetPick, ScopePresetCurated, ScopePresetFull)
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO sync_scope (source_id, mode, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (source_id) DO UPDATE SET mode = excluded.mode, updated_at = excluded.updated_at`,
		sourceID, mode, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sync_scope_kinds WHERE source_id = ?", sourceID); err != nil {
		return err
	}
	if preset == ScopePresetCurated {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_scope_kinds (source_id, kind, mode, updated_at)
			VALUES (?, 'direct', 'all', ?)`, sourceID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CuratedChatKeys returns every chat v_chat_scope knows that is in scope
// (in_scope 1), the active curated set. A chat the view does not know (no
// scope, catalog or chats row) counts as in scope elsewhere, so callers that
// filter with this should treat a missing key accordingly.
func (v *Vault) CuratedChatKeys(ctx context.Context) (map[PrefID]bool, error) {
	rows, err := v.DB.QueryContext(ctx, "SELECT source_id, chat FROM v_chat_scope WHERE in_scope = 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[PrefID]bool{}
	for rows.Next() {
		var id PrefID
		if err := rows.Scan(&id.SourceID, &id.Chat); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkChats marks a source's chats MarkInclude or MarkExclude; an empty mark
// clears theirs. Marks only steer later syncs: messages already in the vault
// stay there (the vault is append-only).
func (v *Vault) MarkChats(ctx context.Context, sourceID int64, mark string, chats []string) error {
	if mark != "" && mark != MarkInclude && mark != MarkExclude {
		return fmt.Errorf("scope mark %q: want %q, %q or none", mark, MarkInclude, MarkExclude)
	}
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := `INSERT INTO sync_scope_chats (source_id, chat, mark, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (source_id, chat) DO UPDATE SET mark = excluded.mark, updated_at = excluded.updated_at`
	if mark == "" {
		q = "DELETE FROM sync_scope_chats WHERE source_id = ? AND chat = ?"
	}
	st, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now().Unix()
	for _, c := range chats {
		args := []any{sourceID, c}
		if mark != "" {
			args = append(args, mark, now)
		}
		if _, err := st.ExecContext(ctx, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ScopeChat is one chat of a source with its scope: the chats with messages
// in the vault, the chats a sync was offered (chat_catalog) and the marked
// ones.
type ScopeChat struct {
	Chat
	Mode     string // the source's mode
	KindMode string // its kind's mode (sync_scope_kinds), "" if it follows the source
	Mark     string // MarkInclude, MarkExclude or ""
	InScope  bool   // later syncs store its messages
	Seen     int    // most messages one sync was offered
	// Skipped means a sync left messages of it out since the source was last
	// read in full; re-including it backfills them on the next sync.
	Skipped  bool
	Tags     []string // chat_prefs.tags
	Note     string   // chat_prefs.note
	Remark   string   // contacts.remark
	Nickname string   // contacts.nickname
}

// EffectiveMode is the mode the chat follows when unmarked: its kind's, else
// the source's.
func (c *ScopeChat) EffectiveMode() string { return firstNonEmpty(c.KindMode, c.Mode, ScopeAll) }

// Kept reports whether the chat is out of scope yet has messages in the
// vault: they stay (append-only), only new ones are no longer stored.
func (c *ScopeChat) Kept() bool { return !c.InScope && c.Count > 0 }

// ScopeChats lists a source's chats with their scope, newest activity first.
func (v *Vault) ScopeChats(ctx context.Context, sourceID int64) ([]ScopeChat, error) {
	kindMode := "''"
	if ok, err := v.hasTable(ctx, "sync_scope_kinds"); err != nil {
		return nil, err
	} else if ok {
		kindMode = "x.kind_mode"
	}
	rows, err := v.DB.QueryContext(ctx, `
		SELECT x.source_id, x.platform, x.account, x.chat, x.kind, coalesce(ct.name, ''), coalesce(p.alias, ''),
		       coalesce(p.folder, ''), coalesce(p.hidden, 0), x.message_count,
		       coalesce(c.first_time, 0), x.last_time, x.mode, `+kindMode+`, x.mark, x.in_scope, x.seen, x.skipped,
		       coalesce(p.tags, ''), coalesce(p.note, ''), coalesce(ct.remark, ''), coalesce(ct.nickname, '')
		FROM v_chat_scope x
		LEFT JOIN chats c ON c.source_id = x.source_id AND c.chat = x.chat
		LEFT JOIN contacts ct ON ct.source_id = x.source_id AND ct.username = x.chat
		LEFT JOIN chat_prefs p ON p.source_id = x.source_id AND p.chat = x.chat
		WHERE x.source_id = ?
		ORDER BY x.last_time DESC, x.chat`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScopeChat
	for rows.Next() {
		var c ScopeChat
		var tags string
		if err := rows.Scan(&c.SourceID, &c.Platform, &c.Account, &c.Chat.Chat, &c.Kind, &c.ContactName, &c.Alias,
			&c.Folder, &c.Hidden, &c.Count, &c.First, &c.Last, &c.Mode, &c.KindMode, &c.Mark, &c.InScope, &c.Seen, &c.Skipped,
			&tags, &c.Note, &c.Remark, &c.Nickname); err != nil {
			return nil, err
		}
		c.Tags = SplitTags(tags)
		if c.Kind == "" {
			c.Kind = ChatKindFor(c.Platform, c.Chat.Chat)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// inScopeSQL is true for a chat of source sourceCol and kind kindCol a sync
// stores, as SyncScope.InScope decides; the three are column expressions.
func inScopeSQL(sourceCol, chatCol, kindCol string) string {
	return fmt.Sprintf(`NOT EXISTS (SELECT 1 FROM sync_scope_chats sx WHERE sx.source_id = %[1]s AND sx.chat = %[2]s AND sx.mark = 'exclude')
		AND (EXISTS (SELECT 1 FROM sync_scope_chats si WHERE si.source_id = %[1]s AND si.chat = %[2]s AND si.mark = 'include')
		     OR coalesce((SELECT mode FROM sync_scope_kinds sk WHERE sk.source_id = %[1]s AND sk.kind = %[3]s),
		                 (SELECT mode FROM sync_scope ss WHERE ss.source_id = %[1]s), 'all') = 'all')`,
		sourceCol, chatCol, kindCol)
}

// PendingBackfill counts the source's chats that are in scope now but had
// messages left out by an earlier sync (out of scope then, or a catalog-only
// sync): the next full sync has to read the source again to store them.
func (v *Vault) PendingBackfill(ctx context.Context, sourceID int64) (int, error) {
	var n int
	err := v.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_catalog cc
		WHERE cc.source_id = ? AND cc.skipped = 1 AND `+inScopeSQL("cc.source_id", "cc.chat", "cc.kind"), sourceID).Scan(&n)
	return n, err
}

// ClearSkipped marks the source's in-scope chats as read in full, once a
// sync re-read every database of the source.
func (v *Vault) ClearSkipped(ctx context.Context, sourceID int64) error {
	_, err := v.DB.ExecContext(ctx, `UPDATE chat_catalog SET skipped = 0
		WHERE source_id = ? AND skipped = 1 AND `+inScopeSQL("chat_catalog.source_id", "chat_catalog.chat", "chat_catalog.kind"), sourceID)
	return err
}

type catalogOnlyKey struct{}

// CatalogOnly returns a context under which runs store no messages at all:
// a sync records the source's contacts and the chats it offers
// (chat_catalog), and marks every chat skipped so a later full sync reads
// them in full.
func CatalogOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, catalogOnlyKey{}, true)
}

// IsCatalogOnly reports whether ctx came from CatalogOnly.
func IsCatalogOnly(ctx context.Context) bool {
	b, _ := ctx.Value(catalogOnlyKey{}).(bool)
	return b
}

// runScope is what a Run knows of its source's scope.
type runScope struct {
	off     bool // the vault predates selective sync (tests open old schemas)
	scope   *SyncScope
	catalog bool
	offered map[string]*offer
}

// offer is what one run was offered of one chat.
type offer struct {
	n           int
	first, last int64
	skipped     bool
	recorded    bool // a skipped row is already in chat_catalog
}

// loadScope readies the run's scope when BeginRun starts it.
func (r *Run) loadScope(ctx context.Context) error {
	var n int
	if err := r.v.DB.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'chat_catalog'").Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		r.scope = runScope{off: true}
		return nil
	}
	s, err := r.v.SyncScope(ctx, r.Source.ID)
	if err != nil {
		return err
	}
	r.scope = runScope{scope: s, catalog: IsCatalogOnly(ctx), offered: map[string]*offer{}}
	return nil
}

// scopeGate records that the run was offered msgs of chat and reports
// whether they are to be left out. A chat left out is written to
// chat_catalog as skipped at once, so a sync that fails later still knows
// to backfill it; in-scope chats are recorded when the run finishes.
func (r *Run) scopeGate(ctx context.Context, chat string, msgs []Message) (skip bool, err error) {
	if r.scope.off || r.scope.offered == nil {
		return false, nil
	}
	o := r.scope.offered[chat]
	if o == nil {
		o = &offer{}
		r.scope.offered[chat] = o
	}
	o.n += len(msgs)
	for i := range msgs {
		if t := msgs[i].Time; t > 0 {
			if o.first == 0 || t < o.first {
				o.first = t
			}
			if t > o.last {
				o.last = t
			}
		}
	}
	skip = r.scope.catalog || !r.scope.scope.InScope(chat, ChatKindFor(r.Source.Platform, chat))
	if !skip {
		return false, nil
	}
	o.skipped = true
	if !o.recorded {
		if err := r.recordOffer(ctx, r.v.DB, chat, o); err != nil {
			return true, err
		}
		o.recorded = true
	}
	return true, nil
}

func (r *Run) recordOffer(ctx context.Context, db execer, chat string, o *offer) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO chat_catalog (source_id, chat, kind, seen, first_time, last_time, skipped, run_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (source_id, chat) DO UPDATE SET
		    kind = excluded.kind,
		    seen = max(seen, excluded.seen),
		    first_time = coalesce(min(first_time, excluded.first_time), first_time, excluded.first_time),
		    last_time = coalesce(max(last_time, excluded.last_time), last_time, excluded.last_time),
		    skipped = max(skipped, excluded.skipped),
		    run_id = excluded.run_id`,
		r.Source.ID, chat, ChatKindFor(r.Source.Platform, chat), o.n, nullInt(o.first), nullInt(o.last), o.skipped, r.ID)
	return err
}

// finishCatalog writes what the run was offered to chat_catalog.
func (r *Run) finishCatalog(ctx context.Context, tx execer) error {
	for chat, o := range r.scope.offered {
		if err := r.recordOffer(ctx, tx, chat, o); err != nil {
			return err
		}
	}
	return nil
}
