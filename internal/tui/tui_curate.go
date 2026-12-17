package tui

import (
	"context"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// curateScreen is the Curate screen: one account's chats split by category
// (kind), each synced or not. Sync, the TUI's active view and MCP follow
// that choice. With several accounts the top row has a pill per account
// (A or a click switches the account shown here, and nothing else); the
// category pills under it switch categories and show each one's mode;
// space turns the chat under the cursor on or off; the Details panel on the
// right says why a chat is synced or not and shows its latest messages.
//
// It reads only what ScopeChats, SyncScope, NameHistory and LatestMessages
// give, never ContactDetail, so catalog-only chats (no messages, maybe no
// contact) work like any other.
type curateScreen struct {
	srcID    int64 // the account shown: picked here, never by A on other screens
	src      vault.Source
	sources  []vault.Source
	stats    []curateStat // parallel to sources
	chats    []vault.ScopeChat
	ss       *vault.SyncScope
	history  map[vault.PrefID][]string // earlier names, loaded when the screen opens
	folders  []string                  // the vault's folders, for tab in the folder edit
	backfill int                       // chats the next sync reads the account again for
	hay      []string                  // parallel to chats: lowercased text / matches
	tracks   []view.Track              // the account's tracks, scopeTracks order
	trackAt  int                       // 0 is every track, i > 0 is tracks[i-1]
	slice    int                       // sliceAll or sliceActive, u switches
	shown    []int                     // indexes into chats the track, slice and query keep
	cursor   int                       // index into shown
	picked   map[string]bool
	loaded   bool
	err      error
	seq      int // drops loads overtaken by another

	pseq int // drops previews overtaken by another
	pv   curatePreview

	card     bool            // the card has the focus (on a narrow screen, is shown)
	query    textinput.Model // / narrows the list: words AND, #tag
	typingQ  bool
	input    textinput.Model // a/f/t/N edit the chat's prefs in place
	editFor  string          // "alias", "folder", "tags" or "note" while editing
	folderAt int

	// onOpenChat, when set, opens an archived chat (enter on a chat with
	// messages) in the reader.
	onOpenChat func(m *uiModel, c vault.Chat) tea.Cmd
	// onExport, when set, is what E does: open the export drawer with the
	// picked chats, the listed ones, and how many chats are curated. With
	// none set E does nothing.
	onExport func(m *uiModel, picked, filtered []export.ChatRef, curatedCount int) tea.Cmd
}

// curatePreview is the latest messages of one chat, for the card.
type curatePreview struct {
	chat string
	msgs []vault.MessageView // oldest first
	done bool
	err  error
}

// The two lists u switches between within a category: every chat, or only
// the synced ones.
const (
	sliceAll = iota
	sliceActive
)

// curateStat is one account's chats synced, known and waiting for a sync to
// pull their messages, for the account pills and the summary.
type curateStat struct {
	in, total, pending int
}

type curateLoadedMsg struct {
	seq      int
	src      vault.Source
	sources  []vault.Source
	stats    []curateStat
	ss       *vault.SyncScope
	chats    []vault.ScopeChat
	backfill int
	history  map[vault.PrefID][]string // nil when not read again
	folders  []string
	note     string // what a change did, for the status line
	err      error
}

type curatePreviewMsg struct {
	seq  int
	chat string
	msgs []vault.MessageView
	err  error
}

func (s *curateScreen) name(l loc) string { return l.T("Curate") }

func (s *curateScreen) typing(*uiModel) bool { return s.typingQ || s.editFor != "" }

// open reads the account's chats and scope, and the vault's earlier names
// once, so the card needs no query per chat.
func (s *curateScreen) open(m *uiModel) tea.Cmd { return s.load(m, nil, true) }

// has reports whether the screen shows an account.
func (s *curateScreen) has() bool { return s.src.ID != 0 }

func (s *curateScreen) reload(m *uiModel) tea.Cmd { return s.load(m, nil, true) }

// change runs fn on the shown account's scope and then reloads; fn's
// string is the status line.
func (s *curateScreen) change(m *uiModel, fn func(context.Context, *vault.Vault, vault.Source) (string, error)) tea.Cmd {
	return s.load(m, fn, false)
}

// load picks the account (the one picked here, else the vault's first, so
// the screen is never empty while the vault has one), runs fn on it, and
// reads its chats and scope and every account's counts; with names it reads
// the earlier names and folders again too.
func (s *curateScreen) load(m *uiModel, fn func(context.Context, *vault.Vault, vault.Source) (string, error), names bool) tea.Cmd {
	s.seq++
	seq, v, ctx, want := s.seq, m.v, m.ctx, s.srcID
	return func() tea.Msg {
		r := curateLoadedMsg{seq: seq}
		if r.sources, r.err = v.Sources(ctx); r.err != nil || len(r.sources) == 0 {
			return r
		}
		r.src = r.sources[0]
		if i := slices.IndexFunc(r.sources, func(src vault.Source) bool { return src.ID == want }); i >= 0 {
			r.src = r.sources[i]
		}
		if fn != nil {
			if r.note, r.err = fn(ctx, v, r.src); r.err != nil {
				return r
			}
		}
		if r.ss, r.err = v.SyncScope(ctx, r.src.ID); r.err != nil {
			return r
		}
		if r.chats, r.err = v.ScopeChats(ctx, r.src.ID); r.err != nil {
			return r
		}
		if r.backfill, r.err = v.PendingBackfill(ctx, r.src.ID); r.err != nil {
			return r
		}
		r.stats = make([]curateStat, len(r.sources))
		for i, src := range r.sources {
			chats := r.chats
			if src.ID != r.src.ID {
				if chats, r.err = v.ScopeChats(ctx, src.ID); r.err != nil {
					return r
				}
			}
			st := curateStat{total: len(chats)}
			for j := range chats {
				if chats[j].InScope {
					st.in++
				}
			}
			if st.pending, r.err = v.PendingBackfill(ctx, src.ID); r.err != nil {
				return r
			}
			r.stats[i] = st
		}
		if names {
			if r.history, r.err = v.NameHistory(ctx); r.err != nil {
				return r
			}
			if r.history == nil {
				r.history = map[vault.PrefID][]string{}
			}
			r.folders, r.err = v.Folders(ctx)
		}
		return r
	}
}

func (s *curateScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch r := msg.(type) {
	case curateLoadedMsg:
		if r.seq != s.seq {
			return nil, true
		}
		return s.apply(m, r), true
	case curatePreviewMsg:
		if r.seq != s.pseq {
			return nil, true
		}
		s.pv = curatePreview{chat: r.chat, msgs: r.msgs, done: true, err: r.err}
		return nil, true
	}
	return nil, false
}

func (s *curateScreen) apply(m *uiModel, r curateLoadedMsg) tea.Cmd {
	keep, at := "", s.cursor
	if c := s.selected(); c != nil {
		keep = c.Chat.Chat
	}
	if r.src.ID != s.src.ID {
		s.picked, s.trackAt, s.slice, s.card, keep = nil, 0, sliceAll, false, ""
	}
	s.src, s.sources, s.stats, s.loaded = r.src, r.sources, r.stats, true
	if r.src.ID != 0 {
		s.srcID = r.src.ID
	}
	s.err = r.err
	if r.err != nil {
		m.setStatus(m.loc.Tf("curate: %s", r.err.Error()), true)
		if r.ss == nil || r.chats == nil {
			return nil
		}
	}
	s.ss, s.chats, s.backfill = r.ss, r.chats, r.backfill
	if r.history != nil {
		s.history, s.folders = r.history, r.folders
	}
	if r.note != "" && r.err == nil {
		m.setStatus(r.note, false)
	}
	s.tracks = nil
	if s.has() {
		s.tracks = view.ScopeTracks(s.src, s.ss, s.chats)
	}
	s.trackAt = min(s.trackAt, len(s.tracks))
	s.hay = make([]string, len(s.chats))
	for i := range s.chats {
		s.hay[i] = s.haystack(&s.chats[i])
	}
	for id := range s.picked {
		if !slices.ContainsFunc(s.chats, func(c vault.ScopeChat) bool { return c.Chat.Chat == id }) {
			delete(s.picked, id)
		}
	}
	s.refilter(keep)
	if keep != "" && (s.selected() == nil || s.selected().Chat.Chat != keep) {
		// The chat left the list (space turned it off while only synced
		// chats are listed): rest on the row that took its place.
		s.cursor = max(0, min(at, len(s.shown)-1))
	}
	s.pv = curatePreview{} // the chat may have new messages
	return s.loadPreview(m)
}

// nextSource is A on this screen: show the next account here. It never
// changes what the other screens show.
func (s *curateScreen) nextSource(m *uiModel) tea.Cmd {
	if len(s.sources) < 2 {
		return nil
	}
	i := slices.IndexFunc(s.sources, func(x vault.Source) bool { return x.ID == s.src.ID })
	return s.setSource(m, s.sources[(i+1)%len(s.sources)].ID)
}

// setSource shows account id here.
func (s *curateScreen) setSource(m *uiModel, id int64) tea.Cmd {
	if id == s.src.ID || !slices.ContainsFunc(s.sources, func(x vault.Source) bool { return x.ID == id }) {
		return nil
	}
	s.srcID = id
	m.setStatus(m.loc.Tf("showing %s", view.SourceLabel(s.sources, id)), false)
	return s.load(m, nil, false)
}

// pendingTotal is how many chats wait for a sync to pull their messages,
// over every account, and on how many accounts.
func (s *curateScreen) pendingTotal() (chats, accounts int) {
	for _, st := range s.stats {
		if st.pending > 0 {
			chats += st.pending
			accounts++
		}
	}
	if len(s.stats) == 0 && s.backfill > 0 {
		return s.backfill, 1
	}
	return chats, accounts
}

// haystack is what / searches in for a chat: its names, earlier names, id
// and folder.
func (s *curateScreen) haystack(c *vault.ScopeChat) string {
	fields := []string{c.Name(), c.ContactName, c.Remark, c.Alias, c.Nickname, c.Folder, c.Chat.Chat}
	fields = append(fields, s.history[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat.Chat}]...)
	return view.Haystack(fields...)
}

