package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseXMLPlistVersion(t *testing.T) {
	xml := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleShortVersionString</key>
  <string>6.9.89</string>
  <key>CFBundleVersion</key>
  <string>36373</string>
</dict></plist>`
	short, build := parseXMLPlistVersion(xml)
	if short != "6.9.89" || build != "36373" {
		t.Fatalf("parseXMLPlistVersion = (%q, %q), want (6.9.89, 36373)", short, build)
	}

	app := filepath.Join(t.TempDir(), "Fake.app")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
	s2, b2 := readAppBundleVersion(context.Background(), app)
	if s2 != "6.9.89" || b2 != "36373" {
		t.Fatalf("readAppBundleVersion = (%q, %q), want (6.9.89, 36373)", s2, b2)
	}
}

func TestPlatformOverviewVersionLabel(t *testing.T) {
	cases := []struct {
		p    PlatformOverview
		want string
	}{
		{PlatformOverview{Installed: false}, "not installed"},
		{PlatformOverview{Installed: true, AppVersion: "4.1.15", AppBuild: "270135"}, "v4.1.15 (270135)"},
		{PlatformOverview{Installed: true, AppVersion: "4.1.15", AppBuild: "4.1.15"}, "v4.1.15"},
		{PlatformOverview{Installed: true, AppVersion: "4.1.15"}, "v4.1.15"},
		{PlatformOverview{Installed: true}, "installed"},
	}
	for _, tc := range cases {
		if got := tc.p.VersionLabel(); got != tc.want {
			t.Errorf("VersionLabel(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestInspectAndRemoveHelperToolsAt(t *testing.T) {
	toolsRoot := t.TempDir()
	qqTools := filepath.Join(toolsRoot, "qq")
	if err := os.MkdirAll(filepath.Join(qqTools, "QQ.app", "Contents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qqTools, "QQ.app", "Contents", "bin"), make([]byte, 128), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qqTools, "stamp.txt"), []byte("v4"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(toolsRoot, "venv", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolsRoot, "venv", "bin", "python"), make([]byte, 256), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolsRoot, "extract_key.py"), make([]byte, 64), 0o600); err != nil {
		t.Fatal(err)
	}

	entries := inspectHelperToolsAt(toolsRoot, qqTools)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[0].ID != "tool:qq" || entries[0].Bytes != 130 || !entries[0].SafeAuto || !entries[0].Cleanable {
		t.Fatalf("unexpected qq tool entry: %+v", entries[0])
	}
	if entries[1].ID != "tool:wechat-helper" || entries[1].Bytes != 320 || entries[1].SafeAuto || !entries[1].Cleanable {
		t.Fatalf("unexpected wechat tool entry: %+v", entries[1])
	}

	// Removing tool:qq must leave venv intact.
	r1 := removeHelperToolAt("tool:qq", toolsRoot, qqTools)
	if r1.Err != nil || r1.Bytes != 130 || r1.Files != 2 {
		t.Fatalf("remove tool:qq = %+v", r1)
	}
	if _, err := os.Stat(qqTools); !os.IsNotExist(err) {
		t.Fatalf("expected qqTools removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(toolsRoot, "venv", "bin", "python")); err != nil {
		t.Fatalf("venv damaged by removing tool:qq: %v", err)
	}

	// Removing tool:wechat-helper cleans venv and script, and empties toolsRoot.
	r2 := removeHelperToolAt("tool:wechat-helper", toolsRoot, qqTools)
	if r2.Err != nil || r2.Bytes != 320 || r2.Files != 2 {
		t.Fatalf("remove tool:wechat-helper = %+v", r2)
	}
	entriesAfter := inspectHelperToolsAt(toolsRoot, qqTools)
	for _, e := range entriesAfter {
		if e.Bytes != 0 || e.Files != 0 || e.Cleanable {
			t.Fatalf("expected clean entry after removal, got %+v", e)
		}
	}
}

func TestLaunchPlatformSetupNonTTY(t *testing.T) {
	cmd := launchPlatformSetup(&App{}, "qq", "nt_qq_test")
	if cmd == nil {
		t.Fatal("expected non-nil cmd")
	}
	msg, ok := cmd().(setupFinishedMsg)
	if !ok || msg.Err == nil || msg.Platform != "qq" || msg.AccountID != "nt_qq_test" {
		t.Fatalf("unexpected setupFinishedMsg: %+v", msg)
	}
}

func TestReadInstalledMacAppVersions(t *testing.T) {
	ctx := context.Background()
	for _, p := range []string{"/Applications/WeChat.app", "/Applications/QQ.app"} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		short, build := readAppBundleVersion(ctx, p)
		if short == "" && build == "" {
			t.Errorf("readAppBundleVersion(%s) returned empty version", p)
		}
	}
}
