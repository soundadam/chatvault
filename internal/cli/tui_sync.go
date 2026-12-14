package cli

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

type (
	syncEventMsg struct {
		e  pipeline.Event
		ch chan tea.Msg
	}
	syncDoneMsg struct {
		rep   *pipeline.Report
		media bool // a media rescan, not a full sync
		err   error
	}
)

func (m *uiModel) startSync() tea.Cmd {
	return m.runSync(false, func(ctx context.Context, v *vault.Vault, version string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		return pipeline.Sync(ctx, v, pipeline.Options{ToolVersion: version}, progress)
	})
}

// startRescan re-checks missing and pending media, as
// `chatvault media sync --rescan --export` does.
func (m *uiModel) startRescan() tea.Cmd { return m.runSync(true, rescanMedia) }

func (m *uiModel) runSync(media bool, run func(context.Context, *vault.Vault, string, func(pipeline.Event)) (*pipeline.Report, error)) tea.Cmd {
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
		ch <- syncDoneMsg{rep: rep, media: media, err: err}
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
		what := map[bool]string{false: "sync: ", true: "media rescan: "}[msg.media]
		if msg.err != nil {
			m.setStatus(what+msg.err.Error(), true)
		} else if msg.rep != nil {
			m.setStatus(syncSummary(msg.rep, msg.media), false)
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
