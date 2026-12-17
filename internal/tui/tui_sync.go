package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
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

// syncOptions are what s syncs: every configured source, whatever A shows.
// A only filters what the browsing screens list; syncing one account alone
// is Sources' s and C (startSyncFor).
func (m *uiModel) syncOptions() pipeline.Options {
	return pipeline.Options{ToolVersion: m.cfg.Identity.Version}
}

// startSync syncs every configured source, as `chatvault sync` does.
func (m *uiModel) startSync() tea.Cmd {
	opt := m.syncOptions()
	return m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		return tuiSync(ctx, v, opt, progress)
	})
}

// startSyncFor syncs one account, or with catalog only its contacts and
// chat list (as `chatvault sync --catalog`), whatever A shows.
func (m *uiModel) startSyncFor(platform, account string, catalog bool) tea.Cmd {
	opt := m.syncOptions()
	opt.Platform, opt.Account, opt.Catalog = view.Or(platform, "wechat"), account, catalog
	cmd := m.runSync(syncFull, func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		return tuiSync(ctx, v, opt, progress)
	})
	m.syncLine = m.loc.Tf("starting · %s only", account)
	if catalog {
		m.syncLine = m.loc.Tf("starting · %s · chat list only", account)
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
	if m.demo != nil {
		// Every sync, rescan and export goes through here: none of them may
		// read this machine's apps or write outside the demo folder.
		what := map[syncKind]string{syncFull: m.loc.T("sync"), syncMedia: m.loc.T("media rescan"), syncExport: m.loc.T("export")}[kind]
		m.setStatus(m.demoRefusal(what), true)
		return nil
	}
	m.syncing = true
	m.syncLine = m.loc.T("starting")
	m.syncErrs = 0
	m.setStatus("", false)
	ch := make(chan tea.Msg, 64)
	v, ctx, version := m.v, m.ctx, m.cfg.Identity.Version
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
		m.syncLine = progressLine(m.loc, msg.e)
		return waitSync(msg.ch)
	case syncDoneMsg:
		m.syncing = false
		l := m.loc
		what := map[syncKind]string{syncFull: l.T("sync: "), syncMedia: l.T("media rescan: "), syncExport: l.T("export: ")}[msg.kind]
		switch {
		case msg.err != nil:
			m.setStatus(what+msg.err.Error(), true)
		case msg.rep != nil && msg.kind == syncExport:
			m.setStatus(exportSummary(l, msg.rep.Exports), false)
		case msg.rep != nil:
			m.setStatus(syncSummary(l, msg.rep, msg.kind == syncMedia), false)
		}
		m.applyPendingCurated()
		cmds := []tea.Cmd{m.load()}
		if m.chat != nil && len(m.months) > 0 {
			// Show what the sync archived where the reader is.
			cmds = append(cmds, m.loadMonth(*m.chat, m.month, atSame))
		}
		if m.active != scrChats {
			cmds = append(cmds, m.screens[m.active].open(m))
		}
		if m.active != scrCurate {
			// The desk's counts and backfill follow every sync, the
			// catalog sync C starts included.
			cmds = append(cmds, m.curate().reload(m))
		}
		return tea.Batch(cmds...)
	}
	return nil
}

// applyPendingCurated puts the account onboarding's C chose curated mode
// for on the curated preset once a sync made its source; until then the
// choice stays pending. It is safe to call after every sync: the preset is
// applied only to a scope never set (applyCuratedPreset).
func (m *uiModel) applyPendingCurated() {
	ref := m.pendingCurated
	if ref == "" {
		return
	}
	_, found, err := applyCuratedPreset(m.ctx, m.v, ref)
	switch {
	case err != nil:
		m.setStatus(m.loc.Tf("curated mode for %s: %s", ref, oneLine(err.Error())), true)
	case found:
		m.pendingCurated = ""
	}
}

// progressLine is one sync event as "media 1200/5000 (24%) · image", led
// by the account it is on when a sync covers several: "qq · merge 1/1".
func progressLine(l loc, e pipeline.Event) string {
	s := stageName(l, e.Stage)
	if e.Account != "" {
		s = ansi.Truncate(e.Account, 24, "…") + " · " + s
	}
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

// stageName is a sync stage as the progress line names it.
func stageName(l loc, stage string) string {
	switch stage {
	case pipeline.StageDecrypt:
		return l.T("decrypt")
	case pipeline.StageMerge:
		return l.T("merge")
	case pipeline.StageParse:
		return l.T("parse")
	case pipeline.StageMedia:
		return l.T("media")
	case pipeline.StageExport:
		return l.T("export")
	case pipeline.StageBackup:
		return l.T("backup")
	}
	return stage
}

// mediaCounts are the media stage's outcome, as "3 stored, 1 missing";
// empty when it checked nothing.
func mediaCounts(l loc, r pipeline.MediaReport) string {
	if r.Checked == 0 && r.Errors == 0 {
		return ""
	}
	s := l.Tf("%d stored", r.Stored)
	if r.Pending > 0 {
		s += l.Tf(", %d pending", r.Pending)
	}
	if r.Missing > 0 {
		s += l.Tf(", %d missing", r.Missing)
	}
	if r.Errors > 0 {
		s += l.Tf(", %d unreadable", r.Errors)
	}
	return s
}

// syncSummary is the status line after a sync, or after a media rescan if
// media.
func syncSummary(l loc, r *pipeline.Report, media bool) string {
	if media {
		if c := mediaCounts(l, r.Media); c != "" {
			return l.Tf("media rescanned: %s (%d checked)", c, r.Media.Checked)
		}
		return l.T("media rescanned: nothing left to check")
	}
	s := l.Tf("synced: %d new, %d revised, %d databases changed", r.Added, r.Revised, len(r.Changed))
	if n := len(r.Accounts); n > 1 {
		s = l.Tf("synced %d accounts: %d new%s, %d revised, %d databases changed",
			n, r.Added, accountsSummary(l, r), r.Revised, len(r.Changed))
	}
	if c := mediaCounts(l, r.Media); c != "" {
		s += l.Tf(", media %s", c)
	}
	for _, b := range r.Backups {
		if !b.Skipped {
			s += l.Tf(", backed up to %s", b.Target)
		}
	}
	return s
}

// exportSummary is the status line after e on Storage.
func exportSummary(l loc, rs []export.Result) string {
	if len(rs) == 0 {
		return l.T("exported: no export targets")
	}
	s := l.T("exported:")
	for i, r := range rs {
		if i > 0 {
			s += ";"
		}
		what := l.T("up to date")
		if r.Written > 0 || r.Removed > 0 {
			what = l.Tf("%d files written, %d removed", r.Written, r.Removed)
		}
		s += " " + r.Target + " " + what
	}
	return s
}
