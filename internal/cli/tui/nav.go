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

// Hit is a clickable span of one row: cells [X0, X1) are tab Tab, or one
// of the bar's extras (HitLang, HitBadge).
type Hit struct {
	X0, X1 int
	Tab    int
}

// The extras a Hit can name instead of a tab.
const (
	HitLang  = -1 // the language chip
	HitBadge = -2 // the badge, as DEMO
)

// NavBar is what the navigation bar shows besides the tabs.
type NavBar struct {
	Brand, Version string
	// Badge is a mode the user must never lose sight of, as DEMO: drawn
	// after the brand on every layout that has room for anything.
	Badge string
	// Lang is the language chip at the right, as "L 中文": the first thing
	// to go when the bar is short of room.
	Lang string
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
func navWidth(head, badge, lang string, chips []string, gap string) int {
	n := 1 // the leading space
	if head != "" {
		n += ansi.StringWidth(head) + 2
	}
	if badge != "" {
		n += ansi.StringWidth(badge) + 2 + 1
	}
	for i, c := range chips {
		n += ansi.StringWidth(c)
		if i < len(chips)-1 {
			n += ansi.StringWidth(gap)
		}
	}
	if lang != "" {
		n += 1 + ansi.StringWidth(lang) + 2
	}
	return n
}

// Nav draws the navigation bar w cells wide with no badge or language chip;
// see NavWith.
func Nav(t Theme, brand, version string, tabs []Tab, active, w int) (string, []Hit) {
	return NavWith(t, NavBar{Brand: brand, Version: version}, tabs, active, w)
}

// NavWith draws the navigation bar w cells wide: the brand, its version,
// the badge and the tabs, the active one in its accent, and the language
// chip at the right. It picks the fullest layout whose measured width fits,
// trying each level first with the language chip and then without, so the
// chip goes first, then the version, then the tabs' keys, then the brand,
// and at last every tab name but the active one; the badge stays. It
// returns where each tab and extra is on the middle row.
func NavWith(t Theme, bar NavBar, tabs []Tab, active, w int) (string, []Hit) {
	in := Inner(w)
	var head, gap, lang string
	var chips []string
	badge := bar.Badge
	fit := false
	langs := []string{""}
	if bar.Lang != "" {
		langs = []string{bar.Lang, ""}
	}
	for _, lv := range navLevels {
		for _, l := range langs {
			head, chips, gap = navLayout(lv, bar.Brand, bar.Version, tabs, active)
			lang = l
			if navWidth(head, badge, lang, chips, gap) <= in {
				fit = true
				break
			}
		}
		if fit {
			break
		}
	}
	if !fit && badge != "" && navWidth(head, "", "", chips, gap) <= in {
		badge = "" // a bar too narrow for the badge and every tab key
	}

	var sb strings.Builder
	x := 1 // after the left border
	put := func(s string, st lipgloss.Style) {
		sb.WriteString(st.Render(s))
		x += ansi.StringWidth(s)
	}
	var hits []Hit
	put(" ", lipgloss.NewStyle())
	if head != "" {
		put(head, Fg(t.Brand).Bold(true))
		put("  ", lipgloss.NewStyle())
	}
	if badge != "" && x+ansi.StringWidth(badge)+2 <= in+1 {
		hits = append(hits, Hit{X0: x, X1: x + ansi.StringWidth(badge) + 2, Tab: HitBadge})
		put(" "+badge+" ", lipgloss.NewStyle().Background(t.Warn).Foreground(chipText(t)).Bold(true))
		put(" ", lipgloss.NewStyle())
	}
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
	if lang != "" {
		lw := ansi.StringWidth(lang) + 2
		if pad := in + 1 - x - lw; pad >= 1 {
			put(strings.Repeat(" ", pad), lipgloss.NewStyle())
			hits = append(hits, Hit{X0: x, X1: x + lw, Tab: HitLang})
			put(" "+lang+" ", Fg(t.Muted).Underline(true))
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
