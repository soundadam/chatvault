package tui

import (
	"context"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// Fixtures for the platform hubs: onboarding and Sources.

var wechatChecks = []EnvCheck{
	{Label: "App version", Status: "ok", Detail: "WeChat 4.1.15 is a version chatvault reads"},
	{Label: "Process", Status: "warn", Detail: "WeChat is running; setup asks you to quit it first"},
	{Label: "Compatibility", Status: "error", Detail: "an unusually long detail that has to wrap onto further lines on any pane narrower than this whole sentence"},
	{Label: "Helper", Status: "muted", Detail: "not needed yet"},
}

var wechatSteps = []string{
	"Quit WeChat when asked.",
	"chatvault starts WeChat again and reads the database keys while you log in; they are saved in the vault and never leave this Mac.",
	"Come back here: choose chats or sync.",
}

// fixturePlatforms is WeChat with accounts in every state, and QQ
// installed with none on this Mac and no in-screen setup.
func fixturePlatforms() []PlatformOverview {
	last := time.Date(2026, 12, 1, 10, 30, 0, 0, time.Local).Unix()
	return []PlatformOverview{{
		Platform: "wechat", DisplayName: "WeChat", Installed: true,
		AppPath: "/Applications/WeChat.app", AppVersion: "4.1.15", AppBuild: "270135",
		CanSetup: true, SetupLabel: "Connect WeChat", Summary: "4 accounts · 2 ready",
		Checks: wechatChecks, Steps: wechatSteps,
		ReconfigureNote: "Run setup again after a WeChat update or when sync reports unreadable databases.",
		Accounts: []AccountStatus{
			{Platform: "wechat", ID: "wxid_ready_1111", Self: "wxid_ready", SourceID: 1, InVault: true, OnDisk: true, Configured: true,
				ReadyDBs: 3, TotalDBs: 3, Chats: 12, Messages: 3400, LastRun: last, Status: "ok", StateLabel: "ready (3/3 DBs)"},
			{Platform: "wechat", ID: "wxid_part_2222", OnDisk: true, Configured: true, ReadyDBs: 2, TotalDBs: 3, OptionalSkipped: 4,
				Status: "warn", StateLabel: "incomplete (2/3 DBs)", Issue: "message_1.db does not open with the saved key"},
			{Platform: "wechat", ID: "wxid_new_3333", Self: "wxid_new", OnDisk: true, Status: "warn", StateLabel: "not set up",
				SetupHint: "chatvault keys extract --account wxid_new_3333"},
			{Platform: "wechat", ID: "wxid_gone_4444", SourceID: 4, InVault: true, Configured: true, Chats: 3, Messages: 50,
				Status: "muted", StateLabel: "not on this Mac", SetupHint: "set it up on the Mac that has it"},
		},
	}, {
		Platform: "qq", DisplayName: "QQ (NTQQ)", Installed: true, AppPath: "/Applications/QQ.app", AppVersion: "6.9.80",
		CanSetup: false, Summary: "needs Terminal access",
		Checks: []EnvCheck{{Label: "App version", Status: "ok", Detail: "QQ 6.9.80"}},
		Steps:  []string{"Run the key import from Terminal.", "Press r here."},
	}}
}

// freshPlatforms is a new machine: WeChat with two accounts and QQ with
// one, none set up; QQ's setup cannot run in the screen.
func freshPlatforms() []PlatformOverview {
	return []PlatformOverview{{
		Platform: "wechat", DisplayName: "WeChat", Installed: true, AppPath: "/Applications/WeChat.app",
		AppVersion: "4.1.15", AppBuild: "270135", CanSetup: true, SetupLabel: "Connect WeChat", Summary: "2 accounts to set up",
		Checks: wechatChecks, Steps: wechatSteps,
		Accounts: []AccountStatus{
			{Platform: "wechat", ID: "wxid_first_1111", Self: "wxid_first", OnDisk: true, Status: "warn", StateLabel: "not set up"},
			{Platform: "wechat", ID: "wxid_second_2222", OnDisk: true, Status: "warn", StateLabel: "not set up", Issue: "logged out"},
		},
	}, {
		Platform: "qq", DisplayName: "QQ (NTQQ)", Installed: true, AppVersion: "6.9.80", CanSetup: false,
		Summary: "needs Terminal access", Checks: []EnvCheck{{Label: "App version", Status: "ok", Detail: "QQ 6.9.80"}},
		Steps: []string{"Run the key import from Terminal."},
		Accounts: []AccountStatus{{Platform: "qq", ID: "10001", OnDisk: true, Status: "warn", StateLabel: "not set up",
			SetupHint: "chatvault keys import --platform qq --account 10001 <qq_key.txt>"}},
	}}
}

// configure marks account id set up in ps.
func configure(ps []PlatformOverview, id string) []PlatformOverview {
	for i := range ps {
		for j := range ps[i].Accounts {
			if a := &ps[i].Accounts[j]; a.ID == id {
				a.Configured, a.Status, a.StateLabel, a.ReadyDBs, a.TotalDBs = true, "ok", "ready (3/3 DBs)", 3, 3
			}
		}
	}
	return ps
}

// platformStub serves inspectPlatforms from a value the test can change,
// counting the calls.
type platformStub struct {
	mu    sync.Mutex
	ps    []PlatformOverview
	calls int
}

func stubPlatforms(t *testing.T, ps []PlatformOverview) *platformStub {
	t.Helper()
	st := &platformStub{ps: ps}
	old := inspectPlatforms
	inspectPlatforms = func(context.Context, *vault.Vault) []PlatformOverview {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.calls++
		return st.ps
	}
	t.Cleanup(func() { inspectPlatforms = old })
	return st
}

func (st *platformStub) set(ps []PlatformOverview) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.ps = ps
}

func (st *platformStub) count() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.calls
}

// setupCall is one terminal setup the screen asked for.
type setupCall struct{ platform, account string }

// stubSetup records each setup asked for and finishes it with err, after
// running then (to change what the next check finds).
func stubSetup(t *testing.T, err error, then func(setupCall)) *[]setupCall {
	t.Helper()
	var calls []setupCall
	old := startPlatformSetup
	startPlatformSetup = func(_ context.Context, _ Config, platform, account string) tea.Cmd {
		c := setupCall{platform, account}
		calls = append(calls, c)
		return func() tea.Msg {
			if then != nil {
				then(c)
			}
			return SetupFinishedMsg{Platform: platform, AccountID: account, Err: err}
		}
	}
	t.Cleanup(func() { startPlatformSetup = old })
	return &calls
}

// stubSyncs records the options of every sync and catalog run.
func stubSyncs(t *testing.T) *[]pipeline.Options {
	t.Helper()
	var mu sync.Mutex
	var got []pipeline.Options
	old := tuiSync
	tuiSync = func(_ context.Context, _ *vault.Vault, opt pipeline.Options, _ func(pipeline.Event)) (*pipeline.Report, error) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, opt)
		return &pipeline.Report{}, nil
	}
	t.Cleanup(func() { tuiSync = old })
	return &got
}

// emptyModel is the TUI on a brand-new vault, loaded as at start.
func emptyModel(t *testing.T, w, h int) *uiModel {
	t.Helper()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	m := newUIModel(context.Background(), Config{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	m.active = scrChats
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	drive(m, m.load())
	return m
}
