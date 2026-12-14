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

func newChatsFilter() kindFilter {
	return kindFilter{key: vault.ViewChats, kinds: chatKinds, short: kindShort}
}

// newContactsFilter shows hidden contacts by default, as the Contacts
// screen always has (marked "(hidden)"), so triage can find them.
func newContactsFilter() kindFilter {
	return kindFilter{key: vault.ViewContacts, kinds: append(slices.Clone(chatKinds), "member"),
		labels: map[string]string{"member": "group-only"}, short: kindShort, hidden: true, defHidden: true}
}

func (f *kindFilter) label(k string) string {
	if l, ok := f.labels[k]; ok {
		return l
	}
	return k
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
func (f *kindFilter) summary() string {
	var parts []string
	if len(f.off) > 0 {
		// Name the smaller side: "direct,group" or "no official,openim".
		var on, off []string
		for _, k := range f.kinds {
			if f.off[k] {
				off = append(off, f.label(k))
			} else {
				on = append(on, f.label(k))
			}
		}
		switch {
		case len(on) == 0:
			parts = append(parts, "no kinds")
		case len(off) < len(on):
			parts = append(parts, "no "+strings.Join(off, ","))
		default:
			parts = append(parts, strings.Join(on, ","))
		}
	}
	if f.hidden != f.defHidden {
		parts = append(parts, map[bool]string{true: "+hidden", false: "no hidden"}[f.hidden])
	}
	if f.min > 0 {
		parts = append(parts, fmt.Sprintf("≥%d msgs", f.min))
	}
	return or(strings.Join(parts, " · "), "all")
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
		m.setStatus("showing all; d saves it as the default", false)
		return true
	case "u":
		if f.hasSaved {
			f.fromPref(f.saved)
			m.setStatus("back to the saved default", false)
		} else {
			f.reset()
			m.setStatus("no saved default: showing all", false)
		}
		return true
	case "d":
		p := f.toPref()
		if err := m.v.SaveViewFilter(m.ctx, f.key, p); err != nil {
			m.setStatus(err.Error(), true)
			return false
		}
		f.saved, f.hasSaved = p, true
		m.setStatus("saved as the default view: "+f.summary(), false)
	}
	return false
}

// click toggles the pill at x of the pill row, reporting whether one was hit.
func (f *kindFilter) click(th tui.Theme, w, x int) bool {
	_, hits := f.render(th, w, nil)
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
func (f *kindFilter) pillText(i int, short bool) string {
	mark := func(on bool) string { return map[bool]string{true: "●", false: "○"}[on] }
	switch {
	case i < len(f.kinds):
		k := f.kinds[i]
		l := f.label(k)
		if short {
			l = or(f.short[k], l)
		}
		return mark(!f.off[k]) + l
	case i == len(f.kinds):
		return mark(f.hidden) + map[bool]string{false: "hidden", true: "hid"}[short]
	}
	if f.min == 0 {
		return map[bool]string{false: "any size", true: "any"}[short]
	}
	return fmt.Sprintf("≥%d", f.min) + map[bool]string{false: " msgs", true: ""}[short]
}

// render draws the pills in w cells and says where each is, from x 0 of the
// row; accent colours the shown kinds.
func (f *kindFilter) render(th tui.Theme, w int, accent color.Color) (string, []tui.Hit) {
	short := false
	width := func() int {
		n := 1
		for i := range f.pills() {
			n += ansi.StringWidth(f.pillText(i, short)) + 1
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
		t := f.pillText(i, short)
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
func (f *kindFilter) help() []tui.Hint {
	return []tui.Hint{{Text: "←→ move", Rank: 0}, {Text: "space toggle", Rank: 0}, {Text: "o only", Rank: 2},
		{Text: "a all", Rank: 1}, {Text: "d save default", Rank: 1}, {Text: "u saved", Rank: 3}, {Text: "esc done", Rank: 0}}
}

// filterGuide is the keyboard guide's lines for the pills.
var filterGuide = []tui.Key{
	{Keys: "F", What: "filter pills: ←→ move, space toggle, o only this kind"},
	{Keys: "F then a / d / u", What: "show all / save as the default view / back to the saved default"},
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
// name, alias, folder, username and the names the contact went by before.
func chatHaystack(c *vault.Chat, earlier []string) string {
	return haystack(append([]string{c.Name(), c.ContactName, c.Alias, c.Folder, c.Chat}, earlier...)...)
}

// chatView is the Chats list's filter state: the pills, and per chat the
// lowercased text / searches.
type chatView struct {
	kindFilter
	hay []string // parallel to uiModel.chats
}
