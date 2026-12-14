package cli

import (
	"fmt"
	"image/color"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// overviewScreen is the vault at a glance: totals with breakdown bars,
// the export and backup targets, and the latest syncs.
type overviewScreen struct {
	d      *overview
	err    error
	scroll int
	seq    int
}

type overview struct {
	stats   vault.Stats
	kinds   []vault.KindCount
	roles   []vault.MediaRoleSummary
	exports []export.Target
	backups []backup.Target
	runs    []vault.RunSummary
	accts   []vault.SourceStat
}

type overviewMsg struct {
	seq int
	d   *overview
	err error
}

func (s *overviewScreen) name() string         { return "Overview" }
func (s *overviewScreen) typing(*uiModel) bool { return false }

func (s *overviewScreen) open(m *uiModel) tea.Cmd {
	s.seq++
	seq, v, ctx := s.seq, m.v, m.ctx
	return func() tea.Msg {
		d := &overview{}
		var err error
		if d.stats, err = v.Stats(ctx); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		if d.kinds, err = v.ChatKinds(ctx); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		if d.roles, _, err = v.MediaSummary(ctx); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		if d.exports, err = export.Targets(ctx, v); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		if d.backups, err = backup.Targets(ctx, v); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		if d.accts, err = v.SourceStats(ctx); err != nil {
			return overviewMsg{seq: seq, err: err}
		}
		d.runs, err = v.RecentRuns(ctx, 8)
		return overviewMsg{seq: seq, d: d, err: err}
	}
}

func (s *overviewScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	r, ok := msg.(overviewMsg)
	if !ok {
		return nil, false
	}
	if r.seq == s.seq {
		s.d, s.err = r.d, r.err
	}
	return nil, true
}

func (s *overviewScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "q", "esc":
		return tea.Quit
	case "up", "k":
		s.scroll = max(0, s.scroll-1)
	case "down", "j":
		s.scroll++
	case "home", "g":
		s.scroll = 0
	case "r":
		return s.open(m)
	}
	return nil
}

func (s *overviewScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	s.scroll = max(0, s.scroll+e.wheel*3)
	return nil
}

func (s *overviewScreen) view(m *uiModel, w, h int) string {
	th := m.theme
	acc := th.Accent(scrOverview)
	sp := splitBody(w, 44, 60)
	if s.d == nil {
		line := th.MutedStyle().Render("loading…")
		if s.err != nil {
			line = th.ErrStyle().Render(s.err.Error())
		}
		return tui.Panel{Title: "Overview", Lines: []string{" " + line}, Focused: true, Accent: acc}.Render(th, w, h)
	}
	left := s.vaultLines(m, tui.Inner(sp.leftW))
	right := s.targetLines(m, tui.Inner(sp.right))
	if !sp.wide {
		lines := append(append(left, ""), right...)
		s.scroll = min(s.scroll, max(0, len(lines)-tui.InnerRows(h)))
		return tui.Panel{Title: "Overview", Lines: lines[s.scroll:], Focused: true, Accent: acc}.Render(th, w, h)
	}
	s.scroll = min(s.scroll, max(0, max(len(left), len(right))-tui.InnerRows(h)))
	cut := func(l []string) []string { return l[min(s.scroll, len(l)):] }
	return joinPanes(
		tui.Panel{Title: "Vault", Lines: cut(left), Focused: true, Accent: acc}.Render(th, sp.leftW, h),
		tui.Panel{Title: "Targets & syncs", Lines: cut(right), Accent: acc}.Render(th, sp.right, h))
}

