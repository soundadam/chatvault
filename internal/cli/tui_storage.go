package cli

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

// storageScreen is Storage & vault overview: every place the vault takes
// disk space, from the protected database and media to caches, sync
// working copies, helper tools and outputs, each explained and the
// reclaimable ones cleanable (d one, X every safe one); then the vault at a
// glance: totals, messages by kind, media, exports, backups and the latest
// syncs.
type storageScreen struct {
	d      *storageData
	err    error
	order  []int // indexes into d.rep.Entries, in display order
	cursor int   // index into order
	scroll int   // the detail pane's first line
	detail bool  // narrow: the detail pane is shown instead of the list
	seq    int
}

type storageData struct {
	rep     StorageReport
	stats   vault.Stats
	kinds   []vault.KindCount
	roles   []vault.MediaRoleSummary
	exports []export.Target
	backups []backup.Target
	runs    []vault.RunSummary
}

type storageLoadedMsg struct {
	seq int
	d   *storageData
	err error
}

// storageCleanedMsg is the outcome of d (one entry) or X (all safe ones).
type storageCleanedMsg struct {
	all     bool
	results []CleanResult
}

// storageGroups are the list's headings, in order, and the groups under
// each.
var storageGroups = []struct {
	title  string
	groups []string
}{
	{"Protected vault data", []string{StorageCore}},
	{"Cache & working copies", []string{StorageCache, StorageWorking}},
	{"Helper tools & temp files", []string{StorageTools}},
	{"External outputs", []string{StorageOutputs}},
}

func (s *storageScreen) name() string         { return "Storage" }
func (s *storageScreen) typing(*uiModel) bool { return false }

func (s *storageScreen) open(m *uiModel) tea.Cmd {
	s.seq++
	seq, v, ctx := s.seq, m.v, m.ctx
	return func() tea.Msg {
		d := &storageData{}
		var err error
		fail := func(err error) tea.Msg { return storageLoadedMsg{seq: seq, err: err} }
		if d.rep, err = collectStorageReport(ctx, v); err != nil {
			return fail(err)
		}
		if d.stats, err = v.Stats(ctx); err != nil {
			return fail(err)
		}
		if d.kinds, err = v.ChatKinds(ctx); err != nil {
			return fail(err)
		}
		if d.roles, _, err = v.MediaSummary(ctx); err != nil {
			return fail(err)
		}
		if d.exports, err = export.Targets(ctx, v); err != nil {
			return fail(err)
		}
		if d.backups, err = backup.Targets(ctx, v); err != nil {
			return fail(err)
		}
		d.runs, err = v.RecentRuns(ctx, 8)
		return storageLoadedMsg{seq: seq, d: d, err: err}
	}
}

func (s *storageScreen) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	switch r := msg.(type) {
	case storageLoadedMsg:
		if r.seq != s.seq {
			return nil, true
		}
		s.err = r.err
		if r.d == nil {
			return nil, true
		}
		keep := ""
		if e := s.selected(); e != nil {
			keep = e.ID
		}
		s.d = r.d
		s.order, s.cursor = s.order[:0], 0
		for _, g := range storageGroups {
			for i, e := range s.d.rep.Entries {
				if !containsStr(g.groups, e.Group) {
					continue
				}
				if e.ID == keep {
					s.cursor = len(s.order)
				}
				s.order = append(s.order, i)
			}
		}
		return nil, true
	case storageCleanedMsg:
		text, isErr := cleanStatus(r)
		m.setStatus(text, isErr)
		return s.open(m), true
	}
	return nil, false
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (s *storageScreen) selected() *StorageEntry {
	if s.d == nil || s.cursor < 0 || s.cursor >= len(s.order) {
		return nil
	}
	return &s.d.rep.Entries[s.order[s.cursor]]
}

// entryEmpty reports whether nothing is stored at e.
func entryEmpty(e StorageEntry) bool { return e.Bytes == 0 && e.Files == 0 }

// entryTag is an entry's status word in the list.
func entryTag(e StorageEntry) string {
	switch {
	case e.Protected && e.Group == StorageOutputs:
		return "output"
	case e.Protected:
		return "protected"
	case e.AutoCleaned:
		return "auto-cleaned"
	case e.SafeAuto:
		return "safe"
	}
	return "optional"
}

