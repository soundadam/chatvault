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

// Nav draws the navigation bar w cells wide: the brand, the version when
// there is room, and the tabs, the active one in its accent. Under 88 cells
// the tabs lose their keys, under 45 only the active one keeps its name and
// the others show their key. It returns where each tab is on the middle row.
func Nav(t Theme, brand, version string, tabs []Tab, active, w int) (string, []Hit) {
	in := Inner(w)
	labels := make([]string, len(tabs))
	for i, tb := range tabs {
		switch {
		case w >= 88:
			labels[i] = tb.Key + " " + tb.Name
		case w >= 45 || i == active:
			labels[i] = tb.Name
		default:
			labels[i] = tb.Key
		}
	}
	head := brand
	if version != "" && w >= 72 {
		head += " " + version
	}
	if w < 45 {
		head = ""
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
	for i, l := range labels {
		chip := " " + l + " "
		st := Fg(t.Muted)
		if i == active {
			st = lipgloss.NewStyle().Background(t.Accent(i)).Foreground(chipText(t)).Bold(true)
		}
		if x+ansi.StringWidth(chip) > in+1 {
			break
		}
		hits = append(hits, Hit{X0: x, X1: x + ansi.StringWidth(chip), Tab: i})
		put(chip, st)
		if i < len(labels)-1 && x < in+1 {
			put(" ", lipgloss.NewStyle())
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
