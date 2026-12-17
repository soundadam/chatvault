package tui

import (
	"context"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// The Contacts screen's views, cycled with [ and ].
var contactViews = []string{"all", "unaliased", "drifted", "collisions", "group-only"}

// contactsScreen is the contact triage workspace: every chat and
// group-only speaker with alias, drift and collision badges on the left,
// and on the right what identifies the selected one: upstream names, name
// history, shared groups and recent messages.
type contactsScreen struct {
	all     []vault.Contact
	shown   []int // indexes into all
	cursor  int
	viewAt  int // index into contactViews
	folders []string
	loaded  bool
	err     error
	seq     int

	detail  *vault.ContactDetail
	dseq    int
	inspect bool // the inspector has the keys (narrow: is shown)

	search    textinput.Model
	searching bool
	input     textinput.Model
	editFor   string // alias, folder, tags, note; "" when not editing
	folderAt  int    // folder completion: index into folders
	selectKey contactKey

	kf  kindFilter // the scope pills
	hay []string   // parallel to all: the text / searches

	// showCold also lists the cold archive: chats out of scope (kept in
	// the vault, left out of sync and MCP by default). V toggles it.
	showCold bool
	scope    map[vault.PrefID]vault.ChatScope // the listed chats' scope; missing: in scope
	picked   map[contactKey]bool              // space picks; i / x / c act on these
}

type contactKey struct {
	source   int64
	username string
}

type (
	contactsLoadedMsg struct {
		seq      int
		contacts []vault.Contact
		folders  []string
		history  map[vault.PrefID][]string
		scope    map[vault.PrefID]vault.ChatScope
		view     vault.ViewFilter
		hasView  bool
		err      error
	}
	contactDetailMsg struct {
		seq int
		d   *vault.ContactDetail
		err error
	}
)

func newContactsScreen() *contactsScreen {
	return &contactsScreen{
		search: newInput("/ ", ""),
		input:  newInput("", ""),
		kf:     newContactsFilter(),
	}
}

func (s *contactsScreen) name(l loc) string { return l.T("Contacts") }

func (s *contactsScreen) typing(*uiModel) bool { return s.searching || s.editFor != "" }

func (s *contactsScreen) open(m *uiModel) tea.Cmd {
	s.seq++
	seq, v, ctx, acct, cold := s.seq, m.v, m.ctx, m.acct, s.showCold
	return func() tea.Msg {
		cs, err := v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: true, InScopeOnly: !cold})
		if err != nil {
			return contactsLoadedMsg{seq: seq, err: err}
		}
		cs = slices.DeleteFunc(cs, func(c vault.Contact) bool { return !acct.has(c.SourceID) })
		msg := contactsLoadedMsg{seq: seq, contacts: cs}
		if msg.scope, msg.err = contactScopes(ctx, v, cs); msg.err != nil {
			return msg
		}
		if msg.folders, msg.err = v.Folders(ctx); msg.err == nil {
			msg.history, msg.err = v.NameHistory(ctx)
		}
		if msg.err == nil {
			msg.view, msg.hasView, msg.err = v.ViewFilter(ctx, vault.ViewContacts)
		}
		return msg
	}
}

func (s *contactsScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case contactsLoadedMsg:
		if msg.seq != s.seq {
			return nil, true
		}
		if c := s.selected(); c != nil && s.selectKey == (contactKey{}) {
			s.selectKey = contactKey{c.SourceID, c.Username}
		}
		s.all, s.folders, s.err, s.loaded = msg.contacts, msg.folders, msg.err, true
		// The old indexes point into the old list, which may have been longer
		// (V back to the curated set drops the cold archive).
		s.shown = s.shown[:0]
		s.scope = msg.scope
		s.prunePicks()
		s.kf.loadedPref(msg.view, msg.hasView)
		s.hay = make([]string, len(s.all))
		for i := range s.all {
			c := &s.all[i]
			s.hay[i] = view.Haystack(append([]string{c.Name, c.Alias, c.Username, c.UpstreamName, c.Remark, c.Nickname,
				c.PlatformID, c.Folder, strings.Join(c.Tags, ","), c.Note},
				msg.history[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}]...)...)
		}
		s.applyFilter()
		return s.loadDetail(m), true
	case contactDetailMsg:
		if msg.seq == s.dseq {
			s.detail = msg.d
			if msg.err != nil {
				m.setStatus(msg.err.Error(), true)
			}
		}
		return nil, true
	}
	return nil, false
}

// matchContact reports whether c belongs in the view named kind.
func matchContact(c *vault.Contact, kind string) bool {
	switch kind {
	case "unaliased":
		if c.Alias != "" || c.Hidden {
			return false
		}
	case "drifted":
		if !c.Drifted {
			return false
		}
	case "collisions":
		if !c.Collides {
			return false
		}
	case "group-only":
		if !c.GroupOnly {
			return false
		}
	}
	return true
}

