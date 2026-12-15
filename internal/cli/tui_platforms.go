package cli

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/cli/tui"
)

// Shared drawing for the platform hubs, onboarding and Sources: a
// platform's header, its environment checks, its setup walkthrough and its
// accounts, all from the PlatformOverview contract.

// statusMark is the one-cell marker of a check's status.
func statusMark(s string) string {
	switch s {
	case "ok":
		return "✓"
	case "warn":
		return "!"
	case "error":
		return "×"
	}
	return "·"
}

// wrapLines wraps text to w cells, the first line after first and the rest
// after indent (both plain text), each line drawn in st.
func wrapLines(text string, w int, first, indent string, st lipgloss.Style) []string {
	ww := max(8, w-ansi.StringWidth(indent)-1)
	var out []string
	for i, l := range strings.Split(ansi.Wrap(oneLine(text), ww, ""), "\n") {
		lead := indent
		if i == 0 {
			lead = first
		}
		out = append(out, lead+st.Render(l))
	}
	return out
}

// platformStatus is how ready a platform is as a whole: ok with an account
// set up, warn with one on disk to set up, muted otherwise.
func platformStatus(p PlatformOverview) string {
	status := "muted"
	for _, a := range p.Accounts {
		if a.Configured {
			return "ok"
		}
		if a.OnDisk {
			status = "warn"
		}
	}
	return status
}

// platformName is the display name of platform among ps, else its tag.
func platformName(ps []PlatformOverview, platform string) string {
	for _, p := range ps {
		if p.Platform == platform && p.DisplayName != "" {
			return p.DisplayName
		}
	}
	switch or(platform, "wechat") {
	case "wechat":
		return "WeChat"
	case "qq":
		return "QQ"
	}
	return platform
}

// platformHeader is "<DisplayName> · <version>" and the app's path.
func platformHeader(th tui.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render(p.DisplayName) + th.MutedStyle().Render(" · "+p.VersionLabel())}
	if p.AppPath != "" {
		lines = append(lines, " "+th.MutedStyle().Render(tui.Fit(tilde(p.AppPath), max(1, w-1))))
	}
	return lines
}

// checkLines are the platform's environment and version checks, each with
// its status marker, label and wrapped detail.
func checkLines(th tui.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render("Environment & version checks")}
	if len(p.Checks) == 0 {
		return append(lines, " "+th.MutedStyle().Render("no checks for this app"))
	}
	for _, c := range p.Checks {
		mark := th.Status(c.Status).Render(statusMark(c.Status))
		lines = append(lines, " "+mark+" "+tui.Fit(c.Label, max(1, w-3)))
		if c.Detail != "" {
			lines = append(lines, wrapLines(c.Detail, w, "   ", "   ", th.MutedStyle())...)
		}
	}
	return lines
}

// stepLines are the platform's setup walkthrough, numbered and wrapped
// under each number.
func stepLines(th tui.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render("How setup works")}
	if len(p.Steps) == 0 {
		return append(lines, " "+th.MutedStyle().Render("no setup steps for this app"))
	}
	for i, st := range p.Steps {
		n := fmt.Sprintf(" %d. ", i+1)
		lines = append(lines, wrapLines(st, w, n, strings.Repeat(" ", len(n)), lipgloss.NewStyle())...)
	}
	return lines
}

// accountName is an account's id with its own handle when that differs.
func accountName(a AccountStatus) string {
	if a.Self != "" && a.Self != a.ID {
		return or(a.ID, a.Self) + " (" + a.Self + ")"
	}
	return or(a.ID, a.Self)
}
