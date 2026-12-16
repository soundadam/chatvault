package cli

import (
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/vault"
)

// toggleLang is L: switch the screen between English and Chinese in place.
// The screen, cursor, filters, open chat and scroll stay; text that comes
// from the platform hooks (onboarding, Sources, Storage) is asked for
// again in the new language, and the open chat's lines are re-rendered.
// What is shown stays until the new text arrives, so nothing blanks.
//
// The choice is saved in the vault's ui_prefs (ui.lang) unless this is a
// demo: a demo's vault is thrown away, and the real vault's copy is
// written by runUI when the demo hands the language back.
func (m *uiModel) toggleLang() tea.Cmd {
	m.loc = m.loc.other()
	m.relabel()
	l := m.loc
	status := l.Tf("language: %s · L switches back", l.native())
	if m.demo == nil && m.v != nil {
		if err := m.v.SetUIPref(m.ctx, vault.UILang, l.code()); err != nil {
			m.setStatus(l.Tf("language: %s (not saved: %s)", l.native(), oneLine(err.Error())), true)
			status = ""
		}
	}
	if status != "" {
		m.setStatus(status, false)
	}
	var cmds []tea.Cmd
	if m.onboard != nil {
		cmds = append(cmds, m.onboard.reload(m))
	}
	if s, ok := m.screens[scrSources].(*sourcesScreen); ok && s.loaded {
		cmds = append(cmds, s.reload(m))
	}
	if s, ok := m.screens[scrStorage].(*storageScreen); ok && s.d != nil {
		cmds = append(cmds, s.open(m))
	}
	if m.chat != nil && len(m.months) > 0 {
		cmds = append(cmds, m.loadMonth(*m.chat, m.month, atSame))
	}
	if s, ok := m.screens[scrSearch].(*searchScreen); ok {
		cmds = append(cmds, s.relang(m))
	}
	return tea.Batch(cmds...)
}

// relabel sets the text inputs' placeholders in the screen's language.
func (m *uiModel) relabel() {
	l := m.loc
	m.filter.Placeholder = l.T("words in a name, old name, username or folder")
	if s, ok := m.screens[scrContacts].(*contactsScreen); ok {
		s.search.Placeholder = l.T("words in a name, old name, alias, username, folder, tag or note")
	}
	if s, ok := m.screens[scrSearch].(*searchScreen); ok {
		s.input.Placeholder = l.T("words or file names; 1-2 characters work too")
	}
	if s, ok := m.screens[scrMedia].(*mediaScreen); ok && s.query.Prompt != "" {
		s.query.Placeholder = l.T("file name, message or chat")
	}
	if s, ok := m.screens[scrCurate].(*curateScreen); ok && s.query.Prompt != "" {
		s.query.Placeholder = l.T("words, #tag")
	}
}

// quit is q: it quits, except in a demo opened from onboarding, where it
// goes back there (ctrl+c still quits).
func (m *uiModel) quit() tea.Cmd {
	if m.demo != nil && m.demo.back {
		m.next = nextBack
	}
	return tea.Quit
}

// relang reads the shown preview again in the new language, keeping the
// old lines on screen until the new ones come.
func (s *searchScreen) relang(m *uiModel) tea.Cmd {
	if s.pv.id == 0 {
		return nil
	}
	old := s.pv
	s.pv.id = 0
	cmd := s.loadPreview(m)
	s.pv.lines, s.pv.hit = old.lines, old.hit
	return cmd
}
