package tui

import (
	"errors"
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/tui/kit"
	"github.com/soundadam/chatvault/internal/view"
)

// The export drawer is a form drawn in place of a screen's right pane (the
// whole body on a narrow screen) that writes a chosen set of chats once,
// with export.RunAdHoc, or saves it as an export target that every sync
// keeps up to date, with export.Save. A screen opens it with
// exportDrawerOpen, says what its picked and filtered chats are, and while
// it is active hands it its keys, messages, body and help.

// exportDrawerOpen is what the screen opening the drawer offers to export.
type exportDrawerOpen struct {
	Title        string
	Picked       []export.ChatRef // the chats the user ticked
	Filtered     []export.ChatRef // the chats the list shows
	CuratedCount int              // chats in the active curated set
	FixedChat    *export.ChatRef  // the one chat the reader shows; locks the scope
	DefaultMonth string           // YYYY-MM, as the reader's month: preselects that month
	Platform     string           // optional: limit "all curated" to this platform
	Account      string           // optional: limit "all curated" to this account
	VaultDir     string
}

// exportDrawerScope is which chats the drawer exports.
type exportDrawerScope int

const (
	xdScopePicked exportDrawerScope = iota
	xdScopeFiltered
	xdScopeCurated
	xdScopeFixed
)

// exportDrawerTime is which months the drawer exports.
type exportDrawerTime int

const (
	xdTimeAll exportDrawerTime = iota
	xdTimeThisMonth
	xdTime30d
	xdTimeCustom
)

var xdTimes = []exportDrawerTime{xdTimeAll, xdTimeThisMonth, xdTime30d, xdTimeCustom}

// xdMedia are the drawer's attachment modes, the default first.
var xdMedia = []string{export.MediaNone, export.MediaRelative, export.MediaClone}

// exportDrawerField is a row of the form.
type exportDrawerField int

const (
	xdFieldScope exportDrawerField = iota
	xdFieldTime
	xdFieldRange // only with a custom time
	xdFieldFormat
	xdFieldMedia
	xdFieldVoice // only with media
	xdFieldName
	xdFieldDir
)

// textField reports whether f is typed into rather than chosen.
func (f exportDrawerField) textField() bool {
	return f == xdFieldRange || f == xdFieldName || f == xdFieldDir
}

type (
	// exportDrawerRanMsg is an ad-hoc export's outcome.
	exportDrawerRanMsg struct {
		dir string
		res export.Result
		err error
	}
	// exportDrawerSavedMsg is a saved target's outcome.
	exportDrawerSavedMsg struct {
		name     string
		replaced bool // a target of that name was there and is now changed
		err      error
	}
	// exportDrawerRevealMsg is o's outcome.
	exportDrawerRevealMsg struct {
		path string
		err  error
	}
)

// exportDrawer is the drawer's state; its zero value is closed.
type exportDrawer struct {
	shown bool
	req   exportDrawerOpen
	l     loc

	scopes []exportDrawerScope // the scopes on offer, in order
	scope  int                 // index into scopes
	time   exportDrawerTime
	format int // index into export.Formats
	media  int // index into xdMedia
	voice  int // index into export.VoiceFormats

	rangeText  string // the custom time, YYYY-MM..YYYY-MM
	name, dir  string // what the user typed; empty follows the default
	nameEdited bool
	dirEdited  bool

	cursor  exportDrawerField
	editing bool
	input   textinput.Model

	busy       string // what runs ("export", "save"); empty: idle
	note       string // the last outcome, shown in the drawer
	noteErr    bool
	lastOutDir string // where the last ad-hoc export wrote; o shows it

	now func() time.Time // the clock; time.Now unless a test sets it
}

