package cli

import (
	"context"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// curateScreen is the Curate Desk: one account's chats split by track
// (kind), each in or out of the curated scope that sync, the TUI's active
// view and MCP follow. The funnel on top switches tracks and shows each
// track's mode; the list marks chats one or many at a time; the card on the
// right says why a chat is in or out and shows its latest messages.
//
// It reads only what ScopeChats, SyncScope, NameHistory and LatestMessages
// give, never ContactDetail, so catalog-only chats (no messages, maybe no
// contact) work like any other.
type curateScreen struct {
	src      vault.Source
	sources  []vault.Source
	chats    []vault.ScopeChat
	ss       *vault.SyncScope
	history  map[vault.PrefID][]string // earlier names, loaded when the screen opens
	folders  []string                  // the vault's folders, for tab in the folder edit
	backfill int                       // chats the next sync reads the account again for
	hay      []string                  // parallel to chats: lowercased text / matches
	tracks   []track                   // the account's tracks, scopeTracks order
	trackAt  int                       // 0 is every track, i > 0 is tracks[i-1]
	slice    int                       // index into curateSlices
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
	// messages) in the reader. Wave 3 wires it to the Chats screen.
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

// The slices u steps through within a track.
const (
	sliceAll = iota
	sliceActive
	sliceOut
	sliceMarked
)

var curateSlices = []int{sliceAll, sliceActive, sliceOut, sliceMarked}

type curateLoadedMsg struct {
	seq      int
	src      vault.Source
	sources  []vault.Source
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

// load picks the account (the one A shows, else the vault's first, so the
// desk is never empty while the vault has one), runs fn on it, and reads
// its chats and scope; with names it reads the earlier names and folders
// again too.
func (s *curateScreen) load(m *uiModel, fn func(context.Context, *vault.Vault, vault.Source) (string, error), names bool) tea.Cmd {
	s.seq++
	seq, v, ctx, only := s.seq, m.v, m.ctx, m.acct.only
	return func() tea.Msg {
		r := curateLoadedMsg{seq: seq}
		if r.sources, r.err = v.Sources(ctx); r.err != nil || len(r.sources) == 0 {
			return r
		}
		r.src = r.sources[0]
		if i := slices.IndexFunc(r.sources, func(src vault.Source) bool { return src.ID == only }); i >= 0 {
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
	keep := ""
	if c := s.selected(); c != nil {
		keep = c.Chat.Chat
	}
	if r.src.ID != s.src.ID {
		s.picked, s.trackAt, s.slice, s.card, keep = nil, 0, sliceAll, false, ""
	}
	s.src, s.sources, s.loaded = r.src, r.sources, true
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
		s.tracks = scopeTracks(s.src, s.ss, s.chats)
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
	s.pv = curatePreview{} // the chat may have new messages
	return s.loadPreview(m)
}

// haystack is what / searches in for a chat: its names, earlier names, id
// and folder.
func (s *curateScreen) haystack(c *vault.ScopeChat) string {
	fields := []string{c.Name(), c.ContactName, c.Remark, c.Alias, c.Nickname, c.Folder, c.Chat.Chat}
	fields = append(fields, s.history[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat.Chat}]...)
	return haystack(fields...)
}

// track is the track shown, nil for every track.
func (s *curateScreen) track() *track {
	if s.trackAt <= 0 || s.trackAt > len(s.tracks) {
		return nil
	}
	return &s.tracks[s.trackAt-1]
}

// inSlice reports whether chat c is in slice n.
func inSlice(c *vault.ScopeChat, n int) bool {
	switch n {
	case sliceActive:
		return c.InScope
	case sliceOut:
		return !c.InScope
	case sliceMarked:
		return c.Mark != ""
	}
	return true
}

// keeps reports whether chat i is listed: on the track, in the slice and
// matching every word of the query (#word matches a tag).
func (s *curateScreen) keeps(i int, terms []string) bool {
	c := &s.chats[i]
	if t := s.track(); t != nil && c.Kind != t.kind {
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
	return termsMatch(s.hay[i], words)
}

// refilter lists the chats kept, with the cursor on chat keep if it is
// still listed.
func (s *curateScreen) refilter(keep string) {
	terms := queryTerms(s.query.Value())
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
		vault.MarkInclude: l.Tn(len(ids), "included %d chat", "included %d chats", len(ids)),
		vault.MarkExclude: l.Tn(len(ids), "excluded %d chat", "excluded %d chats", len(ids)),
		"":                l.Tn(len(ids), "cleared %d chat", "cleared %d chats", len(ids)),
	}[mark]
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.MarkChats(ctx, src.ID, mark, ids); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, ids)
	})
}

// toggleTrack switches the shown track between all and selected. A track
// that comes back to the account's own mode drops its override.
func (s *curateScreen) toggleTrack(m *uiModel) tea.Cmd {
	l := m.loc
	t := s.track()
	if !s.has() {
		return nil
	}
	if t == nil {
		m.setStatus(l.T("m sets one track's mode: ← → pick a track first, or P switches the whole account"), false)
		return nil
	}
	kind, mode := t.kind, vault.ScopeSelected
	if t.mode == vault.ScopeSelected {
		mode = vault.ScopeAll
	}
	set := mode
	if s.ss != nil && s.ss.Mode == mode {
		set = ""
	}
	did := l.Tf("track %s now takes %s", kindName(l, kind), scopeModeName(l, mode))
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.SetScopeKindMode(ctx, src.ID, kind, set); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, did, nil)
	})
}

