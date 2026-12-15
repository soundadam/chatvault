package cli

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

type (
	syncEventMsg struct {
		e  pipeline.Event
		ch chan tea.Msg
	}
	syncDoneMsg struct {
		rep  *pipeline.Report
		kind syncKind
		err  error
	}
)

// syncKind is what a background run on the progress line does.
type syncKind int

const (
	syncFull   syncKind = iota // s: copy, decrypt, merge, parse, media, export, backup
	syncMedia                  // M: rescan media, then export
	syncExport                 // e on Storage: the export targets alone
)

// tuiSync runs a sync; a variable so tests do not read local archives.
var tuiSync = pipeline.Sync

// tuiExport brings every export target up to date; a variable for tests.
var tuiExport = func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
	rep := &pipeline.Report{}
	var err error
	rep.Exports, err = pipeline.Export(ctx, v, progress)
	return rep, err
}

// syncOptions are what s syncs: the source A shows, or with all of them
// shown, every configured one.
func (m *uiModel) syncOptions() pipeline.Options {
	opt := pipeline.Options{ToolVersion: m.app.Identity.Version}
	if src, ok := m.acct.selected(); ok {
		opt.Platform, opt.Account = or(src.Platform, "wechat"), src.Account
	}
	return opt
}

func (m *uiModel) startSync() tea.Cmd {
	opt := m.syncOptions()
	cmd := m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		return tuiSync(ctx, v, opt, progress)
	})
	if opt.Account != "" {
		m.syncLine = "starting · " + m.acct.name() + " only"
	}
	return cmd
}

// startSyncFor syncs one account, or with catalog only its contacts and
// chat list (as `chatvault sync --catalog`), whatever A shows.
func (m *uiModel) startSyncFor(platform, account string, catalog bool) tea.Cmd {
	opt := m.syncOptions()
	opt.Platform, opt.Account, opt.Catalog = or(platform, "wechat"), account, catalog
	cmd := m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		return tuiSync(ctx, v, opt, progress)
	})
	m.syncLine = "starting · " + account + " only"
	if catalog {
		m.syncLine = "starting · " + account + " · chat list only"
	}
	return cmd
}

// startRescan re-checks missing and pending media, as
// `chatvault media sync --rescan --export` does.
func (m *uiModel) startRescan() tea.Cmd { return m.runSync(syncMedia, rescanMedia) }

// startExport brings the export targets up to date, as `chatvault export`
// does.
func (m *uiModel) startExport() tea.Cmd { return m.runSync(syncExport, tuiExport) }

func (m *uiModel) runSync(kind syncKind, run func(context.Context, *vault.Vault, string, func(pipeline.Event)) (*pipeline.Report, error)) tea.Cmd {
	m.syncing = true
	m.syncLine = "starting"
	m.syncErrs = 0
	m.setStatus("", false)
	ch := make(chan tea.Msg, 64)
	v, ctx, version := m.v, m.ctx, m.app.Identity.Version
	go func() {
		rep, err := run(ctx, v, version, func(e pipeline.Event) {
			select {
			case ch <- syncEventMsg{e: e, ch: ch}:
			default: // the screen is behind; drop progress, not results
			}
		})
		ch <- syncDoneMsg{rep: rep, kind: kind, err: err}
		close(ch)
	}()
	return waitSync(ch)
}

func waitSync(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return nil
		}
		if e, ok := msg.(syncEventMsg); ok {
			e.ch = ch
			return e
		}
		return msg
	}
}

// updateSync shows a sync's progress and, once done, its outcome, and
// reloads what the shown screen holds.
func (m *uiModel) updateSync(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case syncEventMsg:
		if msg.e.Err != nil {
			m.syncErrs++
		}
		m.syncLine = progressLine(msg.e)
		return waitSync(msg.ch)
	case syncDoneMsg:
		m.syncing = false
		what := map[syncKind]string{syncFull: "sync: ", syncMedia: "media rescan: ", syncExport: "export: "}[msg.kind]
		switch {
		case msg.err != nil:
			m.setStatus(what+msg.err.Error(), true)
		case msg.rep != nil && msg.kind == syncExport:
			m.setStatus(exportSummary(msg.rep.Exports), false)
		case msg.rep != nil:
			m.setStatus(syncSummary(msg.rep, msg.kind == syncMedia), false)
		}
		cmds := []tea.Cmd{m.load()}
		if m.chat != nil && len(m.months) > 0 {
			// Show what the sync archived where the reader is.
			cmds = append(cmds, m.loadMonth(*m.chat, m.month, atSame))
		}
		if m.active != scrChats {
			cmds = append(cmds, m.screens[m.active].open(m))
		}
		return tea.Batch(cmds...)
	}
	return nil
}

// progressLine is one sync event as "media 1200/5000 (24%) · image".
func progressLine(e pipeline.Event) string {
	s := e.Stage
	if e.Total > 0 {
		unit := ""
		if e.Stage == pipeline.StageBackup {
			unit = " MB"
		}
		s += fmt.Sprintf(" %d/%d%s (%d%%)", e.Done, e.Total, unit, e.Done*100/e.Total)
	}
	if e.Item != "" {
		s += " · " + e.Item
	}
	return s
}

// mediaCounts are the media stage's outcome, as "3 stored, 1 missing";
// empty when it checked nothing.
func mediaCounts(r pipeline.MediaReport) string {
	if r.Checked == 0 && r.Errors == 0 {
		return ""
	}
	s := fmt.Sprintf("%d stored", r.Stored)
	for _, x := range []struct {
		n    int
		what string
	}{{r.Pending, "pending"}, {r.Missing, "missing"}, {r.Errors, "unreadable"}} {
		if x.n > 0 {
			s += fmt.Sprintf(", %d %s", x.n, x.what)
		}
	}
	return s
}

// syncSummary is the status line after a sync, or after a media rescan if
// media.
func syncSummary(r *pipeline.Report, media bool) string {
	if media {
		if c := mediaCounts(r.Media); c != "" {
			return fmt.Sprintf("media rescanned: %s (%d checked)", c, r.Media.Checked)
		}
		return "media rescanned: nothing left to check"
	}
	s := fmt.Sprintf("synced: %d new, %d revised, %d databases changed", r.Added, r.Revised, len(r.Changed))
	if n := len(r.Accounts); n > 1 {
		s = fmt.Sprintf("synced %d accounts: %d new%s, %d revised, %d databases changed",
			n, r.Added, accountsSummary(r), r.Revised, len(r.Changed))
	}
	if c := mediaCounts(r.Media); c != "" {
		s += ", media " + c
	}
	for _, b := range r.Backups {
		if !b.Skipped {
			s += ", backed up to " + b.Target
		}
	}
	return s
}

// exportSummary is the status line after e on Storage.
func exportSummary(rs []export.Result) string {
	if len(rs) == 0 {
		return "exported: no export targets"
	}
	s := "exported:"
	for i, r := range rs {
		if i > 0 {
			s += ";"
		}
		what := "up to date"
		if r.Written > 0 || r.Removed > 0 {
			what = fmt.Sprintf("%d files written, %d removed", r.Written, r.Removed)
		}
		s += " " + r.Target + " " + what
	}
	return s
}
