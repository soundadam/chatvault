// Package pipeline runs a sync: copy and decrypt each configured source's
// databases, merge what changed into the vault, parse new messages, archive
// local media, and bring every configured export and backup target up to date.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/source"
	_ "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
)

// Stage names, in order.
const (
	StageDecrypt = "decrypt"
	StageMerge   = "merge"
	StageParse   = "parse"
	StageMedia   = "media"
	StageExport  = "export"
	StageBackup  = "backup"
)

// Event is progress within a stage.
type Event struct {
	// Account names the source a per-account stage (decrypt, merge, media)
	// is working on when a sync covers more than one: its platform ("qq")
	// when that platform has only this account in the sync, else the
	// account ("wxid_a_1234", or "wechat:wxid_a_1234" across platforms).
	// Empty when the sync covers one source and for the shared stages.
	Account string
	Stage   string
	Item    string // database, chat, export or backup target
	Done    int
	Total   int
	Err     error
}

// Options say what to sync.
type Options struct {
	// Platform limits sync to one platform ("wechat", "qq"); empty covers all
	// registered platforms.
	Platform string
	// Account picks one account by directory name, username, path, or
	// "<platform>:<account>"; empty takes every account with keys.
	Account     string
	ToolVersion string
	// NoMedia skips the media archiving stage.
	NoMedia bool
	// RescanMedia re-checks previously audited missing/pending media rows.
	RescanMedia bool
	// UpgradeThumbs looks again at images archived only as a thumbnail and
	// archives the standard or HD original instead when it is now on disk.
	UpgradeThumbs bool
	// ImageDecoder optionally overrides the platform driver's image decoder
	// (tests); each driver type-asserts the decoder type it understands.
	ImageDecoder any
	// NoExport skips the export stage.
	NoExport bool
	// NoBackup skips the backup stage.
	NoBackup bool
	// Catalog stores contacts and the chat list only, no messages, so the
	// sync scope can be chosen first (see scope.go).
	Catalog bool
}

// MediaReport is the outcome of the media archiving stage.
type MediaReport struct {
	Checked int
	Stored  int
	Pending int
	Missing int
	// Upgraded counts thumbnail images replaced by a better variant.
	Upgraded int
	Changed  int
	Errors   int
}

// Report is the outcome of a sync.
type Report struct {
	Account string
	// Accounts holds each synced source's decrypt, merge and media outcome.
	Accounts  []AccountReport
	Changed   []string // databases with a new plain copy
	Failed    []string // databases no key opened
	Added     int
	Revised   int
	Parsed    int
	Media     MediaReport
	Exports   []export.Result
	Backups   []backup.Result
	Durations map[string]time.Duration
}

// legacyPlatform is the platform of sources recorded before chatvault read
// more than one platform; an empty platform means it.
const legacyPlatform = "wechat"

// EssentialDBFor reports whether platform's driver reads the database at rel.
// An empty or unregistered platform is taken as the legacy (WeChat) platform;
// with no driver for that either, every database counts as essential.
func EssentialDBFor(platform, rel string) bool {
	d, ok := source.Get(platform)
	if !ok {
		d, ok = source.Get(legacyPlatform)
	}
	if !ok {
		return true
	}
	return d.EssentialDB(rel)
}

// FailedEssential are the failed databases sync reads from; their data is
// not in this sync.
func (r *Report) FailedEssential() []string {
	if len(r.Accounts) > 0 {
		var out []string
		for i := range r.Accounts {
			out = append(out, r.Accounts[i].FailedEssential()...)
		}
		return out
	}
	return failedEssentialFor("", r.Failed)
}

// FailedAuxiliary are the failed databases sync does not read.
func (r *Report) FailedAuxiliary() []string {
	if len(r.Accounts) > 0 {
		var out []string
		for i := range r.Accounts {
			out = append(out, r.Accounts[i].FailedAuxiliary()...)
		}
		return out
	}
	return failedAuxiliaryFor("", r.Failed)
}

func failedEssentialFor(platform string, failed []string) []string {
	return slices.DeleteFunc(slices.Clone(failed), func(s string) bool { return !EssentialDBFor(platform, s) })
}

func failedAuxiliaryFor(platform string, failed []string) []string {
	return slices.DeleteFunc(slices.Clone(failed), func(s string) bool { return EssentialDBFor(platform, s) })
}

// KeysPathFor is where acct's database keys live in the vault, as its
// platform's driver keeps them; "" when the platform is not registered.
func KeysPathFor(v *vault.Vault, acct source.Account) string {
	d, ok := source.Get(acct.Platform)
	if !ok {
		return ""
	}
	return d.KeysPath(v, acct)
}

// ErrNoKeys means keys have not been imported for the account.
var ErrNoKeys = source.ErrNoKeys