// track is the track shown, nil for every track.
func (s *curateScreen) track() *view.Track {
	if s.trackAt <= 0 || s.trackAt > len(s.tracks) {
		return nil
	}
	return &s.tracks[s.trackAt-1]
}

// inSlice reports whether chat c is in list n: every chat, or only the
// synced ones.
func inSlice(c *vault.ScopeChat, n int) bool {
	return n != sliceActive || c.InScope
}

// keeps reports whether chat i is listed: on the track, in the slice and
// matching every word of the query (#word matches a tag).
func (s *curateScreen) keeps(i int, terms []string) bool {
	c := &s.chats[i]
	if t := s.track(); t != nil && c.Kind != t.Kind {
		return false
	}
	if !inSlice(c, s.slice) {
		return false
	}
	var words []string
	for _, t := range terms {
		tag, ok := strings.CutPrefix(t, "#")
		if !ok {
			words = append(words, t)
			continue
		}
		if tag != "" && !slices.ContainsFunc(c.Tags, func(x string) bool { return strings.HasPrefix(strings.ToLower(x), tag) }) {
			return false
		}
	}
	return view.TermsMatch(s.hay[i], words)
}

// refilter lists the chats kept, with the cursor on chat keep if it is
// still listed.
func (s *curateScreen) refilter(keep string) {
	terms := view.QueryTerms(s.query.Value())
	s.shown, s.cursor = s.shown[:0], 0
	for i := range s.chats {
		if !s.keeps(i, terms) {
			continue
		}
		if s.chats[i].Chat.Chat == keep {
			s.cursor = len(s.shown)
		}
		s.shown = append(s.shown, i)
	}
}

