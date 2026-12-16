package cli

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// seedMedia gives alice, in October 2026, a stored file, thirty lines of
// text, a missing file, a pending HD image and a stored image, and returns
// the stored file's and image's paths.
func seedMedia(t *testing.T, v *vault.Vault) (file, image string) {
	t.Helper()
	ctx := context.Background()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 2, 10, 0, 0, 0, time.Local).Unix()
	msgs := []vault.Message{{ServerID: 5001, LocalType: 49 | (6 << 32), Time: ts, Sender: "alice",
		Content: []byte(`<msg><appmsg><title>report.pdf</title><type>6</type></appmsg></msg>`)}}
	for i := range 30 {
		msgs = append(msgs, vault.Message{ServerID: 5100 + int64(i), LocalType: 1, Time: ts + 60 + int64(i),
			Sender: "alice", Content: []byte(fmt.Sprintf("line %d", i))})
	}
	msgs = append(msgs,
		vault.Message{ServerID: 5002, LocalType: 49 | (6 << 32), Time: ts + 600, Sender: "alice",
			Content: []byte(`<msg><appmsg><title>missing.docx</title><type>6</type></appmsg></msg>`)},
		vault.Message{ServerID: 5003, LocalType: 3, Time: ts + 660, Sender: "alice",
			Content: []byte(`<msg><img md5="abc" length="10"/></msg>`)},
		vault.Message{ServerID: 5004, LocalType: 3, Time: ts + 720, Sender: "alice",
			Content: []byte(`<msg><img md5="def" length="10"/></msg>`)},
	)
	if err := run.Messages(ctx, "alice", msgs); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 4 {
		t.Fatalf("%d media candidates, want 4", len(cands))
	}
	pdfSHA, pdfRel, pdfSize, err := v.StoreMediaBytes([]byte("pdf-data"), "pdf")
	if err != nil {
		t.Fatal(err)
	}
	jpgSHA, jpgRel, jpgSize, err := v.StoreMediaBytes([]byte("jpg-data-jpg-data"), "jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{
		{MessageID: cands[0].MessageID, SourceID: src.ID, Role: "file", Variant: "orig", Status: vault.MediaStored,
			SHA256: pdfSHA, Ext: "pdf", Filename: "report.pdf", Size: pdfSize, RelPath: pdfRel},
		{MessageID: cands[1].MessageID, SourceID: src.ID, Role: "file", Status: vault.MediaMissing, Filename: "missing.docx"},
		{MessageID: cands[2].MessageID, SourceID: src.ID, Role: "image", Variant: "hd", Status: vault.MediaPending},
		{MessageID: cands[3].MessageID, SourceID: src.ID, Role: "image", Variant: "std", Status: vault.MediaStored,
			SHA256: jpgSHA, Ext: "jpg", Size: jpgSize, RelPath: jpgRel},
	}); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(v.Dir, filepath.FromSlash(pdfRel)), filepath.Join(v.Dir, filepath.FromSlash(jpgRel))
}

func TestShowAttachmentBadges(t *testing.T) {
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedMedia(t, v)
	v.Close()
	code, out, errOut := runCLI(dir, "", "show", "alice", "--month", "2026-10")
	if code != 0 {
		t.Fatalf("show failed (%d): %s", code, errOut)
	}
	for _, want := range []string{
		"alice: [文件] report.pdf [pdf · 8 B]",
		"alice: [文件] missing.docx [file · missing]",
		"alice: [图片] [HD · pending]",
		"alice: [图片] [std · 17 B]",
		"alice: line 3\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("show has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("show printed escape codes:\n%q", out)
	}
}

