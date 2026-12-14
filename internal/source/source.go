// Package source defines the platform-agnostic Driver contract that unifies
// multi-account WeChat, QQ (NTQQ), and future messaging sources under one
// chatvault pipeline.
package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// ErrNoKeys means database keys have not been imported for the account.
var ErrNoKeys = errors.New("no database keys yet; import them with `chatvault keys import`")

// ErrNotInstalled means a platform has no usable local data on this machine:
// the app is not installed, was never logged in, or only data from a version
// chatvault does not read is there. Drivers' Discover errors match it (or
// os.ErrNotExist) in that case; test with NotInstalled.
var ErrNotInstalled = errors.New("platform data not found")

// NewNotInstalled returns a platform-specific sentinel error with the given
// text that matches ErrNotInstalled under errors.Is.
func NewNotInstalled(text string) error { return &notInstalledError{text} }

type notInstalledError struct{ text string }

func (e *notInstalledError) Error() string        { return e.text }
func (e *notInstalledError) Is(target error) bool { return target == ErrNotInstalled }

// NotInstalled reports whether err (typically from Driver.Discover) only says
// the platform is absent on this machine, as opposed to a real failure such as
// a permission error.
func NotInstalled(err error) bool {
	return errors.Is(err, ErrNotInstalled) || errors.Is(err, os.ErrNotExist)
}

// Account is one local messaging account discovered on this machine.
type Account struct {
	Platform string    // "wechat", "qq"
	ID       string    // stable account directory name or platform ID
	Self     string    // the account's own username/UIN when known
	Root     string    // local account data directory on disk
	RecentAt time.Time // latest local activity timestamp (for ordering)
}

// Ref returns the canonical "<platform>:<id>" reference.
func (a Account) Ref() string {
	if a.Platform == "" {
		return a.ID
	}
	return a.Platform + ":" + a.ID
}

// Event reports progress within one driver stage.
type Event struct {
	Stage string
	Item  string
	Done  int
	Total int
	Err   error
}

// KeyCoverage reports which databases an account's imported keys can open.
type KeyCoverage struct {
	Keys    int
	Opened  []string
	Missing []string
}

// PrepareResult summarizes the snapshot + decrypt stage for one account.
type PrepareResult struct {
	Changed  []string // relative DB paths whose decrypted copy changed
	Failed   []string // relative DB paths no key opened
	PlainDir string   // directory containing decrypted plain SQLite copies
}

// MergeResult summarizes Layer 1 ingestion for one account.
type MergeResult struct {
	Added   int
	Revised int
}

// MediaOptions controls media archiving for one account.
type MediaOptions struct {
	Rescan        bool
	UpgradeThumbs bool
	ImageDecoder  any // optional platform-specific decoder override for tests
}

// MediaResult summarizes media archiving for one account.
type MediaResult struct {
	Checked  int
	Stored   int
	Pending  int
	Missing  int
	Upgraded int
	Changed  int
	Errors   int
}

// Driver encapsulates all platform-specific discovery, key handling, database
// decryption, message ingestion, and media archiving.
type Driver interface {
	Platform() string
	DisplayName() string
	Root() string

	// Discover returns local accounts found on this machine, most recently
	// active first. If the platform has no local data, Discover returns an
	// error for which NotInstalled is true.
	Discover() ([]Account, error)
	FindAccount(query string) (Account, error)
	CheckLayout(acct Account) error

	// Key management (kept strictly inside platform drivers).
	KeyForms() string
	KeysPath(v *vault.Vault, acct Account) string
	HasKeys(v *vault.Vault, acct Account) bool
	ImportKeys(v *vault.Vault, acct Account, from string) (KeyCoverage, error)
	CheckKeys(v *vault.Vault, acct Account) (KeyCoverage, error)
	KeyHint(acct Account, multi bool) string
	EssentialDB(rel string) bool

	// Sync stages.
	Prepare(ctx context.Context, v *vault.Vault, acct Account, progress func(Event)) (PrepareResult, error)
	Merge(ctx context.Context, v *vault.Vault, src vault.Source, acct Account, plainDir, toolVersion string, progress func(Event)) (MergeResult, error)
	SyncMedia(ctx context.Context, v *vault.Vault, src vault.Source, acct Account, plainDir string, opt MediaOptions, progress func(Event)) (MediaResult, error)
}

var (
	regMu   sync.RWMutex
	drivers = map[string]Driver{}
	order   []string
)

