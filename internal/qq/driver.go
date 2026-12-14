package qq

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// Driver implements source.Driver for macOS NTQQ.
type Driver struct {
	// KeyCoverageHook lets tests override KeyCoverage without encrypted DBs.
	KeyCoverageHook func(Account, [][]byte) ([]string, []string, error)
}

// NewDriver returns an NTQQ source.Driver.
func NewDriver() *Driver { return &Driver{} }

func (d *Driver) Platform() string            { return "qq" }
func (d *Driver) DisplayName() string         { return "QQ (NTQQ)" }
func (d *Driver) Root() string                { return Root() }
func (d *Driver) KeyForms() string            { return KeyForms }
func (d *Driver) EssentialDB(rel string) bool { return EssentialDB(rel) }

func toSourceAccount(a Account) source.Account {
	return source.Account{
		Platform: "qq",
		ID:       a.ID(),
		Root:     a.Dir,
		RecentAt: a.LastActive(),
	}
}

func (d *Driver) Discover() ([]source.Account, error) {
	accts, err := Accounts(d.Root())
	if err != nil {
		return nil, err
	}
	out := make([]source.Account, len(accts))
	for i, a := range accts {
		out[i] = toSourceAccount(a)
	}
	return out, nil
}

func (d *Driver) FindAccount(query string) (source.Account, error) {
	a, err := FindAccount(d.Root(), query)
	if err != nil {
		return source.Account{}, err
	}
	return toSourceAccount(a), nil
}

func (d *Driver) CheckLayout(acct source.Account) error {
	return Account{Dir: acct.Root}.CheckLayout()
}

func (d *Driver) KeysPath(v *vault.Vault, acct source.Account) string {
	return filepath.Join(v.SourceDir("qq", acct.ID), "keys.json")
}

func (d *Driver) HasKeys(v *vault.Vault, acct source.Account) bool {
	_, err := os.Stat(d.KeysPath(v, acct))
	return err == nil
}

func (d *Driver) keyCoverage(a Account, keys [][]byte) ([]string, []string, error) {
	if d.KeyCoverageHook != nil {
		return d.KeyCoverageHook(a, keys)
	}
	return KeyCoverage(a, keys)
}

func (d *Driver) ImportKeys(v *vault.Vault, acct source.Account, from string) (source.KeyCoverage, error) {
	keys, err := LoadKeys(from)
	if err != nil {
		return source.KeyCoverage{}, err
	}
	opened, missing, err := d.keyCoverage(Account{Dir: acct.Root}, keys)
	if err != nil {
		return source.KeyCoverage{}, err
	}
	cov := source.KeyCoverage{Keys: len(keys), Opened: opened, Missing: missing}
	if len(opened) == 0 {
		return cov, fmt.Errorf("none of the %d keys in %s opens an NTQQ database of %s; check --account or dbkey; nothing imported", len(keys), from, acct.ID)
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return cov, err
	}
	dst := d.KeysPath(v, acct)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return cov, err
	}
	if err := os.WriteFile(dst+".tmp", data, 0o600); err != nil {
		return cov, err
	}
	if err := os.Rename(dst+".tmp", dst); err != nil {
		return cov, err
	}
	return cov, nil
}

func (d *Driver) CheckKeys(v *vault.Vault, acct source.Account) (source.KeyCoverage, error) {
	keys, err := LoadKeys(d.KeysPath(v, acct))
	if err != nil {
		return source.KeyCoverage{}, err
	}
	opened, missing, err := d.keyCoverage(Account{Dir: acct.Root}, keys)
	return source.KeyCoverage{Keys: len(keys), Opened: opened, Missing: missing}, err
}

func (d *Driver) KeyHint(acct source.Account, multi bool) string {
	if multi {
		return fmt.Sprintf("run `chatvault keys extract --platform qq --account %s` (or `chatvault keys import --platform qq --account %s <qq_key.txt>`)", acct.ID, acct.ID)
	}
	return "run `chatvault keys extract --platform qq` (or `chatvault keys import --platform qq <qq_key.txt>`)"
}

func (d *Driver) paths(v *vault.Vault, acct source.Account) Paths {
	dir := v.SourceDir("qq", acct.ID)
	return Paths{
		Snapshot: filepath.Join(dir, "snapshot"),
		Plain:    filepath.Join(dir, "plain"),
		State:    filepath.Join(dir, "state.json"),
		Keys:     d.KeysPath(v, acct),
	}
}

func (d *Driver) Prepare(ctx context.Context, v *vault.Vault, acct source.Account, progress func(source.Event)) (source.PrepareResult, error) {
	a := Account{Dir: acct.Root}
	if err := a.CheckLayout(); err != nil {
		return source.PrepareResult{}, err
	}
	p := d.paths(v, acct)
	keys, err := LoadKeys(p.Keys)
	if errors.Is(err, os.ErrNotExist) {
		return source.PrepareResult{}, fmt.Errorf("%s: %w", acct.Ref(), source.ErrNoKeys)
	}
	if err != nil {
		return source.PrepareResult{}, err
	}
	st, err := LoadState(p.State)
	if err != nil {
		return source.PrepareResult{}, err
	}
	changed, failed, err := Prepare(ctx, a, p, st, keys, func(e Event) {
		if progress == nil {
			return
		}
		ev := source.Event{Stage: "decrypt", Item: e.DB, Done: e.Done, Total: e.Total, Err: e.Err}
		if ev.Err != nil && !EssentialDB(e.DB) {
			ev.Err = nil
		}
		progress(ev)
	})
	if serr := st.Save(p.State); err == nil {
		err = serr
	}
	return source.PrepareResult{Changed: changed, Failed: failed, PlainDir: p.Plain}, err
}

func (d *Driver) Merge(ctx context.Context, v *vault.Vault, src vault.Source, acct source.Account, plainDir, toolVersion string, progress func(source.Event)) (source.MergeResult, error) {
	p := d.paths(v, acct)
	if plainDir != "" {
		p.Plain = plainDir
	}
	st, err := LoadState(p.State)
	if err != nil {
		return source.MergeResult{}, err
	}
	var pending []string
	for rel, db := range st.DBs {
		if db.Plain && !db.Merged {
			pending = append(pending, rel)
		}
	}
	if len(pending) == 0 {
		return source.MergeResult{}, nil
	}
	run, err := v.BeginRun(ctx, src, toolVersion)
	if err != nil {
		return source.MergeResult{}, err
	}
	if err := readPlainDBs(ctx, run, p.Plain, progress); err != nil {
		return source.MergeResult{}, err
	}
	for _, rel := range pending {
		st.DBs[rel].Merged = true
	}
	if err := run.Finish(ctx); err != nil {
		return source.MergeResult{}, err
	}
	if err := st.Save(p.State); err != nil {
		return source.MergeResult{}, err
	}
	return source.MergeResult{Added: run.Added, Revised: run.Revised}, nil
}

func (d *Driver) SyncMedia(_ context.Context, _ *vault.Vault, _ vault.Source, _ source.Account, _ string, _ source.MediaOptions, _ func(source.Event)) (source.MediaResult, error) {
	return source.MediaResult{}, nil
}
