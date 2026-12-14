package cli

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// overviewScreen is the vault at a glance: totals with breakdown bars, the
// sources in the vault and those found on this machine, the preview cache,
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
	local   []tuiLocalSource
	// cacheBytes and cacheFiles are what <vault>/cache/ holds.
	cacheBytes int64
	cacheFiles int
}

type overviewMsg struct {
	seq int
	d   *overview
	err error
}

// tuiLocalSource is a messaging account found on this machine and whether
// sync can read it yet.
type tuiLocalSource struct {
	Platform string
	ID       string // the account's directory name: its source in the vault
	Self     string
	Keyed    bool   // its database keys are in the vault
	Hint     string // how to set it up, when not Keyed
}

// ref is the source's "<platform>:<account>", as the vault names it.
func (l tuiLocalSource) ref() string { return or(l.Platform, "wechat") + ":" + l.ID }

// tuiLocalSources finds this machine's messaging accounts for the
// Overview, reading only; a variable so tests never look at real local
// archives.
var tuiLocalSources = func(v *vault.Vault) []tuiLocalSource {
	accts, _ := source.DiscoverAll("") // a platform not installed is no error here
	out := make([]tuiLocalSource, 0, len(accts))
	for _, a := range accts {
		l := tuiLocalSource{Platform: a.Platform, ID: a.ID, Self: a.Self, Keyed: pipeline.HasKeysFor(v, a)}
		if d, ok := source.Get(a.Platform); ok && !l.Keyed {
			l.Hint = shortKeyHint(d.KeyHint(a, len(accts) > 1))
		}
		out = append(out, l)
	}
	return out
}

// shortKeyHint is a driver's key hint cut to its first command, as
// "chatvault keys extract --account wxid_x".
func shortKeyHint(h string) string {
	h = strings.TrimPrefix(h, "run ")
	if i := strings.Index(h, " (or "); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "`")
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
		d.local = tuiLocalSources(v)
		d.cacheBytes, d.cacheFiles, _ = tuiCacheSize(v.Dir) // unreadable: shown as empty
		d.runs, err = v.RecentRuns(ctx, 8)
		return overviewMsg{seq: seq, d: d, err: err}
	}
}

func (s *overviewScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch r := msg.(type) {
	case overviewMsg:
		if r.seq == s.seq {
			s.d, s.err = r.d, r.err
		}
		return nil, true
	case tuiCacheClearedMsg:
		m.cacheCleared(r)
		return s.open(m), true
	}
	return nil, false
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
	case "e":
		return s.export(m)
	case "X":
		if m.syncing {
			m.setStatus("clear cache: wait for the sync to finish", true)
			return nil
		}
		return m.clearCache()
	}
	return nil
}

// export runs the export targets in the background, if there are any and
// nothing else is running.
func (s *overviewScreen) export(m *uiModel) tea.Cmd {
	switch {
	case s.d == nil:
		return nil
	case len(s.d.exports) == 0:
		m.setStatus("no export targets (optional): add one with `chatvault export add <name>`", false)
		return nil
	case m.syncing:
		m.setStatus("export: wait for the sync to finish", true)
		return nil
	}
	return m.startExport()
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

// vaultLines are the totals, the sources, the breakdowns by chat kind and
// media status, and the preview cache, w cells wide.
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
	lines = append(lines, s.sourceLines(m, w)...)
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
		lines = append(lines, " "+muted.Render("no attachments yet"))
	} else {
		lines = append(lines,
			bar("stored", st.MediaStored, total, th.OK, fmt.Sprintf("%d (%s)", st.MediaStored, humanSize(st.MediaBytes))),
			bar("pending", st.MediaPending, total, th.Pending, fmt.Sprint(st.MediaPending)),
			bar("missing", st.MediaMissing, total, th.Warn, fmt.Sprint(st.MediaMissing)))
		lines = append(lines, "")
		for _, r := range s.d.roles {
			n := r.Stored + r.Pending + r.Missing
			lines = append(lines, bar(r.Role, r.Stored, n, th.Accent(scrMedia), fmt.Sprintf("%d/%d stored", r.Stored, n)))
		}
	}

	lines = append(lines, "", " "+head.Render("Preview cache"))
	if s.d.cacheFiles == 0 {
		return append(lines, " "+muted.Render("empty"))
	}
	return append(lines, " "+fmt.Sprintf("%s in %d file%s · ", humanSize(s.d.cacheBytes), s.d.cacheFiles, plural(s.d.cacheFiles))+
		th.WarnStyle().Render("X clears it"))
}

