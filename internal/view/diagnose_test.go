package view

import (
	"context"
	"errors"
	"testing"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// fakeDriver finds accts, or fails with err. The embedded nil Driver makes
// any call Diagnose has no business making panic.
type fakeDriver struct {
	source.Driver
	platform string
	accts    []source.Account
	err      error
	keyed    string // the ID of the account with keys
}

func (d *fakeDriver) Platform() string                    { return d.platform }
func (d *fakeDriver) Discover() ([]source.Account, error) { return d.accts, d.err }
func (d *fakeDriver) HasKeys(_ *vault.Vault, a source.Account) bool {
	return d.keyed != "" && a.ID == d.keyed
}

// fakeDrivers puts a fake in place of every registered driver until the
// test ends, so DiscoverAll never looks at this machine's own accounts. An
// empty HOME backs that up.
func fakeDrivers(t *testing.T) map[string]*fakeDriver {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	fakes := map[string]*fakeDriver{}
	for _, d := range source.All() {
		f := &fakeDriver{platform: d.Platform()}
		fakes[f.platform] = f
		source.Register(f)
		t.Cleanup(func() { source.Register(d) })
	}
	if fakes["wechat"] == nil || fakes["qq"] == nil {
		t.Fatalf("diagnose.go registers no WeChat or QQ driver: %v", source.PlatformNames())
	}
	return fakes
}

func TestDiagnose(t *testing.T) {
	ctx := context.Background()
	drivers := fakeDrivers(t)
	wx, qq := drivers["wechat"], drivers["qq"]
	v, src := openVault(t)
	check := func(what string, v *vault.Vault, want Setup) {
		t.Helper()
		if got := Diagnose(ctx, v); got != want {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}

	errWX, errQQ := errors.New("no WeChat"), errors.New("no QQ")
	check("nothing found, nothing wrong", v, Setup{Step: StepSource})
	qq.err = errQQ
	check("only QQ says why", v, Setup{Step: StepSource, Why: errQQ})
	wx.err = errWX
	check("WeChat's reason first", v, Setup{Step: StepSource, Why: errWX})

	// One platform is enough; the other's error no longer matters.
	qq.err, qq.accts = nil, []source.Account{{Platform: "qq", ID: "10001"}, {Platform: "qq", ID: "10002"}}
	check("no vault yet", nil, Setup{Step: StepKeys})
	check("no keys", v, Setup{Step: StepKeys})
	qq.keyed = "10002"
	check("keys for one account, never synced", v, Setup{Step: StepSync})

	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	check("synced", v, Setup{Step: StepNone})
}

func TestShortKeyHint(t *testing.T) {
	for in, want := range map[string]string{
		"run `chatvault keys extract --account x` (or `chatvault keys import --account x k.json`)": "chatvault keys extract --account x",
		"run `chatvault keys import --platform qq <qq_key.txt>`":                                   "chatvault keys import --platform qq <qq_key.txt>",
		"chatvault keys import": "chatvault keys import",
		"":                      "",
	} {
		if got := ShortKeyHint(in); got != want {
			t.Errorf("ShortKeyHint(%q) = %q, want %q", in, got, want)
		}
	}
}
