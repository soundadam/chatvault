package cli

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// headerLines is how many lines the Scope list has above its rows: the
// mode and the counts, then the notes (warnings, or in detailed hints the
// keys). The quiet view leaves out the third line when it has nothing to
// warn about. view, rows and mouse all count with it.
func (s *scopeScreen) headerLines(m *uiModel) int {
	if m.detailed || len(s.chats) == 0 || len(s.notes(m)) > 0 {
		return 3
	}
	return 2
}

// scopeTally counts the account's chats: in scope, marked, and kept in the
// vault though out of scope, with those chats' messages.
type scopeTally struct{ inScope, marked, kept, keptMsgs int }

func (s *scopeScreen) tally() scopeTally {
	var t scopeTally
	for i := range s.chats {
		c := &s.chats[i]
		if c.InScope {
			t.inScope++
		}
		if c.Mark != "" {
			t.marked++
		}
		if c.Kept() {
			t.kept++
			t.keptMsgs += c.Count
		}
	}
	return t
}

// notes are the warnings above the Scope list: nothing included, chats the
// next sync backfills, and out-of-scope messages the vault keeps. The
// quiet view says each in a few words.
func (s *scopeScreen) notes(m *uiModel) []string {
	l, t := m.loc, s.tally()
	var notes []string
	if s.mode() == vault.ScopeSelected && t.inScope == 0 {
		if m.detailed {
			notes = append(notes, l.T("nothing is included: sync stores no messages of this account"))
		} else {
			notes = append(notes, l.T("nothing included: no messages sync"))
		}
	}
	if s.backfill > 0 {
		if m.detailed {
			notes = append(notes, l.Tn(s.backfill, "next sync reads the account again to backfill %d chat",
				"next sync reads the account again to backfill %d chats", s.backfill))
		} else {
			notes = append(notes, l.Tf("backfill %d", s.backfill))
		}
	}
	if t.kept > 0 {
		if m.detailed {
			notes = append(notes, l.Tf("the vault keeps %s of %s (append-only)",
				l.Tn(t.keptMsgs, "%d message", "%d messages", t.keptMsgs), l.Tn(t.kept, "%d out-of-scope chat", "%d out-of-scope chats", t.kept)))
		} else {
			notes = append(notes, l.Tn(t.keptMsgs, "%d msg kept", "%d msgs kept", t.keptMsgs))
		}
	}
	return notes
}

// scopeScreen is selective sync, as `chatvault scope`: one account's chats
// with whether sync stores them, picked one or many at a time to include,
// exclude or clear, and the account's mode. The scope is per account, so
// with several accounts it shows the one A picks.
type scopeScreen struct {
	src      vault.Source
	sources  []vault.Source
	accounts int // how many accounts the vault has
	chats    []vault.ScopeChat
	backfill int   // chats the next sync reads the account again for
	shown    []int // indexes into chats that match the query
	cursor   int   // index into shown
	picked   map[string]bool
	loaded   bool
	err      error
	seq      int             // drops results of a load overtaken by another
	query    textinput.Model // / narrows the list by name or id
	typingQ  bool            // the query has the keys
}

type scopeLoadedMsg struct {
	seq      int
	src      vault.Source
	sources  []vault.Source
	accounts int
	chats    []vault.ScopeChat
	backfill int
	note     string // what a change did, for the status line
	err      error
}

func (s *scopeScreen) name(l loc) string       { return l.T("Scope") }
func (s *scopeScreen) typing(*uiModel) bool    { return s.typingQ }
func (s *scopeScreen) open(m *uiModel) tea.Cmd { return s.reload(m) }

// has reports whether the screen shows one account's scope.
func (s *scopeScreen) has() bool { return s.src.ID != 0 }

func (s *scopeScreen) reload(m *uiModel) tea.Cmd { return s.change(m, nil) }