// sourceLines are the sources the vault holds, each with its figures and
// whether s can sync it here, then the accounts found on this machine that
// the vault does not hold yet, with how to set each up. A vault of one
// source with nothing else found shows none of this.
func (s *overviewScreen) sourceLines(m *uiModel, w int) []string {
	th := m.theme
	head, muted := th.Title(scrOverview), th.MutedStyle()
	local := map[string]tuiLocalSource{}
	for _, l := range s.d.local {
		local[l.ref()] = l
	}
	held := map[string]bool{}
	platforms := map[string]bool{}
	for _, a := range s.d.accts {
		held[or(a.Platform, "wechat")+":"+a.Account] = true
		platforms[or(a.Platform, "wechat")] = true
	}
	var fresh []tuiLocalSource
	for _, l := range s.d.local {
		if !held[l.ref()] {
			fresh = append(fresh, l)
			platforms[or(l.Platform, "wechat")] = true
		}
	}
	if len(s.d.accts) < 2 && len(fresh) == 0 {
		return nil
	}
	who := func(platform, id, self string) string {
		n := or(id, self)
		if len(platforms) > 1 {
			n = source.PlatformTag(platform) + " · " + n
		}
		if self != "" && self != or(id, self) {
			n += " " + muted.Render("("+self+")")
		}
		return n
	}
	wrapped := func(indent, text string) []string {
		var out []string
		for _, l := range strings.Split(ansi.Wrap(text, max(10, w-len(indent)-1), ""), "\n") {
			out = append(out, indent+muted.Render(l))
		}
		return out
	}

	var lines []string
	if len(s.d.accts) > 0 {
		lines = append(lines, "", " "+head.Render("Sources in the vault"))
	}
	for _, a := range s.d.accts {
		name := " " + who(a.Platform, a.Account, a.Self)
		if a.ID == m.acct.only {
			name += " " + th.OKStyle().Render("◂ s syncs this")
		}
		synced := "never synced"
		if a.LastRun > 0 {
			synced = time.Unix(a.LastRun, 0).Format("01-02 15:04")
		}
		here := ""
		switch l, ok := local[or(a.Platform, "wechat")+":"+a.Account]; {
		case !ok:
			here = " · " + muted.Render("not on this machine")
		case !l.Keyed:
			here = " · " + th.WarnStyle().Render("no keys")
		}
		lines = append(lines, name,
			"   "+tui.Fit(fmt.Sprintf("%d chats · %d messages · ", a.Chats, a.Messages)+muted.Render(synced)+here, max(1, w-4)))
		if l, ok := local[or(a.Platform, "wechat")+":"+a.Account]; ok && !l.Keyed && l.Hint != "" {
			lines = append(lines, wrapped("   ", l.Hint)...)
		}
	}
	if len(fresh) == 0 {
		return lines
	}
	lines = append(lines, "", " "+head.Render("Found on this machine, not in the vault"))
	for _, l := range fresh {
		state := th.WarnStyle().Render("not set up")
		hint := l.Hint
		if l.Keyed {
			state = th.OKStyle().Render("keys in")
			hint = "press s to sync it"
		}
		lines = append(lines, " "+who(l.Platform, l.ID, l.Self)+" · "+state)
		if hint != "" {
			lines = append(lines, wrapped("   ", hint)...)
		}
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
	wrapped := func(text string) []string {
		var out []string
		for _, l := range strings.Split(ansi.Wrap(text, max(10, w-2), ""), "\n") {
			out = append(out, " "+muted.Render(l))
		}
		return out
	}
	lines := []string{" " + head.Render("Exports")}
	if len(s.d.exports) == 0 {
		lines = append(lines, wrapped("None, and none needed: exports are optional. "+
			"This screen and MCP clients read the vault directly.")...)
		lines = append(lines, wrapped("For Markdown or JSONL files as well: chatvault export add <name>")...)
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
	keys := "s sync now · M rescan media · r refresh"
	if len(s.d.exports) > 0 {
		keys += " · e export now"
	}
	if s.d.cacheFiles > 0 {
		keys += " · X clear cache"
	}
	return append(append(lines, ""), wrapped(keys)...)
}

func (s *overviewScreen) help(m *uiModel) []tui.Hint {
	h := []tui.Hint{{Text: "↑↓ scroll", Rank: 1}, {Text: m.acct.syncHint(), Rank: 0}, {Text: "M rescan", Rank: 2}}
	if s.d != nil && len(s.d.exports) > 0 {
		h = append(h, tui.Hint{Text: "e export", Rank: 2})
	}
	if s.d != nil && s.d.cacheFiles > 0 {
		h = append(h, tui.Hint{Text: "X clear cache", Rank: 3})
	}
	return append(h, tui.Hint{Text: "r refresh", Rank: 3}, tui.Hint{Text: "q quit", Rank: 0})
}

func (s *overviewScreen) guide() tui.Section {
	return tui.Section{Title: "Overview", Keys: []tui.Key{
		{Keys: "↑↓ j k", What: "scroll"},
		{Keys: "r", What: "refresh the figures"},
		{Keys: "e", What: "bring the export targets up to date (exports are optional)"},
		{Keys: "X", What: "clear the preview cache (<vault>/cache/; never the messages or media/)"},
	}}
}