func TestAttachmentLabels(t *testing.T) {
	for _, c := range []struct {
		a    vault.Attachment
		text string
		want string
	}{
		{vault.Attachment{Role: "file", Filename: "a.pdf", Ext: "pdf", Size: 2048, Status: vault.MediaStored}, "[文件] b", "[a.pdf · 2.0 KB]"},
		{vault.Attachment{Role: "video", Ext: "mp4", Size: 3 << 20, Status: vault.MediaStored}, "[视频]", "[mp4 · 3.0 MB]"},
		{vault.Attachment{Role: "voice", Ext: "silk", Status: vault.MediaMissing}, "[语音 3s]", "[silk · missing]"},
		{vault.Attachment{Role: "thumb", Ext: "jpg", Size: 10, Status: vault.MediaStored}, "[视频]", "[thumb · 10 B]"},
		{vault.Attachment{Role: "image", Variant: "thumb", Status: vault.MediaPending}, "[图片]", "[thumb · pending]"},
		{vault.Attachment{Role: "file", Filename: strings.Repeat("长", 30) + ".pdf", Status: vault.MediaMissing}, "", "[" + strings.Repeat("长", 13) + "….pdf · missing]"},
	} {
		if got := attachmentBadges(loc{}, []vault.Attachment{c.a}, c.text, nil); got != c.want {
			t.Errorf("badge for %+v = %q, want %q", c.a, got, c.want)
		}
	}
}

// pump runs cmd and feeds the screen the messages it and what follows
// produce, leaving out the updater's.
func pump(m *uiModel, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			pump(m, c)
		}
	case monthMsg, loadedMsg, revealMsg, syncEventMsg, syncDoneMsg:
		_, next := m.Update(msg)
		pump(m, next)
	}
}

// checkFits fails if any row of the screen is wider or there are more rows
// than it has.
func checkFits(t *testing.T, m *uiModel) {
	t.Helper()
	rows := strings.Split(strings.TrimSuffix(view(m), "\n"), "\n")
	if len(rows) > m.height {
		t.Errorf("%d rows on a screen of %d:\n%s", len(rows), m.height, view(m))
	}
	for i, r := range rows {
		if w := ansi.StringWidth(r); w > m.width {
			t.Errorf("row %d is %d wide on a screen of %d: %q", i, w, m.width, ansi.Strip(r))
		}
	}
}

// plain is the screen without styles or non-breaking spaces.
func plain(m *uiModel) string { return strings.ReplaceAll(ansi.Strip(view(m)), "\u00a0", " ") }

func openAlice(t *testing.T, m *uiModel) {
	t.Helper()
	m.Update(m.load()())
	selectChat(t, m, "alice")
	_, cmd := m.Update(key("enter"))
	pump(m, cmd)
	if m.mode != modeChat || len(m.marks) != 4 {
		t.Fatalf("chat not open with 4 attachments: mode %v, %d", m.mode, len(m.marks))
	}
}

func TestUIAttachmentBadgesFit(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(m.load()())
	if got := plain(m); !strings.Contains(got, "media 2 stored (25 B) · 1 pending · 1 missing") {
		t.Fatalf("list has no media summary:\n%s", got)
	}
	checkFits(t, m)
	openAlice(t, m)
	got := plain(m)
	for _, want := range []string{"[file · missing]", "[HD · pending]", "[std · 17 B]", "4 with media", "? keys", "I details"} {
		if !strings.Contains(got, want) {
			t.Errorf("chat view has no %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "tab media") {
		t.Errorf("quiet chat view footer has the rank-1 %q:\n%s", "tab media", got)
	}
	m.detailed = true
	if got := plain(m); !strings.Contains(got, "tab media") || !strings.Contains(got, "I quiet") {
		t.Errorf("detailed chat view has no %q:\n%s", "tab media", got)
	}
	checkFits(t, m)
	m.Update(key("g"))
	if got := plain(m); !strings.Contains(got, "report.pdf [pdf · 8 B]") {
		t.Errorf("chat view has no stored file badge:\n%s", got)
	}

	for _, w := range []int{20, 34, 50} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 12})
		m.Update(key("tab"))
		m.setStatus(strings.Repeat("long status ", 20), true)
		checkFits(t, m)
		if !strings.Contains(view(m), "esc back") {
			t.Errorf("help at width %d dropped esc:\n%s", w, view(m))
		}
		m.Update(key("esc"))
		m.Update(key("esc"))
		checkFits(t, m)
		m.Update(key("enter"))
	}
}

