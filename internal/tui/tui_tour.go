package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/demo"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/view"
)

// The guided tour: a bar docked under the navigation bar that walks the
// seven screens, one stop each. Each stop shows its screen (and, in the
// demo, puts something worth seeing on it); the body shrinks by the bar's
// height (bodyHeight), so no screen draws under it. Keys: . or > next,
// , or < back, T ends; they are taken only while no text input has the
// keys, and none of them is a screen's key. It opens by itself in the demo
// (unless --no-tour) and on T anywhere, or from the ? guide.

type tour struct {
	step int
	// restore is the account 1 Curate showed before a stop switched it for
	// its illustration; leaving that stop puts it back.
	restore *int64
}

// tourStop is one stop: its screen, what to say, and in the demo what to
// show.
type tourStop struct {
	screen int
	title  func(l loc) string
	body   func(l loc, demo bool) string
	prep   func(m *uiModel) tea.Cmd // nil: show the screen as it is
}

var tourStops = []tourStop{
	{scrCurate,
		func(l loc) string { return l.T("Curate: what sync stores, the TUI shows and MCP reads") },
		func(l loc, d bool) string {
			if d {
				return l.T("The old office group is paused: sync no longer stores it, the TUI and MCP leave it out, and its history stays. space turns a chat on or off, ctrl+a picks all, E exports.")
			}
			return l.T("Choose the chats sync stores, the TUI shows and MCP reads: every chat, or only the curated set (P). Pausing a chat keeps what is already in the vault.")
		},
		func(m *uiModel) tea.Cmd {
			// Curation is per account: in the demo, show the WeChat one,
			// where the old office group is paused.
			if m.demo == nil {
				return nil
			}
			for _, src := range m.acct.sources {
				if src.Platform == "wechat" && src.Account == demo.WeChatAccount {
					s := m.curate()
					if s.srcID != src.ID {
						prev := s.srcID
						m.tour.restore, s.srcID = &prev, src.ID
					}
					break
				}
			}
			return nil
		}},
	{scrChats,
		func(l loc) string { return l.T("Chats: every account in one list") },
		func(l loc, d bool) string {
			if d {
				return l.T("Lin Xia's chat is open: she recalled a message, and the vault kept it (marked recalled). There is a quote, a file and a missing one too. / filters, enter reads, A switches account.")
			}
			return l.T("Chats from every account, newest first. / filters by name, the pills pick kinds, enter reads a chat, A switches account.")
		},
		func(m *uiModel) tea.Cmd {
			if m.demo != nil {
				m.selectID = demo.ChatLinXia
			}
			return nil
		}},
	{scrContacts,
		func(l loc) string { return l.T("Contacts: people and groups, with their earlier names") },
		func(l loc, d bool) string {
			if d {
				return l.T("Lin Xia shows her earlier names (Xia, then Summer). She is also on QQ: the note says it is the same person. Add aliases, tags and notes here; space picks, i and x curate their chats, V shows paused chats.")
			}
			return l.T("Everyone you have chatted with, their earlier names, and the groups you share. Add aliases, tags and notes; / searches all of them, space picks, i and x curate their chats.")
		}, nil},
	{scrMedia,
		func(l loc) string { return l.T("Media: every file, image and voice note") },
		func(l loc, d bool) string {
			if d {
				return l.T("One file is missing and one HD image is pending: their rows say so. enter opens a stored file; in your own vault M looks for missing ones again.")
			}
			return l.T("Archived files and images, and those still missing or pending. enter opens one; M looks for missing ones again.")
		}, nil},
	{scrSearch,
		func(l loc) string { return l.T("Search: words across every chat") },
		func(l loc, d bool) string {
			if d {
				return l.T("The search below found the checklist on both WeChat and QQ. / types a new search; enter jumps to the message.")
			}
			return l.T("Find words or file names in every chat; one or two characters work too. / types, enter jumps to the message. ctrl+k opens it from anywhere.")
		},
		func(m *uiModel) tea.Cmd {
			s := m.screens[scrSearch].(*searchScreen)
			if m.demo != nil && strings.TrimSpace(s.input.Value()) == "" {
				// Search in the language the demo vault's messages were built in,
				// even if the user toggled the UI language with L.
				dl := newLoc(view.Or(m.demo.dataLang, m.loc.code()))
				s.input.SetValue(dl.T("checklist"))
			}
			return nil
		}},
	{scrSources,
		func(l loc) string { return l.T("Sources: apps and accounts") },
		func(l loc, d bool) string {
			if d {
				return l.T("In the demo these accounts are made up. In your own vault this screen checks WeChat and QQ, sets accounts up (K) and syncs them (s).")
			}
			return l.T("WeChat and QQ on this computer: their checks, your accounts, setup (K), the chat list (C) and sync (s).")
		}, nil},
	{scrStorage,
		func(l loc) string { return l.T("Storage: disk use and cleanup") },
		func(l loc, d bool) string {
			if d {
				return l.T("The demo left a cache and sync leftovers: X cleans the safe ones, try it. Messages and media are never cleaned.")
			}
			return l.T("What the vault uses on disk. X cleans what is safe to clean; messages and media are never cleaned.")
		}, nil},
}