func (s *curateScreen) selected() *vault.ScopeChat {
	if s.cursor < 0 || s.cursor >= len(s.shown) {
		return nil
	}
	return &s.chats[s.shown[s.cursor]]
}

// loadPreview reads the latest messages of the chat under the cursor for
// the card, if the vault has any and they are not shown already.
func (s *curateScreen) loadPreview(m *uiModel) tea.Cmd {
	c := s.selected()
	if c == nil || c.Count == 0 {
		s.pseq++
		s.pv = curatePreview{}
		return nil
	}
	if s.pv.chat == c.Chat.Chat {
		return nil
	}
	s.pseq++
	s.pv = curatePreview{chat: c.Chat.Chat}
	seq, v, ctx, src, chat := s.pseq, m.v, m.ctx, s.src.ID, c.Chat.Chat
	return func() tea.Msg {
		page, err := v.LatestMessages(ctx, src, chat, 6, 0)
		return curatePreviewMsg{seq: seq, chat: chat, msgs: page.Messages, err: err}
	}
}

// move puts the cursor on shown row to and reads that chat's preview.
func (s *curateScreen) move(m *uiModel, to int) tea.Cmd {
	s.cursor = max(0, min(len(s.shown)-1, to))
	return s.loadPreview(m)
}

// setTrack shows track i (0 is every track), keeping the cursor's chat if
// it is on it.
func (s *curateScreen) setTrack(m *uiModel, i int) tea.Cmd {
	n := len(s.tracks) + 1
	s.trackAt = ((i % n) + n) % n
	return s.relist(m)
}

