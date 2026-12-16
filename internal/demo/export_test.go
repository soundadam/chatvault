package demo

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// webDemo is the static web demo, from this package's directory.
const webDemo = "../../web-demo"

// webBudget is the hard limit on the web demo's gzipped size: index.html,
// style.css, app.js and data.json together, 50 KiB.
const webBudget = 50 * 1024

func TestExportBundle(t *testing.T) {
	b, err := Export(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != BundleVersion || b.En == nil || b.Zh == nil {
		t.Fatalf("version %d, en %v, zh %v", b.Version, b.En != nil, b.Zh != nil)
	}
	want := map[string]struct{ recalled, former, nickname, query string }{
		"en": {"scared of heights", "Xia", "Summer", "checklist"},
		"zh": {"怕高", "小夏", "夏天", "清单"},
	}
	for lang, w := range want {
		l := b.Locale(lang)
		if l == nil {
			t.Fatalf("no %s locale", lang)
		}
		t.Run(lang, func(t *testing.T) {
			var accounts []string
			for _, s := range l.Sources {
				accounts = append(accounts, s.Account)
				if s.Chats == 0 || s.Messages == 0 || s.LastTime == 0 {
					t.Errorf("source %+v: no chats, messages or time", s)
				}
			}
			if !slices.Equal(accounts, []string{WeChatAccount, QQAccount}) {
				t.Errorf("accounts %v", accounts)
			}
			if len(l.Chats) != 8 {
				t.Fatalf("%d chats, want 8 (6 synced, 2 chat list only)", len(l.Chats))
			}
			chat := map[string]ExportChat{}
			for _, c := range l.Chats {
				chat[c.Chat] = c
				n := len(l.Messages[c.Key])
				if c.Catalog {
					if ms, ok := l.Messages[c.Key]; !ok || ms == nil || n != 0 || c.MessageCount != 0 {
						t.Errorf("catalog chat %s: %d messages exported, count %d", c.Key, n, c.MessageCount)
					}
					continue
				}
				if n != c.MessageCount || n == 0 {
					t.Errorf("chat %s: %d messages exported, count %d", c.Key, n, c.MessageCount)
				}
			}
			if c := chat[ChatOldOffic]; c.InScope || c.ScopeMark != "" || c.MessageCount == 0 {
				t.Errorf("old office: in scope %v, mark %q, %d messages; want not picked with history kept", c.InScope, c.ScopeMark, c.MessageCount)
			}
			if c := chat[ChatHikers]; !c.InScope || c.ScopeMark != "include" {
				t.Errorf("hikers: in scope %v, mark %q; want picked", c.InScope, c.ScopeMark)
			}
			if c := chat[ChatLinXia]; !c.InScope || c.ScopeMark != "" {
				t.Errorf("Lin Xia: in scope %v, mark %q; want in by kind", c.InScope, c.ScopeMark)
			}
			for _, c := range []string{ChatAds, ChatSupport} {
				ec, ok := chat[c]
				if !ok || !ec.Catalog || ec.Seen == 0 || ec.InScope || ec.MessageCount != 0 || ec.Name == "" {
					t.Errorf("catalog-only %s: %+v; want exported as chat list only, out of scope", c, ec)
				}
			}
			for _, s := range l.Sources {
				switch s.Platform {
				case "wechat":
					if s.ScopeMode != "selected" || len(s.KindModes) != 1 || s.KindModes["direct"] != "all" || s.Backfill != 0 {
						t.Errorf("wechat scope %q kinds %v backfill %d; want curated", s.ScopeMode, s.KindModes, s.Backfill)
					}
				case "qq":
					if s.ScopeMode != "all" || s.KindModes != nil {
						t.Errorf("qq scope %q kinds %v; want all", s.ScopeMode, s.KindModes)
					}
				}
			}
			if c := chat[ChatDigest]; c.Kind != "official" || !c.Hidden {
				t.Errorf("digest: kind %q hidden %v", c.Kind, c.Hidden)
			}

			recalled, quotes := 0, 0
			for _, ms := range l.Messages {
				for i, m := range ms {
					if i > 0 && m.Time < ms[i-1].Time {
						t.Errorf("message %d out of order", m.ID)
					}
					if m.Recalled {
						recalled++
					}
					if m.Quote != nil {
						quotes++
					}
				}
			}
			found := false
			for _, m := range l.Messages[chat[ChatLinXia].Key] {
				if m.Recalled && strings.Contains(m.Text, w.recalled) {
					found = true
				}
			}
			if !found || recalled != 2 || quotes != 2 {
				t.Errorf("recalled message found %v; %d recalled, %d quotes, want 2 and 2", found, recalled, quotes)
			}

			var lin *ExportContact
			groupOnly := 0
			for i, c := range l.Contacts {
				if c.SourceID == 1 && c.Username == ChatLinXia {
					lin = &l.Contacts[i]
				}
				if c.GroupOnly {
					groupOnly++
				}
			}
			if lin == nil || !slices.Contains(lin.FormerNames, w.former) || lin.Nickname != w.nickname || len(lin.SharedGroups) == 0 || lin.Note == "" {
				t.Errorf("Lin Xia: %+v", lin)
			}
			if groupOnly == 0 {
				t.Error("no group-only contacts")
			}

			status := map[string]int{}
			for _, m := range l.Media {
				status[m.Status]++
				if m.Status == "stored" && (m.RelPath == "" || m.Size == 0) {
					t.Errorf("stored media %d: no path or size", m.ID)
				}
			}
			if status["missing"] == 0 || status["pending"] == 0 || status["stored"] == 0 {
				t.Errorf("media statuses %v", status)
			}

			if len(l.Storage) != 5 {
				t.Fatalf("%d storage entries, want 5", len(l.Storage))
			}
			var protected, safe, reclaimable int64
			for _, s := range l.Storage {
				switch {
				case s.Protected:
					protected += s.Bytes
				case s.Safe:
					safe += s.Bytes
					reclaimable += s.Bytes
				default:
					reclaimable += s.Bytes
				}
				if s.Bytes == 0 || s.Files == 0 || s.Label == "" || s.Summary == "" || s.Impact == "" {
					t.Errorf("storage %+v", s)
				}
			}
			if protected == 0 || safe == 0 || reclaimable <= safe {
				t.Errorf("storage: protected %d, safe %d, reclaimable %d", protected, safe, reclaimable)
			}

			if len(l.Tour) != 7 {
				t.Fatalf("%d tour stops, want 7", len(l.Tour))
			}
			for i, s := range l.Tour {
				if s.Screen != i+1 || s.Title == "" || s.Body == "" {
					t.Errorf("tour stop %d: %+v", i+1, s)
				}
			}
			if l.Tour[0].Source != chat[ChatOldOffic].SourceID || l.Tour[1].Chat != chat[ChatLinXia].Key || l.Tour[4].Query != w.query {
				t.Errorf("tour stops 1, 2, 5: %+v %+v %+v", l.Tour[0], l.Tour[1], l.Tour[4])
			}
		})
	}
}

// TestWebDemoData checks web-demo/data.json is valid and what the exporter
// makes now: regenerate it with `go run ./cmd/demo-export -o web-demo/data.json`.
func TestWebDemoData(t *testing.T) {
	have, err := os.ReadFile(filepath.Join(webDemo, "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	var b ExportBundle
	if err := json.Unmarshal(have, &b); err != nil {
		t.Fatalf("data.json: %v", err)
	}
	now, err := ExportJSON(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, now) {
		t.Fatal("web-demo/data.json is out of date: go run ./cmd/demo-export -o web-demo/data.json")
	}
}

// TestWebDemoBudget keeps the whole web demo under webBudget gzipped.
func TestWebDemoBudget(t *testing.T) {
	total := 0
	for _, f := range []string{"index.html", "style.css", "app.js", "data.json"} {
		raw, err := os.ReadFile(filepath.Join(webDemo, f))
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		zw.Write(raw)
		zw.Close()
		t.Logf("%-10s %6d bytes, %6d gzipped", f, len(raw), buf.Len())
		total += buf.Len()
	}
	t.Logf("total %d gzipped, budget %d", total, webBudget)
	if total >= webBudget {
		t.Errorf("web demo is %d bytes gzipped, over the %d budget", total, webBudget)
	}
}

// TestWebDemoSelfContained: no external loads (scripts, styles, fonts,
// images) in the page.
func TestWebDemoSelfContained(t *testing.T) {
	for _, f := range []string{"index.html", "style.css", "app.js"} {
		raw, err := os.ReadFile(filepath.Join(webDemo, f))
		if err != nil {
			t.Fatal(err)
		}
		// Only plain navigation links to the project's own pages are allowed.
		s := string(raw)
		for _, okHref := range []string{
			`href="https://github.com/soundadam/chatvault"`,
			`href="https://chatvault.mintlify.site/"`,
			`href="https://soundadam.com/projects/chatvault/"`,
			`href="https://soundadam.com/"`,
		} {
			s = strings.ReplaceAll(s, okHref, "")
		}
		for _, bad := range []string{"://", "@import", "@font-face", `src="//`, `src='//`, "url(//"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s loads something external: %q", f, bad)
			}
		}
	}
}