// Sync runs every stage for the sources SyncSources picks: each source's
// databases are decrypted and merged in turn, then the shared stages (parse,
// media per source, configured exports, configured backups) run once. With
// several sources, one that fails does not stop the others.
func Sync(ctx context.Context, v *vault.Vault, opt Options, progress func(Event)) (*Report, error) {
	if progress == nil {
		progress = func(Event) {}
	}
	rep := &Report{Durations: map[string]time.Duration{}}
	ctx, opt = catalogMode(ctx, opt)
	accts, err := SyncSources(v, opt.Platform, opt.Account, true)
	if err != nil {
		return rep, err
	}
	rep.Account = accts[0].ID

	type ready struct {
		driver source.Driver
		acct   source.Account
		src    vault.Source
		plain  string
		at     int
	}
	var ok []ready
	var errs []error
	fail := func(at int, err error) bool {
		rep.Accounts[at].Err = err
		if len(accts) == 1 || ctx.Err() != nil {
			return true
		}
		errs = append(errs, fmt.Errorf("%s: %w", accts[at].Ref(), err))
		return false
	}
	labels := AccountLabels(accts)

	for i, acct := range accts {
		forward := forwarder(progress, labels[i])
		rep.Accounts = append(rep.Accounts, AccountReport{
			Platform: acct.Platform,
			Account:  acct.ID,
			Self:     acct.Self,
		})
		d, exists := source.Get(acct.Platform)
		if !exists {
			err := fmt.Errorf("unknown platform %q", acct.Platform)
			if fail(i, err) {
				rep.total()
				return rep, err
			}
			continue
		}
		t := time.Now()
		prep, err := d.Prepare(ctx, v, acct, forward)
		rep.Durations[StageDecrypt] += time.Since(t)
		rep.Accounts[i].Changed = prep.Changed
		rep.Accounts[i].Failed = prep.Failed
		if err != nil {
			if fail(i, err) {
				rep.total()
				return rep, err
			}
			continue
		}

		t = time.Now()
		src, err := v.EnsureSource(ctx, acct.Platform, acct.ID, acct.Self)
		if err == nil {
			var mres source.MergeResult
			var backfilled func() error
			if backfilled, err = scopeMerge(ctx, v, src, func(e Event) {
				e.Account = labels[i]
				progress(e)
			}); err == nil {
				mres, err = d.Merge(ctx, v, src, acct, prep.PlainDir, opt.ToolVersion, forward)
			}
			rep.Accounts[i].Added = mres.Added
			rep.Accounts[i].Revised = mres.Revised
			// An essential database no key opened was not re-read: keep the
			// backfill pending so the next sync reads the source in full again.
			// Auxiliary databases that Merge never reads do not block clearing it.
			if err == nil && len(failedEssentialFor(acct.Platform, prep.Failed)) == 0 {
				err = backfilled()
			}
		}
		rep.Durations[StageMerge] += time.Since(t)
		if err != nil {
			if fail(i, err) {
				rep.total()
				return rep, err
			}
			continue
		}
		ok = append(ok, ready{driver: d, acct: acct, src: src, plain: prep.PlainDir, at: i})
	}
	rep.total()
	if len(ok) == 0 {
		return rep, errors.Join(errs...)
	}

	t := time.Now()
	rep.Parsed, err = v.Reparse(ctx, func(done, total int) {
		progress(Event{Stage: StageParse, Done: done, Total: total})
	})
	if err == nil {
		_, err = v.EnsureSearchIndex(ctx, func(done, total int) {
			progress(Event{Stage: StageParse, Done: done, Total: total, Item: "search index"})
		})
	}
	rep.Durations[StageParse] = time.Since(t)
	if err != nil {
		return rep, err
	}

	if !opt.NoMedia {
		t = time.Now()
		mopt := source.MediaOptions{
			Rescan:        opt.RescanMedia,
			UpgradeThumbs: opt.UpgradeThumbs,
			ImageDecoder:  opt.ImageDecoder,
		}
		for _, r := range ok {
			mres, merr := r.driver.SyncMedia(ctx, v, r.src, r.acct, r.plain, mopt, forwarder(progress, labels[r.at]))
			rep.Accounts[r.at].Media = fromSourceMedia(mres)
			if merr != nil && fail(r.at, merr) {
				rep.total()
				return rep, merr
			}
		}
		rep.Durations[StageMedia] = time.Since(t)
		rep.total()
	}

	if !opt.NoExport {
		t = time.Now()
		rep.Exports, err = Export(ctx, v, progress)
		rep.Durations[StageExport] = time.Since(t)
		if err != nil {
			return rep, errors.Join(append(errs, err)...)
		}
	}
	if opt.NoBackup {
		return rep, errors.Join(errs...)
	}
	t = time.Now()
	rep.Backups, err = Backup(ctx, v, false, progress)
	rep.Durations[StageBackup] = time.Since(t)
	return rep, errors.Join(append(errs, err)...)
}

