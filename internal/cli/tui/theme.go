// Package tui holds the interactive screen's building blocks: the palette,
// rounded panels, the top navigation bar, the key-help line and the modal.
// It knows nothing of the vault; the screens in package cli compose these.
package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Theme is the palette every screen draws with. Colors are given as
// truecolor and downgraded by the renderer for the terminal (and dropped
// with NO_COLOR).
type Theme struct {
	Dark bool

	Brand       color.Color // teal: the brand and the Curate screen
	Text        color.Color
	Muted       color.Color // secondary text, unfocused borders
	Faint       color.Color // separators
	Border      color.Color // unfocused panel borders
	SelBg       color.Color // a selected row's background
	SelFg       color.Color
	OK, Warn    color.Color
	Err         color.Color
	Pending     color.Color
	Accents     []color.Color // one per screen, in tab order
	ModalBorder color.Color
}

// NewTheme is the palette for a dark (or light) terminal background.
func NewTheme(dark bool) Theme {
	ld := lipgloss.LightDark(dark)
	c := func(light, darkHex string) color.Color { return ld(lipgloss.Color(light), lipgloss.Color(darkHex)) }
	teal := c("#0F8B8D", "#2EC4B6")
	return Theme{
		Dark:    dark,
		Brand:   teal,
		Text:    c("#1F2328", "#E6EDF3"),
		Muted:   c("#6E7781", "#8B949E"),
		Faint:   c("#D0D7DE", "#30363D"),
		Border:  c("#AFB8C1", "#3D444D"),
		SelBg:   c("#D8F3F1", "#173B3A"),
		SelFg:   c("#0B4F50", "#B8F2EC"),
		OK:      c("#1A7F37", "#3FB950"),
		Warn:    c("#9A6700", "#D29922"),
		Err:     c("#CF222E", "#F85149"),
		Pending: c("#8250DF", "#A371F7"),
		Accents: []color.Color{
			teal,                    // Curate
			c("#8250DF", "#BC8CFF"), // Chats
			c("#BF3989", "#F778BA"), // Contacts
			c("#BC4C00", "#F0883E"), // Media
			c("#7D4E00", "#E3B341"), // Search
			c("#0969DA", "#58A6FF"), // Sources
			c("#2F7A4A", "#7EE787"), // Storage
		},
		ModalBorder: teal,
	}
}

// Accent is screen i's color, the brand's for an unknown screen.
func (t Theme) Accent(i int) color.Color {
	if i >= 0 && i < len(t.Accents) {
		return t.Accents[i]
	}
	return t.Brand
}

// Fg is a style that draws in c.
func Fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func (t Theme) MutedStyle() lipgloss.Style { return Fg(t.Muted) }
func (t Theme) OKStyle() lipgloss.Style    { return Fg(t.OK) }
func (t Theme) WarnStyle() lipgloss.Style  { return Fg(t.Warn) }
func (t Theme) ErrStyle() lipgloss.Style   { return Fg(t.Err) }
func (t Theme) Title(i int) lipgloss.Style { return Fg(t.Accent(i)).Bold(true) }

// Selected is a selected row: a tinted background, not reversed video.
func (t Theme) Selected() lipgloss.Style {
	return lipgloss.NewStyle().Background(t.SelBg).Foreground(t.SelFg).Bold(true)
}

// Status draws a status word (stored, pending, missing, error) in its color.
func (t Theme) Status(s string) lipgloss.Style {
	switch s {
	case "stored", "ok":
		return Fg(t.OK)
	case "pending":
		return Fg(t.Pending)
	case "missing", "warn":
		return Fg(t.Warn)
	case "error", "unreadable":
		return Fg(t.Err)
	}
	return Fg(t.Muted)
}