// tagStyle is the color of a status word.
func tagStyle(th tui.Theme, tag string) lipgloss.Style {
	switch tag {
	case "safe", "auto-cleaned":
		return th.OKStyle()
	case "optional":
		return th.WarnStyle()
	case "protected":
		return tui.Fg(th.Accent(scrStorage))
	}
	return th.MutedStyle()
}

// clean is d: the selected entry, unless it is protected or empty.
func (s *storageScreen) clean(m *uiModel) tea.Cmd {
	e := s.selected()
	switch {
	case e == nil:
		return nil
	case m.syncing:
		m.setStatus("clean: wait for the sync to finish", true)
		return nil
	case e.Protected:
		m.setStatus(e.Label+" is protected and never deleted", false)
		return nil
	case !e.Cleanable || entryEmpty(*e):
		m.setStatus(e.Label+" is already clean", false)
		return nil
	}
	ctx, v, id, label := m.ctx, m.v, e.ID, e.Label
	m.setStatus("cleaning "+label+"…", false)
	return func() tea.Msg {
		r := cleanStorageByID(ctx, v, id)
		r.Label = or(r.Label, label)
		return storageCleanedMsg{results: []CleanResult{r}}
	}
}

// cleanSafe is X: every safe redundant entry, never protected data, the
// sync working copies or helper tools kept for setup.
func (s *storageScreen) cleanSafe(m *uiModel) tea.Cmd {
	if m.syncing {
		m.setStatus("clean: wait for the sync to finish", true)
		return nil
	}
	ctx, v := m.ctx, m.v
	m.setStatus("cleaning safe redundant files…", false)
	return func() tea.Msg { return storageCleanedMsg{all: true, results: cleanAllSafeStorageEntries(ctx, v)} }
}

// keptNote is what the preview cache kept for export targets, and how to
// drop it.
func keptNote(kept int, targets []string) string {
	return fmt.Sprintf("kept %d file%s linked by export targets %s — to drop them: `chatvault cache prune --all`, then `chatvault export run --rebuild`",
		kept, plural(kept), strings.Join(targets, ", "))
}

// freed is "freed 2.0 KB in 1 file", or nothing to free.
func freed(bytes int64, files int) string {
	if bytes == 0 && files == 0 {
		return "nothing to free"
	}
	return fmt.Sprintf("freed %s in %d file%s", humanSize(bytes), files, plural(files))
}

// cleanStatus is the status line after d or X.
func cleanStatus(r storageCleanedMsg) (string, bool) {
	if !r.all {
		if len(r.results) == 0 {
			return "nothing cleaned", false
		}
		c := r.results[0]
		label := or(c.Label, c.ID)
		if c.Err != nil {
			s := "clean " + label + ": " + oneLine(c.Err.Error())
			if c.Bytes > 0 || c.Files > 0 {
				s += " (" + freed(c.Bytes, c.Files) + " before that)"
			}
			return s, true
		}
		s := label + ": " + freed(c.Bytes, c.Files)
		if c.Kept > 0 {
			s += "; " + keptNote(c.Kept, c.Targets)
		}
		if c.Note != "" {
			s += " (" + c.Note + ")"
		}
		return s, false
	}
	if len(r.results) == 0 {
		return "safe cleanup: nothing to clean", false
	}
	var bytes int64
	var files, kept int
	var targets, failed, notes []string
	for _, c := range r.results {
		bytes += c.Bytes
		files += c.Files
		kept += c.Kept
		for _, t := range c.Targets {
			if !containsStr(targets, t) {
				targets = append(targets, t)
			}
		}
		if c.Err != nil {
			failed = append(failed, or(c.Label, c.ID)+": "+oneLine(c.Err.Error()))
		}
		if c.Note != "" {
			notes = append(notes, c.Note)
		}
	}
	s := fmt.Sprintf("safe cleanup: %s across %d item%s", freed(bytes, files), len(r.results), plural(len(r.results)))
	if kept > 0 {
		s += "; " + keptNote(kept, targets)
	}
	if len(notes) > 0 {
		s += " (" + strings.Join(notes, "; ") + ")"
	}
	if len(failed) > 0 {
		return s + "; failed: " + strings.Join(failed, "; "), true
	}
	return s, false
}

