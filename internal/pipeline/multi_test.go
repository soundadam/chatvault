package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

// fakeWeChat makes a WeChat root under a scratch HOME holding the given
// accounts, each used one hour before the next, and returns it.
func fakeWeChat(t *testing.T, ids ...string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(qq.EnvRoot, filepath.Join(home, "no-qq"))
	root := wechat.Root()
	if !strings.HasPrefix(root, home) {
		t.Skip("WeChat root does not follow HOME here")
	}
	for i, id := range ids {
		dir := filepath.Join(root, id, "db_storage", "message")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-len(ids)) * time.Hour)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func giveKeys(t *testing.T, v *vault.Vault, root string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		p := KeysPathFor(v, source.Account{Platform: "wechat", ID: id, Root: filepath.Join(root, id)})
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"keys": ["`+strings.Repeat("0", 64)+`"]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func ids(as []source.Account) string {
	var out []string
	for _, a := range as {
		out = append(out, a.ID)
	}
	return strings.Join(out, " ")
}

func TestSyncSources(t *testing.T) {
	root := fakeWeChat(t, "wxid_old_0001", "wxid_new_0002")
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// None keyed among two: an error naming both, most recent first.
	_, err = SyncSources(v, "wechat", "", true)
	var nk *NoKeysError
	if !errors.As(err, &nk) || !errors.Is(err, ErrNoKeys) {
		t.Fatalf("no keys: %v", err)
	}
	for _, want := range []string{"(wxid_new_0002, wxid_old_0001)", "--account wxid_new_0002", "keys extract"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no-keys error lacks %q: %v", want, err)
		}
	}
	if _, err := SyncSources(v, "wechat", "", false); !errors.As(err, &nk) {
		t.Fatalf("media, no keys: %v", err)
	}

	// An explicit account is taken whether or not it has keys.
	for _, name := range []string{"wxid_old_0001", "wxid_old", filepath.Join(root, "wxid_old_0001")} {
		got, err := SyncSources(v, "wechat", name, true)
		if err != nil || ids(got) != "wxid_old_0001" {
			t.Fatalf("%s: %v, %v", name, ids(got), err)
		}
	}
	if _, err := SyncSources(v, "wechat", "wxid_nobody", true); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatalf("unknown account: %v", err)
	}

	// Only the keyed one, then both, most recent first.
	giveKeys(t, v, root, "wxid_old_0001")
	if got, err := SyncSources(v, "wechat", "", true); err != nil || ids(got) != "wxid_old_0001" {
		t.Fatalf("one keyed: %v, %v", ids(got), err)
	}
	giveKeys(t, v, root, "wxid_new_0002")
	if got, err := SyncSources(v, "wechat", "", true); err != nil || ids(got) != "wxid_new_0002 wxid_old_0001" {
		t.Fatalf("both keyed: %v, %v", ids(got), err)
	}
}

func TestSyncSourcesSingleLocal(t *testing.T) {
	fakeWeChat(t, "wxid_solo_0001")
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	_, err = SyncSources(v, "wechat", "", true)
	var nk *NoKeysError
	if !errors.Is(err, ErrNoKeys) || errors.As(err, &nk) || !strings.HasPrefix(err.Error(), "wxid_solo_0001: ") {
		t.Fatalf("sync, one account without keys: %v", err)
	}
	// Media sync does not need keys.
	if got, err := SyncSources(v, "wechat", "", false); err != nil || ids(got) != "wxid_solo_0001" {
		t.Fatalf("media, one account: %v, %v", ids(got), err)
	}
}

func TestSyncSourcesAcrossPlatforms(t *testing.T) {
	root := fakeWeChat(t, "wxid_old_0001", "wxid_new_0002")
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// Without a platform, every registered driver is asked; QQ has no data
	// here, so the WeChat accounts are picked as with --platform wechat.
	var nk *NoKeysError
	if _, err := SyncSources(v, "", "", true); !errors.As(err, &nk) || strings.Join(nk.Accounts, " ") != "wxid_new_0002 wxid_old_0001" {
		t.Fatalf("no keys: %v", err)
	}
	for _, name := range []string{"wxid_old", "wechat:wxid_old_0001"} {
		if got, err := SyncSources(v, "", name, true); err != nil || ids(got) != "wxid_old_0001" || got[0].Platform != "wechat" {
			t.Fatalf("%s: %v, %v", name, got, err)
		}
	}
	giveKeys(t, v, root, "wxid_old_0001", "wxid_new_0002")
	if got, err := SyncSources(v, "", "", true); err != nil || ids(got) != "wxid_new_0002 wxid_old_0001" {
		t.Fatalf("both keyed: %v, %v", ids(got), err)
	}
}

func TestSyncSourcesNothingInstalled(t *testing.T) {
	fakeWeChat(t)
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// No platform has data: the primary (first registered) platform's
	// reason is the error.
	if _, err := SyncSources(v, "", "", true); !errors.Is(err, wechat.ErrNoWeChat) {
		t.Fatalf("nothing installed: %v", err)
	}
	if _, err := SyncSources(v, "qq", "", true); !errors.Is(err, qq.ErrNoQQ) || !source.NotInstalled(err) {
		t.Fatalf("no QQ: %v", err)
	}
}