// open shows the drawer for req, in language l, with every field at its
// default.
func (d *exportDrawer) open(l loc, req exportDrawerOpen) {
	now := d.now
	*d = exportDrawer{shown: true, req: req, l: l, now: now}
	if d.now == nil {
		d.now = time.Now
	}
	switch {
	case req.FixedChat != nil:
		d.scopes = []exportDrawerScope{xdScopeFixed}
	default:
		if len(req.Picked) > 0 {
			d.scopes = append(d.scopes, xdScopePicked)
		}
		if len(req.Filtered) > 0 {
			d.scopes = append(d.scopes, xdScopeFiltered)
		}
		d.scopes = append(d.scopes, xdScopeCurated)
		// Ticked chats are the likeliest meaning; else the curated set.
		if len(req.Picked) == 0 {
			d.scope = len(d.scopes) - 1
		}
	}
	if req.DefaultMonth != "" {
		d.time = xdTimeCustom
		d.rangeText = req.DefaultMonth + ".." + req.DefaultMonth
	}
	d.input = newInput("", "")
}

// close hides the drawer. What the last export wrote is kept, so o still
// finds it if the drawer is opened again.
func (d *exportDrawer) close() {
	last := d.lastOutDir
	now := d.now
	*d = exportDrawer{lastOutDir: last, now: now}
}

// active reports whether the drawer is shown and has the keys.
func (d *exportDrawer) active() bool { return d.shown }

// typing reports whether a text field has the keys.
func (d *exportDrawer) typing() bool { return d.shown && d.editing }

// fields are the rows shown, in order.
func (d *exportDrawer) fields() []exportDrawerField {
	fs := []exportDrawerField{xdFieldScope, xdFieldTime}
	if d.time == xdTimeCustom {
		fs = append(fs, xdFieldRange)
	}
	fs = append(fs, xdFieldFormat, xdFieldMedia)
	if xdMedia[d.media] != export.MediaNone {
		fs = append(fs, xdFieldVoice)
	}
	return append(fs, xdFieldName, xdFieldDir)
}

// move steps the cursor by delta rows, wrapping.
func (d *exportDrawer) move(delta int) {
	fs := d.fields()
	i := max(0, slices.Index(fs, d.cursor))
	d.cursor = fs[((i+delta)%len(fs)+len(fs))%len(fs)]
}

// cycle steps the option under the cursor by delta, wrapping.
func (d *exportDrawer) cycle(delta int) {
	step := func(i, n int) int { return ((i+delta)%n + n) % n }
	switch d.cursor {
	case xdFieldScope:
		d.scope = step(d.scope, len(d.scopes))
	case xdFieldTime:
		i := slices.Index(xdTimes, d.time)
		d.time = xdTimes[step(i, len(xdTimes))]
		if d.time == xdTimeCustom && d.rangeText == "" {
			m := d.now().Format("2006-01")
			d.rangeText = m + ".." + m
		}
	case xdFieldFormat:
		d.format = step(d.format, len(export.Formats))
	case xdFieldMedia:
		d.media = step(d.media, len(xdMedia))
	case xdFieldVoice:
		d.voice = step(d.voice, len(export.VoiceFormats))
	}
}

// curScope is the chosen scope.
func (d *exportDrawer) curScope() exportDrawerScope { return d.scopes[d.scope] }

// refs are the chats an explicit scope names; nil for the curated set.
func (d *exportDrawer) refs() []export.ChatRef {
	switch d.curScope() {
	case xdScopeFixed:
		return []export.ChatRef{*d.req.FixedChat}
	case xdScopePicked:
		return d.req.Picked
	case xdScopeFiltered:
		return d.req.Filtered
	}
	return nil
}

// scopeCount is how many chats the chosen scope has.
func (d *exportDrawer) scopeCount() int {
	if d.curScope() == xdScopeCurated {
		return d.req.CuratedCount
	}
	return len(d.refs())
}

// scopeLabel names scope s with its count.
func (d *exportDrawer) scopeLabel(s exportDrawerScope) string {
	l := d.l
	switch s {
	case xdScopeFixed:
		return l.Tf("this chat · %s", d.req.FixedChat.Chat)
	case xdScopePicked:
		return l.Tf("picked %d", len(d.req.Picked))
	case xdScopeFiltered:
		return l.Tf("filtered %d", len(d.req.Filtered))
	}
	return l.Tf("all curated %d", d.req.CuratedCount)
}