// startTour opens the tour at its first stop.
func (m *uiModel) startTour() tea.Cmd {
	if m.onboard != nil {
		return nil
	}
	m.guide = false
	m.tour = &tour{}
	m.setStatus("", false)
	return m.tourGo(0)
}

// endTour closes the tour where it is.
func (m *uiModel) endTour() tea.Cmd {
	m.tour = nil
	m.setStatus(m.loc.T("tour ended · T takes it again"), false)
	return nil
}

// tourGo shows stop i: its screen and, in the demo, its illustration.
func (m *uiModel) tourGo(i int) tea.Cmd {
	if m.tour == nil {
		return nil
	}
	if i < 0 {
		i = 0
	}
	if i >= len(tourStops) {
		return m.endTour()
	}
	m.tour.step = i
	if r := m.tour.restore; r != nil {
		m.curate().srcID, m.tour.restore = *r, nil
	}
	st := tourStops[i]
	if m.active == scrChats && m.mode == modeChat {
		m.mode = modeList
	}
	var cmds []tea.Cmd
	if st.prep != nil {
		cmds = append(cmds, st.prep(m))
	}
	cmds = append(cmds, m.switchTo(st.screen))
	if s, ok := m.screens[scrSearch].(*searchScreen); ok && st.screen == scrSearch {
		// open focuses an empty search box; the tour keeps the keys.
		s.blurInput()
	}
	return tea.Batch(cmds...)
}

// tourKey takes the tour's keys, reporting whether k was one.
func (m *uiModel) tourKey(k string) (tea.Cmd, bool) {
	if m.tour == nil {
		return nil, false
	}
	switch k {
	case ".", ">":
		return m.tourGo(m.tour.step + 1), true
	case ",", "<":
		return m.tourGo(m.tour.step - 1), true
	}
	return nil, false
}

// tourLines is the tour bar w cells wide: a heading with the stop number
// and keys, then the stop's text wrapped to at most three lines (one on a
// short screen). Nothing when the tour is off.
func (m *uiModel) tourLines(w int) []string {
	if m.tour == nil || m.onboard != nil {
		return nil
	}
	l, th := m.loc, m.theme
	st := tourStops[m.tour.step]
	_, h := m.size()
	head := th.Title(0).Render(l.Tf("Tour %d/%d", m.tour.step+1, len(tourStops))) + " " + st.title(l)
	keys := l.T(", back · . next · T end")
	if m.tour.step == len(tourStops)-1 {
		keys = l.T(", back · . finish · T end")
	}
	if m.typing() {
		keys = l.T("esc, then . next")
	}
	line := head
	if gap := w - 1 - ansi.StringWidth(head) - ansi.StringWidth(keys); gap >= 2 {
		line = head + strings.Repeat(" ", gap) + th.MutedStyle().Render(keys)
	}
	out := []string{" " + ansi.Truncate(line, w-1, "…")}
	maxBody := 3
	switch {
	case h < 16:
		maxBody = 0
	case h < 24:
		maxBody = 1
	case h < 32:
		maxBody = 2
	}
	if maxBody > 0 {
		body := kit.Wrap(st.body(l, m.demo != nil), max(8, w-2))
		if len(body) > maxBody {
			body = body[:maxBody]
			body[maxBody-1] = ansi.Truncate(body[maxBody-1]+" …", w-2, "…")
		}
		for _, b := range body {
			out = append(out, " "+th.MutedStyle().Render(b))
		}
	}
	return out
}

// tourHeight is the rows the tour bar takes.
func (m *uiModel) tourHeight() int { return len(m.tourLines(m.width0())) }

// width0 is the screen width with the same floor size gives.
func (m *uiModel) width0() int { w, _ := m.size(); return w }

// tourView is the tour bar, or "" when it is off.
func (m *uiModel) tourView(w int) string { return strings.Join(m.tourLines(w), "\n") }

// tourMouse is a click on the tour bar: on its right half it goes on, on
// its left half back.
func (m *uiModel) tourMouse(mo tea.Mouse, click bool) tea.Cmd {
	if !click || m.tour == nil {
		return nil
	}
	if mo.X >= m.width0()/2 {
		return m.tourGo(m.tour.step + 1)
	}
	return m.tourGo(m.tour.step - 1)
}