// relist lists the chats again after the track, slice or query changed.
func (s *curateScreen) relist(m *uiModel) tea.Cmd {
	keep := ""
	if c := s.selected(); c != nil {
		keep = c.Chat.Chat
	}
	s.refilter(keep)
	return s.loadPreview(m)
}

// targets are the picked chats, or with none picked the one under the
// cursor.
func (s *curateScreen) targets() []string {
	var ids []string
	for i := range s.chats {
		if s.picked[s.chats[i].Chat.Chat] {
			ids = append(ids, s.chats[i].Chat.Chat)
		}
	}
	if len(ids) == 0 {
		if c := s.selected(); c != nil {
			ids = []string{c.Chat.Chat}
		}
	}
	return ids
}

func (s *curateScreen) togglePick(id string) {
	if s.picked == nil {
		s.picked = map[string]bool{}
	}
	if s.picked[id] {
		delete(s.picked, id)
	} else {
		s.picked[id] = true
	}
}

// pickAll picks every listed chat, or drops the picks if all are picked.
func (s *curateScreen) pickAll() {
	all := len(s.shown) > 0
	for _, i := range s.shown {
		all = all && s.picked[s.chats[i].Chat.Chat]
	}
	s.picked = nil
	if !all {
		for _, i := range s.shown {
			s.togglePick(s.chats[i].Chat.Chat)
		}
	}
}

// curated counts the account's chats in the curated scope.
func (s *curateScreen) curated() int {
	n := 0
	for i := range s.chats {
		if s.chats[i].InScope {
			n++
		}
	}
	return n
}

// exportTargets are what an export from the desk can take: the picked
// chats, the chats listed (track, slice and query applied), and how many
// of the account's chats are curated (in scope).
func (s *curateScreen) exportTargets() (picked, filtered []export.ChatRef, curatedCount int) {
	ref := func(c *vault.ScopeChat) export.ChatRef {
		return export.ChatRef{SourceID: or64(c.SourceID, s.src.ID), Chat: c.Chat.Chat}
	}
	for i := range s.chats {
		if s.picked[s.chats[i].Chat.Chat] {
			picked = append(picked, ref(&s.chats[i]))
		}
	}
	for _, i := range s.shown {
		filtered = append(filtered, ref(&s.chats[i]))
	}
	return picked, filtered, s.curated()
}