// forwarder passes a driver's progress on as the pipeline's, tagged with
// the account label (see Event.Account).
func forwarder(progress func(Event), account string) func(source.Event) {
	return func(e source.Event) {
		progress(Event{Account: account, Stage: e.Stage, Item: e.Item, Done: e.Done, Total: e.Total, Err: e.Err})
	}
}

// AccountLabels are the short names progress gives each of accts (see
// Event.Account): none for a single source; a platform's name when it has
// one account among accts; else the account, prefixed with its platform
// when accts span several.
func AccountLabels(accts []source.Account) []string {
	out := make([]string, len(accts))
	if len(accts) < 2 {
		return out
	}
	platform := func(a source.Account) string {
		return strings.ToLower(or(a.Platform, legacyPlatform))
	}
	per := map[string]int{}
	for _, a := range accts {
		per[platform(a)]++
	}
	for i, a := range accts {
		p := platform(a)
		switch {
		case per[p] == 1:
			out[i] = p
		case len(per) == 1:
			out[i] = a.ID
		default:
			out[i] = p + ":" + a.ID
		}
	}
	return out
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func fromSourceMedia(m source.MediaResult) MediaReport {
	return MediaReport{
		Checked:  m.Checked,
		Stored:   m.Stored,
		Pending:  m.Pending,
		Missing:  m.Missing,
		Upgraded: m.Upgraded,
		Changed:  m.Changed,
		Errors:   m.Errors,
	}
}

// Export runs every configured export target.
func Export(ctx context.Context, v *vault.Vault, progress func(Event)) ([]export.Result, error) {
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return nil, err
	}
	var out []export.Result
	for _, t := range ts {
		r, err := export.Run(ctx, v, t, func(name string, done, total int) {
			if progress != nil {
				progress(Event{Stage: StageExport, Item: name, Done: done, Total: total})
			}
		})
		out = append(out, r)
		if err != nil {
			return out, fmt.Errorf("export %s: %w", t.Name, err)
		}
	}
	return out, nil
}

// Backup runs every backup target. A target that fails (its drive not
// mounted, say) does not stop the others; every failure is returned.
func Backup(ctx context.Context, v *vault.Vault, force bool, progress func(Event)) ([]backup.Result, error) {
	ts, err := backup.Targets(ctx, v)
	if err != nil {
		return nil, err
	}
	var out []backup.Result
	var errs []error
	for _, t := range ts {
		r, err := backup.Run(ctx, v, t, force, func(name string, done, total int64) {
			if progress != nil {
				progress(Event{Stage: StageBackup, Item: name, Done: int(done >> 20), Total: int(total >> 20)})
			}
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("backup %s: %w", t.Name, err))
			continue
		}
		out = append(out, r)
	}
	return out, errors.Join(errs...)
}

// SyncMedia archives local media assets for the sources SyncSources picks
// without re-running database decryption or message ingestion.
func SyncMedia(ctx context.Context, v *vault.Vault, opt Options, progress func(Event)) (*Report, error) {
	if progress == nil {
		progress = func(Event) {}
	}
	rep := &Report{Durations: map[string]time.Duration{}}
	accts, err := SyncSources(v, opt.Platform, opt.Account, false)
	if err != nil {
		return rep, err
	}
	t := time.Now()
	defer func() { rep.Durations[StageMedia] = time.Since(t) }()
	labels := AccountLabels(accts)
	mopt := source.MediaOptions{
		Rescan:        opt.RescanMedia,
		UpgradeThumbs: opt.UpgradeThumbs,
		ImageDecoder:  opt.ImageDecoder,
	}
	var errs []error
	for i, acct := range accts {
		forward := forwarder(progress, labels[i])
		ar := AccountReport{Platform: acct.Platform, Account: acct.ID, Self: acct.Self}
		d, ok := source.Get(acct.Platform)
		var serr error
		if !ok {
			serr = fmt.Errorf("unknown platform %q", acct.Platform)
		} else {
			var src vault.Source
			src, serr = v.EnsureSource(ctx, acct.Platform, acct.ID, acct.Self)
			if serr == nil {
				plainDir := filepath.Join(v.SourceDir(acct.Platform, acct.ID), "plain")
				var mres source.MediaResult
				mres, serr = d.SyncMedia(ctx, v, src, acct, plainDir, mopt, forward)
				ar.Media = fromSourceMedia(mres)
			}
		}
		ar.Err = serr
		rep.Accounts = append(rep.Accounts, ar)
		if serr != nil {
			if len(accts) == 1 || ctx.Err() != nil {
				rep.total()
				return rep, serr
			}
			errs = append(errs, fmt.Errorf("%s: %w", acct.Ref(), serr))
		}
	}
	rep.total()
	return rep, errors.Join(errs...)
}
