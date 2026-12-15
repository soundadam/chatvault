package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Tab is one screen in the top navigation bar.
type Tab struct {
	Key  string // the key that switches to it, "1"
	Name string
}

// NavHeight is how many rows the navigation bar takes.
const NavHeight = 3

// Hit is a clickable span of one row: cells [X0, X1) are tab Tab.
type Hit struct {
	X0, X1 int
	Tab    int
}

// navLevel is one way of drawing the bar, from the fullest to the most
// compact: whether the brand and its version show, how inactive and active
// tabs are labelled, and whether chips are padded and spaced.
type navLevel struct {
	brand, version bool
	keys           bool // "1 Chats" rather than "Chats"
	keysOnly       bool // inactive tabs show only their key
	activeKey      bool // the active tab shows only its key too
	tight          bool // no padding around inactive keys, no gaps
}

var navLevels = []navLevel{
	{brand: true, version: true, keys: true},
	{brand: true, keys: true},
	{brand: true},
	{},
	{keysOnly: true},
	{keysOnly: true, tight: true},
	{keysOnly: true, activeKey: true, tight: true},
}

// navLayout is the brand text and tab chips of one level.
func navLayout(lv navLevel, brand, version string, tabs []Tab, active int) (head string, chips []string, gap string) {
	if lv.brand {
		head = brand
		if lv.version && version != "" {
			head += " " + version
		}
	}
	gap = " "
	if lv.tight {
		gap = ""
	}
	chips = make([]string, len(tabs))
	for i, tb := range tabs {
		l := tb.Name
		switch {
		case lv.keys:
			l = tb.Key + " " + tb.Name
		case lv.keysOnly && (i != active || lv.activeKey):
			l = tb.Key
		}
		if lv.tight && i != active {
			chips[i] = l
		} else {
			chips[i] = " " + l + " "
		}
	}
	return head, chips, gap
}

// navWidth is the cells a layout takes after the left border.
func navWidth(head string, chips []string, gap string) int {
	n := 1 // the leading space
	if head != "" {
		n += ansi.StringWidth(head) + 2
	}
	for i, c := range chips {
		n += ansi.StringWidth(c)
		if i < len(chips)-1 {
			n += ansi.StringWidth(gap)
		}
	}
	return n
}

// Nav draws the navigation bar w cells wide: the brand, its version and the
// tabs, the active one in its accent. It picks the fullest layout whose
// measured width fits: dropping the version first, then the tabs' keys,
// then the brand, and at last naming only the active tab, the others by
// key. It returns where each tab is on the middle row.
func Nav(t Theme, brand, version string, tabs []Tab, active, w int) (string, []Hit) {
	in := Inner(w)
	var head, gap string
	var chips []string
	for _, lv := range navLevels {
		head, chips, gap = navLayout(lv, brand, version, tabs, active)
		if navWidth(head, chips, gap) <= in {
			break
		}
	}

	var sb strings.Builder
	x := 1 // after the left border
	put := func(s string, st lipgloss.Style) {
		sb.WriteString(st.Render(s))
		x += ansi.StringWidth(s)
	}
	put(" ", lipgloss.NewStyle())
	if head != "" {
		put(head, Fg(t.Brand).Bold(true))
		put("  ", lipgloss.NewStyle())
	}
	var hits []Hit
	for i, chip := range chips {
		st := Fg(t.Muted)
		if i == active {
			st = lipgloss.NewStyle().Background(t.Accent(i)).Foreground(chipText(t)).Bold(true)
		}
		if x+ansi.StringWidth(chip) > in+1 {
			break // only on a bar too narrow for even the last layout
		}
		hits = append(hits, Hit{X0: x, X1: x + ansi.StringWidth(chip), Tab: i})
		put(chip, st)
		if i < len(chips)-1 && gap != "" && x < in+1 {
			put(gap, lipgloss.NewStyle())
		}
	}
	p := Panel{Lines: []string{sb.String()}}
	return p.Render(t, w, NavHeight), hits
}

// chipText is the active tab's text, dark on the accent.
func chipText(t Theme) color.Color {
	if t.Dark {
		return lipgloss.Color("#0D1117")
	}
	return lipgloss.Color("#FFFFFF")
}
