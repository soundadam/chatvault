package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	appkit "github.com/soundadam/appkit/go"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// qqPB is one protobuf field: a varint when b is nil, else bytes.
func qqPB(num int, v uint64, b []byte) []byte {
	varint := func(out []byte, x uint64) []byte {
		for x >= 0x80 {
			out = append(out, byte(x)|0x80)
			x >>= 7
		}
		return append(out, byte(x))
	}
	if b == nil {
		return varint(varint(nil, uint64(num)<<3), v)
	}
	return append(varint(varint(nil, uint64(num)<<3|2), uint64(len(b))), b...)
}

// e2eQQMsg is a QQ text message as NTQQ stores its body: one text element.
func e2eQQMsg(id int64, t time.Time, sender, text string) vault.Message {
	elem := append(qqPB(45002, 1, nil), qqPB(45101, 0, []byte(text))...)
	return vault.Message{ServerID: id, LocalType: 2, Time: t.Unix(), Sender: sender, Content: qqPB(40800, 0, elem)}
}

// TestCurateTwoAccountsE2E curates a WeChat and a QQ account from one
// desk: A switches only the desk, space turns a chat on in each account,
// the summary counts both, and s (from Curate, then from Storage) syncs
// both accounts so both chats land in the Chats list.
func TestCurateTwoAccountsE2E(t *testing.T) {
	fastSearch(t)
	ctx := context.Background()
	dir := t.TempDir()
	nov := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.Local) }

	wx := &e2eDriver{discover: true,
		dbs: map[string]map[string][]vault.Message{"a.db": {
			"wxid_alice": {
				e2eMsg(101, nov(1, 9), "wxid_alice", "alice on wechat"),
				e2eMsg(102, nov(1, 10), "wxid_me", "hi alice"),
			},
			"wxid_bob":      {e2eMsg(201, nov(2, 9), "wxid_bob", "bob on wechat")},
			"team@chatroom": {e2eMsg(301, nov(3, 9), "wxid_alice", "team notes")},
		}},
		contacts: []vault.UpstreamContact{
			{Username: "wxid_alice", Nickname: "Alice", Raw: map[string]any{"n": "Alice"}},
			{Username: "wxid_bob", Nickname: "Bob", Raw: map[string]any{"n": "Bob"}},
			{Username: "team@chatroom", Nickname: "Team", Raw: map[string]any{"n": "Team"}},
		},
	}
	qq := &e2eDriver{platform: "qq", account: "10000", self: "u_me", discover: true,
		dbs: map[string]map[string][]vault.Message{"nt_msg.db": {
			"c2c:10001": {
				e2eQQMsg(1, nov(4, 9), "u_carol", "carol on qq"),
				e2eQQMsg(2, nov(4, 10), "u_me", "hi carol"),
			},
			"c2c:10002": {e2eQQMsg(3, nov(5, 9), "u_dave", "dave on qq")},
		}},
		contacts: []vault.UpstreamContact{
			{Username: "c2c:10001", Nickname: "Carol", Raw: map[string]any{"n": "Carol"}},
			{Username: "c2c:10002", Nickname: "Dave", Raw: map[string]any{"n": "Dave"}},
		},
	}
	e2eRegister(t, wx)
	e2eRegister(t, qq)
	// A sync of every account asks every driver: each must be a fake, so
	// none reaches this machine's own archives.
	for _, d := range source.All() {
		if _, fake := d.(*e2eDriver); !fake {
			t.Fatalf("driver %s is real: a global sync would read this machine", d.Platform())
		}
	}

	// Both accounts' chat lists, then the pick preset on both: nothing syncs
	// until a chat is turned on.
	for _, d := range []*e2eDriver{wx, qq} {
		a := d.acct()
		if code, out, errOut := runCLI(dir, "", "sync", "--catalog", "--platform", a.Platform, "--account", a.ID); code != 0 {
			t.Fatalf("%s catalog failed (%d): %s%s", a.Platform, code, out, errOut)
		}
	}
	v := openVault(t, dir)
	srcs, err := v.Sources(ctx)
	if err != nil || len(srcs) != 2 {
		t.Fatalf("sources: %+v, %v", srcs, err)
	}
	for _, src := range srcs {
		if err := v.ApplyScopePreset(ctx, src.ID, vault.ScopePresetPick); err != nil {
			t.Fatal(err)
		}
	}
	zero := map[string]int{"wxid_alice": 0, "wxid_bob": 0, "team@chatroom": 0, "c2c:10001": 0, "c2c:10002": 0}
	e2eCounts(t, v, "catalog", zero)

	app := &App{Identity: appkit.App{Name: "chatvault", Version: "test"}}
	m := newUIModel(ctx, app, v)
	resize(m, 120, 30)
	e2eDrive(m, m.Init())
	if m.active != scrCurate {
		t.Fatalf("the shell opened on screen %d, want Curate", m.active)
	}
	s := m.curate()
	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	desk := func() string { return ansi.Strip(s.view(m, 120, 26)) }
	summary := func() string { return ansi.Strip(s.summary(m, 200)) }
	if s.src.Platform != "wechat" {
		t.Fatalf("the desk opened on %+v, want the WeChat account", s.src)
	}
	if got := desk(); !strings.Contains(got, "[WeChat 0/3]") || !strings.Contains(got, "[QQ 0/2]") || !strings.Contains(got, "· manual") {
		t.Fatalf("account pills and preset:\n%s", got)
	}

	// space one chat in WeChat, then A to QQ: only the desk moves.
	curateCursorTo(t, m, s, "wxid_alice")
	e2ePress(m, space)
	if c := curateFind(s, "wxid_alice"); c == nil || !c.InScope || !strings.Contains(m.status, "turned on") {
		t.Fatalf("space on alice: %+v, status %q", c, m.status)
	}
	e2eKeys(m, "A")
	if s.src.Platform != "qq" || m.acct.only != 0 {
		t.Fatalf("A: desk on %+v, lists on account %d (want 0)", s.src, m.acct.only)
	}
	curateCursorTo(t, m, s, "c2c:10001")
	e2ePress(m, space)
	if c := curateFind(s, "c2c:10001"); c == nil || !c.InScope {
		t.Fatalf("space on carol: %+v", c)
	}
	if got := summary(); got != "Syncing 1 / 2 · manual · 2 to sync across 2 accounts (press s)" {
		t.Fatalf("summary after two picks: %q", got)
	}
	if got := desk(); !strings.Contains(got, "[WeChat 1/3 · 1 to sync]") || !strings.Contains(got, "[QQ 1/2 · 1 to sync]") {
		t.Fatalf("account pills after two picks:\n%s", got)
	}

	// s from Curate syncs both accounts.
	e2eKeys(m, "s")
	if m.syncing || strings.HasPrefix(m.status, "sync: ") {
		t.Fatalf("s from Curate: syncing %v, status %q", m.syncing, m.status)
	}
	e2eCounts(t, v, "s from Curate", map[string]int{"wxid_alice": 2, "wxid_bob": 0, "team@chatroom": 0, "c2c:10001": 2, "c2c:10002": 0})
	if got := desk(); strings.Contains(got, "to sync") || !strings.Contains(got, "[QQ 1/2]") {
		t.Fatalf("still waiting after the sync:\n%s", got)
	}

	// One more chat in each account, then s from 7 Storage.
	curateCursorTo(t, m, s, "c2c:10002")
	e2ePress(m, space)
	e2eKeys(m, "A")
	if s.src.Platform != "wechat" || m.acct.only != 0 {
		t.Fatalf("A back: desk on %+v, lists on account %d", s.src, m.acct.only)
	}
	curateCursorTo(t, m, s, "wxid_bob")
	e2ePress(m, space)
	if got := summary(); !strings.Contains(got, "2 to sync across 2 accounts (press s)") {
		t.Fatalf("summary before the Storage sync: %q", got)
	}
	wx.add("b.db", "wxid_alice", e2eMsg(103, nov(6, 9), "wxid_alice", "alice again"))
	e2eKeys(m, "7")
	if m.active != scrStorage {
		t.Fatalf("7 opened screen %d", m.active)
	}
	e2eKeys(m, "s")
	if m.syncing || strings.HasPrefix(m.status, "sync: ") {
		t.Fatalf("s from Storage: syncing %v, status %q", m.syncing, m.status)
	}
	e2eCounts(t, v, "s from Storage", map[string]int{"wxid_alice": 3, "wxid_bob": 1, "team@chatroom": 0, "c2c:10001": 2, "c2c:10002": 1})
	for _, src := range srcs {
		if n, err := v.PendingBackfill(ctx, src.ID); err != nil || n != 0 {
			t.Fatalf("%s: %d chats still waiting, %v", src.Platform, n, err)
		}
	}

	// Both accounts' chats are in 2 Chats, which still lists every account.
	e2eKeys(m, "2")
	if m.active != scrChats || m.acct.only != 0 {
		t.Fatalf("2: screen %d, account %d", m.active, m.acct.only)
	}
	listed := "," + shownChats(m) + ","
	for _, chat := range []string{"wxid_alice", "wxid_bob", "c2c:10001", "c2c:10002"} {
		if !strings.Contains(listed, ","+chat+",") {
			t.Errorf("2 Chats does not list %s: %s", chat, listed)
		}
	}
	if strings.Contains(listed, ",team@chatroom,") {
		t.Errorf("2 Chats lists the group never turned on: %s", listed)
	}
}
