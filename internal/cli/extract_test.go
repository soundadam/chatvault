package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/wechat"
)

// extractKeys must not reach sudo, WeChat or the network when it has no
// terminal, because sudo needs one for the password.
func TestExtractRefusesWithoutTerminal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("key extraction is macOS only")
	}
	app := &App{Out: io.Discard, Err: io.Discard}
	err := app.extractKeys(context.Background(), "", 180, false, 0, false)
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("extractKeys = %v, want a terminal error", err)
	}
}

func makeFakeAccounts(t *testing.T, ids ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, id := range ids {
		if err := os.MkdirAll(filepath.Join(root, id, "db_storage"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestResolveExtractAccountAutoSelectsSingleActive(t *testing.T) {
	root := makeFakeAccounts(t, "wxid_personal_1111", "wxid_work_2222")
	var out bytes.Buffer
	app := &App{In: strings.NewReader(""), Out: &out, Err: io.Discard}
	activeFn := func(context.Context, []wechat.Account) map[string]int {
		return map[string]int{"wxid_work_2222": 4321}
	}
	acct, pid, err := app.resolveExtractAccount(context.Background(), root, "", activeFn)
	if err != nil {
		t.Fatalf("resolveExtractAccount: %v", err)
	}
	if acct.ID() != "wxid_work_2222" || pid != 4321 {
		t.Fatalf("got (%s, %d), want (wxid_work_2222, 4321)", acct.ID(), pid)
	}
	if !strings.Contains(out.String(), "wxid_work_2222") {
		t.Fatalf("output missing auto-detected account: %q", out.String())
	}
}

func TestResolveExtractAccountInteractivePromptForMultiple(t *testing.T) {
	root := makeFakeAccounts(t, "wxid_a_1111", "wxid_b_2222")
	var out bytes.Buffer
	app := &App{In: strings.NewReader("2\n"), Out: &out, Err: io.Discard}
	activeFn := func(context.Context, []wechat.Account) map[string]int {
		return map[string]int{"wxid_a_1111": 1001, "wxid_b_2222": 2002}
	}
	acct, pid, err := app.resolveExtractAccount(context.Background(), root, "", activeFn)
	if err != nil {
		t.Fatalf("resolveExtractAccount: %v", err)
	}
	if acct.ID() != "wxid_b_2222" || pid != 2002 {
		t.Fatalf("got (%s, %d), want (wxid_b_2222, 2002)", acct.ID(), pid)
	}
	if !strings.Contains(out.String(), "[active, PID 1001]") || !strings.Contains(out.String(), "[active, PID 2002]") {
		t.Fatalf("prompt output missing active tags: %q", out.String())
	}
}

func TestResolveExtractAccountInvalidChoice(t *testing.T) {
	root := makeFakeAccounts(t, "wxid_a_1111", "wxid_b_2222")
	app := &App{In: strings.NewReader("9\n"), Out: io.Discard, Err: io.Discard}
	if _, _, err := app.resolveExtractAccount(context.Background(), root, "", nil); err == nil {
		t.Fatal("expected error for out-of-range selection")
	}
}

func TestExtractQQRefusesWithoutTerminal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("key extraction is macOS only")
	}
	app := &App{Out: io.Discard, Err: io.Discard}
	err := app.extractQQKeys(context.Background(), "", 180, 0)
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("extractQQKeys = %v, want a terminal error", err)
	}
}

func makeFakeQQAccounts(t *testing.T, ids ...string) string {
	t.Helper()
	root := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range ids {
		dbDir := filepath.Join(root, id, "nt_db")
		if err := os.MkdirAll(dbDir, 0o700); err != nil {
			t.Fatal(err)
		}
		msgDB := filepath.Join(dbDir, "nt_msg.db")
		if err := os.WriteFile(msgDB, []byte("dummy"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Earlier ids have newer mtimes so Accounts() preserves ids order.
		mt := base.Add(-time.Duration(i) * time.Minute)
		for _, p := range []string{msgDB, dbDir, filepath.Join(root, id)} {
			if err := os.Chtimes(p, mt, mt); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func TestResolveQQExtractAccountAutoSelectsActive(t *testing.T) {
	root := makeFakeQQAccounts(t, "nt_qq_aaaa", "nt_qq_bbbb")
	var out bytes.Buffer
	app := &App{In: strings.NewReader(""), Out: &out, Err: io.Discard}
	activeFn := func(context.Context, []qq.Account) map[string]int {
		return map[string]int{"nt_qq_bbbb": 7777}
	}
	acct, pid, err := app.resolveQQExtractAccount(context.Background(), root, "", activeFn)
	if err != nil {
		t.Fatalf("resolveQQExtractAccount: %v", err)
	}
	if acct.ID() != "nt_qq_bbbb" || pid != 7777 {
		t.Fatalf("got (%s, %d), want (nt_qq_bbbb, 7777)", acct.ID(), pid)
	}
}

func TestResolveQQExtractAccountInteractive(t *testing.T) {
	root := makeFakeQQAccounts(t, "nt_qq_aaaa", "nt_qq_bbbb")
	var out bytes.Buffer
	app := &App{In: strings.NewReader("2\n"), Out: &out, Err: io.Discard}
	acct, _, err := app.resolveQQExtractAccount(context.Background(), root, "", nil)
	if err != nil {
		t.Fatalf("resolveQQExtractAccount: %v", err)
	}
	if acct.ID() != "nt_qq_bbbb" {
		t.Fatalf("got %s, want nt_qq_bbbb", acct.ID())
	}
}

func TestResolveExtractPlatform(t *testing.T) {
	wxRoot := makeFakeAccounts(t, "wxid_a_1111")
	qqRoot := makeFakeQQAccounts(t, "nt_qq_aaaa")
	empty := t.TempDir()

	// Only QQ present -> auto-select qq.
	app := &App{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}
	if got, err := app.resolveExtractPlatform(empty, qqRoot, ""); err != nil || got != "qq" {
		t.Fatalf("only qq = (%q, %v), want (qq, nil)", got, err)
	}

	// Both present, --account uniquely matches QQ -> auto-select qq.
	if got, err := app.resolveExtractPlatform(wxRoot, qqRoot, "nt_qq_aaaa"); err != nil || got != "qq" {
		t.Fatalf("account matches qq = (%q, %v), want (qq, nil)", got, err)
	}

	// Both present on TTY, user chooses 2 -> qq.
	var out bytes.Buffer
	appTTY := &App{In: strings.NewReader("2\n"), Out: &out, Err: io.Discard, StdinTTY: true}
	if got, err := appTTY.resolveExtractPlatform(wxRoot, qqRoot, ""); err != nil || got != "qq" {
		t.Fatalf("interactive pick 2 = (%q, %v), want (qq, nil)", got, err)
	}
	if !strings.Contains(out.String(), "WeChat") || !strings.Contains(out.String(), "QQ (NTQQ)") {
		t.Fatalf("prompt output missing platforms: %q", out.String())
	}
}
