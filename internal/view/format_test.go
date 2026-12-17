package view

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// guillemets is a tr that marks every word it is asked for.
func guillemets(s string) string { return "«" + s + "»" }

// The package sits below both front ends (doc.go), so it may import
// neither, nor the TUI framework.
func TestImportsNoFrontEnd(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files: %v", err)
	}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			for _, banned := range []string{
				"github.com/soundadam/chatvault/internal/cli",
				"github.com/soundadam/chatvault/internal/tui",
				"charm.land/bubbletea",
			} {
				if p == banned || strings.HasPrefix(p, banned+"/") {
					t.Errorf("%s imports %s", name, p)
				}
			}
		}
	}
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{
		0:             "0 B",
		1023:          "1023 B",
		1 << 10:       "1.0 KB",
		1536:          "1.5 KB",
		1 << 20:       "1.0 MB",
		1258291:       "1.2 MB",
		1 << 30:       "1.0 GB",
		5 << 40:       "5120.0 GB", // GB is the largest unit
		1<<30 - 1<<20: "1023.0 MB",
	} {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPluralAndOr(t *testing.T) {
	for n, want := range map[int]string{0: "s", 1: "", 2: "s"} {
		if got := Plural(n); got != want {
			t.Errorf("Plural(%d) = %q", n, got)
		}
	}
	if Or("a", "b") != "a" || Or("", "b") != "b" {
		t.Errorf("Or: %q %q", Or("a", "b"), Or("", "b"))
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for in, want := range map[string]string{
		"~":       home,
		"~/a/b":   home + "/a/b",
		"~bob/a":  "~bob/a", // another user's home is not looked up
		"/x/~/a":  "/x/~/a",
		"rel/dir": "rel/dir",
		"":        "",
	} {
		if got := ExpandHome(in); got != want {
			t.Errorf("ExpandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSourceLabel(t *testing.T) {
	one := []vault.Source{
		{ID: 1, Platform: "wechat", Account: "wxid_a_1111", Self: "wxid_a"},
		{ID: 2, Platform: "wechat", Self: "wxid_b"},
		{ID: 3, Platform: "wechat"},
	}
	two := append([]vault.Source{{ID: 4, Platform: "qq", Account: "10001"}}, one...)
	for _, tc := range []struct {
		sources []vault.Source
		id      int64
		want    string
	}{
		{one, 1, "wxid_a_1111"},
		{one, 2, "wxid_b"},
		{one, 3, "source 3"},
		{one, 9, "source 9"},
		{nil, 1, "source 1"},
		{two, 1, "WX:wxid_a_1111"},
		{two, 2, "WX:wxid_b"},
		{two, 3, "source 3"},
		{two, 4, "QQ:10001"},
	} {
		if got := SourceLabel(tc.sources, tc.id); got != tc.want {
			t.Errorf("SourceLabel(%d sources, %d) = %q, want %q", len(tc.sources), tc.id, got, tc.want)
		}
	}
	if MultiPlatformSources(nil) || MultiPlatformSources(one) || !MultiPlatformSources(two) {
		t.Error("MultiPlatformSources")
	}
}

func TestChatKinds(t *testing.T) {
	for _, k := range ChatKinds {
		if !vault.IsScopeKind(k) {
			t.Errorf("the vault knows no %s chats", k)
		}
	}
}
