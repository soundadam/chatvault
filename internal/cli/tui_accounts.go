package cli

import (
	"fmt"
	"slices"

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

// selected is the one source shown, if A picked one.
func (a accountSel) selected() (vault.Source, bool) {
	if a.only == 0 {
		return vault.Source{}, false
	}
	i := slices.IndexFunc(a.sources, func(s vault.Source) bool { return s.ID == a.only })
	if i < 0 {
		return vault.Source{}, false
	}
	return a.sources[i], true
}

// noun is what A steps through: "source" when the vault holds more than
// one platform (WeChat and QQ), else "account".
func (a accountSel) noun(l loc) string {
	if multiPlatformSources(a.sources) {
		return l.T("source")
	}
	return l.T("account")
}

// name is the account shown, or "all accounts" ("all sources" across
// platforms).
func (a accountSel) name(l loc) string {
	if a.only == 0 {
		if multiPlatformSources(a.sources) {
			return l.T("all sources")
		}
		return l.T("all accounts")
	}
	return sourceLabel(a.sources, a.only)
}

// title is the selector after a list panel's title, as " · all accounts";
// empty for a vault of one account.
func (a accountSel) title(l loc) string {
	if !a.multi() {
		return ""
	}
	return " · " + a.name(l)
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

// hint is the key help for A, on a vault of several accounts: "A source"
// across platforms, "A account" within one; nothing for a single source.
func (a accountSel) hint(l loc) []tui.Hint {
	if !a.multi() {
		return nil
	}
	return []tui.Hint{{Text: "A " + a.noun(l), Rank: 2}}
}

// guideKey is the guide's line for A, on a vault of several accounts.
func (a accountSel) guideKey(l loc) []tui.Key {
	if !a.multi() {
		return nil
	}
	return []tui.Key{{Keys: "A", What: l.Tf("show one %s, then the next, then all again; s syncs the one shown", a.noun(l))}}
}

// syncHint is the key help for s: "s sync", or with one source shown,
// "s sync <it>".
func (a accountSel) syncHint(l loc) string {
	if _, ok := a.selected(); ok {
		return l.Tf("s sync %s", ansi.Truncate(sourceLabel(a.sources, a.only), 16, "…"))
	}
	return l.T("s sync")
}

// cycleAccount shows the next account and refilters what is on screen.
func (m *uiModel) cycleAccount() tea.Cmd {
	m.acct.next()
	m.setStatus(m.loc.Tf("showing %s", m.acct.name(m.loc)), false)
	m.applyFilter()
	cmds := []tea.Cmd{m.preview()}
	if m.active != scrChats {
		cmds = append(cmds, m.screens[m.active].open(m))
	}
	if m.active != scrCurate {
		// The desk shows the account A picks even while another screen
		// is shown.
		cmds = append(cmds, m.curate().reload(m))
	}
	return tea.Batch(cmds...)
}

// accountsSummary is what a sync of several accounts did per account, as
// "; wxid_a +3, wxid_b failed: why"; empty for one account.
func accountsSummary(l loc, r *pipeline.Report) string {
	if len(r.Accounts) < 2 {
		return ""
	}
	s := ""
	for i, a := range r.Accounts {
		sep := map[bool]string{true: " (", false: ", "}[i == 0]
		switch {
		case a.Err != nil:
			s += sep + l.Tf("%s failed: %s", a.Account, oneLine(a.Err.Error()))
		default:
			s += sep + fmt.Sprintf("%s +%d", a.Account, a.Added)
		}
	}
	return s + ")"
}
