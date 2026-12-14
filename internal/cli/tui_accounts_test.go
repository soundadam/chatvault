package cli

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// twoAccountModel is the TUI on a vault of two accounts, as
// seedTwoAccounts makes it.
func twoAccountModel(t *testing.T, w, h int) (*uiModel, vault.Source, vault.Source) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	a, b := seedTwoAccounts(t, v)
	m := newUIModel(ctx, &App{Identity: appkit.App{Name: "chatvault", Version: "dev"}}, v)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.Update(m.load()())
	return m, a, b
}

func TestUISingleAccountHasNoSelector(t *testing.T) {
	m := testModel(t)
	for _, scr := range []string{"1", "2", "3", "4", "5"} {
		press(m, scr)
		got := plain(m)
		for _, no := range []string{"all accounts", "A account", "· acct", "Accounts", "Sources in the vault", "Found on this machine"} {
			if strings.Contains(got, no) {
				t.Errorf("screen %s of a single-account vault shows %q:\n%s", scr, no, got)
			}
		}
	}
	press(m, "1")
	press(m, "A")
	if m.acct.only != 0 || len(m.shown) != 2 || m.status != "" {
		t.Fatalf("A on one account: only %d, %d shown, status %q", m.acct.only, len(m.shown), m.status)
	}
	m.guide = true
	if strings.Contains(plain(m), "then the next") {
		t.Fatalf("guide names A on a single-account vault:\n%s", plain(m))
	}
}

func TestUIAccountSelector(t *testing.T) {
	m, a, b := twoAccountModel(t, 100, 24)
	got := folded(plain(m))
	for _, want := range []string{"Chats · all accounts", "Shared wxid_a 2", "Shared wxid_b 2", "OnlyA wxid_a 2", "A account"} {
		if !strings.Contains(got, want) {
			t.Fatalf("chats of two accounts lack %q:\n%s", want, got)
		}
	}
	checkFits(t, m)
	if len(m.shown) != 4 {
		t.Fatalf("all accounts show %d chats, want 4", len(m.shown))
	}

	shownSources := func() map[int64]bool {
		out := map[int64]bool{}
		for _, i := range m.shown {
			out[m.chats[i].SourceID] = true
		}
		return out
	}
	press(m, "A")
	if m.acct.only != a.ID || len(m.shown) != 2 || !shownSources()[a.ID] || shownSources()[b.ID] {
		t.Fatalf("A: only %d, shown %v", m.acct.only, shownSources())
	}
	got = folded(plain(m))
	if !strings.Contains(got, "Chats · wxid_a_1111") || strings.Contains(got, "Shared wxid_a 2") {
		t.Fatalf("one account shown still labels rows or lacks the selector:\n%s", got)
	}
	press(m, "A")
	if m.acct.only != b.ID || !shownSources()[b.ID] || shownSources()[a.ID] {
		t.Fatalf("second A: only %d, shown %v", m.acct.only, shownSources())
	}
	press(m, "A")
	if m.acct.only != 0 || len(m.shown) != 4 {
		t.Fatalf("third A should show all again: only %d, %d shown", m.acct.only, len(m.shown))
	}

	// Contacts follow the account, reloading when it changes.
	press(m, "2")
	cs := m.screens[scrContacts].(*contactsScreen)
	sources := func() map[int64]bool {
		out := map[int64]bool{}
		for _, i := range cs.shown {
			out[cs.all[i].SourceID] = true
		}
		return out
	}
	if !sources()[a.ID] || !sources()[b.ID] || !strings.Contains(plain(m), "wxid_b ") {
		t.Fatalf("contacts of all accounts: %v\n%s", sources(), plain(m))
	}
	checkFits(t, m)
	press(m, "A")
	if !sources()[a.ID] || sources()[b.ID] || !strings.Contains(plain(m), "Contacts · wxid_a_1111") {
		t.Fatalf("contacts of account A: %v\n%s", sources(), plain(m))
	}

	// So does Media.
	press(m, "3")
	ms := m.screens[scrMedia].(*mediaScreen)
	if len(ms.items) != 2 {
		t.Fatalf("media of account A: %d items, want 2", len(ms.items))
	}
	for _, it := range ms.items {
		if it.SourceID != a.ID {
			t.Fatalf("media of account A holds source %d", it.SourceID)
		}
	}
	press(m, "A")
	press(m, "A")
	if len(ms.items) != 4 || !strings.Contains(plain(m), "wxid_a ") {
		t.Fatalf("media of all accounts: %d items\n%s", len(ms.items), plain(m))
	}
	checkFits(t, m)

	// Search follows the account selector and jumpTo reveals filtered kinds.
	press(m, "5")
	ss := m.screens[scrSearch].(*searchScreen)
	ss.input.SetValue("hi from")
	press(m, "enter")
	if len(ss.hits) != 4 || !strings.Contains(plain(m), "Search · all accounts") || !strings.Contains(plain(m), "wxid_a ") {
		t.Fatalf("search of all accounts: %d hits\n%s", len(ss.hits), plain(m))
	}
	checkFits(t, m)
	press(m, "A")
	if len(ss.hits) != 2 || !strings.Contains(plain(m), "Search · wxid_a_1111") {
		t.Fatalf("search of account A: %d hits\n%s", len(ss.hits), plain(m))
	}
	for _, h := range ss.hits {
		if h.SourceID != a.ID {
			t.Fatalf("search of account A returned source %d", h.SourceID)
		}
	}
	// Turn off direct chats in Chats filter pills, then jump from Search to a direct chat.
	m.view.off = map[string]bool{"direct": true}
	press(m, "enter")
	if m.active != scrChats || m.chat == nil || m.view.off["direct"] {
		t.Fatalf("jumpTo should clear blocked kind: screen %d chat %+v off %v", m.active, m.chat, m.view.off)
	}
	if c := m.selected(); c == nil || c.Chat != m.chat.Chat {
		t.Fatalf("jumpTo list cursor on %+v, want %s", c, m.chat.Chat)
	}

	// The guide names A.
	m.guide = true
	if !strings.Contains(plain(m), "then the next") {
		t.Fatalf("guide lacks A:\n%s", plain(m))
	}
	m.guide = false
}

