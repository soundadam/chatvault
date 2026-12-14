package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Hint is one key in a help bar; the higher its rank, the sooner it is left
// out on a narrow screen.
type Hint struct {
	Text string
	Rank int
}

// FitHelp joins hints with " · ", leaving out the highest-ranked ones until
// the line fits in w cells, and truncating if even rank 0 does not.
func FitHelp(w int, hints ...Hint) string {
	top := 0
	for _, h := range hints {
		top = max(top, h.Rank)
	}
	for r := top; ; r-- {
		var keep []string
		for _, h := range hints {
			if h.Rank <= r {
				keep = append(keep, h.Text)
			}
		}
		s := strings.Join(keep, " · ")
		if ansi.StringWidth(s) <= w || r <= 0 {
			return ansi.Truncate(s, w, "…")
		}
	}
}

// Key is one row of the keyboard guide.
type Key struct{ Keys, What string }

// Section is a titled group of keys in the keyboard guide.
type Section struct {
	Title string
	Keys  []Key
}

// Modal draws the sections as a centered rounded box over bg, a screen w by
// h, dimming nothing: the box hides what is under it.
func Modal(t Theme, title string, sections []Section, footer string, bg string, w, h int) string {
	kw := 0
	for _, s := range sections {
		for _, k := range s.Keys {
			kw = max(kw, ansi.StringWidth(k.Keys))
		}
	}
	var lines []string
	for i, s := range sections {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, " "+Fg(t.Brand).Bold(true).Render(s.Title))
		for _, k := range s.Keys {
			// Wrap what a key does under itself when the screen is narrow.
			whatW := max(10, w-2-3-kw-2-1)
			for j, l := range strings.Split(ansi.Wrap(k.What, whatW, ""), "\n") {
				keys := Fit(k.Keys, kw)
				if j > 0 {
					keys = Fit("", kw)
				}
				lines = append(lines, "   "+Fg(t.Text).Bold(true).Render(keys)+"  "+Fg(t.Muted).Render(l))
			}
		}
	}
	lines = append(lines, "", " "+t.MutedStyle().Render(footer))

	bw := 4
	for _, l := range lines {
		bw = max(bw, ansi.StringWidth(l)+3)
	}
	bw = min(bw, w)
	bh := min(len(lines)+2, h)
	if bh < len(lines)+2 && bh >= 3 {
		// Too tall: keep the footer that says how to close it.
		keep := bh - 3
		lines = append(lines[:keep], lines[len(lines)-1])
	}
	box := Panel{Title: title, Lines: lines, Focused: true, Accent: t.ModalBorder}.Render(t, bw, bh)
	return Overlay(bg, box, w, h)
}

// Overlay draws box centered over bg, a screen w by h.
func Overlay(bg, box string, w, h int) string {
	bw, bh := lipgloss.Width(box), lipgloss.Height(box)
	x, y := max(0, (w-bw)/2), max(0, (h-bh)/2)
	c := lipgloss.NewCanvas(w, h)
	c.Compose(lipgloss.NewCompositor(lipgloss.NewLayer(bg), lipgloss.NewLayer(box).X(x).Y(y).Z(1)))
	return c.Render()
}
