package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

	entries := inspectHelperToolsAt(false, toolsRoot, qqTools)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[0].ID != "tool:qq" || entries[0].Bytes != 130 || !entries[0].SafeAuto || !entries[0].Cleanable {
		t.Fatalf("unexpected qq tool entry: %+v", entries[0])
	}
	if entries[1].ID != "tool:wechat-helper" || entries[1].Bytes != 320 || entries[1].SafeAuto || !entries[1].Cleanable {
		t.Fatalf("unexpected wechat tool entry: %+v", entries[1])
	}

	// Chinese localization produces Chinese labels and notes.
	zhEntries := inspectHelperToolsAt(true, toolsRoot, qqTools)
	if len(zhEntries) != 2 || !strings.Contains(zhEntries[0].Label, "临时调试副本") || !strings.Contains(zhEntries[1].Label, "微信密钥") {
		t.Fatalf("unexpected zh tool entries: %+v", zhEntries)
	}

	// Removing tool:qq must leave venv intact.
	r1 := removeHelperToolAt(false, "tool:qq", toolsRoot, qqTools)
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
	r2 := removeHelperToolAt(true, "tool:wechat-helper", toolsRoot, qqTools)
	if r2.Err != nil || r2.Bytes != 320 || r2.Files != 2 || !strings.Contains(r2.Label, "微信") || !strings.Contains(r2.Note, "微信") {
		t.Fatalf("remove tool:wechat-helper = %+v", r2)
	}
	entriesAfter := inspectHelperToolsAt(false, toolsRoot, qqTools)
	for _, e := range entriesAfter {
		if e.Bytes != 0 || e.Files != 0 || e.Cleanable {
			t.Fatalf("expected clean entry after removal, got %+v", e)
		}
	}
}

func TestLaunchPlatformSetupNonTTY(t *testing.T) {
	cmd := launchPlatformSetup(context.Background(), &App{}, "qq", "nt_qq_test")
	if cmd == nil {
		t.Fatal("expected non-nil cmd")
	}
	msg, ok := cmd().(setupFinishedMsg)
	if !ok || msg.Err == nil || msg.Platform != "qq" || msg.AccountID != "nt_qq_test" || !strings.Contains(msg.Err.Error(), "terminal") {
		t.Fatalf("unexpected setupFinishedMsg: %+v", msg)
	}

	zhCmd := launchPlatformSetup(withUILang(context.Background(), UILangZH), &App{}, "qq", "nt_qq_test")
	zhMsg, ok := zhCmd().(setupFinishedMsg)
	if !ok || zhMsg.Err == nil || !strings.Contains(zhMsg.Err.Error(), "终端") {
		t.Fatalf("unexpected zh setupFinishedMsg: %+v", zhMsg)
	}
}

func TestUILangContextAndSummaries(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", UILangEN},
		{"en_US.UTF-8", UILangEN},
		{"zh", UILangZH},
		{"zh_CN.UTF-8", UILangZH},
		{"zh-Hans", UILangZH},
		{"ZH-TW", UILangZH},
	}
	for _, tc := range cases {
		if got := normalizeUILang(tc.in); got != tc.want {
			t.Errorf("normalizeUILang(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := uiLangFromContext(context.Background()); got != UILangEN {
		t.Fatalf("default uiLangFromContext = %q, want %q", got, UILangEN)
	}
	if got := uiLangFromContext(withUILang(context.Background(), "zh_CN.UTF-8")); got != UILangZH {
		t.Fatalf("withUILang zh = %q, want %q", got, UILangZH)
	}

	p := PlatformOverview{
		Installed: true,
		Accounts: []AccountStatus{
			{OnDisk: true, Configured: true, Status: "ok"},
			{OnDisk: true, Configured: false, Status: "warn"},
		},
	}
	if got := summarizePlatform(p, false); got != "1/2 ready · 1 need setup" {
		t.Errorf("summarizePlatform en = %q", got)
	}
	if got := summarizePlatform(p, true); got != "1/2 已就绪 · 1 个待配置" {
		t.Errorf("summarizePlatform zh = %q", got)
	}
	if got := summarizePlatform(PlatformOverview{}, true); got != "未安装" {
		t.Errorf("summarizePlatform empty zh = %q", got)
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

func TestProbeAllPlatformsBilingual(t *testing.T) {
	en := probeAllPlatforms(context.Background(), nil)
	zh := probeAllPlatforms(withUILang(context.Background(), UILangZH), nil)
	if len(en) != 2 || len(zh) != 2 {
		t.Fatalf("got len(en)=%d len(zh)=%d, want 2 each", len(en), len(zh))
	}
	if en[0].DisplayName != "WeChat" || zh[0].DisplayName != "微信" {
		t.Errorf("WeChat DisplayName en=%q zh=%q", en[0].DisplayName, zh[0].DisplayName)
	}
	if en[1].DisplayName != "QQ (NTQQ)" || zh[1].DisplayName != "QQ (NTQQ)" {
		t.Errorf("QQ DisplayName en=%q zh=%q", en[1].DisplayName, zh[1].DisplayName)
	}
	if !strings.Contains(zh[0].SetupLabel, "微信") || !strings.Contains(zh[1].SetupLabel, "QQ") {
		t.Errorf("unexpected zh SetupLabels: %q, %q", zh[0].SetupLabel, zh[1].SetupLabel)
	}
	for i := range zh {
		if len(zh[i].Steps) != len(en[i].Steps) || len(zh[i].Checks) != len(en[i].Checks) {
			t.Errorf("platform %d en/zh counts mismatch: steps %d vs %d, checks %d vs %d",
				i, len(en[i].Steps), len(zh[i].Steps), len(en[i].Checks), len(zh[i].Checks))
		}
		if len(zh[i].Steps) == 0 || strings.Contains(zh[i].Steps[0], "Keep WeChat") || strings.Contains(zh[i].Steps[0], "No sudo") {
			t.Errorf("platform %d zh step still in English: %q", i, zh[i].Steps)
		}
	}
}
