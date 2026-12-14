package wechat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sync"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// EssentialDB reports whether sync reads the WeChat database at rel (relative
// to db_storage): contacts, message/media shards, and hardlink.
func EssentialDB(rel string) bool {
	switch rel = filepath.ToSlash(rel); rel {
	case "contact/contact.db", "hardlink/hardlink.db":
		return true
	}
	return shardDB.MatchString(rel)
}

var shardDB = regexp.MustCompile(`^message/(message|media)_\d+\.db$`)

// Driver implements source.Driver for macOS WeChat 4.x.
type Driver struct {
	// DefaultDecoder constructs the default .dat image decoder for an account
	// (wired by internal/source/all to datcodec.New to avoid an import cycle).
	DefaultDecoder func(Account) AssetDecoder
	// KeyCoverageHook lets tests override KeyCoverage without encrypted DBs.
	KeyCoverageHook func(Account, [][]byte) ([]string, []string, error)
}

// NewDriver returns a WeChat 4.x source.Driver.
func NewDriver(defaultDecoder func(Account) AssetDecoder) *Driver {
	return &Driver{DefaultDecoder: defaultDecoder}
}

func (d *Driver) Platform() string    { return "wechat" }
func (d *Driver) DisplayName() string { return "WeChat 4.x" }
func (d *Driver) Root() string        { return Root() }
func (d *Driver) KeyForms() string    { return KeyForms }
func (d *Driver) EssentialDB(rel string) bool {
	return EssentialDB(rel)
}

func toSourceAccount(a Account) source.Account {
	return source.Account{
		Platform: "wechat",
		ID:       a.ID(),
		Self:     a.Username(),
		Root:     a.Dir,
		RecentAt: a.LastActive(),
	}
}

func (d *Driver) Discover() ([]source.Account, error) {
	accts, err := Accounts(d.Root())
	if err != nil {
		return nil, err
	}
	accts = ByRecentActivity(accts)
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
	return filepath.Join(v.SourceDir("wechat", acct.ID), "keys.json")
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
	a := Account{Dir: acct.Root}
	opened, missing, err := d.keyCoverage(a, keys)
	if err != nil {
		return source.KeyCoverage{}, err
	}
	cov := source.KeyCoverage{Keys: len(keys), Opened: opened, Missing: missing}
	if len(opened) == 0 {
		return cov, fmt.Errorf("none of the %d keys in %s opens a database of %s; they may belong to another account (--account) or be out of date; nothing imported", len(keys), from, acct.ID)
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
		return fmt.Sprintf("run `chatvault keys extract --account %s` (or `chatvault keys import --account %s keys.json`)", acct.ID, acct.ID)
	}
	return "run `chatvault keys extract` (or `chatvault keys import keys.json`)"
}

func (d *Driver) paths(v *vault.Vault, acct source.Account) Paths {
	dir := v.SourceDir("wechat", acct.ID)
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
		return source.PrepareResult{}, fmt.Errorf("%s: %w", acct.ID, source.ErrNoKeys)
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
	var shards []string
	for rel, db := range st.DBs {
		if db.Plain && !db.Merged && MessageDB(rel) {
			shards = append(shards, rel)
		}
	}
	contactRel := filepath.Join("contact", "contact.db")
	contacts := st.DBs[contactRel] != nil && st.DBs[contactRel].Plain && !st.DBs[contactRel].Merged
	if len(shards) == 0 && !contacts {
		return source.MergeResult{}, nil
	}
	run, err := v.BeginRun(ctx, src, toolVersion)
	if err != nil {
		return source.MergeResult{}, err
	}
	if contacts {
		cs, err := ReadContacts(ctx, p.Plain)
		if err != nil {
			return source.MergeResult{}, fmt.Errorf("contacts: %w", err)
		}
		if err := run.Contacts(ctx, cs); err != nil {
			return source.MergeResult{}, fmt.Errorf("contacts: %w", err)
		}
		st.DBs[contactRel].Merged = true
	}
	known, err := KnownUsernames(ctx, p.Plain)
	if err != nil {
		return source.MergeResult{}, err
	}
	for i, rel := range sortedShards(shards) {
		if progress != nil {
			progress(source.Event{Stage: "merge", Item: rel, Done: i, Total: len(shards)})
		}
		err := ReadMessages(ctx, filepath.Join(p.Plain, rel), known, func(chat string, msgs []vault.Message) error {
			return run.Messages(ctx, chat, msgs)
		})
		if err != nil {
			return source.MergeResult{}, fmt.Errorf("%s: %w", rel, err)
		}
		st.DBs[rel].Merged = true
		if err := st.Save(p.State); err != nil {
			return source.MergeResult{}, err
		}
	}
	if progress != nil {
		progress(source.Event{Stage: "merge", Done: len(shards), Total: len(shards)})
	}
	if err := run.Finish(ctx); err != nil {
		return source.MergeResult{}, err
	}
	if err := st.Save(p.State); err != nil {
		return source.MergeResult{}, err
	}
	return source.MergeResult{Added: run.Added, Revised: run.Revised}, nil
}

