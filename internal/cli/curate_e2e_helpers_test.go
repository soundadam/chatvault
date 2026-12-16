package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// e2eDriver stands in for the WeChat driver in the lifecycle test: its
// databases are maps in memory and it reports platform "wechat", so the
// real WeChat parser renders its messages. Like the real drivers it merges
// incrementally: state.json marks a database merged once read, and Merge
// reads only the unmerged ones. It answers only for account "acct1" and
// discovers nothing, so no sync can reach this machine's own archives.
//
// platform, account and self make it stand in for another platform's
// account (the QQ one in the two-account test); discover makes Discover
// report that account, so a sync of every account reaches it.
type e2eDriver struct {
	mu       sync.Mutex
	dbs      map[string]map[string][]vault.Message // database → chat → messages
	contacts []vault.UpstreamContact

	platform, account, self string
	discover                bool
}

type e2eState struct {
	DBs map[string]*e2eDBState `json:"dbs"`
}

type e2eDBState struct {
	Sig    string `json:"sig"`
	Plain  bool   `json:"plain"`
	Merged bool   `json:"merged"`
}

const e2eAccount = "acct1"

func (d *e2eDriver) Platform() string    { return or(d.platform, "wechat") }
func (d *e2eDriver) DisplayName() string { return d.Platform() + " (fake)" }
func (d *e2eDriver) Root() string        { return "" }
func (d *e2eDriver) acct() source.Account {
	return source.Account{Platform: d.Platform(), ID: or(d.account, e2eAccount), Self: or(d.self, "wxid_me")}
}
func (d *e2eDriver) Discover() ([]source.Account, error) {
	if !d.discover {
		return nil, os.ErrNotExist
	}
	return []source.Account{d.acct()}, nil
}
func (d *e2eDriver) FindAccount(q string) (source.Account, error) {
	if a := d.acct(); q == a.ID {
		return a, nil
	}
	return source.Account{}, os.ErrNotExist
}
func (d *e2eDriver) CheckLayout(source.Account) error             { return nil }
func (d *e2eDriver) KeyForms() string                             { return "" }
func (d *e2eDriver) KeysPath(*vault.Vault, source.Account) string { return "" }
func (d *e2eDriver) HasKeys(*vault.Vault, source.Account) bool    { return true }
func (d *e2eDriver) KeyHint(source.Account, bool) string          { return "" }
func (d *e2eDriver) EssentialDB(string) bool                      { return true }
func (d *e2eDriver) CheckKeys(*vault.Vault, source.Account) (source.KeyCoverage, error) {
	return source.KeyCoverage{}, nil
}
func (d *e2eDriver) ImportKeys(*vault.Vault, source.Account, string) (source.KeyCoverage, error) {
	return source.KeyCoverage{}, nil
}

// add appends msg to chat in database db, as the app writing a new message.
func (d *e2eDriver) add(db, chat string, msg vault.Message) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dbs[db] == nil {
		d.dbs[db] = map[string][]vault.Message{}
	}
	d.dbs[db][chat] = append(d.dbs[db][chat], msg)
}

func (d *e2eDriver) statePath(v *vault.Vault, a source.Account) string {
	return filepath.Join(v.SourceDir(d.Platform(), a.ID), "state.json")
}

func (d *e2eDriver) load(path string) (*e2eState, error) {
	st := &e2eState{}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, st); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if st.DBs == nil {
		st.DBs = map[string]*e2eDBState{}
	}
	return st, nil
}

func (d *e2eDriver) save(path string, st *e2eState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(st)
	return os.WriteFile(path, b, 0o600)
}

// Prepare marks a database unmerged when its content changed.
func (d *e2eDriver) Prepare(_ context.Context, v *vault.Vault, a source.Account, _ func(source.Event)) (source.PrepareResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	path := d.statePath(v, a)
	st, err := d.load(path)
	if err != nil {
		return source.PrepareResult{}, err
	}
	var changed []string
	for name, db := range d.dbs {
		b, _ := json.Marshal(db)
		sig := fmt.Sprintf("%x", sha256.Sum256(b))
		if s := st.DBs[name]; s == nil || s.Sig != sig || !s.Plain {
			st.DBs[name] = &e2eDBState{Sig: sig, Plain: true}
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	return source.PrepareResult{Changed: changed, PlainDir: filepath.Dir(path)}, d.save(path, st)
}

func (d *e2eDriver) Merge(ctx context.Context, v *vault.Vault, src vault.Source, a source.Account, _, tv string, _ func(source.Event)) (source.MergeResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	path := d.statePath(v, a)
	st, err := d.load(path)
	if err != nil {
		return source.MergeResult{}, err
	}
	var pending []string
	for name, s := range st.DBs {
		if s.Plain && !s.Merged {
			pending = append(pending, name)
		}
	}
	if len(pending) == 0 {
		return source.MergeResult{}, nil
	}
	sort.Strings(pending)
	run, err := v.BeginRun(ctx, src, tv)
	if err != nil {
		return source.MergeResult{}, err
	}
	if err := run.Contacts(ctx, d.contacts); err != nil {
		return source.MergeResult{}, err
	}
	for _, name := range pending {
		chats := make([]string, 0, len(d.dbs[name]))
		for chat := range d.dbs[name] {
			chats = append(chats, chat)
		}
		sort.Strings(chats)
		for _, chat := range chats {
			if err := run.Messages(ctx, chat, d.dbs[name][chat]); err != nil {
				return source.MergeResult{}, err
			}
		}
		st.DBs[name].Merged = true
		if err := d.save(path, st); err != nil {
			return source.MergeResult{}, err
		}
	}
	return source.MergeResult{Added: run.Added, Revised: run.Revised}, run.Finish(ctx)
}

func (d *e2eDriver) SyncMedia(context.Context, *vault.Vault, vault.Source, source.Account, string, source.MediaOptions, func(source.Event)) (source.MediaResult, error) {
	return source.MediaResult{}, nil
}

// e2eRegister puts d in place of its platform's driver for the test and
// puts the real one back when it ends.
func e2eRegister(t *testing.T, d *e2eDriver) {
	t.Helper()
	orig, ok := source.Get(d.Platform())
	source.Register(d)
	t.Cleanup(func() {
		if ok {
			source.Register(orig)
		}
	})
}

// e2eDrive feeds the model every message cmd and what follows produce: the
// screens' loads, a sync's progress and outcome, and the export drawer's
// outcomes. Ticks and other repeating messages are dropped so it ends.
func e2eDrive(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			e2eDrive(m, c)
		}
	case loadedMsg, monthMsg, revealMsg, mediaLoadedMsg, contactsLoadedMsg, contactDetailMsg,
		searchTickMsg, searchResultMsg, searchPreviewMsg, searchIndexMsg, searchIndexDoneMsg,
		curateLoadedMsg, curatePreviewMsg, sourcesLoadedMsg, storageLoadedMsg,
		syncEventMsg, syncDoneMsg, exportDrawerRanMsg, exportDrawerSavedMsg:
		_, next := m.Update(msg)
		e2eDrive(m, next)
	}
}

// e2ePress presses k and drives what follows.
func e2ePress(m *uiModel, k tea.KeyPressMsg) {
	_, cmd := m.Update(k)
	e2eDrive(m, cmd)
}

// e2eKeys presses each key, typing one rune per key.
func e2eKeys(m *uiModel, keys ...string) {
	for _, k := range keys {
		e2ePress(m, key(k))
	}
}

// e2eType types s into whatever takes the keys.
func e2eType(m *uiModel, s string) {
	for _, r := range s {
		e2ePress(m, key(string(r)))
	}
}
