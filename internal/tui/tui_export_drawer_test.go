package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/tui/kit"
)

// drawerModel is testModel (chats alice and bob, one message each in
// 2026-10) with refs to its chats and an export drawer on a fixed clock.
func drawerModel(t *testing.T) (*uiModel, *exportDrawer, map[string]export.ChatRef) {
	t.Helper()
	m := testModel(t)
	refs := map[string]export.ChatRef{}
	for _, c := range m.chats {
		refs[c.Chat] = export.ChatRef{SourceID: c.SourceID, Chat: c.Chat}
	}
	if len(refs) != 2 {
		t.Fatalf("chats = %v", refs)
	}
	d := &exportDrawer{now: func() time.Time { return time.Date(2026, 10, 20, 12, 0, 0, 0, time.Local) }}
	return m, d, refs
}

func down() tea.KeyPressMsg { return tea.KeyPressMsg{Code: tea.KeyDown} }

// drawerTo moves the cursor onto field f.
func drawerTo(t *testing.T, m *uiModel, d *exportDrawer, f exportDrawerField) {
	t.Helper()
	for range 20 {
		if d.cursor == f {
			return
		}
		d.key(m, down())
	}
	t.Fatalf("field %d not shown: %v", f, d.fields())
}

// drawerRun runs the command a key gave and feeds its message back.
func drawerRun(t *testing.T, m *uiModel, d *exportDrawer, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatalf("no command; note %q", d.note)
	}
	msg := cmd()
	if _, ok := d.update(m, msg); !ok {
		t.Fatalf("drawer did not take %T", msg)
	}
	return msg
}

func TestExportDrawerOpenDefaults(t *testing.T) {
	_, d, refs := drawerModel(t)
	if d.active() || d.typing() {
		t.Fatal("zero drawer is active")
	}
	a, b := refs["alice"], refs["bob"]

	d.open(loc{}, exportDrawerOpen{Picked: []export.ChatRef{a}, Filtered: []export.ChatRef{a, b}, CuratedCount: 2})
	if !d.active() || !slices.Equal(d.scopes, []exportDrawerScope{xdScopePicked, xdScopeFiltered, xdScopeCurated}) || d.curScope() != xdScopePicked {
		t.Fatalf("scopes %v at %d", d.scopes, d.scope)
	}
	if d.time != xdTimeAll || export.Formats[d.format] != "md" || xdMedia[d.media] != export.MediaNone {
		t.Fatalf("defaults: time %d format %d media %d", d.time, d.format, d.media)
	}
	if d.now == nil {
		t.Fatal("open lost the clock")
	}

	// Nothing ticked: the curated set, and no empty scopes on offer.
	d.open(loc{}, exportDrawerOpen{CuratedCount: 3})
	if !slices.Equal(d.scopes, []exportDrawerScope{xdScopeCurated}) || d.scopeCount() != 3 {
		t.Fatalf("scopes %v count %d", d.scopes, d.scopeCount())
	}
	d.open(loc{}, exportDrawerOpen{Filtered: []export.ChatRef{a, b}, CuratedCount: 3})
	if d.curScope() != xdScopeCurated {
		t.Fatalf("default scope %d", d.curScope())
	}

	// From the reader: locked to its chat and month.
	d.open(loc{}, exportDrawerOpen{FixedChat: &a, Picked: []export.ChatRef{b}, CuratedCount: 2, DefaultMonth: "2026-10"})
	if !slices.Equal(d.scopes, []exportDrawerScope{xdScopeFixed}) || !slices.Equal(d.refs(), []export.ChatRef{a}) {
		t.Fatalf("fixed: scopes %v refs %v", d.scopes, d.refs())
	}
	d.cycle(1)
	if d.curScope() != xdScopeFixed {
		t.Fatal("a fixed scope changed")
	}
	if d.time != xdTimeCustom || d.rangeText != "2026-10..2026-10" {
		t.Fatalf("time %d range %q", d.time, d.rangeText)
	}
	if got := d.targetName(); got != "chat-alice-md" {
		t.Fatalf("name %q", got)
	}

	d.close()
	if d.active() {
		t.Fatal("close left it open")
	}
}