func (d *Driver) SyncMedia(ctx context.Context, v *vault.Vault, src vault.Source, acct source.Account, plainDir string, opt source.MediaOptions, progress func(source.Event)) (source.MediaResult, error) {
	var rep source.MediaResult
	a := Account{Dir: acct.Root}
	var dec AssetDecoder
	if opt.ImageDecoder != nil {
		dec, _ = opt.ImageDecoder.(AssetDecoder)
	}
	if dec == nil && d.DefaultDecoder != nil {
		dec = d.DefaultDecoder(a)
	}
	cands, err := v.PendingMedia(ctx, src.ID, opt.Rescan, dec != nil)
	if err != nil {
		return rep, err
	}
	if opt.UpgradeThumbs {
		thumbs, err := v.UpgradableImages(ctx, src.ID)
		if err != nil {
			return rep, err
		}
		cands = append(cands, thumbs...)
	}
	if len(cands) == 0 {
		return rep, nil
	}
	if plainDir == "" {
		plainDir = filepath.Join(v.SourceDir("wechat", acct.ID), "plain")
	}
	idx, err := OpenMediaIndex(ctx, a, plainDir)
	if err != nil {
		return rep, err
	}
	defer idx.Close()

	const batchSize = 500
	batch := make([]vault.Attachment, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		n, err := v.UpsertAttachments(ctx, batch)
		rep.Changed += n
		batch = batch[:0]
		return err
	}

	total := len(cands)
	workers := min(max(runtime.NumCPU(), 1), 8, total)

	type mediaResult struct {
		kind    string
		upgrade bool
		atts    []vault.Attachment
		err     error
	}

	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan vault.MediaCandidate, workers*2)
	results := make(chan mediaResult, workers*2)

	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for c := range jobs {
				if workCtx.Err() != nil {
					return
				}
				atts, err := idx.Resolve(workCtx, v, c, dec)
				select {
				case results <- mediaResult{kind: c.Kind, upgrade: c.StoredVariant != "", atts: atts, err: err}:
				case <-workCtx.Done():
					return
				}
			}
		})
	}

	go func() {
		defer close(jobs)
		for _, c := range cands {
			select {
			case jobs <- c:
			case <-workCtx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	var done int
	var flushErr error
	for r := range results {
		done++
		if r.err != nil {
			if errors.Is(r.err, context.Canceled) && ctx.Err() != nil {
				continue
			}
			rep.Errors++
			if progress != nil {
				progress(source.Event{Stage: "media", Item: r.kind, Done: done, Total: total, Err: r.err})
			}
			if len(r.atts) == 0 {
				continue
			}
		}
		rep.Checked++
		for _, att := range r.atts {
			switch att.Status {
			case vault.MediaStored:
				if r.upgrade {
					rep.Upgraded++
				} else {
					rep.Stored++
				}
			case vault.MediaPending:
				rep.Pending++
			case vault.MediaMissing:
				rep.Missing++
			}
			batch = append(batch, att)
		}
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				flushErr = err
				cancel()
				break
			}
		}
		if progress != nil && (done%50 == 0 || done == total) {
			progress(source.Event{Stage: "media", Item: r.kind, Done: done, Total: total})
		}
	}
	for range results {
	}
	if flushErr != nil {
		return rep, flushErr
	}
	if ctx.Err() != nil {
		_ = flush()
		return rep, ctx.Err()
	}
	if err := flush(); err != nil {
		return rep, err
	}
	return rep, nil
}

func sortedShards(s []string) []string {
	out := slices.Clone(s)
	slices.SortFunc(out, func(a, b string) int { return shardNum(a) - shardNum(b) })
	return out
}

func shardNum(rel string) int {
	var n int
	fmt.Sscanf(filepath.Base(rel), "message_%d.db", &n)
	return n
}
