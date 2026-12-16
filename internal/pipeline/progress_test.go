package pipeline

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// progressDriver is a platform whose accounts have nothing to merge; each
// stage reports one step of progress, so a test sees which account the
// pipeline says it is on.
type progressDriver struct {
	scopeDriver
	platform string
	accts    []source.Account
}

func (d *progressDriver) Platform() string                    { return d.platform }
func (d *progressDriver) Discover() ([]source.Account, error) { return d.accts, nil }
func (d *progressDriver) FindAccount(q string) (source.Account, error) {
	for _, a := range d.accts {
		if a.ID == q {
			return a, nil
		}
	}
	return source.Account{}, os.ErrNotExist
}

func (d *progressDriver) Prepare(_ context.Context, v *vault.Vault, a source.Account, progress func(source.Event)) (source.PrepareResult, error) {
	progress(source.Event{Stage: StageDecrypt, Item: "db", Done: 1, Total: 1})
	return source.PrepareResult{PlainDir: v.SourceDir(d.platform, a.ID)}, nil
}

func (d *progressDriver) Merge(_ context.Context, _ *vault.Vault, _ vault.Source, _ source.Account, _, _ string, progress func(source.Event)) (source.MergeResult, error) {
	progress(source.Event{Stage: StageMerge, Item: "db", Done: 1, Total: 1})
	return source.MergeResult{}, nil
}

func (d *progressDriver) SyncMedia(_ context.Context, _ *vault.Vault, _ vault.Source, _ source.Account, _ string, _ source.MediaOptions, progress func(source.Event)) (source.MediaResult, error) {
	progress(source.Event{Stage: StageMedia, Done: 1, Total: 1})
	return source.MediaResult{}, nil
}

// registerProgress registers a progressDriver for platform holding accts,
// and leaves an empty one behind once the test ends: the registry outlives
// a test, and other tests discover every platform.
func registerProgress(t *testing.T, platform string, accts ...source.Account) {
	t.Helper()
	for i := range accts {
		accts[i].Platform = platform
	}
	source.Register(&progressDriver{platform: platform, accts: accts})
	t.Cleanup(func() { source.Register(&progressDriver{platform: platform}) })
}

// stagesBy is each account label's stages, in the order they came.
func stagesBy(events []Event) map[string][]string {
	out := map[string][]string{}
	for _, e := range events {
		out[e.Account] = append(out[e.Account], e.Stage)
	}
	return out
}

func TestSyncEventAccount(t *testing.T) {
	const platform = "fakeprogress"
	registerProgress(t, platform, source.Account{ID: "acct_a"}, source.Account{ID: "acct_b"})
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	ctx := context.Background()

	// Two accounts: their own stages say which one is going, the shared
	// parse stage names none.
	var events []Event
	opt := Options{Platform: platform, NoExport: true, NoBackup: true}
	rep, err := Sync(ctx, v, opt, func(e Event) { events = append(events, e) })
	if err != nil || len(rep.Accounts) != 2 {
		t.Fatalf("sync: %v, %+v", err, rep)
	}
	by := stagesBy(events)
	for _, id := range []string{"acct_a", "acct_b"} {
		if want := []string{StageDecrypt, StageMerge, StageMedia}; !slices.Equal(by[id], want) {
			t.Errorf("%s stages %v, want %v (all events %+v)", id, by[id], want, events)
		}
	}
	for _, e := range events {
		if e.Account == "" && e.Stage != StageParse {
			t.Errorf("per-account stage without its account: %+v", e)
		}
		if e.Account != "" && e.Stage == StageParse {
			t.Errorf("shared stage names an account: %+v", e)
		}
	}

	// Media alone, for every account: the same.
	events = nil
	if _, err := SyncMedia(ctx, v, Options{Platform: platform}, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if by := stagesBy(events); len(by) != 2 || len(by["acct_a"]) != 1 || len(by["acct_b"]) != 1 {
		t.Fatalf("media-only events %+v", events)
	}

	// One account named: nothing to tell apart, no label.
	events = nil
	if _, err := Sync(ctx, v, Options{Platform: platform, Account: "acct_b", NoExport: true, NoBackup: true},
		func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("no progress for one account")
	}
	for _, e := range events {
		if e.Account != "" {
			t.Fatalf("single-account sync labels %+v", e)
		}
	}
}

func TestAccountLabels(t *testing.T) {
	wx := func(id string) source.Account { return source.Account{Platform: "wechat", ID: id} }
	qq := source.Account{Platform: "qq", ID: "10001"}
	for _, c := range []struct {
		accts []source.Account
		want  []string
	}{
		{nil, []string{}},
		{[]source.Account{qq}, []string{""}},
		{[]source.Account{wx("wxid_a"), qq}, []string{"wechat", "qq"}},
		{[]source.Account{{ID: "legacy"}, qq}, []string{"wechat", "qq"}},
		{[]source.Account{wx("wxid_a"), wx("wxid_b")}, []string{"wxid_a", "wxid_b"}},
		{[]source.Account{wx("wxid_a"), qq, wx("wxid_b")}, []string{"wechat:wxid_a", "qq", "wechat:wxid_b"}},
	} {
		if got := AccountLabels(c.accts); !slices.Equal(got, c.want) {
			t.Errorf("AccountLabels(%v) = %q, want %q", c.accts, got, c.want)
		}
	}
}
