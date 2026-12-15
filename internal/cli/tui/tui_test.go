package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// fits fails unless s is exactly w cells wide and h rows high.
func fits(t *testing.T, s string, w, h int) {
	t.Helper()
	rows := strings.Split(s, "\n")
	if len(rows) != h {
		t.Fatalf("%d rows, want %d:\n%s", len(rows), h, s)
	}
	for i, r := range rows {
		if got := ansi.StringWidth(r); got != w {
			t.Fatalf("row %d is %d wide, want %d: %q", i, got, w, ansi.Strip(r))
		}
	}
}

func TestPanelSizes(t *testing.T) {
	th := NewTheme(true)
	long := strings.Repeat("长", 50)
	for _, w := range []int{4, 5, 8, 12, 30, 97} {
		for _, h := range []int{2, 3, 6} {
			p := Panel{Title: "Title " + long, Info: "3/40 " + long, Lines: []string{long, "short", "", "x", "y", "z", "past the bottom"}, Focused: w%2 == 0}
			fits(t, p.Render(th, w, h), w, h)
		}
	}
	got := ansi.Strip(Panel{Title: "Chats", Info: "2/9"}.Render(th, 30, 3))
	if !strings.HasPrefix(got, "╭─ Chats ─") || !strings.Contains(got, " 2/9 ─╮") || !strings.HasPrefix(strings.Split(got, "\n")[2], "╰") {
		t.Fatalf("panel:\n%s", got)
	}
}

func TestRowSelectionIsTinted(t *testing.T) {
	th := NewTheme(true)
	r := Row(th, "alice", "direct 3 ", 30, true, th.MutedStyle())
	if ansi.StringWidth(r) != 30 || !strings.Contains(r, "48;2;") || strings.Contains(r, "\x1b[7m") {
		t.Fatalf("selected row %q", r)
	}
	if r := Row(th, strings.Repeat("x", 80), "right", 20, false, th.MutedStyle()); ansi.StringWidth(r) != 20 || !strings.Contains(ansi.Strip(r), "…") {
		t.Fatalf("long row %q", ansi.Strip(r))
	}
}

func TestNavLabelsAndHits(t *testing.T) {
	th := NewTheme(true)
	tabs := []Tab{{"1", "Chats"}, {"2", "Contacts"}, {"3", "Media"}, {"4", "Search"}, {"5", "Scope"}, {"6", "Sources"}, {"7", "Storage"}}
	for _, c := range []struct {
		w          int
		want, not  []string
		visibleTab int
	}{
		{120, []string{"chatvault v1.2", "1 Chats", "7 Storage"}, nil, 7},
		{100, []string{"chatvault v1.2", "1 Chats", "6 Sources", "7 Storage"}, nil, 7},
		{93, []string{"chatvault", "1 Chats", "7 Storage"}, []string{"v1.2"}, 7},
		{80, []string{"chatvault", "Contacts", "Sources", "Storage"}, []string{"v1.2", "1 Chats"}, 7},
		{70, []string{"Chats", "Contacts", "Storage"}, []string{"chatvault", "1 Chats"}, 7},
		{40, []string{" Media ", " 1 ", " 7 "}, []string{"chatvault", "Contacts"}, 7},
		{20, []string{" Media ", "12", "4567"}, []string{"chatvault", "Contacts"}, 7},
		{14, []string{" 3 ", "12", "4567"}, []string{"Media"}, 7},
	} {
		s, hits := Nav(th, "chatvault", "v1.2", tabs, 2, c.w)
		fits(t, s, c.w, NavHeight)
		plain := ansi.Strip(s)
		for _, w := range c.want {
			if !strings.Contains(plain, w) {
				t.Errorf("width %d: no %q in\n%s", c.w, w, plain)
			}
		}
		for _, w := range c.not {
			if strings.Contains(plain, w) {
				t.Errorf("width %d: %q in\n%s", c.w, w, plain)
			}
		}
		if len(hits) != c.visibleTab {
			t.Fatalf("width %d: %d hits", c.w, len(hits))
		}
		mid := []rune(strings.Split(plain, "\n")[1])
		for _, h := range hits {
			label := strings.TrimSpace(ansi.Cut(string(mid), h.X0, h.X1))
			if label != tabs[h.Tab].Name && label != tabs[h.Tab].Key && label != tabs[h.Tab].Key+" "+tabs[h.Tab].Name {
				t.Errorf("width %d: hit %+v covers %q", c.w, h, label)
			}
		}
	}
}

func TestFitHelpDropsHighRanksFirst(t *testing.T) {
	hs := []Hint{{"↑↓ move", 0}, {"o files", 3}, {"/ filter", 1}, {"q quit", 0}}
	if got := FitHelp(100, hs...); got != "↑↓ move · o files · / filter · q quit" {
		t.Fatalf("wide: %q", got)
	}
	if got := FitHelp(30, hs...); got != "↑↓ move · / filter · q quit" {
		t.Fatalf("narrow: %q", got)
	}
	if got := FitHelp(8, hs...); ansi.StringWidth(got) > 8 {
		t.Fatalf("tiny: %q", got)
	}
}

func TestModalCentersOverBackground(t *testing.T) {
	th := NewTheme(false)
	bg := strings.TrimSuffix(strings.Repeat(strings.Repeat("b", 60)+"\n", 20), "\n")
	out := ansi.Strip(Modal(th, "Keys", []Section{{"Everywhere", []Key{{"?", "this guide"}}}}, "esc closes", bg, 60, 20))
	rows := strings.Split(out, "\n")
	if len(rows) != 20 || !strings.HasPrefix(rows[0], "bbbb") {
		t.Fatalf("background lost:\n%s", out)
	}
	top := -1
	for i, r := range rows {
		if strings.Contains(r, "╭─ Keys") {
			top = i
		}
	}
	if top < 5 || top > 8 || !strings.Contains(out, "this guide") || !strings.Contains(out, "esc closes") {
		t.Fatalf("modal not centered (top %d):\n%s", top, out)
	}
	// Taller than the screen: the closing hint stays.
	many := Section{Title: "Lots"}
	for range 40 {
		many.Keys = append(many.Keys, Key{"k", "a key"})
	}
	out = ansi.Strip(Modal(th, "Keys", []Section{many}, "esc closes", bg, 60, 10))
	if len(strings.Split(out, "\n")) != 10 || !strings.Contains(out, "esc closes") {
		t.Fatalf("tall modal:\n%s", out)
	}
}
