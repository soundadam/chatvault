package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/cli/tui"
	"github.com/soundadam/chatvault/internal/export"
)

func TestUIMediaScreen(t *testing.T) {
	m := testModel(t)
	file, image := seedMedia(t, m.v)
	var opened, revealed []string
	oldOpen, oldReveal := openPath, revealPath
	openPath = func(p string) error { opened = append(opened, p); return nil }
	revealPath = func(p string) error { revealed = append(revealed, p); return nil }
	t.Cleanup(func() { openPath, revealPath = oldOpen, oldReveal })

	resize(m, 120, 24)
	press(m, "3")
	s := m.screens[scrMedia].(*mediaScreen)
	if len(s.items) != 4 || s.items[0].Variant != "std" {
		t.Fatalf("media screen loaded %d, newest %+v", len(s.items), s.items)
	}
	if got := plain(m); !strings.Contains(got, "vault     media/") || !strings.Contains(got, "missing.docx") {
		t.Fatalf("media wide view:\n%s", got)
	}
	press(m, "enter")
	press(m, "O")
	if len(opened) != 1 || opened[0] != image || len(revealed) != 1 || revealed[0] != image {
		t.Fatalf("opened %v revealed %v, want %s", opened, revealed, image)
	}

	// f cycles the status: stored, then missing.
	press(m, "f")
	if len(s.items) != 2 || !strings.Contains(plain(m), "f stored") {
		t.Fatalf("stored filter: %d items", len(s.items))
	}
	press(m, "f")
	if len(s.items) != 1 || s.items[0].Filename != "missing.docx" {
		t.Fatalf("missing filter: %+v", s.items)
	}
	press(m, "enter")
	if !m.statusErr || !strings.Contains(m.status, "missing.docx is missing") || len(opened) != 1 {
		t.Fatalf("opening a missing file: %q", m.status)
	}
	if got := plain(m); !strings.Contains(got, "download it in WeChat") {
		t.Fatalf("detail has no hint for the missing file:\n%s", got)
	}
	// t narrows to a kind; with nothing left, the list says so.
	press(m, "f")
	press(m, "f") // back to all
	press(m, "t")
	press(m, "t")
	press(m, "t") // file
	if len(s.items) != 2 || s.items[0].Role != "file" {
		t.Fatalf("file filter: %+v", s.items)
	}
	press(m, "G")
	press(m, "enter")
	if len(opened) != 2 || opened[1] != file {
		t.Fatalf("opened %v, want %s", opened, file)
	}

	// Narrow: the list alone, enter shows the details, esc goes back.
	resize(m, 70, 20)
	press(m, "g")
	if got := plain(m); strings.Contains(got, "vault     media/") {
		t.Fatalf("narrow list shows details:\n%s", got)
	}
	press(m, "enter")
	if !s.detail || !strings.Contains(plain(m), "status") {
		t.Fatalf("enter did not show details:\n%s", plain(m))
	}
	press(m, "esc")
	if s.detail {
		t.Fatal("esc did not go back to the list")
	}

	// Click a row to select it, again to open it; the wheel moves.
	resize(m, 120, 24)
	press(m, "g")
	row := tui.NavHeight + 2
	click(m, 5, row+1)
	if s.cursor != 1 {
		t.Fatalf("click selected %d", s.cursor)
	}
	click(m, 5, row+1)
	if len(opened) != 3 {
		t.Fatalf("second click did not open: %v", opened)
	}
	wheel(m, 5, row, false)
	if s.cursor != 0 {
		t.Fatalf("wheel up: %d", s.cursor)
	}
}

func TestUIOverviewScreen(t *testing.T) {
	m := testModel(t)
	seedMedia(t, m.v)
	ctx := context.Background()
	if err := export.Save(ctx, m.v, "notes", "", export.Config{Format: "md", MediaMode: export.MediaClone}); err != nil {
		t.Fatal(err)
	}
	if err := backup.Save(ctx, m.v, "nas", t.TempDir(), backup.Config{IncludeMedia: true}); err != nil {
		t.Fatal(err)
	}
	resize(m, 120, 30)
	press(m, "4")
	got := plain(m)
	for _, want := range []string{"Messages by kind", "direct", "stored", "2 (25 B)", "pending", "missing",
		"notes", "media clone", "nas", "plain + media", "Recent syncs", "+34 new", "s sync now"} {
		if !strings.Contains(got, want) {
			t.Errorf("overview has no %q", want)
		}
	}
	if t.Failed() {
		t.Fatalf("overview:\n%s", got)
	}
	checkFits(t, m)
	resize(m, 60, 14)
	press(m, "j")
	press(m, "j")
	if s := m.screens[scrOverview].(*overviewScreen); s.scroll != 2 {
		t.Fatalf("scroll %d", s.scroll)
	}
	checkFits(t, m)
}