func or64(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

// mark sets mark on the target chats, then drops the picks.
func (s *curateScreen) mark(m *uiModel, mark string) tea.Cmd {
	ids := s.targets()
	if !s.has() || len(ids) == 0 {
		return nil
	}
	s.picked = nil
	l := m.loc
	did := map[string]string{
		vault.MarkInclude: l.Tn(len(ids), "turned on %d chat", "turned on %d chats", len(ids)),
		vault.MarkExclude: l.Tn(len(ids), "turned off %d chat", "turned off %d chats", len(ids)),
		"":                l.Tn(len(ids), "reset %d chat to its category", "reset %d chats to their category", len(ids)),
	}[mark]
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.MarkChats(ctx, src.ID, mark, ids); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, ids)
	})
}

// toggleMark is the mark space sets to turn chat c on or off in one step,
// with no mark left that only repeats its category's mode.
func toggleMark(c *vault.ScopeChat) string {
	if c.InScope {
		if c.EffectiveMode() == vault.ScopeSelected && c.Mark == vault.MarkInclude {
			return ""
		}
		return vault.MarkExclude
	}
	if c.EffectiveMode() == vault.ScopeAll && c.Mark == vault.MarkExclude {
		return ""
	}
	return vault.MarkInclude
}

// toggle is space: turn the chat under the cursor on or off. The cursor
// stays on it, so a second space undoes the first.
func (s *curateScreen) toggle(m *uiModel) tea.Cmd {
	c := s.selected()
	if !s.has() || c == nil {
		return nil
	}
	l := m.loc
	id, mark := c.Chat.Chat, toggleMark(c)
	did := l.Tf("%s turned on", c.Name())
	if c.InScope {
		did = l.Tf("%s turned off", c.Name())
	}
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.MarkChats(ctx, src.ID, mark, []string{id}); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, []string{id})
	})
}

// toggleTrack is m: switch the shown category between all chats and only
// the ones turned on. A category that comes back to the account's own mode
// drops its override.
func (s *curateScreen) toggleTrack(m *uiModel) tea.Cmd {
	l := m.loc
	t := s.track()
	if !s.has() {
		return nil
	}
	if t == nil {
		m.setStatus(l.T("m switches one category: click a category first, or P picks a preset"), false)
		return nil
	}
	kind, mode := t.Kind, vault.ScopeSelected
	if t.Mode == vault.ScopeSelected {
		mode = vault.ScopeAll
	}
	set := mode
	if s.ss != nil && s.ss.Mode == mode {
		set = ""
	}
	did := l.Tf("%s: only the chats you turn on sync", kindName(l, kind))
	if mode == vault.ScopeAll {
		did = l.Tf("%s: every chat syncs", kindName(l, kind))
	}
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.SetScopeKindMode(ctx, src.ID, kind, set); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, nil)
	})
}

// preset is which preset the account's scope matches: vault.ScopePresetPick,
// vault.ScopePresetCurated, vault.ScopePresetFull, or "" for none (custom).
func (s *curateScreen) preset() string {
	if s.ss == nil {
		return ""
	}
	switch {
	case s.ss.Mode == vault.ScopeSelected && len(s.ss.KindModes) == 0:
		return vault.ScopePresetPick
	case s.ss.Mode == vault.ScopeSelected && len(s.ss.KindModes) == 1 && s.ss.KindModes["direct"] == vault.ScopeAll:
		return vault.ScopePresetCurated
	case s.ss.Mode == vault.ScopeAll && len(s.ss.KindModes) == 0:
		return vault.ScopePresetFull
	}
	return ""
}

// curatedPreset reports whether the account follows the curated preset.
func (s *curateScreen) curatedPreset() bool { return s.preset() == vault.ScopePresetCurated }

// cyclePreset is P: manual (pick) → direct all (curated) → all chats (full)
// → manual; from a custom scope it goes to manual. Per-chat marks stay.
func (s *curateScreen) cyclePreset(m *uiModel) tea.Cmd {
	if !s.has() {
		return nil
	}
	l := m.loc
	preset, did := vault.ScopePresetPick, l.T("preset manual: only the chats you turn on sync")
	switch s.preset() {
	case vault.ScopePresetPick:
		preset, did = vault.ScopePresetCurated, l.T("preset direct all: every direct chat syncs, other chats only when you turn them on")
	case vault.ScopePresetCurated:
		preset, did = vault.ScopePresetFull, l.T("preset all chats: every chat syncs but the ones you turn off")
	}
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.ApplyScopePreset(ctx, src.ID, preset); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, nil)
	})
}