// export runs the export targets in the background, if there are any and
// nothing else is running.
func (s *storageScreen) export(m *uiModel) tea.Cmd {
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

// storageSplit is the Storage body's panes.
func storageSplit(m *uiModel) split {
	w, _ := m.size()
	return splitBody(w, 40, 56)
}

func (s *storageScreen) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	last := len(s.order) - 1
	page := max(1, tui.InnerRows(m.bodyHeight())-1)
	wide := storageSplit(m).wide
	if s.detail && !wide {
		switch k.String() {
		case "esc", "left", "h":
			s.detail = false
			return nil
		case "up", "k":
			s.scroll = max(0, s.scroll-1)
			return nil
		case "down", "j":
			s.scroll++
			return nil
		case "home", "g":
			s.scroll = 0
			return nil
		}
	}
	switch k.String() {
	case "q", "esc":
		return tea.Quit
	case "up", "k":
		s.move(s.cursor - 1)
	case "down", "j":
		s.move(s.cursor + 1)
	case "home", "g":
		s.move(0)
	case "end", "G":
		s.move(last)
	case "pgup", "ctrl+b":
		s.scroll = max(0, s.scroll-page)
	case "pgdown", "ctrl+f":
		s.scroll += page
	case "enter", "right", "l":
		if !wide && s.selected() != nil {
			s.detail, s.scroll = true, 0
		}
	case "d", "x":
		return s.clean(m)
	case "X":
		return s.cleanSafe(m)
	case "e":
		return s.export(m)
	case "r":
		return s.open(m)
	}
	return nil
}

func (s *storageScreen) move(i int) {
	i = max(0, min(len(s.order)-1, i))
	if i != s.cursor {
		s.cursor, s.scroll = i, 0
	}
}

func (s *storageScreen) mouse(m *uiModel, e mouseEvent) tea.Cmd {
	if s.d == nil {
		return nil
	}
	sp := storageSplit(m)
	inList := !s.detail || sp.wide
	if sp.wide && e.x >= sp.leftW {
		inList = false
	}
	if !inList {
		if e.wheel != 0 {
			s.scroll = max(0, s.scroll+e.wheel*3)
		}
		return nil
	}
	if e.wheel != 0 {
		s.move(s.cursor + e.wheel)
		return nil
	}
	_, rowAt, off := s.listLines(m, tui.Inner(sp.leftW), tui.InnerRows(m.bodyHeight()))
	if i := e.y - 1 + off; i >= 0 && i < len(rowAt) && rowAt[i] >= 0 {
		if rowAt[i] == s.cursor && !sp.wide {
			s.detail, s.scroll = true, 0
			return nil
		}
		s.move(rowAt[i])
	}
	return nil
}

// listLines are the left pane: the summary, then the entries under their
// headings. rowAt maps lines to entries (-1 for the rest), and off is the
// first line shown so the cursor stays in view in rows lines.
func (s *storageScreen) listLines(m *uiModel, w, rows int) (lines []string, rowAt []int, off int) {
	th, rep := m.theme, s.d.rep
	muted := th.MutedStyle()
	cur := 0
	add := func(l string, row int) {
		lines = append(lines, l)
		rowAt = append(rowAt, row)
		if row == s.cursor {
			cur = len(lines) - 1
		}
	}
	sum := func(label, value string) { add(" "+muted.Render(tui.Fit(label, 13))+value, -1) }
	sum("vault total", humanSize(rep.TotalVaultBytes))
	sum("protected", humanSize(rep.CoreBytes))
	sum("reclaimable", humanSize(rep.ReclaimableBytes)+muted.Render(" · ")+th.OKStyle().Render(humanSize(rep.SafeBytes)+" safe to clean"))
	if rep.ToolsBytes > 0 {
		sum("helper tools", humanSize(rep.ToolsBytes))
	}
	head := len(lines)
	row := 0
	for _, g := range storageGroups {
		var idx []int
		for _, i := range s.order[row:] {
			if !containsStr(g.groups, rep.Entries[i].Group) {
				break
			}
			idx = append(idx, i)
		}
		if len(idx) == 0 {
			continue
		}
		add("", -1)
		add(" "+th.Title(scrStorage).Render(g.title), -1)
		for _, i := range idx {
			e := rep.Entries[i]
			size := "empty"
			if !entryEmpty(e) {
				size = humanSize(e.Bytes)
			}
			tag := entryTag(e)
			right := fmt.Sprintf("%9s  %-13s", size, tag)
			if w < 46 {
				right = size + " "
			}
			add(tui.Row(th, e.Label, right, w, row == s.cursor, tagStyle(th, tag)), row)
			row++
		}
	}
	off = max(0, cur-rows+1)
	if off > 0 && off < head {
		off = head
	}
	return lines, rowAt, off
}

