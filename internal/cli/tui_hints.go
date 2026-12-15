package cli

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/vault"
)

// The two amounts of help text the screen shows, as saved in ui_prefs
// (vault.UIHints) and read from $CHATVAULT_UI_HINTS.
const (
	hintsQuiet    = "quiet"
	hintsDetailed = "detailed"
)

// resolveUIHints says whether the screen starts with detailed hints:
// $CHATVAULT_UI_HINTS, else the choice saved with I, else quiet. Values
// other than quiet and detailed are ignored.
func resolveUIHints(getenv func(string) string, saved string, hasSaved bool) bool {
	if d, ok := knownUIHints(getenv("CHATVAULT_UI_HINTS")); ok {
		return d
	}
	if d, ok := knownUIHints(saved); ok && hasSaved {
		return d
	}
	return false
}

// knownUIHints reads "quiet" or "detailed" (any case, spaces ignored).
func knownUIHints(s string) (detailed, ok bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case hintsQuiet:
		return false, true
	case hintsDetailed:
		return true, true
	}
	return false, false
}

// hintsName is the saved form of a hints setting.
func hintsName(detailed bool) string {
	if detailed {
		return hintsDetailed
	}
	return hintsQuiet
}

// toggleHints is I: switch between the quiet view (data, statuses,
// errors and warnings, no prose) and detailed hints, in place. The screen,
// cursor and scroll stay.
//
// The choice is saved in the vault's ui_prefs (ui.hints) unless this is a
// demo, as with L: a demo's vault is thrown away.
func (m *uiModel) toggleHints() tea.Cmd {
	m.detailed = !m.detailed
	l := m.loc
	status := l.T("quiet view · I shows details")
	if m.detailed {
		status = l.T("details shown · I hides")
	}
	if m.demo == nil && m.v != nil {
		if err := m.v.SetUIPref(m.ctx, vault.UIHints, hintsName(m.detailed)); err != nil {
			m.setStatus(l.Tf("%s (not saved: %s)", status, oneLine(err.Error())), true)
			return nil
		}
	}
	m.setStatus(status, false)
	return nil
}

// hintsChip is the footer's I hint: what pressing I shows next.
func (m *uiModel) hintsChip() string {
	if m.detailed {
		return m.loc.T("I quiet")
	}
	return m.loc.T("I details")
}

// quietHelp keeps the hints a quiet footer shows: the ones ranked 0.
func quietHelp(hs []tui.Hint) []tui.Hint {
	var out []tui.Hint
	for _, h := range hs {
		if h.Rank == 0 {
			out = append(out, h)
		}
	}
	return out
}
