package tui

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// claudeIgnored is the set of paths in the repository's .claudeignore, which
// the catalog scan leaves alone.
func claudeIgnored(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	f, err := os.Open(filepath.Join("..", "..", ".claudeignore"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			out[filepath.Base(l)] = strings.HasPrefix(l, "internal/tui/")
		}
	}
	return out
}

// catalogUses parses the source of this package and returns every literal
// passed as copy to loc.T / Tf / Tn, and the positions of calls whose copy is
// not a literal. internal/view is scanned too: the copy it puts in the
// screen's language goes through a parameter named tr.
func catalogUses(t *testing.T) (map[string][]string, []string) {
	t.Helper()
	ignored := claudeIgnored(t)
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := filepath.Glob(filepath.Join("..", "view", "*.go"))
	if err != nil || len(shared) == 0 {
		t.Fatalf("internal/view not found: %v", err)
	}
	files = append(files, shared...)
	uses := map[string][]string{}
	var bad []string
	for _, name := range files {
		// tui_i18n.go is loc itself: its T(format) is the lookup, not copy.
		if strings.HasSuffix(name, "_test.go") || ignored[name] || name == "tui_i18n.go" {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var fn string
			switch f := call.Fun.(type) {
			case *ast.SelectorExpr:
				fn = f.Sel.Name
			case *ast.Ident:
				fn = f.Name
			}
			var args []ast.Expr
			switch fn {
			case "T", "Tf", "tr":
				if len(call.Args) > 0 {
					args = call.Args[:1]
				}
			case "Tn":
				if len(call.Args) >= 3 {
					args = call.Args[1:3]
				}
			default:
				return true
			}
			for i, a := range args {
				s, ok := literal(a)
				if !ok {
					bad = append(bad, fset.Position(a.Pos()).String())
					continue
				}
				if fn == "Tn" && i == 0 {
					continue // the singular: Chinese keys on the plural
				}
				uses[s] = append(uses[s], fset.Position(a.Pos()).String())
			}
			return true
		})
	}
	return uses, bad
}

// literal is a string literal, or literals joined with +.
func literal(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		a, ok1 := literal(e.X)
		b, ok2 := literal(e.Y)
		return a + b, ok1 && ok2
	case *ast.ParenExpr:
		return literal(e.X)
	}
	return "", false
}

var verbRE = regexp.MustCompile(`%(?:\[\d+\])?[-+# 0]*\d*(?:\.\d+)?[a-zA-Z%]`)

// verbs is a format's verbs without explicit indexes, sorted, so "%[2]s
// %[1]d" and "%d %s" compare equal.
func verbs(s string) []string {
	var out []string
	for _, v := range verbRE.FindAllString(s, -1) {
		if v == "%%" {
			continue
		}
		v = regexp.MustCompile(`\[\d+\]`).ReplaceAllString(v, "")
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func TestZHCatalogComplete(t *testing.T) {
	uses, bad := catalogUses(t)
	for _, p := range bad {
		t.Errorf("%s: loc copy must be a string literal, so the catalog can be checked", p)
	}
	if len(uses) < 300 {
		t.Errorf("only %d translatable strings found; is the scan broken?", len(uses))
	}
	var missing []string
	for s, at := range uses {
		z, ok := zhCatalog[s]
		switch {
		case !ok:
			missing = append(missing, strconv.Quote(s)+"  // "+at[0])
		case strings.TrimSpace(z) == "":
			t.Errorf("empty translation for %q", s)
		case !slices.Equal(verbs(s), verbs(z)):
			t.Errorf("format verbs differ: %q %v vs %q %v", s, verbs(s), z, verbs(z))
		}
	}
	sort.Strings(missing)
	for _, s := range missing {
		t.Errorf("no Chinese for %s", s)
	}
	var unused []string
	for s := range zhCatalog {
		if _, ok := uses[s]; !ok {
			unused = append(unused, strconv.Quote(s))
		}
	}
	sort.Strings(unused)
	for _, s := range unused {
		t.Errorf("catalog entry no code uses: %s", s)
	}
}

func TestLocTn(t *testing.T) {
	en, zh := loc{}, newLoc("zh_CN.UTF-8")
	if !zh.zh() || en.zh() {
		t.Fatal("languages")
	}
	if got := en.Tn(1, "%d chat", "%d chats", 1); got != "1 chat" {
		t.Errorf("en one = %q", got)
	}
	if got := en.Tn(3, "%d chat", "%d chats", 3); got != "3 chats" {
		t.Errorf("en many = %q", got)
	}
	if got := zh.T("no such English copy"); got != "no such English copy" {
		t.Errorf("missing copy falls back to English, got %q", got)
	}
}

func TestResolveUILang(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	cases := []struct {
		flag     string
		env      func(string) string
		saved    string
		hasSaved bool
		want     string
		from     langSource
	}{
		{"", env(), "", false, UILangEN, langDefault},
		{"", env("LANG", "zh_CN.UTF-8"), "", false, UILangZH, langFromLocale},
		{"", env("LANG", "zh_CN.UTF-8", "LC_ALL", "C"), "", false, UILangEN, langFromLocale},
		{"", env("LANG", "en_US.UTF-8", "LC_MESSAGES", "zh_TW.UTF-8"), "", false, UILangZH, langFromLocale},
		{"", env("LANG", "zh_CN.UTF-8"), "en", true, UILangEN, langFromPref},
		{"", env("LANG", "en_US.UTF-8"), "zh", true, UILangZH, langFromPref},
		{"", env("CHATVAULT_LANG", "en", "LANG", "zh_CN.UTF-8"), "zh", true, UILangEN, langFromEnv},
		{"zh", env("CHATVAULT_LANG", "en"), "en", true, UILangZH, langFromFlag},
		{"klingon", env("CHATVAULT_LANG", "zh-Hans"), "", false, UILangZH, langFromEnv},
		{"", env(), "garbage", true, UILangEN, langDefault},
	}
	for i, c := range cases {
		got, from := resolveUILang(c.flag, c.env, c.saved, c.hasSaved)
		if got != c.want || from != c.from {
			t.Errorf("case %d: got %s from %s, want %s from %s", i, got, from, c.want, c.from)
		}
	}
}

func TestRegisterZH(t *testing.T) {
	const key = "registerZH test entry"
	t.Cleanup(func() { delete(zhCatalog, key) })
	registerZH(map[string]string{key: "测试"})
	registerZH(map[string]string{key: "测试"}) // the same pair again is fine
	if got := newLoc(UILangZH).T(key); got != "测试" {
		t.Fatalf("T = %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("conflicting translation did not panic")
		}
	}()
	registerZH(map[string]string{key: "别的"})
}
