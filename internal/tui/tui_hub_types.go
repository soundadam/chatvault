package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// Supported TUI display language codes passed across package boundaries.
const (
	UILangEN = "en"
	UILangZH = "zh"
)

type uiLangCtxKey struct{}

// normalizeUILang maps any locale tag (such as "zh", "zh_CN.UTF-8", "zh-Hans",
// or "en_US") to UILangZH or UILangEN, defaulting to UILangEN.
func normalizeUILang(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == UILangZH || strings.HasPrefix(s, "zh_") || strings.HasPrefix(s, "zh-") {
		return UILangZH
	}
	return UILangEN
}

// withUILang attaches a display language to ctx so platform probing, interactive
// setup, and helper-storage hooks can render in the active TUI language without
// shared mutable state.
func withUILang(ctx context.Context, lang string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, uiLangCtxKey{}, normalizeUILang(lang))
}

// LangFromContext reads the display language from ctx, defaulting to UILangEN.
func LangFromContext(ctx context.Context) string {
	if ctx != nil {
		if v, ok := ctx.Value(uiLangCtxKey{}).(string); ok {
			return normalizeUILang(v)
		}
	}
	return UILangEN
}

// EnvCheck is one readiness check shown for a local messaging app (installed
// version, process status, helper tools, compatibility).
type EnvCheck struct {
	Label  string // short label, e.g. "App version", "Process", "Compatibility"
	Status string // "ok", "warn", "error", "muted" (matches kit.Theme.Status)
	Detail string // human-readable value or guidance
}

// AccountStatus summarizes one messaging account discovered on this machine,
// stored in the vault, or both.
type AccountStatus struct {
	Platform        string // "wechat", "qq"
	ID              string // stable account directory name
	Self            string // account username/handle if known
	SourceID        int64  // vault source row ID, or 0 if not yet in the vault
	InVault         bool   // present in vault.sqlite
	OnDisk          bool   // present in the local app data container on this machine
	Configured      bool   // local access credentials are stored in the vault
	ReadyDBs        int    // essential databases accessible
	TotalDBs        int    // total essential databases sync reads
	OptionalSkipped int    // optional auxiliary databases sync does not read
	Chats           int    // synced chats in the vault
	Messages        int    // synced messages in the vault
	LastRun         int64  // unix timestamp of last sync, 0 if never
	Status          string // "ok", "warn", "error", "muted"
	StateLabel      string // concise badge, e.g. "ready (3/3)", "not set up"
	SetupHint       string // CLI fallback command when interactive setup is unavailable
	Issue           string // extra explanation when Status is warn/error
}

// Ref returns "<platform>:<id>", matching the vault's account identity.
func (a AccountStatus) Ref() string { return view.Or(a.Platform, "wechat") + ":" + a.ID }

// PlatformOverview aggregates app version detection, environment readiness
// checks, plain-language setup guidance, and per-account status for one
// supported platform (WeChat or QQ).
type PlatformOverview struct {
	Platform        string          // "wechat", "qq"
	DisplayName     string          // "WeChat", "QQ (NTQQ)"
	Installed       bool            // app bundle found on this machine
	AppPath         string          // installed app bundle path, if found
	AppVersion      string          // CFBundleShortVersionString, e.g. "4.1.15"
	AppBuild        string          // CFBundleVersion, e.g. "270135"
	Running         bool            // messaging app currently running
	CanSetup        bool            // true when interactive in-TUI setup can run here
	SetupLabel      string          // primary action label, e.g. "Connect WeChat"
	Summary         string          // one-line platform readiness summary
	Checks          []EnvCheck      // app version & environment checks
	Steps           []string        // concise user-facing walkthrough of one-time setup
	ReconfigureNote string          // when re-running setup is useful
	Accounts        []AccountStatus // accounts found on disk and/or stored in the vault
}

// VersionLabel formats AppVersion and AppBuild as "v4.1.15 (270135)", or
// "not installed" when absent.
func (p PlatformOverview) VersionLabel() string {
	switch {
	case !p.Installed:
		return "not installed"
	case p.AppVersion != "" && p.AppBuild != "" && p.AppBuild != p.AppVersion:
		return "v" + p.AppVersion + " (" + p.AppBuild + ")"
	case p.AppVersion != "":
		return "v" + p.AppVersion
	case p.AppBuild != "":
		return "build " + p.AppBuild
	default:
		return "installed"
	}
}

// SetupFinishedMsg is sent back to the TUI after an interactive terminal setup
// command finishes and the TUI resumes.
type SetupFinishedMsg struct {
	Platform  string
	AccountID string
	Err       error
}

// StorageGroup constants classify entries in the Storage screen.
const (
	StorageCore    = "core"    // permanent vault data (protected, never deleted)
	StorageWorking = "working" // per-account working copies and snapshots
	StorageCache   = "cache"   // derived preview and audio cache
	StorageTools   = "tools"   // external helper tools & temporary app copies
	StorageOutputs = "outputs" // configured export & backup targets (info only)
)

// StorageEntry describes one disk-usage category in the Storage screen.
type StorageEntry struct {
	ID          string // stable id, e.g. "core:db", "core:media", "cache:preview", "working:snapshots", "working:plain", "tool:qq", "tool:wechat-helper"
	Group       string // StorageCore, StorageWorking, StorageCache, StorageTools, StorageOutputs
	Label       string // short display title
	Path        string // human-readable path
	Bytes       int64  // bytes on disk
	Files       int    // regular file count
	Protected   bool   // permanent data or external output; never cleaned from Storage
	Cleanable   bool   // can be cleaned individually with d/x when Bytes > 0 || Files > 0
	SafeAuto    bool   // included in one-key "clean safe redundant files" (X)
	AutoCleaned bool   // normally auto-cleaned by chatvault after runs
	Summary     string // one-line description of what lives here
	Impact      string // plain-language note of what cleaning does (or why protected)
}

// StorageReport aggregates every storage area associated with a vault.
type StorageReport struct {
	VaultDir         string
	Entries          []StorageEntry
	CoreBytes        int64 // vault.sqlite + media/
	ReclaimableBytes int64 // working + cache + tools
	SafeBytes        int64 // subset with SafeAuto == true
	TotalVaultBytes  int64 // core + working + cache inside VaultDir
	ToolsBytes       int64 // external helper tools outside VaultDir
}

// CleanResult reports what cleaning one StorageEntry freed.
type CleanResult struct {
	ID      string
	Label   string
	Bytes   int64
	Files   int
	Kept    int      // files intentionally kept (e.g. export-linked voice copies)
	Targets []string // export target names keeping those files, if any
	Note    string   // extra user-facing note
	Err     error
}

// Platform probing, interactive setup, and external tool-storage hooks.
// All four accept ctx carrying the active UI language (via withUILang).
// Wired to real implementations at startup; tests override them so TUI tests
// never touch real local apps, helper directories, or interactive terminals.
var (
	inspectPlatforms   = func(context.Context, *vault.Vault) []PlatformOverview { return nil }
	startPlatformSetup = func(context.Context, Config, string, string) tea.Cmd { return nil }
	probeHelperTools   = func(context.Context) []StorageEntry { return nil }
	cleanHelperTool    = func(context.Context, string) CleanResult { return CleanResult{} }
)
