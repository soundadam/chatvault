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