func TestExportDrawerFields(t *testing.T) {
	m, d, _ := drawerModel(t)
	d.open(loc{}, exportDrawerOpen{CuratedCount: 1})
	want := []exportDrawerField{xdFieldScope, xdFieldTime, xdFieldFormat, xdFieldMedia, xdFieldName, xdFieldDir}
	if !slices.Equal(d.fields(), want) {
		t.Fatalf("fields %v", d.fields())
	}
	// Voice only with media; Months only with a custom time.
	drawerTo(t, m, d, xdFieldMedia)
	d.key(m, key("l"))
	if xdMedia[d.media] != export.MediaRelative || !slices.Contains(d.fields(), xdFieldVoice) {
		t.Fatalf("media %q fields %v", xdMedia[d.media], d.fields())
	}
	d.key(m, key("h"))
	if slices.Contains(d.fields(), xdFieldVoice) {
		t.Fatal("voice shown without media")
	}
	drawerTo(t, m, d, xdFieldTime)
	for d.time != xdTimeCustom {
		d.key(m, key("l"))
	}
	if !slices.Contains(d.fields(), xdFieldRange) || d.rangeText != "2026-10..2026-10" {
		t.Fatalf("custom: fields %v range %q", d.fields(), d.rangeText)
	}
	// Moving wraps.
	d.cursor = xdFieldScope
	d.key(m, key("k"))
	if d.cursor != xdFieldDir {
		t.Fatalf("up from the top went to %d", d.cursor)
	}
	d.key(m, key("tab"))
	if d.cursor != xdFieldScope {
		t.Fatalf("tab from the bottom went to %d", d.cursor)
	}
	// The format follows into the default name and folder.
	drawerTo(t, m, d, xdFieldFormat)
	d.key(m, key("l"))
	if d.targetName() != "curated-txt" || d.outDir() != filepath.Join("", "export", "curated-txt") {
		t.Fatalf("name %q dir %q", d.targetName(), d.outDir())
	}
}

func TestExportDrawerConfig(t *testing.T) {
	_, d, refs := drawerModel(t)
	a, b := refs["alice"], refs["bob"]
	d.open(loc{}, exportDrawerOpen{Picked: []export.ChatRef{a}, Filtered: []export.ChatRef{a, b}, CuratedCount: 2})

	cfg, err := d.config()
	if err != nil || cfg.CuratedOnly || !cfg.Hidden || !slices.Equal(cfg.Chats, []export.ChatRef{a}) || cfg.MediaMode != export.MediaNone || cfg.Voice != "" {
		t.Fatalf("picked: %+v %v", cfg, err)
	}
	d.scope = 2 // all curated
	d.media, d.voice = 2, 2
	if cfg, err = d.config(); err != nil || !cfg.CuratedOnly || cfg.Hidden || cfg.Chats != nil || cfg.MediaMode != export.MediaClone || cfg.Voice != "mp3" {
		t.Fatalf("curated: %+v %v", cfg, err)
	}

	for _, c := range []struct {
		time         exportDrawerTime
		rng          string
		since, until string
		bad          bool
	}{
		{time: xdTimeAll},
		{time: xdTimeThisMonth, since: "2026-10", until: "2026-10"},
		{time: xdTime30d, since: "2026-09"},
		{time: xdTimeCustom, rng: "2026-01..2026-03", since: "2026-01", until: "2026-03"},
		{time: xdTimeCustom, rng: " 2026-01 .. ", since: "2026-01"},
		{time: xdTimeCustom, rng: "..2026-03", until: "2026-03"},
		{time: xdTimeCustom, rng: "2026-05", since: "2026-05", until: "2026-05"},
		{time: xdTimeCustom, rng: ""},
		{time: xdTimeCustom, rng: "2026-13", bad: true},
		{time: xdTimeCustom, rng: "2026-1..2026-02", bad: true},
		{time: xdTimeCustom, rng: "2026-04..2026-02", bad: true},
	} {
		d.time, d.rangeText = c.time, c.rng
		cfg, err := d.config()
		if c.bad {
			if err == nil || !strings.Contains(err.Error(), "YYYY-MM") {
				t.Errorf("%q: err %v", c.rng, err)
			}
			continue
		}
		if err != nil || cfg.SinceMonth != c.since || cfg.UntilMonth != c.until {
			t.Errorf("time %d %q: %q..%q %v", c.time, c.rng, cfg.SinceMonth, cfg.UntilMonth, err)
		}
	}
}