func (d *exportDrawer) timeLabel(t exportDrawerTime) string {
	l := d.l
	switch t {
	case xdTimeThisMonth:
		return l.T("this month")
	case xdTime30d:
		return l.T("last 30 days")
	case xdTimeCustom:
		return l.T("custom")
	}
	return l.T("all time")
}

func (d *exportDrawer) mediaLabel(mode string) string {
	l := d.l
	switch mode {
	case export.MediaRelative:
		return l.T("link to the vault")
	case export.MediaClone:
		return l.T("copy beside the files")
	}
	return l.T("no attachments")
}

func (d *exportDrawer) voiceLabel(v string) string {
	if v == "orig" {
		return d.l.T("as recorded")
	}
	return v
}

// months is the chosen time as SinceMonth and UntilMonth (both empty: every
// month).
func (d *exportDrawer) months() (since, until string, err error) {
	now := d.now()
	switch d.time {
	case xdTimeThisMonth:
		m := now.Format("2006-01")
		return m, m, nil
	case xdTime30d:
		// Exports are by month: the month 30 days ago onwards.
		return now.AddDate(0, 0, -30).Format("2006-01"), "", nil
	case xdTimeCustom:
		return parseMonthRange(d.rangeText)
	}
	return "", "", nil
}

// parseMonthRange reads YYYY-MM..YYYY-MM; either end may be left open, and
// one month alone is that month.
func parseMonthRange(s string) (since, until string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", nil
	}
	since, until, ok := strings.Cut(s, "..")
	if !ok {
		until = since
	}
	since, until = strings.TrimSpace(since), strings.TrimSpace(until)
	for _, m := range []string{since, until} {
		if m == "" {
			continue
		}
		if t, err := time.Parse("2006-01", m); err != nil || t.Format("2006-01") != m {
			return "", "", fmt.Errorf("bad month %q", m)
		}
	}
	if since != "" && until != "" && since > until {
		return "", "", fmt.Errorf("%s is after %s", since, until)
	}
	return since, until, nil
}

// targetName is the name a saved target gets: what the user typed, else one
// made from the scope and format.
func (d *exportDrawer) targetName() string {
	if d.nameEdited {
		return d.name
	}
	var base string
	switch d.curScope() {
	case xdScopeFixed:
		base = "chat-" + safeName(d.req.FixedChat.Chat)
	case xdScopePicked:
		base = "picked"
	case xdScopeFiltered:
		base = "filtered"
	default:
		base = "curated"
	}
	return base + "-" + export.Formats[d.format]
}

// safeName is s fit for a file name: path separators and spaces made dashes.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ' ', ':', '\t', '\n':
			return '-'
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return "chat"
	}
	return s
}

// outDir is where the export goes: what the user typed (~/ is the home
// folder), else <vault>/export/<name>.
func (d *exportDrawer) outDir() string {
	if d.dirEdited && strings.TrimSpace(d.dir) != "" {
		return view.ExpandHome(strings.TrimSpace(d.dir))
	}
	return filepath.Join(d.req.VaultDir, "export", d.targetName())
}

// config is the export.Config the form describes.
func (d *exportDrawer) config() (export.Config, error) {
	cfg := export.Config{Format: export.Formats[d.format], MediaMode: xdMedia[d.media]}
	if cfg.MediaMode != export.MediaNone {
		cfg.Voice = export.VoiceFormats[d.voice]
	}
	if refs := d.refs(); refs != nil {
		// Chats named one by one are exported even if hidden: the user
		// chose them.
		cfg.Chats = slices.Clone(refs)
		cfg.Hidden = true
	} else {
		cfg.CuratedOnly = true
		if d.req.Platform != "" {
			cfg.Platforms = []string{d.req.Platform}
		}
		if d.req.Account != "" {
			cfg.Accounts = []string{d.req.Account}
		}
	}
	var err error
	if cfg.SinceMonth, cfg.UntilMonth, err = d.months(); err != nil {
		return cfg, errors.New(d.l.Tf("time: %s (want YYYY-MM..YYYY-MM)", err.Error()))
	}
	return cfg, nil
}

