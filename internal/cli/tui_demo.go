package cli

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/vault"
)

// The demo is a made-up vault (internal/demo) in a folder of its own,
// browsed in a program of its own: runUI quits the real workspace, runs the
// demo, removes its folder and starts the real workspace again. Two
// programs instead of one swapping vaults means nothing of either can
// reach the other: no stale reply from the real vault lands in the demo,
// and the real model's onboarding and "set up" state is never touched.
//
// In a demo nothing reads this machine: Sources shows accounts made up
// from the demo vault (demoPlatforms), never inspectPlatforms or
// startPlatformSetup; Storage measures with withSandbox, so neither
// probeHelperTools nor cleanHelperTool runs; every sync, rescan and export
// is refused in runSync.

// demoState marks a model as browsing the demo.
type demoState struct {
	dir      string // the demo vault's folder
	dataLang string // language the demo vault's messages were generated in ("en" or "zh")
	back     bool   // opened from onboarding: q goes back there
}

// What runUI does once a program ends.
const (
	nextNone = iota // quit
	nextDemo        // run the demo, then come back
	nextBack        // the demo ended with q: back to the real workspace
)

// demoVersion stands for the app version on the demo's made-up platforms.
const demoVersion = "demo"

// enterDemo is d on onboarding: end this program so runUI can run the demo.
func (m *uiModel) enterDemo() tea.Cmd {
	if m.demo != nil {
		return nil
	}
	m.next = nextDemo
	return tea.Quit
}

// demoRefusal says why what cannot run in the demo.
func (m *uiModel) demoRefusal(what string) string {
	return m.loc.Tf("demo: %s is off here (it would read this computer's apps); run chatvault without demo to use your own", what)
}

// storageCtx is the context Storage measures and cleans with: the screen's
// language and, in a demo, the sandbox that keeps it inside the demo
// folder.
func (m *uiModel) storageCtx() context.Context {
	ctx := withUILang(m.ctx, m.loc.code())
	if m.demo != nil {
		ctx = withSandbox(ctx)
	}
	return ctx
}

// demoPlatforms are the demo's Sources: one made-up WeChat and one QQ
// account, built from the demo vault alone.
func demoPlatforms(ctx context.Context, l loc, v *vault.Vault) []PlatformOverview {
	stats, _ := v.SourceStats(ctx)
	ps := []PlatformOverview{
		{Platform: "wechat", DisplayName: l.T("WeChat")},
		{Platform: "qq", DisplayName: "QQ (NTQQ)"},
	}
	for i := range ps {
		p := &ps[i]
		p.Installed, p.AppVersion, p.CanSetup = true, demoVersion, false
		p.Summary = l.T("Made-up sample account: nothing on this computer is read.")
		p.Checks = []EnvCheck{
			{Label: l.T("Demo"), Status: "ok", Detail: l.T("This account and its messages are generated sample data in a temporary folder.")},
			{Label: l.T("Your apps"), Status: "muted", Detail: l.T("Not checked in the demo. Quit the demo and run chatvault to set up your own accounts.")},
		}
		p.Steps = []string{
			l.T("In your own vault, chatvault finds the app's local data and asks you to set the account up once."),
			l.T("Then s syncs: messages are copied into one plaintext vault you own."),
		}
		for _, s := range stats {
			if or(s.Platform, "wechat") != p.Platform {
				continue
			}
			p.Accounts = append(p.Accounts, AccountStatus{
				Platform: p.Platform, ID: s.Account, Self: s.Self, SourceID: s.ID,
				InVault: true, OnDisk: false, Configured: true,
				Chats: s.Chats, Messages: s.Messages, LastRun: s.LastRun,
				Status: "ok", StateLabel: l.T("demo"),
			})
		}
	}
	return ps
}

// staleDemoAge is how old a leftover demo folder (from a demo that did not
// end cleanly) must be before a new demo removes it.
const staleDemoAge = 24 * time.Hour