// inScope reports whether contact i passes the scope pills.
func (s *contactsScreen) inScope(i int) bool {
	c := &s.all[i]
	return s.kf.allows(c.Kind, c.Hidden, c.Messages())
}

// keep reports whether contact i is in scope, in the view named kind and has every
// search word.
func (s *contactsScreen) keep(i int, kind string, terms []string) bool {
	return s.inScope(i) && matchContact(&s.all[i], kind) && (i >= len(s.hay) || view.TermsMatch(s.hay[i], terms))
}

func (s *contactsScreen) applyFilter() {
	keep := s.selectKey
	if c := s.selected(); c != nil && keep == (contactKey{}) {
		keep = contactKey{c.SourceID, c.Username}
	}
	s.selectKey = contactKey{}
	terms := view.QueryTerms(s.search.Value())
	s.shown, s.cursor = s.shown[:0], 0
	for i := range s.all {
		c := &s.all[i]
		if !s.keep(i, contactViews[s.viewAt], terms) {
			continue
		}
		if (contactKey{c.SourceID, c.Username}) == keep {
			s.cursor = len(s.shown)
		}
		s.shown = append(s.shown, i)
	}
}

func (s *contactsScreen) selected() *vault.Contact {
	if s.cursor < 0 || s.cursor >= len(s.shown) {
		return nil
	}
	return &s.all[s.shown[s.cursor]]
}

// loadDetail loads the selected contact's identity card, unless it is the
// one shown.
func (s *contactsScreen) loadDetail(m *uiModel) tea.Cmd {
	c := s.selected()
	if c == nil {
		s.detail = nil
		return nil
	}
	if d := s.detail; d != nil && d.SourceID == c.SourceID && d.Username == c.Username {
		return nil
	}
	s.dseq++
	seq, v, ctx, src, u := s.dseq, m.v, m.ctx, c.SourceID, c.Username
	return func() tea.Msg {
		d, err := v.ContactDetail(ctx, src, u)
		return contactDetailMsg{seq: seq, d: d, err: err}
	}
}

func (s *contactsScreen) split(m *uiModel) split {
	w, _ := m.size()
	return contactsSplit(w)
}

// contactsSplit gives the list room for its row of views and badges.
func contactsSplit(w int) split { return splitBody(w, 56, 64) }

// contactsHead is how many lines the list pane shows above the contacts:
// the views, the scope pills and the search or breakdown.
const contactsHead = 3

func (s *contactsScreen) rows(m *uiModel) int {
	return max(1, kit.InnerRows(m.bodyHeight())-contactsHead)
}

func (s *contactsScreen) off(m *uiModel) int { return max(0, s.cursor-s.rows(m)+1) }

func (s *contactsScreen) move(m *uiModel, to int) tea.Cmd {
	s.cursor = max(0, min(len(s.shown)-1, to))
	return s.loadDetail(m)
}

// next moves to the next (or, d < 0, previous) contact that wants triage:
// shown, not hidden, and unaliased or drifted.
func (s *contactsScreen) next(m *uiModel, d int) tea.Cmd {
	n := len(s.shown)
	for i := 1; i <= n; i++ {
		j := ((s.cursor+d*i)%n + n) % n
		c := &s.all[s.shown[j]]
		if !c.Hidden && (c.Alias == "" || c.Drifted) {
			return s.move(m, j)
		}
	}
	m.setStatus(m.loc.T("nothing left to triage here"), false)
	return nil
}