func TestExportDrawerRunAndReveal(t *testing.T) {
	m, d, refs := drawerModel(t)
	var revealed []string
	old := revealPath
	revealPath = func(p string) error { revealed = append(revealed, p); return nil }
	t.Cleanup(func() { revealPath = old })

	vaultDir := t.TempDir()
	d.open(loc{}, exportDrawerOpen{Picked: []export.ChatRef{refs["alice"]}, Filtered: []export.ChatRef{refs["alice"], refs["bob"]}, VaultDir: vaultDir})

	// o before any export says so and does nothing.
	if cmd := d.key(m, key("o")); cmd != nil || !d.noteErr || !strings.Contains(m.status, "nothing exported yet") {
		t.Fatalf("o first: %q", m.status)
	}

	cmd := d.key(m, key("enter"))
	if d.busy == "" || !strings.Contains(d.note, "exporting to") {
		t.Fatalf("not busy: %q", d.note)
	}
	if again := d.key(m, key("enter")); again != nil || !strings.Contains(m.status, "still working") {
		t.Fatalf("a second run started while busy: %q", m.status)
	}
	msg := drawerRun(t, m, d, cmd).(exportDrawerRanMsg)
	want := filepath.Join(vaultDir, "export", "picked-md")
	if msg.err != nil || msg.res.Written != 1 || msg.res.Chats != 1 || msg.dir != want {
		t.Fatalf("ran: %+v", msg)
	}
	if d.busy != "" || d.lastOutDir != want || d.noteErr || !strings.Contains(m.status, "wrote 1 file from 1 chat") || m.statusErr {
		t.Fatalf("after run: busy %q last %q note %q status %q", d.busy, d.lastOutDir, d.note, m.status)
	}
	var files []string
	filepath.WalkDir(want, func(p string, e os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".md") {
			files = append(files, p)
		}
		return nil
	})
	if len(files) != 1 || !strings.Contains(files[0], "alice") {
		t.Fatalf("files %v", files)
	}

	drawerRun(t, m, d, d.key(m, key("o")))
	if !slices.Equal(revealed, []string{want}) || !strings.Contains(m.status, "shown:") {
		t.Fatalf("revealed %v status %q", revealed, m.status)
	}

	// Closing keeps where the export went, so o still finds it.
	d.key(m, key("esc"))
	if d.active() || d.lastOutDir != want {
		t.Fatalf("esc: active %v last %q", d.active(), d.lastOutDir)
	}
	d.open(loc{}, exportDrawerOpen{CuratedCount: 2, VaultDir: vaultDir})
	if d.lastOutDir != "" {
		t.Fatal("open kept the last export")
	}

	// The filtered list, both chats, flat into a folder typed with ~/.
	home := t.TempDir()
	t.Setenv("HOME", home)
	d.open(loc{}, exportDrawerOpen{Filtered: []export.ChatRef{refs["alice"], refs["bob"]}, CuratedCount: 2, VaultDir: vaultDir})
	d.scope = 0
	drawerTo(t, m, d, xdFieldDir)
	d.key(m, key("e"))
	d.input.SetValue("~/out")
	d.key(m, key("enter"))
	if got := d.outDir(); got != filepath.Join(home, "out") {
		t.Fatalf("dir %q", got)
	}
	msg = drawerRun(t, m, d, d.key(m, key("enter"))).(exportDrawerRanMsg)
	if msg.err != nil || msg.res.Written != 2 || msg.res.Chats != 2 || d.lastOutDir != filepath.Join(home, "out") {
		t.Fatalf("filtered: %+v", msg)
	}
}

