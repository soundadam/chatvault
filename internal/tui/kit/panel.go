package kit

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Panel is a rounded box with a title set into its top border.
type Panel struct {
	Title   string // plain text
	Info    string // plain text at the right of the top border
	Lines   []string
	Focused bool
	Accent  color.Color
}

// Inner is the width a panel w cells wide leaves for its lines.
func Inner(w int) int { return max(0, w-2) }

// InnerRows is the number of lines a panel h rows high shows.
func InnerRows(h int) int { return max(0, h-2) }

// Render draws the panel exactly w cells wide and h rows high: lines past
// the bottom are dropped, missing ones left blank, each one cut or padded to
// the inner width.
func (p Panel) Render(t Theme, w, h int) string {
	if w < 4 || h < 2 {
		return strings.TrimSuffix(strings.Repeat(Fit("", w)+"\n", max(0, h)), "\n")
	}
	bc, tc := t.Border, t.Muted
	if p.Focused {
		bc, tc = p.Accent, p.Accent
		if bc == nil {
			bc, tc = t.Brand, t.Brand
		}
	}
	border := Fg(bc)
	b := lipgloss.RoundedBorder()
	in := Inner(w)

	// ╭─ Title ───── info ─╮
	title, info := "", ""
	if p.Title != "" && in >= 8 {
		title = " " + ansi.Truncate(p.Title, max(1, in-4), "…") + " "
	}
	if p.Info != "" && in-ansi.StringWidth(title) > 12 {
		info = " " + ansi.Truncate(p.Info, in-ansi.StringWidth(title)-5, "…") + " "
	}
	fill := max(0, in-1-ansi.StringWidth(title)-ansi.StringWidth(info)-1)
	ts := Fg(tc)
	if p.Focused {
		ts = ts.Bold(true)
	}
	var sb strings.Builder
	sb.WriteString(border.Render(b.TopLeft + b.Top))
	sb.WriteString(ts.Render(title))
	sb.WriteString(border.Render(strings.Repeat(b.Top, fill)))
	sb.WriteString(t.MutedStyle().Render(info))
	sb.WriteString(border.Render(strings.Repeat(b.Top, in-1-ansi.StringWidth(title)-fill-ansi.StringWidth(info)) + b.TopRight))
	sb.WriteByte('\n')

	side := border.Render(b.Left)
	rows := InnerRows(h)
	for i := range rows {
		l := ""
		if i < len(p.Lines) {
			l = p.Lines[i]
		}
		sb.WriteString(side + Fit(l, in) + border.Render(b.Right) + "\n")
	}
	sb.WriteString(border.Render(b.BottomLeft + strings.Repeat(b.Bottom, in) + b.BottomRight))
	return sb.String()
}

// Fit cuts s to w cells, or pads it with spaces to w.
func Fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) > w {
		s = ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", max(0, w-ansi.StringWidth(s)))
}

// Row is one list row of width w: left text and right-aligned columns, the
// left one cut first. A selected row is drawn with the theme's selection.
func Row(t Theme, left, right string, w int, selected bool, rightStyle lipgloss.Style) string {
	rw := ansi.StringWidth(right)
	if rw > w-6 {
		right, rw = "", 0
	}
	lw := max(1, w-rw-1)
	l := " " + Fit(ansi.Truncate(left, lw-1, "…"), lw-1)
	if selected {
		return t.Selected().Render(Fit(l+" "+right, w))
	}
	return Fit(l+" "+rightStyle.Render(right), w)
}

// Bar is a proportional bar of w cells, n out of total filled.
func Bar(t Theme, n, total, w int, c color.Color) string {
	if w <= 0 {
		return ""
	}
	fill := 0
	if total > 0 {
		fill = n * w / total
		if n > 0 && fill == 0 {
			fill = 1
		}
	}
	return Fg(c).Render(strings.Repeat("█", fill)) + Fg(t.Faint).Render(strings.Repeat("░", w-fill))
}