// check is why the form cannot run as it stands; nil if it can.
func (d *exportDrawer) check(m *uiModel) error {
	l := d.l
	switch {
	case m.demo != nil:
		return errors.New(l.T("the demo exports nothing: exports write files on this computer; try it on your own vault"))
	case m.v == nil:
		return errors.New(l.T("no vault is open"))
	case d.busy != "":
		return errors.New(l.T("still working on the last one"))
	case d.scopeCount() == 0 && d.curScope() == xdScopeCurated:
		return errors.New(l.T("nothing is curated yet: include chats on the Curate screen first"))
	}
	return nil
}

// fail shows err in the drawer and the status bar.
func (d *exportDrawer) fail(m *uiModel, err error) {
	d.note, d.noteErr = err.Error(), true
	m.setStatus(err.Error(), true)
}

// run writes the form's export once, in the background.
func (d *exportDrawer) run(m *uiModel) tea.Cmd {
	if err := d.check(m); err != nil {
		d.fail(m, err)
		return nil
	}
	cfg, err := d.config()
	if err != nil {
		d.fail(m, err)
		return nil
	}
	v, ctx, dir := m.v, m.ctx, d.outDir()
	d.busy, d.note, d.noteErr = "export", d.l.Tf("exporting to %s…", tilde(dir)), false
	return func() tea.Msg {
		res, err := export.RunAdHoc(ctx, v, dir, cfg, nil)
		return exportDrawerRanMsg{dir: dir, res: res, err: err}
	}
}

