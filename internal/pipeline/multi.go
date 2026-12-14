package pipeline

import (
	"errors"
	"fmt"
	"strings"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// AccountReport is one source's part of a sync: what its decrypt, merge
// and media stages did.
type AccountReport struct {
	Platform string // "wechat", "qq", ...
	Account  string // the account directory's name, its source in the vault
	Self     string // the account's own username
	Changed  []string
	Failed   []string
	Added    int
	Revised  int
	Media    MediaReport
	Err      error // why the account's part did not finish; nil if it did
}

// FailedEssential are the account's failed databases sync reads from.
func (r *AccountReport) FailedEssential() []string { return failedEssentialFor(r.Platform, r.Failed) }

// FailedAuxiliary are the account's failed databases sync does not read.
func (r *AccountReport) FailedAuxiliary() []string { return failedAuxiliaryFor(r.Platform, r.Failed) }

// total sums the accounts' parts up into r's own fields.
func (r *Report) total() {
	if len(r.Accounts) == 0 {
		return
	}
	ids := make([]string, len(r.Accounts))
	r.Changed, r.Failed, r.Added, r.Revised, r.Media = nil, nil, 0, 0, MediaReport{}
	for i, a := range r.Accounts {
		ids[i] = a.Account
		r.Changed = append(r.Changed, a.Changed...)
		r.Failed = append(r.Failed, a.Failed...)
		r.Added += a.Added
		r.Revised += a.Revised
		r.Media.add(a.Media)
	}
	r.Account = strings.Join(ids, ", ")
}

func (m *MediaReport) add(o MediaReport) {
	m.Checked += o.Checked
	m.Stored += o.Stored
	m.Pending += o.Pending
	m.Missing += o.Missing
	m.Upgraded += o.Upgraded
	m.Changed += o.Changed
	m.Errors += o.Errors
}

// NoKeysError means several local accounts exist and none has keys in the
// vault, so a sync cannot tell which to take. It wraps ErrNoKeys.
type NoKeysError struct {
	Accounts []string // the local accounts, most recently used first
}

func (e *NoKeysError) Error() string {
	return fmt.Sprintf("found %d accounts (%s) and none has database keys yet; "+
		"set each one to sync up with `chatvault keys extract --account <id>` "+
		"(or `chatvault keys import --account <id> <keyfile>`), e.g. --account %s",
		len(e.Accounts), strings.Join(e.Accounts, ", "), e.Accounts[0])
}

func (e *NoKeysError) Unwrap() error { return ErrNoKeys }

// HasKeysFor reports whether keys for acct are in the vault.
func HasKeysFor(v *vault.Vault, acct source.Account) bool {
	d, ok := source.Get(acct.Platform)
	if !ok {
		return false
	}
	return d.HasKeys(v, acct)
}

// SyncSources picks the local sources a sync covers across all registered
// platforms (or only platform when non-empty). A name (directory ID, username,
// path, or "<platform>:<account>") picks that source alone. Without one it
// takes every local source with keys, most recently active first.
func SyncSources(v *vault.Vault, platform, name string, needKeys bool) ([]source.Account, error) {
	if name != "" {
		_, a, err := source.FindAccount(platform, name)
		if err != nil {
			return nil, err
		}
		return []source.Account{a}, nil
	}
	all, errs := source.DiscoverAll(platform)
	if len(all) == 0 {
		if platform != "" {
			if err := errs[platform]; err != nil {
				return nil, err
			}
		}
		if err := discoverError(errs); err != nil {
			return nil, err
		}
		return nil, errors.New("no local messaging accounts found")
	}
	var out []source.Account
	for _, a := range all {
		if HasKeysFor(v, a) {
			out = append(out, a)
		}
	}
	switch {
	case len(out) > 0:
		return out, nil
	case len(all) == 1 && needKeys:
		return nil, fmt.Errorf("%s: %w", all[0].ID, ErrNoKeys)
	case len(all) == 1:
		return all, nil
	}
	ids := make([]string, len(all))
	for i, a := range all {
		ids[i] = a.ID
	}
	return nil, &NoKeysError{Accounts: ids}
}

// discoverError is why discovery found no account: the primary (first
// registered) platform's error when it has one, else every platform's error
// in registration order.
func discoverError(errs map[string]error) error {
	names := source.PlatformNames()
	if len(names) > 0 && errs[names[0]] != nil {
		return errs[names[0]]
	}
	var joined []error
	for _, name := range names {
		if err := errs[name]; err != nil {
			joined = append(joined, err)
		}
	}
	return errors.Join(joined...)
}