func (s *contactsScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch {
	case s.editFor != "":
		return s.editKey(m, k)
	case s.searching:
		return s.searchKey(m, k)
	case s.kf.focus:
		if s.kf.handleKey(m, k.String()) {
			s.applyFilter()
			return s.loadDetail(m)
		}
		return nil
	}
	page := max(1, s.rows(m)-1)
	c := s.selected()
	switch k.String() {
	case "q":
		return m.quit()
	case "esc":
		switch {
		case s.inspect:
			s.inspect = false
		case len(s.picked) > 0:
			s.picked = nil
		case s.search.Value() != "":
			s.search.SetValue("")
			s.applyFilter()
			return s.loadDetail(m)
		}
	case "tab", "shift+tab", "enter":
		s.inspect = !s.inspect && c != nil
	case "up", "k":
		return s.move(m, s.cursor-1)
	case "down", "j":
		return s.move(m, s.cursor+1)
	case "pgup", "ctrl+b":
		return s.move(m, s.cursor-page)
	case "pgdown", "ctrl+f":
		return s.move(m, s.cursor+page)
	case "space":
		if c != nil {
			s.togglePick(c)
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
	case "V":
		s.showCold = !s.showCold
		if c != nil {
			s.selectKey = contactKey{c.SourceID, c.Username}
		}
		if s.showCold {
			m.setStatus(m.loc.T("showing paused chats too: not syncing, history kept"), false)
		} else {
			m.setStatus(m.loc.T("showing the chats that sync"), false)
		}
		return s.open(m)
	case "home", "g":
		return s.move(m, 0)
	case "end", "G":
		return s.move(m, len(s.shown)-1)
	case "[", "]":
		return s.setView(m, s.viewAt+map[string]int{"[": -1, "]": 1}[k.String()])
	case "/":
		s.searching = true
		return s.search.Focus()
	case "F":
		s.kf.focus = true
	case "n":
		return s.next(m, 1)
	case "p":
		return s.next(m, -1)
	case "r":
		return s.open(m)
	case "a", "f", "t", "N":
		if c != nil {
			return s.startEdit(m.loc, c, map[string]string{"a": "alias", "f": "folder", "t": "tags", "N": "note"}[k.String()])
		}
	case "h":
		if c != nil {
			hide := !c.Hidden
			done := m.loc.Tf("shown: %s", c.Name)
			if hide {
				done = m.loc.Tf("hidden: %s", c.Name)
			}
			return s.save(m, c, vault.Pref{Hidden: &hide}, done)
		}
	case "v":
		if c != nil {
			return s.save(m, c, vault.Pref{Reviewed: true}, m.loc.Tf("reviewed: %s", c.Name))
		}
	}
	return nil
}

// setView shows view i (wrapping round), keeping the selection if it is in it.
func (s *contactsScreen) setView(m *uiModel, i int) tea.Cmd {
	s.viewAt = (i + len(contactViews)) % len(contactViews)
	s.applyFilter()
	return s.loadDetail(m)
}

func (s *contactsScreen) searchKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "enter", "esc", "up", "down":
		if k.String() == "esc" {
			s.search.SetValue("")
			s.applyFilter()
		}
		s.search.Blur()
		s.searching = false
		return s.loadDetail(m)
	}
	var cmd tea.Cmd
	s.search, cmd = s.search.Update(k)
	s.applyFilter()
	return tea.Batch(cmd, s.loadDetail(m))
}

// startEdit opens the prompt for field of c, filled with its value; an
// empty alias starts from the upstream name, so it is one key to lock.
func (s *contactsScreen) startEdit(l loc, c *vault.Contact, field string) tea.Cmd {
	val := map[string]string{"alias": c.Alias, "folder": c.Folder, "tags": strings.Join(c.Tags, ", "), "note": c.Note}[field]
	if field == "alias" && val == "" {
		val = view.Or(c.Remark, view.Or(c.Nickname, c.UpstreamName))
	}
	s.editFor, s.folderAt = field, -1
	s.input.Prompt = editLabel(l, field) + ": "
	s.input.SetValue(val)
	s.input.CursorEnd()
	return s.input.Focus()
}

func (s *contactsScreen) editKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		s.input.Blur()
		s.editFor = ""
		return nil
	case "tab", "shift+tab":
		if s.editFor == "folder" && len(s.folders) > 0 {
			// Cycle through the vault's folders, nearest match first.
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
		msg := m.loc.Tf("%s saved for %s", editLabel(m.loc, field), c.Name)
		if field == "alias" || field == "folder" {
			msg = m.loc.Tf("%s saved for %s; exports follow on the next sync", editLabel(m.loc, field), c.Name)
		}
		return s.save(m, c, p, msg)
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(k)
	return cmd
}

// save stores p for c and reloads the list and c's card.
func (s *contactsScreen) save(m *uiModel, c *vault.Contact, p vault.Pref, done string) tea.Cmd {
	if err := m.v.SetPref(m.ctx, c.SourceID, c.Username, p); err != nil {
		m.setStatus(err.Error(), true)
		return nil
	}
	m.setStatus(done, false)
	s.selectKey, s.detail = contactKey{c.SourceID, c.Username}, nil
	if p.Folder != nil && *p.Folder != "" && !slices.Contains(s.folders, *p.Folder) {
		s.folders = append(s.folders, *p.Folder)
		slices.Sort(s.folders)
	}
	return s.open(m)
}

