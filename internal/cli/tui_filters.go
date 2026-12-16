package cli

import (
	"fmt"
	"image/color"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// kindFilter is a list screen's quick filter: which kinds show, whether
// hidden rows do, and an optional minimum message count. It is drawn as a
// row of pills; F focuses it, space toggles the pill under the cursor and a
// click toggles the pill clicked. Nothing in it is hardcoded away: every
// kind starts shown, and the user's choice is saved (d) to ui_prefs under
// key only when asked.
type kindFilter struct {
	key    string            // ui_prefs key
	kinds  []string          // in pill order
	labels map[string]string // display names where they differ from the kind
	short  map[string]string // narrow display names

	off       map[string]bool // kinds left out
	hidden    bool            // show rows the user hid
	defHidden bool            // hidden when nothing is saved
	min       int             // leave out rows with fewer messages; 0 keeps all

	saved    vault.ViewFilter // the default in ui_prefs, for u
	hasSaved bool
	applied  bool // the saved default has been applied once

	focus bool // the pills have the keys
	at    int  // the pill under the cursor
}

// minSteps are the minimum message counts the size pill cycles through.
var minSteps = []int{0, 2, 5, 20}

var kindShort = map[string]string{"direct": "dir", "group": "grp", "official": "off", "openim": "oim",
	"other": "oth", "member": "g-o"}

// kindName is a chat kind as the screen names it: the kind itself in
// English, as the vault and the command line spell it.
func kindName(l loc, k string) string {
	if !l.zh() {
		return k
	}
	switch k {
	case "direct":
		return l.T("direct")
	case "group":
		return l.T("group")
	case "official":
		return l.T("official")
	case "openim":
		return l.T("openim")
	case "other":
		return l.T("other")
	case "member", "group-only":
		return l.T("group-only")
	}
	return k
}

// kindShortName is kindName for a narrow pill row.
func kindShortName(l loc, k string) string {
	if !l.zh() {
		return or(kindShort[k], k)
	}
	switch k {
	case "member":
		return l.T("g-o")
	case "official":
		return l.T("off")
	case "openim":
		return l.T("oim")
	}
	return kindName(l, k)
}

func newChatsFilter() kindFilter {
	return kindFilter{key: vault.ViewChats, kinds: chatKinds, short: kindShort}
}

// newContactsFilter shows hidden contacts by default, as the Contacts
// screen always has (marked "(hidden)"), so triage can find them.
func newContactsFilter() kindFilter {
	return kindFilter{key: vault.ViewContacts, kinds: append(slices.Clone(chatKinds), "member"),
		labels: map[string]string{"member": "group-only"}, short: kindShort, hidden: true, defHidden: true}
}

func (f *kindFilter) label(l loc, k string) string {
	if lb, ok := f.labels[k]; ok {
		return kindName(l, lb)
	}
	return kindName(l, k)
}

// pills is how many pills there are: the kinds, hidden and size.
func (f *kindFilter) pills() int { return len(f.kinds) + 2 }

// allows reports whether a row of kind, hidden or not, with count messages
// passes. A kind the filter does not list counts as other.
func (f *kindFilter) allows(kind string, hidden bool, count int) bool {
	if !slices.Contains(f.kinds, kind) {
		kind = "other"
	}
	return !f.off[kind] && (!hidden || f.hidden) && (f.min == 0 || count >= f.min)
}

// active reports whether the filter leaves anything out that the screen
// would show with nothing chosen.
func (f *kindFilter) active() bool {
	return len(f.off) > 0 || f.hidden != f.defHidden || f.min > 0
}

// summary names what the filter keeps, for the panel title: the kinds when
// some are off, then hidden and size when they differ from the default.
func (f *kindFilter) summary(l loc) string {
	var parts []string
	if len(f.off) > 0 {
		// Name the smaller side: "direct,group" or "no official,openim".
		var on, off []string
		for _, k := range f.kinds {
			if f.off[k] {
				off = append(off, f.label(l, k))
			} else {
				on = append(on, f.label(l, k))
			}
		}
		switch {
		case len(on) == 0:
			parts = append(parts, l.T("no kinds"))
		case len(off) < len(on):
			parts = append(parts, l.Tf("no %s", strings.Join(off, ",")))
		default:
			parts = append(parts, strings.Join(on, ","))
		}
	}
	if f.hidden != f.defHidden {
		if f.hidden {
			parts = append(parts, l.T("+hidden"))
		} else {
			parts = append(parts, l.T("no hidden"))
		}
	}
	if f.min > 0 {
		parts = append(parts, l.Tf("≥%d msgs", f.min))
	}
	return or(strings.Join(parts, " · "), l.T("all"))
}

// toggle flips pill i: a kind on or off, hidden rows shown or not, or the
// next minimum size.
func (f *kindFilter) toggle(i int) {
	switch {
	case i < len(f.kinds):
		k := f.kinds[i]
		if f.off == nil {
			f.off = map[string]bool{}
		}
		if f.off[k] {
			delete(f.off, k)
		} else {
			f.off[k] = true
		}
	case i == len(f.kinds):
		f.hidden = !f.hidden
	default:
		f.min = minSteps[(slices.Index(minSteps, f.min)+1)%len(minSteps)]
	}
}

// only shows kind pill i alone.
func (f *kindFilter) only(i int) {
	if i >= len(f.kinds) {
		return
	}
	f.off = map[string]bool{}
	for j, k := range f.kinds {
		if j != i {
			f.off[k] = true
		}
	}
}

// reset shows everything the screen shows with nothing chosen.
func (f *kindFilter) reset() { f.off, f.hidden, f.min = nil, f.defHidden, 0 }

func (f *kindFilter) toPref() vault.ViewFilter {
	p := vault.ViewFilter{MinMessages: f.min}
	for k := range f.off {
		p.Off = append(p.Off, k)
	}
	if f.hidden != f.defHidden {
		h := f.hidden
		p.Hidden = &h
	}
	return p.Normalize()
}

func (f *kindFilter) fromPref(p vault.ViewFilter) {
	f.reset()
	for _, k := range p.Off {
		if f.off == nil {
			f.off = map[string]bool{}
		}
		f.off[k] = true
	}
	if p.Hidden != nil {
		f.hidden = *p.Hidden
	}
	f.min = max(0, p.MinMessages)
}

// loadedPref takes the default read from the vault; the first one read is
// applied, later ones only remembered for u.
func (f *kindFilter) loadedPref(p vault.ViewFilter, ok bool) {
	f.saved, f.hasSaved = p, ok
	if !f.applied {
		f.applied = true
		if ok {
			f.fromPref(p)
		}
	}
}

// handleKey handles a key while the pills have the keys. It reports whether the
// filter changed, so the list is filtered again.
func (f *kindFilter) handleKey(m *uiModel, k string) bool {
	l := m.loc
	n := f.pills()
	switch k {
	case "esc", "enter", "F", "q":
		f.focus = false
	case "left", "h", "shift+tab":
		f.at = (f.at - 1 + n) % n
	case "right", "l", "tab":
		f.at = (f.at + 1) % n
	case "home", "g":
		f.at = 0
	case "end", "G":
		f.at = n - 1
	case "space", "x":
		f.toggle(f.at)
		return true
	case "o":
		f.only(f.at)
		return true
	case "a":
		f.reset()
		m.setStatus(l.T("showing all; d saves it as the default"), false)
		return true
	case "u":
		if f.hasSaved {
			f.fromPref(f.saved)
			m.setStatus(l.T("back to the saved default"), false)
		} else {
			f.reset()
			m.setStatus(l.T("no saved default: showing all"), false)
		}
		return true
	case "d":
		p := f.toPref()
		if err := m.v.SaveViewFilter(m.ctx, f.key, p); err != nil {
			m.setStatus(err.Error(), true)
			return false
		}
		f.saved, f.hasSaved = p, true
		m.setStatus(l.Tf("saved as the default view: %s", f.summary(l)), false)
	}
	return false
}

// click toggles the pill at x of the pill row, reporting whether one was hit.
func (f *kindFilter) click(l loc, th tui.Theme, w, x int) bool {
	_, hits := f.render(l, th, w, nil)
	for _, h := range hits {
		if x >= h.X0 && x < h.X1 {
			f.at = h.Tab
			f.toggle(h.Tab)
			return true
		}
	}
	return false
}

// pillText is pill i's text, long or short.
func (f *kindFilter) pillText(l loc, i int, short bool) string {
	mark := func(on bool) string { return map[bool]string{true: "●", false: "○"}[on] }
	switch {
	case i < len(f.kinds):
		k := f.kinds[i]
		name := f.label(l, k)
		if short {
			name = kindShortName(l, k)
		}
		return mark(!f.off[k]) + name
	case i == len(f.kinds):
		if short {
			return mark(f.hidden) + l.T("hid")
		}
		return mark(f.hidden) + l.T("hidden")
	}
	switch {
	case f.min == 0 && short:
		return l.T("any")
	case f.min == 0:
		return l.T("any size")
	case short:
		return fmt.Sprintf("≥%d", f.min)
	}
	return l.Tf("≥%d msgs", f.min)
}

// render draws the pills in w cells and says where each is, from x 0 of the
// row; accent colours the shown kinds.
func (f *kindFilter) render(l loc, th tui.Theme, w int, accent color.Color) (string, []tui.Hit) {
	short := false
	width := func() int {
		n := 1
		for i := range f.pills() {
			n += ansi.StringWidth(f.pillText(l, i, short)) + 1
		}
		return n
	}
	if width() > w {
		short = true
	}
	on := th.MutedStyle()
	if accent != nil {
		on = tui.Fg(accent)
	}
	var b strings.Builder
	var hits []tui.Hit
	b.WriteString(" ")
	x := 1
	for i := range f.pills() {
		t := f.pillText(l, i, short)
		st := on
		switch {
		case f.focus && i == f.at:
			st = th.Selected()
		case i < len(f.kinds) && f.off[f.kinds[i]], i == len(f.kinds) && !f.hidden, i > len(f.kinds) && f.min == 0:
			st = th.MutedStyle()
		}
		hits = append(hits, tui.Hit{X0: x, X1: x + ansi.StringWidth(t), Tab: i})
		b.WriteString(st.Render(t) + " ")
		x += ansi.StringWidth(t) + 1
	}
	return b.String(), hits
}

// help is the hints while the pills have the keys.
func (f *kindFilter) help(l loc) []tui.Hint {
	return []tui.Hint{{Text: l.T("←→ move"), Rank: 0}, {Text: l.T("space toggle"), Rank: 0}, {Text: l.T("o only"), Rank: 2},
		{Text: l.T("a all"), Rank: 1}, {Text: l.T("d save default"), Rank: 1}, {Text: l.T("u saved"), Rank: 3}, {Text: l.T("esc done"), Rank: 0}}
}

// filterGuide is the keyboard guide's lines for the pills.
func filterGuide(l loc) []tui.Key {
	return []tui.Key{
		{Keys: "F", What: l.T("filter pills: ←→ move, space toggle, o only this kind")},
		{Keys: l.T("F then a / d / u"), What: l.T("show all / save as the default view / back to the saved default")},
	}
}

// queryTerms splits a search into lowercase words; every one must match.
func queryTerms(q string) []string { return strings.Fields(strings.ToLower(q)) }

// haystack is fields lowercased and joined so no term matches across two.
func haystack(fields ...string) string { return strings.ToLower(strings.Join(fields, "\x00")) }

// termsMatch reports whether every term is in hay.
func termsMatch(hay string, terms []string) bool {
	for _, t := range terms {
		if !strings.Contains(hay, t) {
			return false
		}
	}
	return true
}

// chatHaystack is what / in Chats searches: the shown name, the upstream
// name, alias, folder, username, the names the contact went by before and
// its tags, each as "#tag" so "/ #work" and "/ work" both find it.
func chatHaystack(c *vault.Chat, earlier []string, tags ...string) string {
	fields := append([]string{c.Name(), c.ContactName, c.Alias, c.Folder, c.Chat}, earlier...)
	for _, t := range tags {
		fields = append(fields, "#"+t)
	}
	return haystack(fields...)
}

// chatView is the Chats list's filter state: the pills, per chat the
// lowercased text / searches, and the curation the list shows and acts on.
type chatView struct {
	kindFilter
	hay []string // parallel to uiModel.chats

	// showCold lists the cold archive too: chats out of the active curated
	// set (v_chat_scope.in_scope = 0) whose history stays in the vault. Off,
	// the default, Chats shows what sync, the TUI and MCP keep current.
	showCold bool
	// curated is the active curated set (v.CuratedChatKeys); nil when it
	// could not be read, and then nothing counts as cold.
	curated map[vault.PrefID]bool
	tags    map[vault.PrefID][]string // chat_prefs.tags
	picked  map[vault.PrefID]bool     // the chats ticked with space / ctrl+a
	coldOut int                       // cold chats the list leaves out
}

// cold reports whether c is in the cold archive: v_chat_scope lists every
// chats row, so one with messages that is not in the curated set is out of
// scope with its history kept.
func (v *chatView) cold(c *vault.Chat) bool {
	return v.curated != nil && !v.curated[chatKey(c)]
}

// isPicked reports whether c is ticked.
func (v *chatView) isPicked(c *vault.Chat) bool { return v.picked[chatKey(c)] }

// pick ticks c, or unticks it when on is false.
func (v *chatView) pick(c *vault.Chat, on bool) {
	if !on {
		delete(v.picked, chatKey(c))
		return
	}
	if v.picked == nil {
		v.picked = map[vault.PrefID]bool{}
	}
	v.picked[chatKey(c)] = true
}

// chatKey is c's chat_prefs / scope key.
func chatKey(c *vault.Chat) vault.PrefID { return vault.PrefID{SourceID: c.SourceID, Chat: c.Chat} }