// detailLines are the right pane: the selected entry's card, then the vault
// overview.
func (s *storageScreen) detailLines(m *uiModel, w int) []string {
	th := m.theme
	muted := th.MutedStyle()
	var lines []string
	if e := s.selected(); e != nil {
		lines = append(lines, " "+th.Title(scrStorage).Render(e.Label))
		if e.Path != "" {
			lines = append(lines, " "+muted.Render(tui.Fit(e.Path, max(1, w-1))))
		}
		size := "empty"
		if !entryEmpty(*e) {
			size = fmt.Sprintf("%s in %d file%s", humanSize(e.Bytes), e.Files, plural(e.Files))
		}
		lines = append(lines, " "+size+muted.Render(" · "+entryTag(*e)))
		if e.Summary != "" {
			lines = append(lines, "")
			lines = append(lines, wrapLines(e.Summary, w, " ", " ", lineStyle(th))...)
		}
		if e.AutoCleaned && entryEmpty(*e) {
			lines = append(lines, "", " "+th.OKStyle().Bold(true).Render(tui.Fit("✓ auto-cleanup left zero residual files", max(1, w-1))))
		}
		if e.Impact != "" {
			lines = append(lines, "")
			lines = append(lines, wrapLines(e.Impact, w, " ", " ", muted)...)
		}
		lines = append(lines, "")
		switch {
		case e.Protected:
			lines = append(lines, " "+tui.Fg(th.Accent(scrStorage)).Render("protected · never deleted"))
		case e.Cleanable && !entryEmpty(*e):
			lines = append(lines, " "+th.WarnStyle().Render("d clean this item"))
		default:
			lines = append(lines, " "+th.OKStyle().Render("already clean"))
		}
		lines = append(lines, " "+tui.Fg(th.Faint).Render(strings.Repeat("─", max(1, w-2))))
	}
	return append(lines, s.overviewLines(m, w)...)
}