func TestUIOpenAndRevealAttachments(t *testing.T) {
	m := testModel(t)
	file, image := seedMedia(t, m.v)
	var opened, revealed []string
	oldOpen, oldReveal := openPath, revealPath
	openPath = func(p string) error { opened = append(opened, p); return nil }
	revealPath = func(p string) error { revealed = append(revealed, p); return nil }
	t.Cleanup(func() { openPath, revealPath = oldOpen, oldReveal })
	openAlice(t, m)
	press := func(k string) {
		t.Helper()
		_, cmd := m.Update(key(k))
		pump(m, cmd)
	}

	// From the end of the month, shift+tab picks the last attachment.
	press("shift+tab")
	if m.attCur != 3 || !strings.Contains(m.status, "attachment 4/4 [std · 17 B]") {
		t.Fatalf("shift+tab selected %d: %q", m.attCur, m.status)
	}
	if !strings.Contains(view(m), "48;2;") { // the selection's tinted background
		t.Fatalf("selected message not highlighted:\n%q", view(m))
	}
	press("enter")
	if len(opened) != 1 || opened[0] != image || !strings.Contains(m.status, "opened: ") {
		t.Fatalf("enter opened %v (want %s): %q", opened, image, m.status)
	}
	press("O")
	if len(revealed) != 1 || revealed[0] != image || !strings.Contains(m.status, "shown: ") {
		t.Fatalf("O revealed %v (want %s): %q", revealed, image, m.status)
	}

	press("shift+tab")
	press("enter")
	if len(opened) != 1 || !m.statusErr || !strings.Contains(m.status, "image (HD) is pending") {
		t.Fatalf("pending image: opened %v, status %q", opened, m.status)
	}
	press("shift+tab")
	press("O")
	if len(revealed) != 1 || !strings.Contains(m.status, "missing.docx is missing") {
		t.Fatalf("missing file: revealed %v, status %q", revealed, m.status)
	}

	// The first attachment is above the screen: selecting it scrolls up.
	before := m.scroll
	press("shift+tab")
	start, end := m.markRows(m.attCur)
	if m.attCur != 0 || m.scroll >= before || start < m.scroll || end > m.scroll+m.bodyRows() {
		t.Fatalf("first attachment not scrolled into view: cur %d, rows %d-%d, scroll %d (was %d)", m.attCur, start, end, m.scroll, before)
	}
	press("enter")
	if len(opened) != 2 || opened[1] != file {
		t.Fatalf("enter opened %v, want %s", opened, file)
	}
	// tab wraps round to the last one and scrolls back down.
	press("shift+tab")
	if m.attCur != 3 || m.scroll != m.maxScroll() {
		t.Fatalf("wrap: cur %d scroll %d/%d", m.attCur, m.scroll, m.maxScroll())
	}
	press("tab")
	if m.attCur != 0 {
		t.Fatalf("tab from the last went to %d", m.attCur)
	}

	// An error opening is shown, not fatal.
	openPath = func(string) error { return errors.New("no app") }
	press("enter")
	if !m.statusErr || !strings.Contains(m.status, "no app") {
		t.Fatalf("open error status %q", m.status)
	}

	// o still shows the export file, and esc clears the selection first.
	press("o")
	if !strings.Contains(m.status, "no export file") {
		t.Fatalf("o status %q", m.status)
	}
	press("esc")
	if m.mode != modeChat || m.selecting() {
		t.Fatalf("esc did not just clear the selection")
	}
	press("esc")
	if m.mode != modeList {
		t.Fatalf("second esc did not go back")
	}
}