func TestExportDrawerNothingToExport(t *testing.T) {
	m, d, refs := drawerModel(t)
	a := refs["alice"]
	d.open(loc{}, exportDrawerOpen{FixedChat: &a, DefaultMonth: "2020-01", VaultDir: t.TempDir()})
	msg := drawerRun(t, m, d, d.key(m, key("enter"))).(exportDrawerRanMsg)
	if msg.err != nil || msg.res.Written != 0 {
		t.Fatalf("ran: %+v", msg)
	}
	if d.lastOutDir != "" || !strings.Contains(d.note, "no messages to export") || !m.statusErr {
		t.Fatalf("last %q note %q", d.lastOutDir, d.note)
	}

	// A bad custom range is caught before anything runs.
	d.rangeText = "2026-99"
	if cmd := d.key(m, key("enter")); cmd != nil || !strings.Contains(m.status, "YYYY-MM") {
		t.Fatalf("bad range ran: %q", m.status)
	}

	// Nothing curated: refused with a pointer to Curate.
	d.open(loc{}, exportDrawerOpen{VaultDir: t.TempDir()})
	if cmd := d.key(m, key("enter")); cmd != nil || !strings.Contains(m.status, "nothing is curated") {
		t.Fatalf("empty curated ran: %q", m.status)
	}
	if cmd := d.key(m, key("S")); cmd != nil {
		t.Fatal("empty curated saved")
	}
}

func TestExportDrawerDemoRefuses(t *testing.T) {
	m, d, refs := drawerModel(t)
	m.demo = &demoState{dir: m.v.Dir}
	dir := t.TempDir()
	d.open(loc{}, exportDrawerOpen{Picked: []export.ChatRef{refs["bob"]}, CuratedCount: 2, VaultDir: dir})
	for _, k := range []string{"enter", "S"} {
		m.status = ""
		if cmd := d.key(m, key(k)); cmd != nil || !m.statusErr || !strings.Contains(m.status, "demo") {
			t.Fatalf("%s in the demo: %q", k, m.status)
		}
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("demo wrote %v", ents)
	}
	if ts, _ := export.Targets(context.Background(), m.v); len(ts) != 0 {
		t.Fatalf("demo saved %v", ts)
	}
}

func TestExportDrawerSave(t *testing.T) {
	m, d, refs := drawerModel(t)
	ctx := context.Background()
	a, b := refs["alice"], refs["bob"]
	vaultDir := m.v.Dir

	// The filtered list, months 2026-09.., as a target named by hand.
	d.open(loc{}, exportDrawerOpen{Picked: []export.ChatRef{a}, Filtered: []export.ChatRef{b, a}, CuratedCount: 2, VaultDir: vaultDir})
	d.scope = 1
	d.time, d.rangeText = xdTimeCustom, "2026-09.."
	drawerTo(t, m, d, xdFieldName)
	d.key(m, key("e"))
	if !d.typing() {
		t.Fatal("e did not edit")
	}
	d.input.SetValue("friends")
	d.key(m, key("enter"))
	msg := drawerRun(t, m, d, d.key(m, key("S"))).(exportDrawerSavedMsg)
	if msg.err != nil || msg.replaced || msg.name != "friends" || !strings.Contains(m.status, "every sync") {
		t.Fatalf("saved: %+v %q", msg, m.status)
	}
	ts, err := export.Targets(ctx, m.v)
	if err != nil || len(ts) != 1 {
		t.Fatalf("targets %v %v", ts, err)
	}
	tg := ts[0]
	if tg.Name != "friends" || tg.Dir != filepath.Join(vaultDir, "export", "friends") || tg.Config.CuratedOnly ||
		len(tg.Config.Chats) != 2 || tg.Config.SinceMonth != "2026-09" || tg.Config.UntilMonth != "" || !tg.Config.Hidden {
		t.Fatalf("target %+v", tg)
	}

	// Saving it again as all curated changes it and says so.
	d.scope = 2
	msg = drawerRun(t, m, d, d.key(m, key("S"))).(exportDrawerSavedMsg)
	if msg.err != nil || !msg.replaced || !strings.Contains(m.status, "changed") {
		t.Fatalf("resaved: %+v %q", msg, m.status)
	}
	ts, _ = export.Targets(ctx, m.v)
	if !ts[0].Config.CuratedOnly || ts[0].Config.Chats != nil || ts[0].Config.Hidden {
		t.Fatalf("curated target %+v", ts[0].Config)
	}

	// A name with a slash is refused before anything runs.
	d.name, d.nameEdited = "a/b", true
	if cmd := d.key(m, key("S")); cmd != nil || !strings.Contains(m.status, "no slashes") {
		t.Fatalf("slash: %q", m.status)
	}
}

