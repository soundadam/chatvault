package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

type stubDriver struct {
	platform string
	accts    []Account
	err      error
}

func (s *stubDriver) Platform() string             { return s.platform }
func (s *stubDriver) DisplayName() string          { return s.platform }
func (s *stubDriver) Root() string                 { return "/tmp/" + s.platform }
func (s *stubDriver) Discover() ([]Account, error) { return s.accts, s.err }
func (s *stubDriver) FindAccount(query string) (Account, error) {
	if s.err != nil {
		return Account{}, s.err
	}
	for _, a := range s.accts {
		if query == "" || a.ID == query || a.Self == query {
			return a, nil
		}
	}
	return Account{}, os.ErrNotExist
}
func (s *stubDriver) CheckLayout(Account) error             { return nil }
func (s *stubDriver) KeyForms() string                      { return "stub" }
func (s *stubDriver) KeysPath(*vault.Vault, Account) string { return "" }
func (s *stubDriver) HasKeys(*vault.Vault, Account) bool    { return false }
func (s *stubDriver) ImportKeys(*vault.Vault, Account, string) (KeyCoverage, error) {
	return KeyCoverage{}, nil
}
func (s *stubDriver) CheckKeys(*vault.Vault, Account) (KeyCoverage, error) { return KeyCoverage{}, nil }
func (s *stubDriver) KeyHint(Account, bool) string                         { return "" }
func (s *stubDriver) EssentialDB(string) bool                              { return true }
func (s *stubDriver) Prepare(context.Context, *vault.Vault, Account, func(Event)) (PrepareResult, error) {
	return PrepareResult{}, nil
}
func (s *stubDriver) Merge(context.Context, *vault.Vault, vault.Source, Account, string, string, func(Event)) (MergeResult, error) {
	return MergeResult{}, nil
}
func (s *stubDriver) SyncMedia(context.Context, *vault.Vault, vault.Source, Account, string, MediaOptions, func(Event)) (MediaResult, error) {
	return MediaResult{}, nil
}

func TestParseRefAndDiscover(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	Register(&stubDriver{
		platform: "stubwx",
		accts:    []Account{{Platform: "stubwx", ID: "wx1", Self: "u1", RecentAt: t1}},
	})
	Register(&stubDriver{
		platform: "stubqq",
		accts:    []Account{{Platform: "stubqq", ID: "qq1", Self: "12345", RecentAt: t2}},
	})

	if p, a := ParseRef("stubqq:qq1"); p != "stubqq" || a != "qq1" {
		t.Fatalf("ParseRef(stubqq:qq1) = (%q, %q)", p, a)
	}
	if p, a := ParseRef("unknown:foo"); p != "" || a != "unknown:foo" {
		t.Fatalf("ParseRef(unknown:foo) = (%q, %q)", p, a)
	}

	d, a, err := FindAccount("", "stubqq:qq1")
	if err != nil || d.Platform() != "stubqq" || a.ID != "qq1" {
		t.Fatalf("FindAccount = %v, %+v, %v", d, a, err)
	}

	all, _ := DiscoverAll("stubqq")
	if len(all) != 1 || all[0].ID != "qq1" {
		t.Fatalf("DiscoverAll(stubqq) = %+v", all)
	}
	if PlatformTag("wechat") != "WX" || PlatformTag("qq") != "QQ" {
		t.Fatalf("unexpected PlatformTag")
	}
}

func TestNotInstalled(t *testing.T) {
	errNoApp := NewNotInstalled("no app data")
	wrapped := fmt.Errorf("%w at /x; install it", errNoApp)
	if !NotInstalled(wrapped) || !errors.Is(wrapped, errNoApp) || !errors.Is(wrapped, ErrNotInstalled) {
		t.Fatalf("platform sentinel: %v", wrapped)
	}
	if wrapped.Error() != "no app data at /x; install it" {
		t.Fatalf("message changed: %q", wrapped.Error())
	}
	if errors.Is(wrapped, NewNotInstalled("no app data")) {
		t.Fatal("distinct sentinels match each other")
	}
	if !NotInstalled(fmt.Errorf("root: %w", os.ErrNotExist)) {
		t.Fatal("os.ErrNotExist is not installed")
	}
	if NotInstalled(os.ErrPermission) || NotInstalled(nil) {
		t.Fatal("other errors are real failures")
	}
}