// curatedPreset reports whether the account follows the curated preset's
// shape: mode selected, so tracks take only picked chats unless set to all.
func (s *curateScreen) curatedPreset() bool { return s.ss != nil && s.ss.Mode == vault.ScopeSelected }

// togglePreset applies the full preset to a curated account and the
// curated preset to any other; per-chat marks stay.
func (s *curateScreen) togglePreset(m *uiModel) tea.Cmd {
	if !s.has() {
		return nil
	}
	l := m.loc
	preset, did := vault.ScopePresetCurated, l.T("preset curated: direct chats in, other tracks take only picked chats")
	if s.curatedPreset() {
		preset, did = vault.ScopePresetFull, l.T("preset full: every chat syncs but the excluded ones")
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
	return max(1, tui.InnerRows(m.bodyHeight())-s.headerLines(m))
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
		s.slice = (s.slice + 1) % len(curateSlices)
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
		if c := s.selected(); c != nil {
			s.togglePick(c.Chat.Chat)
			return s.move(m, s.cursor+1)
		}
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
		return s.togglePreset(m)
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
		val = or(c.Remark, or(c.Nickname, c.ContactName))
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
		did += l.Tn(kept, "; the vault keeps the %d message it has of them (append-only)",
			"; the vault keeps the %d messages it has of them (append-only)", kept)
	}
	if n, err := v.PendingBackfill(ctx, src.ID); err != nil {
		return "", err
	} else if n > 0 {
		did += l.Tn(n, "; the next sync reads the account again to backfill %d chat",
			"; the next sync reads the account again to backfill %d chats", n)
	}
	return did, nil
}

// syncCatalog stores the contacts and chat list of the account shown (or of

// scopeModeName is a scope mode as the screen names it.
func scopeModeName(l loc, mode string) string {
	switch mode {
	case vault.ScopeAll:
		return l.T("all")
	case vault.ScopeSelected:
		return l.T("selected")
	}
	return mode
}

// scopeStateName is a chat's scope column, as scopeState, in the screen's
// language.
func scopeStateName(l loc, state string) string {
	switch state {
	case "backfill":
		return l.T("backfill")
	case "in":
		return l.T("in")
	case "out·kept":
		return l.T("out·kept")
	case "out":
		return l.T("out")
	}
	return state
}