// syncCatalog stores the contacts and chat list of the account shown (or of
// every configured one), no messages, as `chatvault sync --catalog`.
func (s *curateScreen) syncCatalog(m *uiModel) tea.Cmd {
	if m.syncing {
		return nil
	}
	if !s.has() {
		opt := m.syncOptions()
		opt.Catalog = true
		cmd := m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
			return tuiSync(ctx, v, opt, progress)
		})
		m.syncLine = m.loc.T("starting · chat list only")
		return cmd
	}
	return m.startSyncFor(s.src.Platform, s.src.Account, true)
}

// rows is how many chats the list shows.
func (s *curateScreen) rows(m *uiModel) int {
	return max(1, kit.InnerRows(m.bodyHeight())-s.headerLines(m))
}

func (s *curateScreen) off(m *uiModel) int { return max(0, s.cursor-s.rows(m)+1) }

func (s *curateScreen) split(m *uiModel) split {
	w, _ := m.size()
	return curateSplit(w)
}

// curateSplit gives the list room for the funnel.
func curateSplit(w int) split { return splitBody(w, 60, 84) }

func (s *curateScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch {
	case s.editFor != "":
		return s.editKey(m, k)
	case s.typingQ:
		return s.queryKey(m, k)
	}
	page := max(1, s.rows(m)-1)
	switch k.String() {
	case "q":
		return m.quit()
	case "/":
		if s.query.Prompt == "" {
			s.query = newInput("/ ", m.loc.T("words, #tag"))
		}
		s.typingQ = true
		return s.query.Focus()
	case "esc":
		switch {
		case len(s.picked) > 0:
			s.picked = nil
		case s.query.Value() != "":
			s.query.SetValue("")
			return s.relist(m)
		case s.card:
			s.card = false
		}
	case "left", "[":
		return s.setTrack(m, s.trackAt-1)
	case "right", "]":
		return s.setTrack(m, s.trackAt+1)
	case "u":
		s.slice = sliceActive - s.slice
		return s.relist(m)
	case "up", "k":
		return s.move(m, s.cursor-1)
	case "down", "j":
		return s.move(m, s.cursor+1)
	case "pgup", "ctrl+b":
		return s.move(m, s.cursor-page)
	case "pgdown", "ctrl+f":
		return s.move(m, s.cursor+page)
	case "home", "g":
		return s.move(m, 0)
	case "end", "G":
		return s.move(m, len(s.shown)-1)
	case "space":
		return s.toggle(m)
	case "ctrl+a":
		s.pickAll()
	case "i":
		return s.mark(m, vault.MarkInclude)
	case "x":
		return s.mark(m, vault.MarkExclude)
	case "c":
		return s.mark(m, "")
	case "m":
		return s.toggleTrack(m)
	case "P":
		return s.cyclePreset(m)
	case "a":
		return s.startEdit(m, "alias")
	case "f":
		return s.startEdit(m, "folder")
	case "t":
		return s.startEdit(m, "tags")
	case "N":
		return s.startEdit(m, "note")
	case "C":
		return s.syncCatalog(m)
	case "r":
		return s.reload(m)
	case "tab":
		s.card = !s.card && s.selected() != nil
	case "enter":
		c := s.selected()
		if c == nil {
			return nil
		}
		if c.Count > 0 && s.onOpenChat != nil {
			return s.onOpenChat(m, c.Chat)
		}
		s.card = true
	case "E":
		if s.onExport != nil {
			picked, filtered, n := s.exportTargets()
			return s.onExport(m, picked, filtered, n)
		}
	}
	return nil
}

func (s *curateScreen) queryKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "enter", "up", "down", "tab":
		s.typingQ = false
		s.query.Blur()
		return nil
	case "esc":
		s.typingQ = false
		s.query.Blur()
		s.query.SetValue("")
		return s.relist(m)
	}
	var cmd tea.Cmd
	s.query, cmd = s.query.Update(k)
	return tea.Batch(cmd, s.relist(m))
}

