package cli

import (
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// accountSel is the account the Chats, Contacts and Media screens show,
// cycled with A. A vault of one account has nothing to pick, and the
// screens look as they always have.
type accountSel struct {
	sources []vault.Source
	only    int64 // the source shown; 0 for all of them
}

// set takes the vault's sources, showing all of them again if the one
// shown is gone.
func (a *accountSel) set(sources []vault.Source) {
	a.sources = sources
	if !slices.ContainsFunc(sources, func(s vault.Source) bool { return s.ID == a.only }) {
		a.only = 0
	}
}

// multi reports whether the vault holds more than one account.
func (a accountSel) multi() bool { return len(a.sources) > 1 }

// has reports whether rows of source id are shown.
func (a accountSel) has(id int64) bool { return a.only == 0 || id == a.only }

// labels reports whether rows say which account they are from: when
// several accounts are shown together.
func (a accountSel) labels() bool { return a.multi() && a.only == 0 }

// next shows the next account: all of them, then each in turn.
func (a *accountSel) next() {
	i := slices.IndexFunc(a.sources, func(s vault.Source) bool { return s.ID == a.only })
	switch {
	case i+1 < len(a.sources):
		a.only = a.sources[i+1].ID
	default:
		a.only = 0
	}
}

// name is the account shown, or "all accounts".
func (a accountSel) name() string {
	if a.only == 0 {
		return "all accounts"
	}
	return sourceLabel(a.sources, a.only)
}

// title is the selector after a list panel's title, as " · all accounts";
// empty for a vault of one account.
func (a accountSel) title() string {
	if !a.multi() {
		return ""
	}
	return " · " + a.name()
}

// tag is the account label that starts a row's right-hand column when
// several accounts are shown, so it stays in view however long the name:
// the account's own username (else its directory), at most 12 cells.
func (a accountSel) tag(id int64) string {
	if !a.labels() {
		return ""
	}
	l := sourceLabel(a.sources, id)
	if i := slices.IndexFunc(a.sources, func(s vault.Source) bool { return s.ID == id }); i >= 0 && a.sources[i].Self != "" {
		l = a.sources[i].Self
		if multiPlatformSources(a.sources) {
			l = source.PlatformTag(a.sources[i].Platform) + ":" + l
		}
	}
	return ansi.Truncate(l, 12, "…") + "  "
}

// hint is the key help for A, on a vault of several accounts.
func (a accountSel) hint() []tui.Hint {
	if !a.multi() {
		return nil
	}
	return []tui.Hint{{Text: "A account", Rank: 2}}
}

// guideKey is the guide's line for A, on a vault of several accounts.
func (a accountSel) guideKey() []tui.Key {
	if !a.multi() {
		return nil
	}
	return []tui.Key{{Keys: "A", What: "show one account, then the next, then all again"}}
}

// cycleAccount shows the next account and refilters what is on screen.
func (m *uiModel) cycleAccount() tea.Cmd {
	m.acct.next()
	m.setStatus("showing "+m.acct.name(), false)
	m.applyFilter()
	cmds := []tea.Cmd{m.preview()}
	if m.active != scrChats {
		cmds = append(cmds, m.screens[m.active].open(m))
	}
	return tea.Batch(cmds...)
}

// accountLines are the Overview's per-account summary, on a vault of
// several accounts: who each is, its chats and messages, and when its
// last sync finished.
func accountLines(th tui.Theme, stats []vault.SourceStat, w int) []string {
	if len(stats) < 2 {
		return nil
	}
	muted := th.MutedStyle()
	lines := []string{"", " " + th.Title(scrOverview).Render("Accounts")}
	multiPlat := false
	for i := 1; i < len(stats); i++ {
		if stats[i].Platform != stats[0].Platform {
			multiPlat = true
			break
		}
	}
	for _, s := range stats {
		who := or(s.Account, s.Self)
		if multiPlat {
			who = source.PlatformTag(s.Platform) + " · " + who
		}
		if s.Self != "" && s.Self != or(s.Account, s.Self) {
			who += " " + muted.Render("("+s.Self+")")
		}
		synced := "never synced"
		if s.LastRun > 0 {
			synced = time.Unix(s.LastRun, 0).Format("01-02 15:04")
		}
		lines = append(lines, " "+who,
			"   "+tui.Fit(fmt.Sprintf("%d chats · %d messages · ", s.Chats, s.Messages)+muted.Render(synced), max(1, w-4)))
	}
	return lines
}

// accountsSummary is what a sync of several accounts did per account, as
// "; wxid_a +3, wxid_b failed: why"; empty for one account.
func accountsSummary(r *pipeline.Report) string {
	if len(r.Accounts) < 2 {
		return ""
	}
	s := ""
	for i, a := range r.Accounts {
		sep := map[bool]string{true: " (", false: ", "}[i == 0]
		switch {
		case a.Err != nil:
			s += sep + a.Account + " failed: " + oneLine(a.Err.Error())
		default:
			s += sep + fmt.Sprintf("%s +%d", a.Account, a.Added)
		}
	}
	return s + ")"
}