func TestExportDrawerEditing(t *testing.T) {
	m, d, _ := drawerModel(t)
	d.open(loc{}, exportDrawerOpen{CuratedCount: 2, VaultDir: "/v"})
	drawerTo(t, m, d, xdFieldName)

	// esc while typing drops the edit and keeps the drawer.
	d.key(m, key("e"))
	typeDrawer(m, d, "x")
	if !d.typing() || d.input.Value() != "curated-mdx" {
		t.Fatalf("typing %v value %q", d.typing(), d.input.Value())
	}
	d.key(m, key("esc"))
	if d.typing() || !d.active() || d.targetName() != "curated-md" {
		t.Fatalf("esc: typing %v active %v name %q", d.typing(), d.active(), d.targetName())
	}

	// space starts an edit too; enter keeps it and the folder follows.
	d.key(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	d.input.SetValue("weekly")
	d.key(m, key("enter"))
	if d.typing() || d.targetName() != "weekly" || d.outDir() != filepath.Join("/v", "export", "weekly") {
		t.Fatalf("name %q dir %q", d.targetName(), d.outDir())
	}
	// Emptied, the name goes back to its default.
	d.key(m, key("e"))
	d.input.SetValue("")
	d.key(m, key("enter"))
	if d.targetName() != "curated-md" {
		t.Fatalf("emptied name %q", d.targetName())
	}
	// e on a chosen field does nothing; esc then closes.
	d.cursor = xdFieldFormat
	d.key(m, key("e"))
	if d.typing() {
		t.Fatal("e edited a chosen field")
	}
	d.key(m, key("esc"))
	if d.active() {
		t.Fatal("second esc did not close")
	}
}

func typeDrawer(m *uiModel, d *exportDrawer, s string) {
	for _, r := range s {
		d.key(m, key(string(r)))
	}
}

func TestExportDrawerViewAndHelp(t *testing.T) {
	m, d, refs := drawerModel(t)
	a := refs["alice"]
	d.open(loc{}, exportDrawerOpen{Title: "Export · picked", Picked: []export.ChatRef{a}, CuratedCount: 2, VaultDir: "/v"})
	accent := m.theme.Accent(0)
	for _, sz := range [][2]int{{60, 20}, {40, 12}, {24, 6}, {3, 1}} {
		w, h := sz[0], sz[1]
		out := d.view(m, w, h, accent)
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Fatalf("%dx%d: %d rows", w, h, len(lines))
		}
		for i, l := range lines {
			if ansi.StringWidth(l) != w {
				t.Fatalf("%dx%d row %d is %d wide: %q", w, h, i, ansi.StringWidth(l), l)
			}
		}
	}
	out := ansi.Strip(d.view(m, 70, 20, accent))
	for _, s := range []string{"Export · picked", "‹ picked 1 ›", "‹ all time ›", "‹ md ›", "‹ no attachments ›", "/v/export/picked-md", "S keeps it"} {
		if !strings.Contains(out, s) {
			t.Fatalf("view lacks %q:\n%s", s, out)
		}
	}
	if strings.Contains(out, "Voice") {
		t.Fatalf("voice shown without media:\n%s", out)
	}
	d.time = xdTimeThisMonth
	if out := ansi.Strip(d.view(m, 70, 20, accent)); !strings.Contains(out, "this month  (2026-10)") {
		t.Fatalf("this month:\n%s", out)
	}
	d.time = xdTime30d
	if out := ansi.Strip(d.view(m, 70, 20, accent)); !strings.Contains(out, "(2026-09 →)") {
		t.Fatalf("30 days:\n%s", out)
	}

	has := func(hs []kit.Hint, s string) bool {
		return slices.ContainsFunc(hs, func(h kit.Hint) bool { return h.Text == s })
	}
	hs := d.help(m)
	if !has(hs, "enter export") || !has(hs, "esc close") || !has(hs, "←→ change") || has(hs, "o show files") {
		t.Fatalf("help %v", hs)
	}
	d.lastOutDir = "/v/export/x"
	drawerTo(t, m, d, xdFieldName)
	if hs := d.help(m); !has(hs, "e edit") || !has(hs, "o show files") {
		t.Fatalf("help on a text field %v", hs)
	}
	d.key(m, key("e"))
	if hs := d.help(m); !has(hs, "enter keep") || has(hs, "enter export") {
		t.Fatalf("help while typing %v", hs)
	}

	// From the reader: no arrows on the one chat, and a word on why.
	d.open(loc{}, exportDrawerOpen{FixedChat: &a, VaultDir: "/v"})
	out = ansi.Strip(d.view(m, 80, 20, accent))
	if !strings.Contains(out, "this chat · alice") || strings.Contains(out, "‹ this chat") || !strings.Contains(out, "the reader's chat only") {
		t.Fatalf("fixed view:\n%s", out)
	}

	// Chinese follows the model's language.
	m.loc = newLoc("zh")
	out = ansi.Strip(d.view(m, 80, 20, accent))
	for _, s := range []string{"导出", "当前聊天 · alice", "格式", "不带附件"} {
		if !strings.Contains(out, s) {
			t.Fatalf("zh view lacks %q:\n%s", s, out)
		}
	}
	if hs := d.help(m); !has(hs, "enter 导出") {
		t.Fatalf("zh help %v", hs)
	}
}