// startEdit edits one of the chat's prefs in place, below the funnel.
func (s *curateScreen) startEdit(m *uiModel, field string) tea.Cmd {
	c := s.selected()
	if c == nil {
		return nil
	}
	if s.input.Prompt == "" {
		s.input = newInput("", "")
	}
	val := map[string]string{"alias": c.Alias, "folder": c.Folder, "tags": strings.Join(c.Tags, ", "), "note": c.Note}[field]
	if field == "alias" && val == "" {
		val = view.Or(c.Remark, view.Or(c.Nickname, c.ContactName))
	}
	s.editFor, s.folderAt = field, -1
	s.input.Prompt = editLabel(m.loc, field) + ": "
	s.input.SetValue(val)
	s.input.CursorEnd()
	return s.input.Focus()
}

func (s *curateScreen) editKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		s.input.Blur()
		s.editFor = ""
		return nil
	case "tab", "shift+tab":
		if s.editFor == "folder" && len(s.folders) > 0 {
			d := map[string]int{"tab": 1, "shift+tab": -1}[k.String()]
			s.folderAt = ((s.folderAt+d)%len(s.folders) + len(s.folders)) % len(s.folders)
			s.input.SetValue(s.folders[s.folderAt])
			s.input.CursorEnd()
		}
		return nil
	case "enter":
		s.input.Blur()
		field := s.editFor
		s.editFor = ""
		c := s.selected()
		if c == nil {
			return nil
		}
		val := strings.TrimSpace(s.input.Value())
		var p vault.Pref
		switch field {
		case "alias":
			p.Alias = &val
		case "folder":
			val = strings.Trim(val, "/")
			p.Folder = &val
		case "tags":
			val = vault.NormalizeTags(val)
			p.Tags = &val
		case "note":
			p.Note = &val
		}
		l := m.loc
		done := l.Tf("%s saved for %s", editLabel(l, field), c.Name())
		if field == "alias" || field == "folder" {
			done = l.Tf("%s saved for %s; exports follow on the next sync", editLabel(l, field), c.Name())
		}
		return s.save(m, c, p, done)
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(k)
	return cmd
}

// save stores p for chat c and reloads the desk.
func (s *curateScreen) save(m *uiModel, c *vault.ScopeChat, p vault.Pref, done string) tea.Cmd {
	if err := m.v.SetPref(m.ctx, or64(c.SourceID, s.src.ID), c.Chat.Chat, p); err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	m.setStatus(done, false)
	if p.Folder != nil && *p.Folder != "" && !slices.Contains(s.folders, *p.Folder) {
		s.folders = append(s.folders, *p.Folder)
		slices.Sort(s.folders)
	}
	return s.load(m, nil, false)
}

// scopeNote is what a change did and means for the next sync: messages kept
// of chats now out of scope, a backfill to come.
func scopeNote(l loc, ctx context.Context, v *vault.Vault, src vault.Source, did string, ids []string) (string, error) {
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		return "", err
	}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	kept := 0
	for i := range chats {
		if chats[i].Kept() && (ids == nil || in[chats[i].Chat.Chat]) {
			kept += chats[i].Count
		}
	}
	if kept > 0 {
		did += l.Tn(kept, " · %d local message kept", " · %d local messages kept", kept)
	}
	if n, err := v.PendingBackfill(ctx, src.ID); err != nil {
		return "", err
	} else if n > 0 {
		did += l.Tf(" · %d to sync (press s)", n)
	}
	return did, nil
}

// scopeStateName is a chat's state column, as scopeState, in plain words.
func scopeStateName(l loc, state string) string {
	switch state {
	case "backfill":
		return l.T("to sync")
	case "in":
		return l.T("syncing")
	case "out·kept":
		return l.T("paused")
	case "out":
		// "off" is also official's short name, translated apart.
		if !l.zh() {
			return "off"
		}
		return l.T("not selected")
	}
	return state
}