// contactScopes is the scope of the chats among cs (group-only speakers
// have no chat of their own). A chat missing from the map is in scope.
func contactScopes(ctx context.Context, v *vault.Vault, cs []vault.Contact) (map[vault.PrefID]vault.ChatScope, error) {
	var ids []vault.PrefID
	for i := range cs {
		if !cs[i].GroupOnly {
			ids = append(ids, vault.PrefID{SourceID: cs[i].SourceID, Chat: cs[i].Username})
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return v.ChatScopes(ctx, ids)
}

// chatScope is c's scope; ok is false for a group-only speaker, who has
// no chat to curate. A chat the scope view does not know is in scope.
func (s *contactsScreen) chatScope(c *vault.Contact) (sc vault.ChatScope, ok bool) {
	if c.GroupOnly {
		return sc, false
	}
	sc, known := s.scope[vault.PrefID{SourceID: c.SourceID, Chat: c.Username}]
	if !known {
		sc.InScope = true
	}
	return sc, true
}

// cold reports whether c's chat is in the cold archive: out of scope, its
// history kept in the vault.
func (s *contactsScreen) cold(c *vault.Contact) bool {
	sc, ok := s.chatScope(c)
	return ok && !sc.InScope
}

func (s *contactsScreen) isPicked(c *vault.Contact) bool {
	return s.picked[contactKey{c.SourceID, c.Username}]
}

// togglePick picks c, or drops it if picked.
func (s *contactsScreen) togglePick(c *vault.Contact) {
	k := contactKey{c.SourceID, c.Username}
	if s.picked[k] {
		delete(s.picked, k)
		return
	}
	if s.picked == nil {
		s.picked = map[contactKey]bool{}
	}
	s.picked[k] = true
}

// pickAll picks every listed contact, or drops the picks if all of them
// are picked already.
func (s *contactsScreen) pickAll() {
	all := len(s.shown) > 0
	for _, i := range s.shown {
		if !s.isPicked(&s.all[i]) {
			all = false
			break
		}
	}
	if all {
		s.picked = nil
		return
	}
	if s.picked == nil {
		s.picked = map[contactKey]bool{}
	}
	for _, i := range s.shown {
		s.picked[contactKey{s.all[i].SourceID, s.all[i].Username}] = true
	}
}

// prunePicks drops picks no longer listed, after a reload.
func (s *contactsScreen) prunePicks() {
	if len(s.picked) == 0 {
		return
	}
	listed := map[contactKey]bool{}
	for i := range s.all {
		listed[contactKey{s.all[i].SourceID, s.all[i].Username}] = true
	}
	for k := range s.picked {
		if !listed[k] {
			delete(s.picked, k)
		}
	}
}

// targets are the contacts i, x and c act on: the picked ones that are
// listed, else the one under the cursor.
func (s *contactsScreen) targets() []*vault.Contact {
	var out []*vault.Contact
	if len(s.picked) > 0 {
		for _, i := range s.shown {
			if c := &s.all[i]; s.isPicked(c) {
				out = append(out, c)
			}
		}
		return out
	}
	if c := s.selected(); c != nil {
		out = append(out, c)
	}
	return out
}

// mark sets the scope mark (vault.MarkInclude, vault.MarkExclude, or ""
// to clear it) on the target contacts' chats, then drops the picks and
// reloads. Group-only speakers have no chat of their own and are skipped.
func (s *contactsScreen) mark(m *uiModel, mark string) tea.Cmd {
	l := m.loc
	targets := s.targets()
	if len(targets) == 0 {
		return nil
	}
	bySource := map[int64][]string{}
	var sources []int64
	n, skipped := 0, 0
	for _, c := range targets {
		if c.GroupOnly {
			skipped++
			continue
		}
		if _, ok := bySource[c.SourceID]; !ok {
			sources = append(sources, c.SourceID)
		}
		bySource[c.SourceID] = append(bySource[c.SourceID], c.Username)
		n++
	}
	if n == 0 {
		m.setStatus(l.T("group-only speakers have no chat of their own: curate the groups they speak in"), false)
		return nil
	}
	for _, src := range sources {
		if err := m.v.MarkChats(m.ctx, src, mark, bySource[src]); err != nil {
			m.setStatus(err.Error(), true)
			return nil
		}
	}
	done := map[string]string{
		vault.MarkInclude: l.Tn(n, "included %d chat", "included %d chats", n),
		vault.MarkExclude: l.Tn(n, "excluded %d chat", "excluded %d chats", n),
		"":                l.Tn(n, "cleared %d chat", "cleared %d chats", n),
	}[mark]
	if skipped > 0 {
		done += l.Tf(" · %d group-only skipped", skipped)
	}
	if mark == vault.MarkExclude && !s.showCold {
		done += l.T(" · history kept; V shows paused chats")
	}
	m.setStatus(done, false)
	if c := s.selected(); c != nil {
		s.selectKey = contactKey{c.SourceID, c.Username}
	}
	s.picked, s.detail = nil, nil
	return s.open(m)
}