func TestExportDrawerOutcomeMessages(t *testing.T) {
	m, d, _ := drawerModel(t)
	if _, ok := d.update(m, revealMsg{}); ok {
		t.Fatal("drawer took another screen's message")
	}
	// Outcomes still reach the status bar after the drawer closed.
	d.update(m, exportDrawerRanMsg{err: os.ErrPermission})
	if !m.statusErr || !strings.Contains(m.status, "export failed") {
		t.Fatalf("failed run: %q", m.status)
	}
	d.update(m, exportDrawerRanMsg{dir: "/x", res: export.Result{Written: 3, Chats: 2, AssetErr: os.ErrNotExist}})
	if !m.statusErr || !strings.Contains(m.status, "wrote 3 files from 2 chats") || !strings.Contains(m.status, "some attachments failed") || d.lastOutDir != "/x" {
		t.Fatalf("asset error: %q", m.status)
	}
	d.update(m, exportDrawerSavedMsg{name: "n", err: os.ErrExist})
	if !m.statusErr || !strings.Contains(m.status, "could not save target n") {
		t.Fatalf("save error: %q", m.status)
	}
	d.update(m, exportDrawerRevealMsg{path: "/x", err: os.ErrNotExist})
	if !m.statusErr || !strings.Contains(m.status, "could not open") {
		t.Fatalf("reveal error: %q", m.status)
	}
}

func TestExportDrawerSafeName(t *testing.T) {
	for in, want := range map[string]string{"wxid_a": "wxid_a", "12@chatroom": "12@chatroom", "a/b c:d": "a-b-c-d", "  ": "chat"} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExportDrawerCuratedRespectsAccountScope(t *testing.T) {
	m, d, _ := drawerModel(t)
	d.open(loc{}, exportDrawerOpen{CuratedCount: 2, Platform: "wechat", Account: "demo_wechat", VaultDir: m.v.Dir})
	cfg, err := d.config()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CuratedOnly || !slices.Equal(cfg.Platforms, []string{"wechat"}) || !slices.Equal(cfg.Accounts, []string{"demo_wechat"}) {
		t.Fatalf("curated config with account scope: %+v", cfg)
	}
}