func TestSyncProgressAndSummary(t *testing.T) {
	for _, c := range []struct {
		e    pipeline.Event
		want string
	}{
		{pipeline.Event{Stage: pipeline.StageMedia, Item: "image", Done: 1200, Total: 5000}, "media 1200/5000 (24%) · image"},
		{pipeline.Event{Stage: pipeline.StageBackup, Item: "nas", Done: 3, Total: 12}, "backup 3/12 MB (25%) · nas"},
		{pipeline.Event{Stage: pipeline.StageParse}, "parse"},
	} {
		if got := progressLine(loc{}, c.e); got != c.want {
			t.Errorf("progressLine(%+v) = %q, want %q", c.e, got, c.want)
		}
	}

	m := testModel(t)
	m.syncing = true
	ch := make(chan tea.Msg)
	m.Update(syncEventMsg{e: pipeline.Event{Stage: pipeline.StageMedia, Item: "file", Done: 50, Total: 200}, ch: ch})
	m.Update(syncEventMsg{e: pipeline.Event{Stage: pipeline.StageMedia, Item: "file", Done: 51, Total: 200, Err: errors.New("x")}, ch: ch})
	if got := plain(m); !strings.Contains(got, "syncing media 51/200 (25%) · file · 1 unreadable") {
		t.Fatalf("no media progress:\n%s", got)
	}
	_, cmd := m.Update(syncDoneMsg{rep: &pipeline.Report{Added: 3, Changed: []string{"a"},
		Media: pipeline.MediaReport{Checked: 6, Stored: 3, Pending: 1, Missing: 2}}})
	pump(m, cmd)
	want := "synced: 3 new, 0 revised, 1 databases changed, media 3 stored, 1 pending, 2 missing"
	if m.syncing || m.status != want {
		t.Fatalf("status %q, want %q", m.status, want)
	}
	m.Update(syncDoneMsg{rep: &pipeline.Report{Added: 1}})
	if m.status != "synced: 1 new, 0 revised, 0 databases changed" {
		t.Fatalf("status without media %q", m.status)
	}
}

func TestUIMediaRescan(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	old := rescanMedia
	t.Cleanup(func() { rescanMedia = old })
	rescanMedia = func(ctx context.Context, v *vault.Vault, _ string, progress func(pipeline.Event)) (*pipeline.Report, error) {
		progress(pipeline.Event{Stage: pipeline.StageMedia, Done: 1, Total: 2})
		return &pipeline.Report{Media: pipeline.MediaReport{Checked: 2, Stored: 1, Missing: 1}}, nil
	}
	openAlice(t, m)
	m.Update(key("shift+tab"))
	sel := m.marks[m.attCur].id
	_, cmd := m.Update(key("M"))
	if !m.syncing {
		t.Fatal("M did not start a rescan")
	}
	pump(m, cmd)
	if m.syncing || m.status != "media rescanned: 1 stored, 1 missing (2 checked)" {
		t.Fatalf("after rescan: syncing %v, status %q", m.syncing, m.status)
	}
	if m.mode != modeChat || !m.selecting() || m.marks[m.attCur].id != sel {
		t.Fatalf("rescan lost the selection")
	}

	rescanMedia = func(context.Context, *vault.Vault, string, func(pipeline.Event)) (*pipeline.Report, error) {
		return &pipeline.Report{}, errors.New("no WeChat account")
	}
	m.Update(key("q"))
	_, cmd = m.Update(key("M"))
	pump(m, cmd)
	if !m.statusErr || m.status != "media rescan: no WeChat account" {
		t.Fatalf("rescan error status %q", m.status)
	}
}

