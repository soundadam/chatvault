// Package pipeline runs a sync: copy and decrypt the platform's databases,
// merge what changed into the vault, parse new messages, and bring every
// export and backup target up to date. Each stage skips work an earlier sync already
// did, so a sync with nothing new takes moments.
package pipeline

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
	"time"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
	"github.com/soundadam/chatvault/internal/wechat/datcodec"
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
	Stage string
	Item  string // database, chat, export or backup target
	Done  int
	Total int
	Err   error
}

// Options say what to sync.
type Options struct {
	// Account picks a WeChat account by directory name or username; empty
	// takes the only (or most recently used) one.
	Account     string
	ToolVersion string
	// NoMedia skips the media archiving stage.
	NoMedia bool
	// RescanMedia re-checks previously audited missing/pending media rows.
	RescanMedia bool
	// UpgradeThumbs looks again at images archived only as a thumbnail and
	// archives the standard or HD original instead when it is now on disk.
	UpgradeThumbs bool
	// ImageDecoder optionally decodes platform-specific image assets.
	ImageDecoder wechat.AssetDecoder
	// NoExport skips the export stage.
	NoExport bool
	// NoBackup skips the backup stage.
	NoBackup bool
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
	Account   string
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

// EssentialDB reports whether sync reads the database at rel (relative to the
// account's db_storage): the contacts, the message shards, and the hardlink
// and media_* databases media archiving looks files and voice notes up in.
// Any other database is auxiliary: one no key opens costs nothing.
func EssentialDB(rel string) bool {
	switch rel = filepath.ToSlash(rel); rel {
	case "contact/contact.db", "hardlink/hardlink.db":
		return true
	}
	return shardDB.MatchString(rel)
}

// shardDB matches the numbered message and media shards, not look-alikes
// such as message/message_resource.db.
var shardDB = regexp.MustCompile(`^message/(message|media)_\d+\.db$`)

// FailedEssential are the failed databases sync reads from; their data is
// not in this sync.
func (r *Report) FailedEssential() []string {
	return slices.DeleteFunc(slices.Clone(r.Failed), func(s string) bool { return !EssentialDB(s) })
}

// FailedAuxiliary are the failed databases sync does not read.
func (r *Report) FailedAuxiliary() []string {
	return slices.DeleteFunc(slices.Clone(r.Failed), EssentialDB)
}

// KeysPath is where a source's database keys live.
func KeysPath(v *vault.Vault, acct wechat.Account) string {
	return filepath.Join(v.SourceDir("wechat", acct.ID()), "keys.json")
}

// ErrNoKeys means keys have not been imported for the account.
var ErrNoKeys = errors.New("no database keys yet; import them with `chatvault keys import keys.json`")

// Sync runs every stage.
func Sync(ctx context.Context, v *vault.Vault, opt Options, progress func(Event)) (*Report, error) {
	if progress == nil {
		progress = func(Event) {}
	}
	rep := &Report{Durations: map[string]time.Duration{}}
	acct, err := wechat.FindAccount(wechat.Root(), opt.Account)
	if err != nil {
		return rep, err
	}
	rep.Account = acct.ID()
	if err := acct.CheckLayout(); err != nil {
		return rep, err
	}
	dir := v.SourceDir("wechat", acct.ID())
	p := wechat.Paths{
		Snapshot: filepath.Join(dir, "snapshot"),
		Plain:    filepath.Join(dir, "plain"),
		State:    filepath.Join(dir, "state.json"),
		Keys:     KeysPath(v, acct),
	}
	keys, err := wechat.LoadKeys(p.Keys)
	if errors.Is(err, os.ErrNotExist) {
		return rep, fmt.Errorf("%s: %w", acct.ID(), ErrNoKeys)
	}
	if err != nil {
		return rep, err
	}
	st, err := wechat.LoadState(p.State)
	if err != nil {
		return rep, err
	}

	t := time.Now()
	rep.Changed, rep.Failed, err = wechat.Prepare(ctx, acct, p, st, keys, func(e wechat.Event) {
		ev := Event{Stage: StageDecrypt, Item: e.DB, Done: e.Done, Total: e.Total, Err: e.Err}
		if ev.Err != nil && !EssentialDB(e.DB) {
			// Sync reads nothing from it; the report sums such databases
			// up on one line instead of warning about each, every sync.
			ev.Err = nil
		}
		progress(ev)
	})
	if serr := st.Save(p.State); err == nil {
		err = serr
	}
	rep.Durations[StageDecrypt] = time.Since(t)
	if err != nil {
		return rep, err
	}

	t = time.Now()
	src, err := v.EnsureSource(ctx, "wechat", acct.ID(), acct.Username())
	if err != nil {
		return rep, err
	}
	var runs int
	if err := v.DB.QueryRowContext(ctx, "SELECT count(*) FROM runs").Scan(&runs); err != nil {
		return rep, err
	}
	if err := merge(ctx, v, src, acct, p, st, opt.ToolVersion, rep, progress); err != nil {
		return rep, err
	}
	if runs == 0 {
		if err := defaultTargets(ctx, v); err != nil {
			return rep, err
		}
	}
	rep.Durations[StageMerge] = time.Since(t)

	t = time.Now()
	rep.Parsed, err = v.Reparse(ctx, func(done, total int) {
		progress(Event{Stage: StageParse, Done: done, Total: total})
	})
	if err == nil {
		// A vault from before the search index gets it filled once.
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
		rep.Media, err = syncMediaForAccount(ctx, v, src, acct, p.Plain, opt, progress)
		rep.Durations[StageMedia] = time.Since(t)
		if err != nil {
			return rep, err
		}
	}

	if !opt.NoExport {
		t = time.Now()
		rep.Exports, err = Export(ctx, v, progress)
		rep.Durations[StageExport] = time.Since(t)
		if err != nil {
			return rep, err
		}
	}
	if opt.NoBackup {
		return rep, nil
	}
	t = time.Now()
	rep.Backups, err = Backup(ctx, v, false, progress)
	rep.Durations[StageBackup] = time.Since(t)
	return rep, err
}

// merge takes in the contacts and every message shard not yet merged in its
// current form.
func merge(ctx context.Context, v *vault.Vault, src vault.Source, acct wechat.Account, p wechat.Paths,
	st *wechat.State, toolVersion string, rep *Report, progress func(Event)) error {
	var shards []string
	for rel, d := range st.DBs {
		if d.Plain && !d.Merged && wechat.MessageDB(rel) {
			shards = append(shards, rel)
		}
	}
	contactRel := filepath.Join("contact", "contact.db")
	contacts := st.DBs[contactRel] != nil && st.DBs[contactRel].Plain && !st.DBs[contactRel].Merged
	if len(shards) == 0 && !contacts {
		return nil
	}
	run, err := v.BeginRun(ctx, src, toolVersion)
	if err != nil {
		return err
	}
	if contacts {
		cs, err := wechat.ReadContacts(ctx, p.Plain)
		if err != nil {
			return fmt.Errorf("contacts: %w", err)
		}
		if err := run.Contacts(ctx, cs); err != nil {
			return fmt.Errorf("contacts: %w", err)
		}
		st.DBs[contactRel].Merged = true
	}
	known, err := wechat.KnownUsernames(ctx, p.Plain)
	if err != nil {
		return err
	}
	for i, rel := range sortedShards(shards) {
		progress(Event{Stage: StageMerge, Item: rel, Done: i, Total: len(shards)})
		err := wechat.ReadMessages(ctx, filepath.Join(p.Plain, rel), known, func(chat string, msgs []vault.Message) error {
			return run.Messages(ctx, chat, msgs)
		})
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		st.DBs[rel].Merged = true
		if err := st.Save(p.State); err != nil {
			return err
		}
	}
	progress(Event{Stage: StageMerge, Done: len(shards), Total: len(shards)})
	if err := run.Finish(ctx); err != nil {
		return err
	}
	rep.Added, rep.Revised = run.Added, run.Revised
	return st.Save(p.State)
}

// sortedShards puts the oldest shards first, so a message seen in two
// shards is first recorded in its oldest form.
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

// defaultTargets gives a new vault one md and one jsonl export, which the
// user may change or remove; txt and json are added with export add.
func defaultTargets(ctx context.Context, v *vault.Vault) error {
	ts, err := export.Targets(ctx, v)
	if err != nil || len(ts) > 0 {
		return err
	}
	for _, f := range []string{"md", "jsonl"} {
		if err := export.Save(ctx, v, f, "", export.Config{Format: f}); err != nil {
			return err
		}
	}
	return nil
}

// Export runs every export target.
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

// SyncMedia archives local media assets for one WeChat account without
// re-running database decryption or message ingestion.
func SyncMedia(ctx context.Context, v *vault.Vault, opt Options, progress func(Event)) (MediaReport, error) {
	if progress == nil {
		progress = func(Event) {}
	}
	acct, err := wechat.FindAccount(wechat.Root(), opt.Account)
	if err != nil {
		return MediaReport{}, err
	}
	src, err := v.EnsureSource(ctx, "wechat", acct.ID(), acct.Username())
	if err != nil {
		return MediaReport{}, err
	}
	plainDir := filepath.Join(v.SourceDir("wechat", acct.ID()), "plain")
	return syncMediaForAccount(ctx, v, src, acct, plainDir, opt, progress)
}

func syncMediaForAccount(ctx context.Context, v *vault.Vault, src vault.Source, acct wechat.Account,
	plainDir string, opt Options, progress func(Event)) (MediaReport, error) {
	var rep MediaReport
	dec := opt.ImageDecoder
	if dec == nil {
		dec = datcodec.New(acct)
	}
	cands, err := v.PendingMedia(ctx, src.ID, opt.RescanMedia, dec != nil)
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
	idx, err := wechat.OpenMediaIndex(ctx, acct, plainDir)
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
			progress(Event{Stage: StageMedia, Item: r.kind, Done: done, Total: total, Err: r.err})
			if len(r.atts) == 0 {
				continue
			}
		}
		rep.Checked++
		for _, a := range r.atts {
			switch a.Status {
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
			batch = append(batch, a)
		}
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				flushErr = err
				cancel()
				break
			}
		}
		if done%50 == 0 || done == total {
			progress(Event{Stage: StageMedia, Item: r.kind, Done: done, Total: total})
		}
	}
	// Drain remaining results if we cancelled early so workers exit cleanly.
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

// ImportKeys copies a keys file into the account's source directory, readable
// only by the user, after checking it parses.
func ImportKeys(v *vault.Vault, acct wechat.Account, from string) (int, error) {
	keys, err := wechat.LoadKeys(from)
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return 0, err
	}
	dst := KeysPath(v, acct)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	if err := os.WriteFile(dst+".tmp", data, 0o600); err != nil {
		return 0, err
	}
	return len(keys), os.Rename(dst+".tmp", dst)
}