// change runs fn on the shown account's scope, if any, and then reloads;
// fn's string is the status line.
func (s *scopeScreen) change(m *uiModel, fn func(context.Context, *vault.Vault, vault.Source) (string, error)) tea.Cmd {
	s.seq++
	seq, v, ctx, only := s.seq, m.v, m.ctx, m.acct.only
	return func() tea.Msg {
		r := scopeLoadedMsg{seq: seq}
		r.sources, r.err = v.Sources(ctx)
		if r.err != nil {
			return r
		}
		r.accounts = len(r.sources)
		for _, src := range r.sources {
			if src.ID == only || (only == 0 && len(r.sources) == 1) {
				r.src = src
			}
		}
		if r.src.ID == 0 {
			return r
		}
		if fn != nil {
			if r.note, r.err = fn(ctx, v, r.src); r.err != nil {
				return r
			}
		}
		if r.chats, r.err = v.ScopeChats(ctx, r.src.ID); r.err != nil {
			return r
		}
		r.backfill, r.err = v.PendingBackfill(ctx, r.src.ID)
		return r
	}
}

func (s *scopeScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	r, ok := msg.(scopeLoadedMsg)
	if !ok {
		return nil, false
	}
	if r.seq != s.seq {
		return nil, true
	}
	keep := ""
	if c := s.selected(); c != nil {
		keep = c.Chat.Chat
	}
	if r.src.ID != s.src.ID {
		s.picked = nil
	}
	s.src, s.sources, s.accounts, s.err, s.loaded = r.src, r.sources, r.accounts, r.err, true
	if r.err == nil {
		s.chats, s.backfill = r.chats, r.backfill
	}
	switch {
	case r.err != nil:
		m.setStatus(m.loc.Tf("scope: %s", r.err.Error()), true)
	case r.note != "":
		m.setStatus(r.note, false)
	}
	s.refilter(keep)
	return nil, true
}

// refilter lists the chats matching the query, keeping the cursor on chat
// keep if it is still listed.
func (s *scopeScreen) refilter(keep string) {
	q := strings.ToLower(strings.TrimSpace(s.query.Value()))
	s.shown, s.cursor = s.shown[:0], 0
	for i := range s.chats {
		c := &s.chats[i]
		if q != "" && !strings.Contains(strings.ToLower(c.Name()), q) && !strings.Contains(strings.ToLower(c.Chat.Chat), q) {
			continue
		}
		if c.Chat.Chat == keep {
			s.cursor = len(s.shown)
		}
		s.shown = append(s.shown, i)
	}
}

func (s *scopeScreen) selected() *vault.ScopeChat {
	if s.cursor < 0 || s.cursor >= len(s.shown) {
		return nil
	}
	return &s.chats[s.shown[s.cursor]]
}