func TestUIOpenVoiceTranscodesOnDemand(t *testing.T) {
	t.Setenv("CHATVAULT_SILK_DECODER", "")
	m := testModel(t)
	ctx := context.Background()
	src, err := m.v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 10, 2, 10, 0, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "alice", []vault.Message{
		{ServerID: 6001, LocalType: 34, Time: ts, Sender: "alice",
			Content: []byte(`<msg><voicemsg voicelength="2000"/></msg>`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := m.v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	cands, err := m.v.PendingMedia(ctx, src.ID, false, false)
	if err != nil || len(cands) != 1 {
		t.Fatalf("pending = %d, %v", len(cands), err)
	}
	silkBytes, err := hex.DecodeString("02232153494c4b5f5633" +
		"0c00a72b74f7843694059c2addc7" +
		"0c00a72b74f7843694059c2addc7")
	if err != nil {
		t.Fatal(err)
	}
	sha, rel, size, err := m.v.StoreMediaBytes(silkBytes, "silk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.v.UpsertAttachments(ctx, []vault.Attachment{
		{MessageID: cands[0].MessageID, SourceID: src.ID, Role: "voice", Variant: "orig",
			Status: vault.MediaStored, SHA256: sha, Ext: "silk", Size: size, RelPath: rel},
	}); err != nil {
		t.Fatal(err)
	}

	var opened, revealed string
	oldOpen, oldReveal := openPath, revealPath
	t.Cleanup(func() { openPath, revealPath = oldOpen, oldReveal })
	openPath = func(p string) error { opened = p; return nil }
	revealPath = func(p string) error { revealed = p; return nil }

	pump(m, m.load())
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	_, cmd := m.Update(key("enter"))
	pump(m, cmd)
	if m.mode != modeChat || len(m.marks) != 1 {
		t.Fatalf("chat not open with 1 attachment: mode %d, %d", m.mode, len(m.marks))
	}
	m.Update(key("tab"))
	_, cmd = m.Update(key("enter"))
	pump(m, cmd)
	if m.statusErr {
		t.Fatalf("open voice error: %s", m.status)
	}
	if !strings.Contains(filepath.ToSlash(opened), "/cache/audio/") || (!strings.HasSuffix(opened, ".m4a") && !strings.HasSuffix(opened, ".wav")) {
		t.Fatalf("opened %q, want playable m4a/wav under cache/audio", opened)
	}
	if st, err := os.Stat(opened); err != nil || st.Size() == 0 {
		t.Fatalf("opened playable file invalid: err=%v size=%d", err, st.Size())
	}

	// Reveal (O) still points at the original archived .silk recording in media/.
	_, cmd = m.Update(key("O"))
	pump(m, cmd)
	wantOrig := filepath.Join(m.v.Dir, filepath.FromSlash(rel))
	if revealed != wantOrig {
		t.Fatalf("revealed %q, want %q", revealed, wantOrig)
	}
}

func TestMediaColdArchiveToggle(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	resize(m, 120, 24)
	press(m, "4")
	ms := m.screens[scrMedia].(*mediaScreen)
	all := len(ms.items)
	if all == 0 || !strings.Contains(plain(m), "V curated") {
		t.Fatalf("media: %d items\n%s", all, plain(m))
	}
	ctx := context.Background()
	src, err := m.v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.v.MarkChats(ctx, src.ID, vault.MarkExclude, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	press(m, "2")
	press(m, "4")
	if len(ms.items) != 0 || ms.showCold {
		t.Fatalf("curated media lists %d from the cold chat", len(ms.items))
	}
	m.detailed = true
	if got := folded(plain(m)); !strings.Contains(got, "V adds the cold") {
		t.Fatalf("empty curated media:\n%s", plain(m))
	}
	press(m, "V")
	if !ms.showCold || len(ms.items) != all || !strings.Contains(plain(m), "V +cold") {
		t.Fatalf("V: showCold %v, %d items, want %d\n%s", ms.showCold, len(ms.items), all, plain(m))
	}
	if g := sectionText(ms.guide(m.loc)); !strings.Contains(g, "V: the active curated set's attachments") {
		t.Fatalf("guide lacks V: %s", g)
	}
	checkFits(t, m)
	press(m, "V")
	if ms.showCold || len(ms.items) != 0 {
		t.Fatalf("V again: showCold %v, %d items", ms.showCold, len(ms.items))
	}
}
