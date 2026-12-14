package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/source"
	sourceall "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

// fakeAccounts makes WeChat 4 account directories under a scratch HOME,
// the first one the most recently used, and returns them.
func fakeAccounts(t *testing.T, ids ...string) []wechat.Account {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := wechat.Root()
	if !strings.HasPrefix(root, home) {
		t.Skip("WeChat root does not follow HOME here")
	}
	var out []wechat.Account
	for i, id := range ids {
		a := wechat.Account{Dir: filepath.Join(root, id)}
		for _, rel := range []string{"contact/contact.db", "message/message_0.db", "session/session.db"} {
			p := filepath.Join(a.DBDir(), rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		at := time.Now().Add(-time.Duration(i) * time.Hour)
		if err := os.Chtimes(filepath.Join(a.DBDir(), "message"), at, at); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func importFakeKeys(t *testing.T, dir string, a wechat.Account) {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	p := pipeline.KeysPathFor(v, source.Account{Platform: "wechat", ID: a.ID(), Root: a.Dir})
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(`{"keys": ["`+strings.Repeat("0", 64)+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckKeysAcrossAccounts(t *testing.T) {
	sourceall.Register()
	t.Cleanup(func() { sourceall.WeChatDriver.KeyCoverageHook = nil })
	essentialMissing := false
	sourceall.WeChatDriver.KeyCoverageHook = func(a wechat.Account, keys [][]byte) ([]string, []string, error) {
		if essentialMissing {
			return []string{"contact/contact.db"}, []string{"message/message_0.db", "session/session.db"}, nil
		}
		return []string{"contact/contact.db", "message/message_0.db"}, []string{"session/session.db"}, nil
	}
	accts := fakeAccounts(t, "wxid_main_0001", "wxid_alt_0002")
	dir := t.TempDir()
	if v, err := vault.Open(dir); err != nil {
		t.Fatal(err)
	} else {
		v.Close()
	}

	// No account has keys: that fails, naming each account.
	code, out, _ := runCLI(dir, "", "check")
	if code == 0 || strings.Count(out, "FAIL  keys for") != 2 ||
		!strings.Contains(out, "chatvault keys extract --account wxid_alt_0002") {
		t.Fatalf("no keys (%d):\n%s", code, out)
	}

	// One configured and passing: the other is only skipped, and the
	// auxiliary database no key opens is a note, not a failure.
	importFakeKeys(t, dir, accts[0])
	code, out, _ = runCLI(dir, "", "check")
	for _, want := range []string{
		"ok    keys for wxid_main_0001: 1 keys open all 2 databases sync reads",
		"1 auxiliary database no key opens, which sync does not read: session/session.db",
		"skip  account wxid_alt_0002: not configured (run `chatvault keys extract --account wxid_alt_0002` to include it)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("one keyed: want %q in:\n%s", want, out)
		}
	}
	if code != 0 || strings.Contains(out, "FAIL") {
		t.Fatalf("one keyed failed (%d):\n%s", code, out)
	}

	// An essential database no key opens fails, with what to do.
	essentialMissing = true
	code, out, _ = runCLI(dir, "", "check")
	if code == 0 || !strings.Contains(out, "FAIL  keys for wxid_main_0001: 1 keys open 1 of 2 databases sync reads; no key for message/message_0.db") ||
		!strings.Contains(out, "keys extract --account wxid_main_0001") {
		t.Fatalf("essential missing (%d):\n%s", code, out)
	}
}

func TestCheckSingleAccountWithoutKeys(t *testing.T) {
	fakeAccounts(t, "wxid_solo_0001")
	dir := t.TempDir()
	if v, err := vault.Open(dir); err != nil {
		t.Fatal(err)
	} else {
		v.Close()
	}
	code, out, _ := runCLI(dir, "", "check")
	if code == 0 || !strings.Contains(out, "FAIL  keys for wxid_solo_0001: not imported") ||
		!strings.Contains(out, "run `chatvault keys extract` (or `chatvault keys import keys.json`)") {
		t.Fatalf("single account (%d):\n%s", code, out)
	}
}

func TestCheckNoPlatformInstalled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(qq.EnvRoot, filepath.Join(home, "no-qq"))
	if !strings.HasPrefix(wechat.Root(), home) {
		t.Skip("WeChat root does not follow HOME here")
	}
	code, out, _ := runCLI(t.TempDir(), "", "check")
	// Neither platform has local data: one failure, the first platform's
	// reason, and no per-platform error line.
	if code == 0 || strings.Count(out, "FAIL") != 1 ||
		!strings.Contains(out, "FAIL  no WeChat 4.x data at ") ||
		strings.Contains(out, "WeChat 4.x: ") || strings.Contains(out, "NTQQ") {
		t.Fatalf("nothing installed (%d):\n%s", code, out)
	}
}
