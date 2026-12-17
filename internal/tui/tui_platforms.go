package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/view"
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
	for i, l := range kit.Wrap(oneLine(text), ww) {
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
	switch view.Or(platform, "wechat") {
	case "wechat":
		return "WeChat"
	case "qq":
		return "QQ"
	}
	return platform
}

// versionLabel is p.VersionLabel in the screen's language.
func versionLabel(l loc, p PlatformOverview) string {
	switch {
	case p.AppVersion == demoVersion:
		return l.T("demo · made-up data")
	case !p.Installed:
		return l.T("not installed")
	case p.AppVersion == "" && p.AppBuild != "":
		return l.Tf("build %s", p.AppBuild)
	case p.AppVersion == "" && p.AppBuild == "":
		return l.T("installed")
	}
	return p.VersionLabel()
}

// platformHeader is "<DisplayName> · <version>" and the app's path.
func platformHeader(l loc, th kit.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render(p.DisplayName) + th.MutedStyle().Render(" · "+versionLabel(l, p))}
	if p.AppPath != "" {
		lines = append(lines, " "+th.MutedStyle().Render(kit.Fit(tilde(p.AppPath), max(1, w-1))))
	}
	return lines
}

// checkLines are the platform's environment and version checks, each with
// its status marker, label and wrapped detail.
func checkLines(l loc, th kit.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render(l.T("Environment & version checks"))}
	if len(p.Checks) == 0 {
		return append(lines, " "+th.MutedStyle().Render(l.T("no checks for this app")))
	}
	for _, c := range p.Checks {
		mark := th.Status(c.Status).Render(statusMark(c.Status))
		lines = append(lines, " "+mark+" "+kit.Fit(c.Label, max(1, w-3)))
		if c.Detail != "" {
			lines = append(lines, wrapLines(c.Detail, w, "   ", "   ", th.MutedStyle())...)
		}
	}
	return lines
}

// compactCheckLines are checkLines for the quiet view: a passing (or
// merely informational) check is one line, its detail cut to fit; a
// warning, an error or any other status keeps its whole detail.
func compactCheckLines(l loc, th kit.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render(l.T("Environment & version checks"))}
	if len(p.Checks) == 0 {
		return append(lines, " "+th.MutedStyle().Render(l.T("no checks for this app")))
	}
	for _, c := range p.Checks {
		mark := th.Status(c.Status).Render(statusMark(c.Status))
		switch c.Status {
		case "ok", "muted", "":
			label := ansi.Truncate(c.Label, max(1, w-3), "…") // kit.Fit pads
			if d := oneLine(c.Detail); d != "" {
				if room := w - 3 - ansi.StringWidth(label) - 3; room >= 6 {
					label += th.MutedStyle().Render(" · " + ansi.Truncate(d, room, "…"))
				}
			}
			lines = append(lines, " "+mark+" "+label)
		default:
			lines = append(lines, " "+mark+" "+kit.Fit(c.Label, max(1, w-3)))
			if c.Detail != "" {
				lines = append(lines, wrapLines(c.Detail, w, "   ", "   ", th.MutedStyle())...)
			}
		}
	}
	return lines
}

// stepLines are the platform's setup walkthrough, numbered and wrapped
// under each number.
func stepLines(l loc, th kit.Theme, acc int, p PlatformOverview, w int) []string {
	lines := []string{" " + th.Title(acc).Render(l.T("How setup works"))}
	if len(p.Steps) == 0 {
		return append(lines, " "+th.MutedStyle().Render(l.T("no setup steps for this app")))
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
		return view.Or(a.ID, a.Self) + " (" + a.Self + ")"
	}
	return view.Or(a.ID, a.Self)
}