// overviewLines are the vault at a glance: totals, messages by kind,
// media, exports, backups and recent syncs.
func (s *storageScreen) overviewLines(m *uiModel, w int) []string {
	th, st := m.theme, s.d.stats
	head := th.Title(scrStorage)
	muted := th.MutedStyle()
	when := func(t int64) string {
		if t == 0 {
			return "never"
		}
		return time.Unix(t, 0).Format("01-02 15:04")
	}
	wrapped := func(text string) []string { return wrapLines(text, w-1, " ", " ", muted) }
	last := "never synced: press s"
	if st.LastRun > 0 {
		last = fmt.Sprintf("last sync %s · %d runs · %d revisions", time.Unix(st.LastRun, 0).Format("2006-01-02 15:04"), st.Runs, st.Revisions)
	}
	lines := []string{
		" " + head.Render("Vault overview"),
		" " + fmt.Sprintf("%d messages · %d chats · %d contacts", st.Messages, st.Chats, st.Contacts),
		" " + muted.Render(last),
	}
	barW := min(20, max(6, w-36))
	bar := func(label string, n, total int, c color.Color, tail string) string {
		return " " + tui.Fit(label, 9) + tui.Bar(th, n, total, barW, c) + " " + tail
	}
	lines = append(lines, "", " "+head.Render("Messages by kind"))
	if len(s.d.kinds) == 0 {
		lines = append(lines, " "+muted.Render("no messages yet"))
	}
	for _, k := range s.d.kinds {
		lines = append(lines, bar(k.Kind, k.Messages, st.Messages, th.Accent(scrChats), fmt.Sprintf("%d · %d chats", k.Messages, k.Chats)))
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
		for _, r := range s.d.roles {
			n := r.Stored + r.Pending + r.Missing
			lines = append(lines, bar(r.Role, r.Stored, n, th.Accent(scrMedia), fmt.Sprintf("%d/%d stored", r.Stored, n)))
		}
	}

	lines = append(lines, "", " "+head.Render("Exports"))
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
	if len(s.d.exports) > 0 {
		lines = append(lines, " "+th.OKStyle().Render("e export now"))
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
	return append(append(lines, ""), wrapped("s sync now · M rescan media · r refresh")...)
}

func (s *storageScreen) view(m *uiModel, w, h int) string {
	th := m.theme
	acc := th.Accent(scrStorage)
	rows := tui.InnerRows(h)
	if s.d == nil {
		line := th.MutedStyle().Render("measuring…")
		if s.err != nil {
			line = th.ErrStyle().Render(s.err.Error())
		}
		return tui.Panel{Title: "Storage", Lines: []string{" " + line}, Focused: true, Accent: acc}.Render(th, w, h)
	}
	sp := splitBody(w, 40, 56)
	if !sp.wide && s.detail {
		lines := s.detailLines(m, tui.Inner(w))
		s.scroll = min(s.scroll, max(0, len(lines)-rows))
		return tui.Panel{Title: "Details & vault overview", Info: "esc back", Lines: lines[s.scroll:], Focused: true, Accent: acc}.Render(th, w, h)
	}
	list, _, off := s.listLines(m, tui.Inner(sp.leftW), rows)
	left := tui.Panel{Title: "Storage", Info: humanSize(s.d.rep.TotalVaultBytes), Lines: list[off:], Focused: true, Accent: acc}.Render(th, sp.leftW, h)
	if !sp.wide {
		return left
	}
	lines := s.detailLines(m, tui.Inner(sp.right))
	s.scroll = min(s.scroll, max(0, len(lines)-rows))
	return joinPanes(left, tui.Panel{Title: "Details & vault overview", Lines: lines[s.scroll:], Accent: acc}.Render(th, sp.right, h))
}

func (s *storageScreen) help(m *uiModel) []tui.Hint {
	if s.detail && !storageSplit(m).wide {
		return []tui.Hint{{Text: "↑↓ scroll", Rank: 0}, {Text: "esc back", Rank: 0}, {Text: "d clean", Rank: 1}}
	}
	h := []tui.Hint{{Text: "↑↓ move", Rank: 0}}
	if !storageSplit(m).wide {
		h = append(h, tui.Hint{Text: "enter details", Rank: 0})
	}
	if e := s.selected(); e != nil && !e.Protected && e.Cleanable && !entryEmpty(*e) {
		h = append(h, tui.Hint{Text: "d clean", Rank: 0})
	}
	h = append(h, tui.Hint{Text: "X clean safe", Rank: 1})
	if s.d != nil && len(s.d.exports) > 0 {
		h = append(h, tui.Hint{Text: "e export", Rank: 2})
	}
	return append(h, tui.Hint{Text: m.acct.syncHint(), Rank: 2}, tui.Hint{Text: "r refresh", Rank: 3}, tui.Hint{Text: "q quit", Rank: 0})
}

func (s *storageScreen) guide() tui.Section {
	return tui.Section{Title: "Storage", Keys: []tui.Key{
		{Keys: "↑↓ j k g G", What: "move through the storage areas (or click one; the wheel moves too)"},
		{Keys: "enter", What: "narrow: show the details and vault overview (esc back)"},
		{Keys: "d / x", What: "clean the selected area; protected data (vault.sqlite, media/, outputs) is never deleted"},
		{Keys: "X", What: "clean every safe redundant file: unused cache, leftover snapshots, residual helper copies"},
		{Keys: "e", What: "bring the export targets up to date (exports are optional)"},
		{Keys: "pgup pgdn", What: "scroll the details"},
		{Keys: "r", What: "measure again"},
	}}
}