func TestDiscoverError(t *testing.T) {
	a, b := errors.New("a"), errors.New("b")
	if err := discoverError(nil); err != nil {
		t.Fatalf("no errors: %v", err)
	}
	if err := discoverError(map[string]error{"qq": b, "wechat": a}); err != a {
		t.Fatalf("primary first: %v", err)
	}
	if err := discoverError(map[string]error{"qq": b}); !errors.Is(err, b) {
		t.Fatalf("others joined: %v", err)
	}
}

func TestKeysPathFor(t *testing.T) {
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	a := source.Account{Platform: "wechat", ID: "wxid_x_0001"}
	want := filepath.Join(v.SourceDir("wechat", "wxid_x_0001"), "keys.json")
	if got := KeysPathFor(v, a); got != want {
		t.Fatalf("KeysPathFor = %q, want %q", got, want)
	}
	if got := KeysPath(v, wechat.Account{Dir: filepath.Join("/x", "wxid_x_0001")}); got != want {
		t.Fatalf("deprecated KeysPath = %q, want %q", got, want)
	}
	if got := KeysPathFor(v, source.Account{Platform: "nope", ID: "x"}); got != "" {
		t.Fatalf("unknown platform: %q", got)
	}
}

func TestSyncKeepsGoingPastAFailingAccount(t *testing.T) {
	root := fakeWeChat(t, "wxid_a_0001", "wxid_b_0002")
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	giveKeys(t, v, root, "wxid_a_0001", "wxid_b_0002")

	// Neither account has a WeChat 4 layout: both are tried, and each
	// failure is reported against its account.
	rep, err := Sync(context.Background(), v, Options{NoMedia: true, NoExport: true, NoBackup: true}, nil)
	if err == nil {
		t.Fatal("sync of broken accounts succeeded")
	}
	if len(rep.Accounts) != 2 || rep.Accounts[0].Account != "wxid_b_0002" || rep.Accounts[1].Account != "wxid_a_0001" {
		t.Fatalf("accounts: %+v", rep.Accounts)
	}
	for _, a := range rep.Accounts {
		if a.Err == nil || !strings.Contains(err.Error(), a.Account+": ") {
			t.Errorf("%s: err %v; sync error %v", a.Account, a.Err, err)
		}
	}
	if rep.Account != "wxid_b_0002, wxid_a_0001" {
		t.Errorf("report account %q", rep.Account)
	}

	// One account named: its error alone, as before.
	rep, err = Sync(context.Background(), v, Options{Account: "wxid_a_0001", NoBackup: true}, nil)
	if err == nil || strings.Contains(err.Error(), "wxid_b") || len(rep.Accounts) != 1 {
		t.Fatalf("one account: %v, %+v", err, rep.Accounts)
	}
}

func TestSyncMediaEveryKeyedAccount(t *testing.T) {
	root := fakeWeChat(t, "wxid_a_0001", "wxid_b_0002", "wxid_c_0003")
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	giveKeys(t, v, root, "wxid_a_0001", "wxid_c_0003")
	ctx := context.Background()
	rep, err := SyncMedia(ctx, v, Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Accounts) != 2 || rep.Accounts[0].Account != "wxid_c_0003" || rep.Accounts[1].Account != "wxid_a_0001" {
		t.Fatalf("accounts: %+v", rep.Accounts)
	}
	if _, ok := rep.Durations[StageMedia]; !ok {
		t.Fatal("no media duration")
	}
	srcs, err := v.Sources(ctx)
	if err != nil || len(srcs) != 2 {
		t.Fatalf("sources: %+v, %v", srcs, err)
	}

	rep, err = SyncMedia(ctx, v, Options{Account: "wxid_b"}, nil)
	if err != nil || rep.Account != "wxid_b_0002" {
		t.Fatalf("named account: %q, %v", rep.Account, err)
	}
}

func TestReportTotals(t *testing.T) {
	r := &Report{Accounts: []AccountReport{
		{Account: "a", Changed: []string{"x"}, Failed: []string{"message/message_1.db"}, Added: 2, Revised: 1,
			Media: MediaReport{Checked: 3, Stored: 2, Pending: 1}},
		{Account: "b", Changed: []string{"y", "z"}, Failed: []string{"session/session.db"}, Added: 5,
			Media: MediaReport{Checked: 1, Missing: 1, Errors: 1}},
	}}
	r.total()
	if r.Account != "a, b" || len(r.Changed) != 3 || r.Added != 7 || r.Revised != 1 {
		t.Fatalf("totals: %+v", r)
	}
	if r.Media != (MediaReport{Checked: 4, Stored: 2, Pending: 1, Missing: 1, Errors: 1}) {
		t.Fatalf("media: %+v", r.Media)
	}
	if len(r.FailedEssential()) != 1 || len(r.Accounts[1].FailedAuxiliary()) != 1 || len(r.Accounts[1].FailedEssential()) != 0 {
		t.Fatalf("failed split: %v / %v", r.FailedEssential(), r.Accounts[1].FailedAuxiliary())
	}
}