// targets are the picked chats, or with none picked the one under the
// cursor.
func (s *scopeScreen) targets() []string {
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

func (s *scopeScreen) togglePick(id string) {
	if s.picked == nil {
		s.picked = map[string]bool{}
	}
	if s.picked[id] {
		delete(s.picked, id)
	} else {
		s.picked[id] = true
	}
}

// mark sets mark on the target chats, then drops the picks.
func (s *scopeScreen) mark(m *uiModel, mark string) tea.Cmd {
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

// toggleMode switches the account between modes all and selected.
func (s *scopeScreen) toggleMode(m *uiModel) tea.Cmd {
	if !s.has() {
		return nil
	}
	mode := vault.ScopeSelected
	if s.mode() == vault.ScopeSelected {
		mode = vault.ScopeAll
	}
	l := m.loc
	return s.change(m, func(ctx context.Context, v *vault.Vault, src vault.Source) (string, error) {
		if err := v.SetScopeMode(ctx, src.ID, mode); err != nil {
			return "", err
		}
		return scopeNote(l, ctx, v, src, l.Tf("mode %s", scopeModeName(l, mode)), nil)
	})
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
// every configured one), no messages, as `chatvault sync --catalog`.
func (s *scopeScreen) syncCatalog(m *uiModel) tea.Cmd {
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

func (s *scopeScreen) mode() string {
	if len(s.chats) > 0 {
		return s.chats[0].Mode
	}
	return vault.ScopeAll
}

func (s *scopeScreen) rows(m *uiModel) int {
	return max(1, tui.InnerRows(m.bodyHeight())-s.headerLines(m))
}

func (s *scopeScreen) off(m *uiModel) int { return max(0, s.cursor-s.rows(m)+1) }

func (s *scopeScreen) queryKey(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "enter", "up", "down", "tab":
		s.typingQ = false
		s.query.Blur()
		return nil
	case "esc":
		s.typingQ = false
		s.query.Blur()
		s.query.SetValue("")
		s.refilter("")
		return nil
	}
	keep := ""
	if c := s.selected(); c != nil {
		keep = c.Chat.Chat
	}
	var cmd tea.Cmd
	s.query, cmd = s.query.Update(k)
	s.refilter(keep)
	return cmd
}

func (s *scopeScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	if s.typingQ {
		return s.queryKey(m, k)
	}
	page := max(1, s.rows(m)-1)
	last := len(s.shown) - 1
	switch k.String() {
	case "q":
		return m.quit()
	case "/":
		if s.query.Prompt == "" {
			s.query = newInput("/ ", m.loc.T("name or id"))
		}
		s.typingQ = true
		return s.query.Focus()
	case "esc":
		switch {
		case len(s.picked) > 0:
			s.picked = nil
		case s.query.Value() != "":
			s.query.SetValue("")
			s.refilter("")
		}
	case "up", "k":
		s.cursor = max(0, s.cursor-1)
	case "down", "j":
		s.cursor = max(0, min(last, s.cursor+1))
	case "pgup", "ctrl+b":
		s.cursor = max(0, s.cursor-page)
	case "pgdown", "ctrl+f":
		s.cursor = max(0, min(last, s.cursor+page))
	case "home", "g":
		s.cursor = 0
	case "end", "G":
		s.cursor = max(0, last)
	case "space", "enter":
		if c := s.selected(); c != nil {
			s.togglePick(c.Chat.Chat)
			s.cursor = max(0, min(last, s.cursor+1))
		}
	case "a":
		// Pick every listed chat, or drop the picks if all are picked.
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
	case "i":
		return s.mark(m, vault.MarkInclude)
	case "x":
		return s.mark(m, vault.MarkExclude)
	case "c":
		return s.mark(m, "")
	case "m":
		return s.toggleMode(m)
	case "C":
		return s.syncCatalog(m)
	case "r":
		return s.reload(m)
	}
	return nil
}

func (s *scopeScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	if e.wheel != 0 {
		s.cursor = max(0, min(len(s.shown)-1, s.cursor+e.wheel*3))
		return nil
	}
	row := e.y - 1 - s.headerLines(m) // the border and the header lines
	if i := s.off(m) + row; row >= 0 && i < len(s.shown) {
		if i == s.cursor {
			return s.key(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		}
		s.cursor = i
	}
	return nil
}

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

// scopeMarkName is a chat's mark, "-" for none.
func scopeMarkName(l loc, mark string) string {
	switch mark {
	case vault.MarkInclude:
		return l.T("include")
	case vault.MarkExclude:
		return l.T("exclude")
	case "":
		return "-"
	}
	return mark
}

// scopeStatus is the theme status a chat's state is drawn in: in green,
// a backfill to come in yellow, out muted.
var scopeStatus = map[string]string{"in": "ok", "backfill": "warn"}

func (s *scopeScreen) view(m *uiModel, w, h int) string {
	th, l := m.theme, m.loc
	in := tui.Inner(w)
	title := l.T("Scope")
	if s.has() && s.accounts > 1 {
		title += " · " + sourceLabel(s.sources, s.src.ID)
	}
	p := tui.Panel{Title: title, Focused: true, Accent: th.Accent(scrScope)}
	muted := func(t string) string { return " " + th.MutedStyle().Render(t) }
	wrapped := func(t string) []string {
		var out []string
		for _, x := range tui.Wrap(t, max(10, in-2)) {
			out = append(out, muted(x))
		}
		return out
	}
	switch {
	case s.err != nil && !s.has():
		p.Lines = []string{" " + th.ErrStyle().Render(s.err.Error())}
		return p.Render(th, w, h)
	case !s.loaded:
		p.Lines = []string{muted(l.T("loading…"))}
		return p.Render(th, w, h)
	case s.accounts == 0:
		p.Lines = append(append(wrapped(l.T("The vault has no account yet.")), ""),
			wrapped(l.T("C stores the contacts and chat list of every configured account, no messages, so you can choose the chats to sync before the first sync."))...)
		return p.Render(th, w, h)
	case !s.has():
		p.Lines = append(append(wrapped(l.Tf("The scope is per account and the vault has %d.", s.accounts)), ""),
			wrapped(l.T("A picks the account to show."))...)
		return p.Render(th, w, h)
	}

	mode := s.mode()
	what := map[string]string{
		vault.ScopeAll:      l.T("sync stores every chat but the excluded ones"),
		vault.ScopeSelected: l.T("sync stores only the included chats"),
	}[mode]
	t := s.tally()
	badge := " " + th.Title(scrScope).Render(l.Tf("mode %s", scopeModeName(l, mode)))
	if m.detailed {
		badge += th.MutedStyle().Render(" · " + what + l.T(" · m switches"))
	}
	p.Lines = append(p.Lines, badge)
	counts := l.Tf("%d known · %d in scope · %d marked", len(s.chats), t.inScope, t.marked)
	if len(s.picked) > 0 {
		counts += l.Tf(" · %d picked", len(s.picked))
	}
	if s.typingQ || s.query.Value() != "" {
		p.Lines = append(p.Lines, " "+s.query.View()+"  "+th.MutedStyle().Render(counts))
	} else {
		p.Lines = append(p.Lines, muted(counts))
	}
	switch notes := s.notes(m); {
	case len(notes) > 0:
		p.Lines = append(p.Lines, " "+th.WarnStyle().Render(strings.Join(notes, " · ")))
	case len(s.chats) == 0:
		p.Lines = append(p.Lines, muted(l.T("No chat known yet: C stores the chat list, no messages.")))
	case m.detailed:
		p.Lines = append(p.Lines, muted(l.T("space picks · i include · x exclude · c clear")))
	}

	for i, end := s.off(m), s.off(m)+s.rows(m); i < len(s.shown) && i < end; i++ {
		c := &s.chats[s.shown[i]]
		box := "  "
		if s.picked[c.Chat.Chat] {
			box = "● "
		}
		name := c.Name()
		if name != c.Chat.Chat && in >= 60 {
			name += " (" + c.Chat.Chat + ")"
		}
		state := scopeState(c)
		stateW := 8
		if l.zh() {
			stateW = 11 // "范围外·保留" is 11 cells
		}
		right := tui.Fit(scopeStateName(l, state), stateW) + " " + tui.Fit(scopeMarkName(l, c.Mark), 7) + " " + l.Tf("%7d msgs ", c.Count)
		if in < 50 {
			right = scopeStateName(l, state) + " "
		}
		p.Lines = append(p.Lines, tui.Row(th, box+name, right, in, i == s.cursor, th.Status(scopeStatus[state])))
	}
	if len(s.shown) > s.rows(m) {
		p.Info = fmt.Sprintf("%d/%d", s.cursor+1, len(s.shown))
	}
	return p.Render(th, w, h)
}

func (s *scopeScreen) help(m *uiModel) []tui.Hint {
	l := m.loc
	if s.typingQ {
		return []tui.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc clear"), Rank: 0}}
	}
	return []tui.Hint{{Text: l.T("↑↓ move"), Rank: 0}, {Text: l.T("space pick"), Rank: 0}, {Text: l.T("i include"), Rank: 0},
		{Text: l.T("x exclude"), Rank: 0}, {Text: l.T("c clear"), Rank: 1}, {Text: l.T("m mode"), Rank: 1}, {Text: l.T("a pick all"), Rank: 3},
		{Text: l.T("C chat list"), Rank: 2}, {Text: l.T("/ filter"), Rank: 2}, {Text: m.quitHint(), Rank: 0}}
}

func (s *scopeScreen) guide(l loc) tui.Section {
	return tui.Section{Title: l.T("Scope (selective sync)"), Keys: []tui.Key{
		{Keys: "↑↓ j k", What: l.T("move through the account's chats, newest first")},
		{Keys: "space / enter", What: l.T("pick a chat (or click it); a picks every listed chat")},
		{Keys: "i x c", What: l.T("include, exclude or clear the picked chats (or the one under the cursor)")},
		{Keys: "m", What: l.T("switch the mode: all (every chat but the excluded) or selected (only the included)")},
		{Keys: "C", What: l.T("sync the contacts and chat list only, no messages (sync --catalog)")},
		{Keys: "/", What: l.T("filter by name or id (esc clears)")},
		{Keys: "esc", What: l.T("drop the picks")},
		{Keys: "r", What: l.T("reload")},
		{Keys: "", What: l.T("Excluding keeps what the vault has (it only grows); including again backfills on the next sync.")},
	}}
}