// Register registers a platform driver. Re-registering the same platform name
// replaces it while keeping its order.
func Register(d Driver) {
	regMu.Lock()
	defer regMu.Unlock()
	name := d.Platform()
	if _, exists := drivers[name]; !exists {
		order = append(order, name)
	}
	drivers[name] = d
}

// Get returns the driver registered for platform.
func Get(platform string) (Driver, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	d, ok := drivers[strings.ToLower(strings.TrimSpace(platform))]
	return d, ok
}

// All returns all registered drivers in registration order.
func All() []Driver {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]Driver, 0, len(order))
	for _, name := range order {
		if d, ok := drivers[name]; ok {
			out = append(out, d)
		}
	}
	return out
}

// ParseRef splits "<platform>:<account>" when the prefix names a registered
// platform; otherwise it returns ("", ref).
func ParseRef(ref string) (platform, account string) {
	ref = strings.TrimSpace(ref)
	if p, a, ok := strings.Cut(ref, ":"); ok {
		p = strings.ToLower(strings.TrimSpace(p))
		if _, known := Get(p); known {
			return p, strings.TrimSpace(a)
		}
	}
	return "", ref
}

// PlatformTag returns a compact uppercase badge for UI rows ("WX", "QQ", ...).
func PlatformTag(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "wechat", "":
		return "WX"
	case "qq":
		return "QQ"
	default:
		return strings.ToUpper(platform)
	}
}

// FindAccount resolves a local account by optional platform and query
// (query may also be "<platform>:<account>").
func FindAccount(platform, query string) (Driver, Account, error) {
	if p, a := ParseRef(query); p != "" {
		if platform != "" && !strings.EqualFold(platform, p) {
			return nil, Account{}, fmt.Errorf("conflicting platform %q and source %q", platform, query)
		}
		platform, query = p, a
	}
	if platform != "" {
		d, ok := Get(platform)
		if !ok {
			return nil, Account{}, fmt.Errorf("unknown platform %q (supported: %s)", platform, strings.Join(PlatformNames(), ", "))
		}
		a, err := d.FindAccount(query)
		return d, a, err
	}
	// Search across all registered platforms.
	type match struct {
		d Driver
		a Account
	}
	var matches []match
	var firstErr error
	for _, d := range All() {
		a, err := d.FindAccount(query)
		if err == nil {
			matches = append(matches, match{d, a})
		} else if firstErr == nil && !errors.Is(err, os.ErrNotExist) {
			firstErr = err
		}
	}
	switch len(matches) {
	case 1:
		return matches[0].d, matches[0].a, nil
	case 0:
		if firstErr != nil {
			return nil, Account{}, firstErr
		}
		return nil, Account{}, fmt.Errorf("no local account matches %q", query)
	default:
		if query == "" {
			// Pick most recently active across platforms.
			slices.SortFunc(matches, func(x, y match) int {
				if x.a.RecentAt.Equal(y.a.RecentAt) {
					return strings.Compare(x.a.Ref(), y.a.Ref())
				}
				if x.a.RecentAt.After(y.a.RecentAt) {
					return -1
				}
				return 1
			})
			return matches[0].d, matches[0].a, nil
		}
		refs := make([]string, len(matches))
		for i, m := range matches {
			refs[i] = m.a.Ref()
		}
		return nil, Account{}, fmt.Errorf("account %q matches multiple platforms (%s); specify --platform or <platform>:<account>", query, strings.Join(refs, ", "))
	}
}

// DiscoverAll discovers local accounts across all registered platforms (or only
// platform when non-empty), sorted most recently active first. Missing
// platform roots (os.ErrNotExist) are reported in errs without blocking other
// platforms.
func DiscoverAll(platform string) ([]Account, map[string]error) {
	var ds []Driver
	if platform != "" {
		if d, ok := Get(platform); ok {
			ds = []Driver{d}
		} else {
			return nil, map[string]error{platform: fmt.Errorf("unknown platform %q", platform)}
		}
	} else {
		ds = All()
	}
	var all []Account
	errs := map[string]error{}
	for _, d := range ds {
		accts, err := d.Discover()
		if err != nil {
			errs[d.Platform()] = err
			continue
		}
		all = append(all, accts...)
	}
	slices.SortFunc(all, func(a, b Account) int {
		if a.RecentAt.Equal(b.RecentAt) {
			return strings.Compare(a.Ref(), b.Ref())
		}
		if a.RecentAt.After(b.RecentAt) {
			return -1
		}
		return 1
	})
	return all, errs
}

// PlatformNames lists registered platform identifiers.
func PlatformNames() []string {
	ds := All()
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Platform()
	}
	return out
}