// save keeps the form as an export target, in the background.
func (d *exportDrawer) save(m *uiModel) tea.Cmd {
	if err := d.check(m); err != nil {
		d.fail(m, err)
		return nil
	}
	cfg, err := d.config()
	if err != nil {
		d.fail(m, err)
		return nil
	}
	name := strings.TrimSpace(d.targetName())
	if name == "" || strings.ContainsAny(name, `/\`) {
		d.fail(m, errors.New(d.l.T("name the target first: no slashes")))
		return nil
	}
	v, ctx, dir := m.v, m.ctx, d.outDir()
	d.busy, d.note, d.noteErr = "save", d.l.Tf("saving target %s…", name), false
	return func() tea.Msg {
		ts, err := export.Targets(ctx, v)
		if err != nil {
			return exportDrawerSavedMsg{name: name, err: err}
		}
		replaced := slices.ContainsFunc(ts, func(t export.Target) bool { return t.Name == name })
		return exportDrawerSavedMsg{name: name, replaced: replaced, err: export.Save(ctx, v, name, dir, cfg)}
	}
}

// reveal shows the last export in the file browser.
func (d *exportDrawer) reveal(m *uiModel) tea.Cmd {
	if d.lastOutDir == "" {
		d.fail(m, errors.New(d.l.T("nothing exported yet: enter exports first")))
		return nil
	}
	p := d.lastOutDir
	return func() tea.Msg { return exportDrawerRevealMsg{path: p, err: revealPath(p)} }
}

// update takes the drawer's own messages, reporting whether msg was one.
// Outcomes arriving after the drawer closed still reach the status bar.
func (d *exportDrawer) update(m *uiModel, msg tea.Msg) (tea.Cmd, bool) {
	l := m.loc
	d.l = l
	switch msg := msg.(type) {
	case exportDrawerRanMsg:
		d.busy = ""
		switch {
		case msg.err != nil:
			d.fail(m, errors.New(l.Tf("export failed: %s", msg.err.Error())))
		case msg.res.Written == 0:
			d.note, d.noteErr = l.T("no messages to export in the chosen chats and months"), true
			m.setStatus(d.note, true)
		default:
			d.lastOutDir = msg.dir
			d.note = l.Tn(msg.res.Written, "wrote %d file from %d chat to %s · o shows it",
				"wrote %d files from %d chats to %s · o shows them", msg.res.Written, msg.res.Chats, tilde(msg.dir))
			d.noteErr = false
			if msg.res.AssetErr != nil {
				d.note += " · " + l.Tf("some attachments failed: %s", msg.res.AssetErr.Error())
				d.noteErr = true
			}
			m.setStatus(d.note, d.noteErr)
		}
		return nil, true
	case exportDrawerSavedMsg:
		d.busy = ""
		switch {
		case msg.err != nil:
			d.fail(m, errors.New(l.Tf("could not save target %s: %s", msg.name, msg.err.Error())))
		case msg.replaced:
			d.note, d.noteErr = l.Tf("target %s changed: the next sync rewrites it", msg.name), false
			m.setStatus(d.note, false)
		default:
			d.note, d.noteErr = l.Tf("target %s saved: every sync now keeps it up to date", msg.name), false
			m.setStatus(d.note, false)
		}
		return nil, true
	case exportDrawerRevealMsg:
		m.revealed(revealMsg{path: msg.path, err: msg.err})
		return nil, true
	}
	return nil, false
}

// key handles a key while the drawer is active.
func (d *exportDrawer) key(m *uiModel, k tea.KeyPressMsg) tea.Cmd {
	d.l = m.loc
	if d.editing {
		return d.editKey(k)
	}
	switch k.String() {
	case "esc":
		d.close()
	case "up", "k", "shift+tab":
		d.move(-1)
	case "down", "j", "tab":
		d.move(1)
	case "left", "h":
		d.cycle(-1)
	case "right", "l", "space":
		if d.cursor.textField() {
			d.startEdit()
		} else {
			d.cycle(1)
		}
	case "e":
		if d.cursor.textField() {
			d.startEdit()
		}
	case "enter":
		return d.run(m)
	case "S":
		return d.save(m)
	case "o":
		return d.reveal(m)
	}
	return nil
}

// startEdit puts the field under the cursor in the text input.
func (d *exportDrawer) startEdit() {
	var val string
	switch d.cursor {
	case xdFieldRange:
		val = d.rangeText
	case xdFieldName:
		val = d.targetName()
	case xdFieldDir:
		val = tilde(d.outDir())
	}
	d.input.SetValue(val)
	d.input.CursorEnd()
	d.input.Focus()
	d.editing = true
}

// editKey is a key while a field is typed into: enter keeps it, esc leaves
// it as it was.
func (d *exportDrawer) editKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		d.input.Blur()
		d.editing = false
		return nil
	case "enter":
		d.input.Blur()
		d.editing = false
		val := strings.TrimSpace(d.input.Value())
		switch d.cursor {
		case xdFieldRange:
			d.rangeText = val
		case xdFieldName:
			d.name, d.nameEdited = val, val != ""
		case xdFieldDir:
			d.dir, d.dirEdited = val, val != ""
		}
		return nil
	}
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(k)
	return cmd
}

// fieldLabel is a row's label.
func (d *exportDrawer) fieldLabel(f exportDrawerField) string {
	l := d.l
	switch f {
	case xdFieldScope:
		return l.T("Chats")
	case xdFieldTime:
		return l.T("Time")
	case xdFieldRange:
		return l.T("Months")
	case xdFieldFormat:
		return l.T("Format")
	case xdFieldMedia:
		return l.T("Media")
	case xdFieldVoice:
		return l.T("Voice")
	case xdFieldName:
		return l.T("Name")
	}
	return l.T("Folder")
}

// fieldValue is a row's value as shown.
func (d *exportDrawer) fieldValue(f exportDrawerField) string {
	switch f {
	case xdFieldScope:
		return d.scopeLabel(d.curScope())
	case xdFieldTime:
		s := d.timeLabel(d.time)
		if d.time == xdTimeThisMonth || d.time == xdTime30d {
			since, until, _ := d.months()
			s += "  (" + monthSpan(since, until) + ")"
		}
		return s
	case xdFieldRange:
		if d.rangeText == "" {
			return d.l.T("every month")
		}
		return d.rangeText
	case xdFieldFormat:
		return export.Formats[d.format]
	case xdFieldMedia:
		return d.mediaLabel(xdMedia[d.media])
	case xdFieldVoice:
		return d.voiceLabel(export.VoiceFormats[d.voice])
	case xdFieldName:
		return d.targetName()
	}
	return tilde(d.outDir())
}

// monthSpan shows a month window: 2026-11 → 2026-12, 2026-11 →.
func monthSpan(since, until string) string {
	if since == until {
		return since
	}
	return strings.TrimSpace(since + " → " + until)
}

// view draws the drawer, exactly w cells by h rows.
func (d *exportDrawer) view(m *uiModel, w, h int, accent color.Color) string {
	d.l = m.loc
	th, l := m.theme, d.l
	in := kit.Inner(w)
	title := d.req.Title
	if title == "" {
		title = l.T("Export")
	}
	fs := d.fields()
	lw := 0
	for _, f := range fs {
		lw = max(lw, ansi.StringWidth(d.fieldLabel(f)))
	}
	acc := kit.Fg(accent).Bold(true)
	var lines []string
	for _, f := range fs {
		sel := f == d.cursor
		label := kit.Fit(d.fieldLabel(f), lw)
		var val string
		switch {
		case sel && d.editing:
			val = d.input.View()
		case f.textField():
			val = d.fieldValue(f)
		case f == xdFieldScope && len(d.scopes) == 1:
			val = d.fieldValue(f) // nothing to choose: no arrows
		default:
			val = "‹ " + d.fieldValue(f) + " ›"
		}
		mark := "  "
		if sel {
			mark = acc.Render("› ")
			label = acc.Render(label)
		} else {
			label = th.MutedStyle().Render(label)
		}
		lines = append(lines, kit.Fit(" "+mark+label+"  "+val, in))
	}
	lines = append(lines, "")
	if d.curScope() == xdScopeFixed {
		lines = append(lines, " "+th.MutedStyle().Render(kit.Fit(l.T("the reader's chat only; open the drawer from a list for more"), max(1, in-1))))
	}
	lines = append(lines, " "+th.MutedStyle().Render(kit.Fit(l.T("enter writes it once · S keeps it as a target every sync updates"), max(1, in-1))))
	if d.note != "" {
		st := th.OKStyle()
		switch {
		case d.busy != "":
			st = th.WarnStyle()
		case d.noteErr:
			st = th.ErrStyle()
		}
		lines = append(lines, "")
		for _, s := range kit.Wrap(d.note, max(1, in-1)) {
			lines = append(lines, " "+st.Render(s))
		}
	}
	info := ""
	if d.busy != "" {
		info = l.T("working…")
	}
	return kit.Panel{Title: title, Info: info, Lines: lines, Focused: true, Accent: accent}.Render(th, w, h)
}

// help is the drawer's key help.
func (d *exportDrawer) help(m *uiModel) []kit.Hint {
	l := m.loc
	if d.editing {
		return []kit.Hint{{Text: l.T("enter keep"), Rank: 0}, {Text: l.T("esc cancel"), Rank: 0}}
	}
	hs := []kit.Hint{{Text: l.T("↑↓ field"), Rank: 1}}
	if d.cursor.textField() {
		hs = append(hs, kit.Hint{Text: l.T("e edit"), Rank: 1})
	} else {
		hs = append(hs, kit.Hint{Text: l.T("←→ change"), Rank: 1})
	}
	hs = append(hs, kit.Hint{Text: l.T("enter export"), Rank: 0}, kit.Hint{Text: l.T("S save as target"), Rank: 2})
	if d.lastOutDir != "" {
		hs = append(hs, kit.Hint{Text: l.T("o show files"), Rank: 3})
	}
	return append(hs, kit.Hint{Text: l.T("esc close"), Rank: 0})
}