func TestUIOverviewPerAccount(t *testing.T) {
	m, _, _ := twoAccountModel(t, 120, 40)
	press(m, "4")
	got := plain(m)
	for _, want := range []string{"Sources in the vault", "wxid_a_1111 (wxid_a)", "wxid_b_2222 (wxid_b)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("overview lacks %q:\n%s", want, got)
		}
	}
	if !regexp.MustCompile(`2 chats · 4 messages · \d\d-\d\d \d\d:\d\d`).MatchString(got) {
		t.Fatalf("overview lacks an account's figures and last sync:\n%s", got)
	}
	checkFits(t, m)
	resize(m, 60, 40)
	checkFits(t, m)
}

func TestSyncSummaryAccounts(t *testing.T) {
	r := &pipeline.Report{Added: 5, Revised: 1, Changed: []string{"x"}, Accounts: []pipeline.AccountReport{
		{Account: "wxid_a_1111", Added: 5}, {Account: "wxid_b_2222", Err: errors.New("no\nkey")}}}
	want := "synced 2 accounts: 5 new (wxid_a_1111 +5, wxid_b_2222 failed: no key), 1 revised, 1 databases changed"
	if got := syncSummary(r, false); got != want {
		t.Fatalf("summary = %q\nwant      %q", got, want)
	}
	r.Accounts = r.Accounts[:1]
	if got := syncSummary(r, false); !strings.HasPrefix(got, "synced: 5 new, 1 revised") {
		t.Fatalf("one-account summary = %q", got)
	}
}
