package cli

import (
	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// contactsScreen is the contact triage workspace (#16).
type contactsScreen struct{}

func (s *contactsScreen) name() string                              { return "Contacts" }
func (s *contactsScreen) typing(*uiModel) bool                      { return false }
func (s *contactsScreen) open(*uiModel) tea.Cmd                     { return nil }
func (s *contactsScreen) update(*uiModel, tea.Msg) (tea.Cmd, bool)  { return nil, false }
func (s *contactsScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd { return nil }
func (s *contactsScreen) mouse(*uiModel, mouseEvent) tea.Cmd        { return nil }
func (s *contactsScreen) help(*uiModel) []tui.Hint                  { return nil }
func (s *contactsScreen) guide() tui.Section                        { return tui.Section{Title: "Contacts"} }
func (s *contactsScreen) view(m *uiModel, w, h int) string {
	return tui.Panel{Title: "Contacts", Focused: true, Accent: m.theme.Accent(scrContacts)}.Render(m.theme, w, h)
}
