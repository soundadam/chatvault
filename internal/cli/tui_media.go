package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// attMark is a message of the shown month that has attachments.
type attMark struct {
	line int // index into the month's lines
	id   int64
	text string
	atts []vault.Attachment
}

// tuiBadge draws stored attachments like the list's kind column and the rest
// dim, with non-breaking spaces so a badge wraps whole.
func tuiBadge(b string, stored bool) string {
	b = strings.ReplaceAll(b, " ", "\u00a0")
	if stored {
		return styleKind.Render(b)
	}
	return styleDim.Render(b)
}

// openPath opens a file in its default app (Preview, QuickTime, ...); a
// variable so tests do not start one.
var openPath = func(p string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", p).Run()
	}
	return exec.Command("xdg-open", p).Run()
}

// rescanMedia re-checks missing and pending attachments, then brings the
// exports up to date; a variable so tests do not read WeChat's files.
var rescanMedia = func(ctx context.Context, v *vault.Vault, version string, progress func(pipeline.Event)) (*pipeline.Report, error) {
	t := time.Now()
	mr, err := pipeline.SyncMedia(ctx, v, pipeline.Options{ToolVersion: version, RescanMedia: true}, progress)
	rep := &pipeline.Report{Media: mr, Durations: map[string]time.Duration{pipeline.StageMedia: time.Since(t)}}
	if err != nil {
		return rep, err
	}
	rep.Exports, err = pipeline.Export(ctx, v, progress)
	return rep, err
}

// selecting reports whether a message with attachments is selected.
func (m *uiModel) selecting() bool { return m.attCur >= 0 && m.attCur < len(m.marks) }

// markRows are the rows [start, end) that mark i takes in chatRows.
func (m *uiModel) markRows(i int) (start, end int) {
	rows := m.chatRows()
	l := m.marks[i].line
	start, end = len(rows), len(rows)
	if l < len(m.lineRow) {
		start = m.lineRow[l]
	}
	if l+1 < len(m.lineRow) {
		end = m.lineRow[l+1]
	}
	return start, end
}

// moveAtt steps the attachment cursor by d (1 or -1), wrapping round the
// month. With none selected it starts from what is on screen.
func (m *uiModel) moveAtt(d int) {
	n := len(m.marks)
	if n == 0 {
		m.setStatus("no attachments this month", false)
		return
	}
	if !m.selecting() {
		top, bottom := m.scroll, m.scroll+m.bodyRows()
		if d > 0 {
			m.attCur = n - 1
			for i := range n {
				if s, _ := m.markRows(i); s >= top {
					m.attCur = i
					break
				}
			}
		} else {
			m.attCur = 0
			for i := n - 1; i >= 0; i-- {
				if s, _ := m.markRows(i); s < bottom {
					m.attCur = i
					break
				}
			}
		}
	} else {
		m.attCur = (m.attCur + d + n) % n
	}
	mk := m.marks[m.attCur]
	// The status line takes a row, so set it before scrolling.
	m.setStatus(fmt.Sprintf("attachment %d/%d %s", m.attCur+1, n, attachmentBadges(mk.atts, mk.text, nil)), false)
	m.scrollToAtt()
}

// scrollToAtt scrolls the selected message into view.
func (m *uiModel) scrollToAtt() {
	if !m.selecting() {
		return
	}
	start, end := m.markRows(m.attCur)
	rows := m.bodyRows()
	switch {
	case end-start > rows || start < m.scroll:
		m.scroll = start
	case end > m.scroll+rows:
		m.scroll = end - rows
	}
	m.scroll = max(0, min(m.scroll, m.maxScroll()))
}

// openAtt opens the selected message's first stored attachment, or shows it
// in the file browser if reveal. With none selected it selects one first.
func (m *uiModel) openAtt(reveal bool) tea.Cmd {
	if !m.selecting() {
		m.moveAtt(1)
		return nil
	}
	mk := m.marks[m.attCur]
	var a *vault.Attachment
	for i := range mk.atts {
		if mk.atts[i].Status == vault.MediaStored && mk.atts[i].RelPath != "" {
			a = &mk.atts[i]
			break
		}
	}
	if a == nil {
		m.setStatus(notStoredHint(mk.atts[0]), true)
		return nil
	}
	p := filepath.Join(m.v.Dir, filepath.FromSlash(a.RelPath))
	att := *a
	vaultDir := m.v.Dir
	ctx := m.ctx
	return func() tea.Msg {
		if _, err := os.Stat(p); err != nil {
			return revealMsg{path: p, err: err}
		}
		if reveal {
			return revealMsg{path: p, err: revealPath(p)}
		}
		target := p
		if att.Role == "voice" {
			playable, err := export.EnsurePlayableVoice(ctx, vaultDir, att, "m4a", "wav")
			if err != nil {
				return revealMsg{path: p, opened: true, err: err}
			}
			target = playable
		}
		return revealMsg{path: target, opened: true, err: openPath(target)}
	}
}

// notStoredHint says why an attachment cannot be opened and what to do.
func notStoredHint(a vault.Attachment) string {
	name := attachmentName(a)
	switch a.Status {
	case vault.MediaMissing:
		return name + " is missing: download it in WeChat, then press M to rescan"
	case vault.MediaPending:
		return name + " is pending (not decoded yet): press M to rescan, or see `chatvault media missing --pending`"
	}
	return name + " is not in the vault yet: press M to rescan"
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

// mediaSummary is the vault's attachments in brief, as
// "media 120 stored (1.2 GB) · 3 missing"; empty with none.
func mediaSummary(s vault.Stats) string {
	if s.MediaStored+s.MediaPending+s.MediaMissing == 0 {
		return ""
	}
	out := fmt.Sprintf("media %d stored (%s)", s.MediaStored, humanSize(s.MediaBytes))
	if s.MediaPending > 0 {
		out += fmt.Sprintf(" · %d pending", s.MediaPending)
	}
	if s.MediaMissing > 0 {
		out += fmt.Sprintf(" · %d missing", s.MediaMissing)
	}
	return out
}

// hint is one key in a help bar; the higher its rank, the sooner it is left
// out on a narrow screen.
type hint struct {
	text string
	rank int
}

// fitHelp joins hints with " · ", leaving out the highest-ranked ones until
// the line fits in w cells, and truncating if even rank 0 does not.
func fitHelp(w int, hints ...hint) string {
	top := 0
	for _, h := range hints {
		top = max(top, h.rank)
	}
	for r := top; ; r-- {
		var keep []string
		for _, h := range hints {
			if h.rank <= r {
				keep = append(keep, h.text)
			}
		}
		s := strings.Join(keep, " · ")
		if ansi.StringWidth(s) <= w || r <= 0 {
			return ansi.Truncate(s, w, "…")
		}
	}
}