// vaultLines are the totals and the breakdowns by chat kind and media
// status, w cells wide.
func (s *overviewScreen) vaultLines(m *uiModel, w int) []string {
	th, st := m.theme, s.d.stats
	head := th.Title(scrOverview)
	muted := th.MutedStyle()
	lines := []string{
		" " + fmt.Sprintf("%d messages · %d chats · %d contacts", st.Messages, st.Chats, st.Contacts),
	}
	if st.LastRun > 0 {
		lines = append(lines, " "+muted.Render(fmt.Sprintf("last sync %s · %d runs · %d revisions",
			time.Unix(st.LastRun, 0).Format("2006-01-02 15:04"), st.Runs, st.Revisions)))
	} else {
		lines = append(lines, " "+muted.Render("never synced: press s"))
	}
	lines = append(lines, accountLines(th, s.d.accts, w)...)
	barW := min(20, max(6, w-36))
	bar := func(label string, n, total int, c color.Color, tail string) string {
		return " " + tui.Fit(label, 9) + tui.Bar(th, n, total, barW, c) + " " + tail
	}

	lines = append(lines, "", " "+head.Render("Messages by kind"))
	for _, k := range s.d.kinds {
		lines = append(lines, bar(k.Kind, k.Messages, st.Messages, th.Accent(scrChats),
			fmt.Sprintf("%d · %d chats", k.Messages, k.Chats)))
	}

	total := st.MediaStored + st.MediaPending + st.MediaMissing
	lines = append(lines, "", " "+head.Render("Media"))
	if total == 0 {
		return append(lines, " "+muted.Render("no attachments yet"))
	}
	lines = append(lines,
		bar("stored", st.MediaStored, total, th.OK, fmt.Sprintf("%d (%s)", st.MediaStored, humanSize(st.MediaBytes))),
		bar("pending", st.MediaPending, total, th.Pending, fmt.Sprint(st.MediaPending)),
		bar("missing", st.MediaMissing, total, th.Warn, fmt.Sprint(st.MediaMissing)))
	lines = append(lines, "")
	for _, r := range s.d.roles {
		n := r.Stored + r.Pending + r.Missing
		lines = append(lines, bar(r.Role, r.Stored, n, th.Accent(scrMedia), fmt.Sprintf("%d/%d stored", r.Stored, n)))
	}
	return lines
}

// targetLines are the export and backup targets and the latest syncs.
func (s *overviewScreen) targetLines(m *uiModel, w int) []string {
	th := m.theme
	head := th.Title(scrOverview)
	muted := th.MutedStyle()
	when := func(t int64) string {
		if t == 0 {
			return "never"
		}
		return time.Unix(t, 0).Format("01-02 15:04")
	}
	lines := []string{" " + head.Render("Exports")}
	if len(s.d.exports) == 0 {
		lines = append(lines, " "+muted.Render("none: chatvault export add"))
	}
	for _, t := range s.d.exports {
		mode := or(t.Config.MediaMode, "relative")
		lines = append(lines, " "+tui.Fit(t.Name, 10)+" "+t.Config.Format+" · media "+mode+" · "+muted.Render(when(t.Updated)),
			"   "+muted.Render(tui.Fit(tilde(t.Dir), max(1, w-4))))
	}
	lines = append(lines, "", " "+head.Render("Backups"))
	if len(s.d.backups) == 0 {
		lines = append(lines, " "+muted.Render("none: chatvault backup add"))
	}
	for _, b := range s.d.backups {
		what := "plain"
		if b.Encrypted() {
			what = "encrypted"
		}
		if b.Config.IncludeMedia {
			what += " + media"
		}
		lines = append(lines, " "+tui.Fit(b.Name, 10)+" "+what+" · "+muted.Render(when(b.Updated)),
			"   "+muted.Render(tui.Fit(tilde(b.Dir), max(1, w-4))))
	}
	lines = append(lines, "", " "+head.Render("Recent syncs"))
	if len(s.d.runs) == 0 {
		lines = append(lines, " "+muted.Render("none yet"))
	}
	for _, r := range s.d.runs {
		took := "unfinished"
		if r.Finished > 0 {
			took = (time.Duration(r.Finished-r.Started) * time.Second).String()
		}
		lines = append(lines, " "+time.Unix(r.Started, 0).Format("01-02 15:04")+"  "+
			fmt.Sprintf("+%d new · %d revised", r.Added, r.Revised)+" · "+muted.Render(took))
	}
	return append(lines, "", " "+muted.Render("s sync now · M rescan media · r refresh"))
}

func (s *overviewScreen) help(m *uiModel) []tui.Hint {
	return []tui.Hint{{Text: "↑↓ scroll", Rank: 1}, {Text: "s sync", Rank: 0}, {Text: "M rescan", Rank: 2},
		{Text: "r refresh", Rank: 3}, {Text: "q quit", Rank: 0}}
}

func (s *overviewScreen) guide() tui.Section {
	return tui.Section{Title: "Overview", Keys: []tui.Key{
		{Keys: "↑↓ j k", What: "scroll"},
		{Keys: "r", What: "refresh the figures"},
	}}
}
