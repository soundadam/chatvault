package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/qq"
	qqkeyextract "github.com/soundadam/chatvault/internal/qq/keyextract"
	"github.com/soundadam/chatvault/internal/source"
	sourceall "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
	wxkeyextract "github.com/soundadam/chatvault/internal/wechat/keyextract"
)

func init() {
	inspectPlatforms = probeAllPlatforms
	startPlatformSetup = launchPlatformSetup
	probeHelperTools = inspectHelperTools
	cleanHelperTool = removeHelperTool
}

// probeAllPlatforms inspects both WeChat and QQ (NTQQ) on this machine,
// checking installed app versions, helper/debugger readiness, compatibility,
// and per-account database key coverage without modifying any files or running
// privileged commands.
func probeAllPlatforms(ctx context.Context, v *vault.Vault) []PlatformOverview {
	sourceall.Register()
	statsByRef := map[string]vault.SourceStat{}
	if v != nil {
		if stats, err := v.SourceStats(ctx); err == nil {
			for _, st := range stats {
				ref := or(st.Platform, "wechat") + ":" + st.Account
				statsByRef[ref] = st
			}
		}
	}
	return []PlatformOverview{
		probeWeChatPlatform(ctx, v, statsByRef),
		probeQQPlatform(ctx, v, statsByRef),
	}
}

func probeWeChatPlatform(ctx context.Context, v *vault.Vault, statsByRef map[string]vault.SourceStat) PlatformOverview {
	p := PlatformOverview{
		Platform:    "wechat",
		DisplayName: "WeChat",
		SetupLabel:  "Read WeChat keys",
		Steps: []string{
			"Keep WeChat open and signed in to the account you want to archive.",
			"On first run, chatvault creates a private helper environment and (if needed) prepares WeChat.app once; reinstalling WeChat restores Apple's signature.",
			"Reads the account's database keys (asks for your macOS password via sudo); click a few chats and Contacts until essential databases are covered.",
			"Keys are saved inside the vault (0600). All daily syncs are read-only and never need sudo again.",
		},
		ReconfigureNote: "Re-run if WeChat creates a new message shard, you add another account, or essential databases show incomplete coverage.",
	}

	if runtime.GOOS != "darwin" {
		p.Checks = append(p.Checks, EnvCheck{Label: "Platform", Status: "warn", Detail: "macOS only for automatic key reading; use `chatvault keys import` elsewhere"})
	} else {
		if appPath, err := wxkeyextract.App(); err == nil {
			p.Installed = true
			p.AppPath = appPath
			p.AppVersion, p.AppBuild = readAppBundleVersion(ctx, appPath)
			p.Checks = append(p.Checks, EnvCheck{Label: "App version", Status: "ok", Detail: p.VersionLabel() + " · " + appPath})
			if dbg, derr := wxkeyextract.Debuggable(ctx, appPath); derr == nil {
				if dbg {
					p.Checks = append(p.Checks, EnvCheck{Label: "App status", Status: "ok", Detail: "prepared for key reading"})
				} else {
					p.Checks = append(p.Checks, EnvCheck{Label: "App status", Status: "warn", Detail: "will ask to prepare WeChat.app once before reading keys"})
				}
			}
		} else {
			p.Checks = append(p.Checks, EnvCheck{Label: "App version", Status: "muted", Detail: "WeChat.app not found in /Applications"})
		}

		if pids, err := wxkeyextract.PIDs(); err == nil && len(pids) > 0 {
			p.Running = true
			p.Checks = append(p.Checks, EnvCheck{Label: "Process", Status: "ok", Detail: fmt.Sprintf("running (PID %d)", pids[0])})
		} else if p.Installed {
			p.Checks = append(p.Checks, EnvCheck{Label: "Process", Status: "warn", Detail: "not running — open WeChat and sign in before reading keys"})
		}

		_, sudoErr := exec.LookPath("sudo")
		hasSudo := sudoErr == nil
		_, pyErr := wxkeyextract.Python(ctx)
		switch {
		case hasSudo && pyErr == nil:
			p.Checks = append(p.Checks, EnvCheck{Label: "Tools", Status: "ok", Detail: "Python 3.8+ and sudo ready"})
		case !hasSudo:
			p.Checks = append(p.Checks, EnvCheck{Label: "Tools", Status: "error", Detail: "sudo not found"})
		default:
			p.Checks = append(p.Checks, EnvCheck{Label: "Tools", Status: "error", Detail: pyErr.Error()})
		}
		p.CanSetup = p.Installed && hasSudo && pyErr == nil
	}

	drv, _ := source.Get("wechat")
	p.Accounts = collectPlatformAccounts(v, drv, "wechat", statsByRef)
	p.Summary = summarizePlatform(p)
	return p
}

func probeQQPlatform(ctx context.Context, v *vault.Vault, statsByRef map[string]vault.SourceStat) PlatformOverview {
	p := PlatformOverview{
		Platform:    "qq",
		DisplayName: "QQ (NTQQ)",
		SetupLabel:  "Read QQ keys",
		Steps: []string{
			"No sudo, no SIP changes, and /Applications/QQ.app is never modified.",
			"chatvault creates a temporary APFS copy-on-write clone of QQ.app and borrows two files (login.db & nt_msg.db) for a few seconds — never your media library.",
			"Sign in to the target QQ account in the window that opens (your regular QQ may briefly sign out once). Capture stops automatically once nt_msg.db unlocks.",
			"The temporary QQ closes and its clone & staging files are auto-cleaned. Every future sync reads your real QQ container read-only.",
		},
		ReconfigureNote: "Re-run only if you add another QQ account or cleanly reinstall QQ with a newly encrypted database.",
	}

	if runtime.GOOS != "darwin" {
		p.Checks = append(p.Checks, EnvCheck{Label: "Platform", Status: "warn", Detail: "macOS only for automatic key reading; use `chatvault keys import --platform qq` elsewhere"})
	} else {
		if appPath, err := qqkeyextract.App(); err == nil {
			p.Installed = true
			p.AppPath = appPath
			p.AppVersion, p.AppBuild = readAppBundleVersion(ctx, appPath)
			p.Checks = append(p.Checks, EnvCheck{Label: "App version", Status: "ok", Detail: p.VersionLabel() + " · " + appPath})

			if offs, oerr := qqkeyextract.FindWrapperNodes(appPath, qq.Root()); oerr == nil && len(offs) > 0 {
				p.Checks = append(p.Checks, EnvCheck{Label: "Compatibility", Status: "ok", Detail: fmt.Sprintf("NTQQ binary verified (%d wrapper.node ready)", len(offs))})
			} else {
				detail := "wrapper.node symbol check failed"
				if oerr != nil {
					detail = oneLine(oerr.Error())
				}
				p.Checks = append(p.Checks, EnvCheck{Label: "Compatibility", Status: "error", Detail: detail})
			}
		} else {
			p.Checks = append(p.Checks, EnvCheck{Label: "App version", Status: "muted", Detail: "QQ.app not found in /Applications"})
		}

		if pids, err := qqkeyextract.PIDs(); err == nil && len(pids) > 0 {
			p.Running = true
			p.Checks = append(p.Checks, EnvCheck{Label: "Process", Status: "ok", Detail: fmt.Sprintf("running (PID %d; isolated copy used during setup)", pids[0])})
		} else if p.Installed {
			p.Checks = append(p.Checks, EnvCheck{Label: "Process", Status: "muted", Detail: "not running (isolated copy launches automatically for setup)"})
		}

		lldbBin, lerr := qqkeyextract.LLDB(ctx)
		if lerr == nil && lldbBin != "" {
			p.Checks = append(p.Checks, EnvCheck{Label: "Debugger", Status: "ok", Detail: "Xcode Command Line Tools lldb ready"})
		} else {
			detail := "lldb not ready; run `xcode-select --install`"
			if lerr != nil {
				detail = oneLine(lerr.Error())
			}
			p.Checks = append(p.Checks, EnvCheck{Label: "Debugger", Status: "error", Detail: detail})
		}

		compatOK := true
		for _, c := range p.Checks {
			if c.Label == "Compatibility" && c.Status == "error" {
				compatOK = false
			}
		}
		p.CanSetup = p.Installed && lerr == nil && compatOK
	}

	drv, _ := source.Get("qq")
	p.Accounts = collectPlatformAccounts(v, drv, "qq", statsByRef)
	p.Summary = summarizePlatform(p)
	return p
}

func collectPlatformAccounts(v *vault.Vault, drv source.Driver, platform string, statsByRef map[string]vault.SourceStat) []AccountStatus {
	var out []AccountStatus
	seen := map[string]bool{}

	if drv != nil {
		localAccts, err := drv.Discover()
		if err == nil {
			multi := len(localAccts) > 1
			for _, a := range localAccts {
				ref := platform + ":" + a.ID
				seen[ref] = true
				st := AccountStatus{
					Platform:  platform,
					ID:        a.ID,
					Self:      a.Self,
					OnDisk:    true,
					SetupHint: shortKeyHint(drv.KeyHint(a, multi)),
				}
				if vs, ok := statsByRef[ref]; ok {
					st.InVault = true
					st.SourceID = vs.ID
					st.Chats = vs.Chats
					st.Messages = vs.Messages
					st.LastRun = vs.LastRun
					if st.Self == "" {
						st.Self = vs.Self
					}
				}
				if lerr := drv.CheckLayout(a); lerr != nil {
					st.Status = "warn"
					st.StateLabel = "no local DB"
					st.Issue = oneLine(lerr.Error())
				} else if v != nil && drv.HasKeys(v, a) {
					st.Configured = true
					cov, cerr := drv.CheckKeys(v, a)
					if cerr != nil {
						st.Status = "error"
						st.StateLabel = "key check failed"
						st.Issue = oneLine(cerr.Error())
					} else {
						for _, db := range cov.Opened {
							if drv.EssentialDB(db) {
								st.ReadyDBs++
								st.TotalDBs++
							}
						}
						var missEss []string
						for _, db := range cov.Missing {
							if drv.EssentialDB(db) {
								st.TotalDBs++
								missEss = append(missEss, db)
							} else {
								st.OptionalSkipped++
							}
						}
						switch {
						case len(missEss) > 0:
							st.Status = "warn"
							st.StateLabel = fmt.Sprintf("incomplete (%d/%d DBs)", st.ReadyDBs, st.TotalDBs)
							st.Issue = "missing key for " + strings.Join(missEss, ", ")
						case st.TotalDBs > 0:
							st.Status = "ok"
							st.StateLabel = fmt.Sprintf("ready (%d/%d DBs)", st.ReadyDBs, st.TotalDBs)
						default:
							st.Status = "ok"
							st.StateLabel = "ready"
						}
					}
				} else {
					st.Status = "warn"
					st.StateLabel = "not set up"
				}
				out = append(out, st)
			}
		}
	}

	// Append vault-only accounts (archived on another Mac or after uninstall).
	for ref, vs := range statsByRef {
		if or(vs.Platform, "wechat") != platform || seen[ref] {
			continue
		}
		out = append(out, AccountStatus{
			Platform:   platform,
			ID:         vs.Account,
			Self:       vs.Self,
			SourceID:   vs.ID,
			InVault:    true,
			OnDisk:     false,
			Chats:      vs.Chats,
			Messages:   vs.Messages,
			LastRun:    vs.LastRun,
			Status:     "muted",
			StateLabel: "not on this Mac",
		})
	}
	return out
}

func summarizePlatform(p PlatformOverview) string {
	if !p.Installed && len(p.Accounts) == 0 {
		return "not installed"
	}
	ready, local := 0, 0
	for _, a := range p.Accounts {
		if a.OnDisk {
			local++
			if a.Configured && a.Status == "ok" {
				ready++
			}
		}
	}
	switch {
	case local == 0 && len(p.Accounts) > 0:
		return fmt.Sprintf("%d archived in vault", len(p.Accounts))
	case local == 0:
		return "installed · no local account data yet"
	case ready == local:
		return fmt.Sprintf("%d/%d account%s ready", ready, local, plural(local))
	case ready > 0:
		return fmt.Sprintf("%d/%d ready · %d need setup", ready, local, local-ready)
	default:
		return fmt.Sprintf("%d account%s found · needs one-time setup", local, plural(local))
	}
}

// readAppBundleVersion reads CFBundleShortVersionString and CFBundleVersion
// from a macOS .app bundle's Contents/Info.plist.
func readAppBundleVersion(ctx context.Context, appPath string) (short, build string) {
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	if _, err := os.Stat(plist); err != nil {
		return "", ""
	}
	if plutil, err := exec.LookPath("plutil"); err == nil {
		if out, err := exec.CommandContext(ctx, plutil, "-convert", "json", "-o", "-", plist).Output(); err == nil {
			var parsed struct {
				Short string `json:"CFBundleShortVersionString"`
				Build string `json:"CFBundleVersion"`
			}
			if json.Unmarshal(out, &parsed) == nil {
				return strings.TrimSpace(parsed.Short), strings.TrimSpace(parsed.Build)
			}
		}
	}
	raw, err := os.ReadFile(plist)
	if err != nil {
		return "", ""
	}
	return parseXMLPlistVersion(string(raw))
}

var (
	plistShortRe = regexp.MustCompile(`<key>\s*CFBundleShortVersionString\s*</key>\s*<string>([^<]+)</string>`)
	plistBuildRe = regexp.MustCompile(`<key>\s*CFBundleVersion\s*</key>\s*<string>([^<]+)</string>`)
)

func parseXMLPlistVersion(xml string) (short, build string) {
	if m := plistShortRe.FindStringSubmatch(xml); len(m) == 2 {
		short = strings.TrimSpace(m[1])
	}
	if m := plistBuildRe.FindStringSubmatch(xml); len(m) == 2 {
		build = strings.TrimSpace(m[1])
	}
	return short, build
}

// launchPlatformSetup suspends the TUI cleanly using Bubble Tea's tea.Exec,
// runs the real interactive terminal key-reading flow for platform/accountID,
// waits for the user to press Enter after reading the outcome, and resumes the
// TUI with setupFinishedMsg.
func launchPlatformSetup(app *App, platform, accountID string) tea.Cmd {
	if app == nil || !app.StdinTTY {
		return func() tea.Msg {
			return setupFinishedMsg{
				Platform:  platform,
				AccountID: accountID,
				Err:       errors.New("interactive setup needs a terminal; run `chatvault keys extract` in Terminal"),
			}
		}
	}
	execCmd := &tuiSetupExec{app: app, platform: platform, accountID: accountID}
	return tea.Exec(execCmd, func(err error) tea.Msg {
		return setupFinishedMsg{Platform: platform, AccountID: accountID, Err: err}
	})
}

type tuiSetupExec struct {
	app       *App
	platform  string
	accountID string
	in        io.Reader
	out       io.Writer
	errOut    io.Writer
}

func (c *tuiSetupExec) SetStdin(r io.Reader)  { c.in = r }
func (c *tuiSetupExec) SetStdout(w io.Writer) { c.out = w }
func (c *tuiSetupExec) SetStderr(w io.Writer) { c.errOut = w }

func (c *tuiSetupExec) Run() error {
	in, out, errOut := c.in, c.out, c.errOut
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}

	child := &App{
		In:        in,
		Out:       out,
		Err:       errOut,
		StdinTTY:  true,
		StdoutTTY: true,
		StderrTTY: true,
		Identity:  c.app.Identity,
		VaultDir:  c.app.VaultDir,
	}

	label := "WeChat"
	if c.platform == "qq" {
		label = "QQ (NTQQ)"
	}
	fmt.Fprintf(out, "\n═══ chatvault · %s setup", label)
	if c.accountID != "" {
		fmt.Fprintf(out, " (%s)", c.accountID)
	}
	fmt.Fprintln(out, " ═══")
	fmt.Fprintln(out)

	runCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	var err error
	switch c.platform {
	case "qq":
		err = child.extractQQKeys(runCtx, c.accountID, 180, 0)
	case "wechat":
		err = child.extractKeys(runCtx, c.accountID, 180, false, 0, false)
	default:
		err = fmt.Errorf("unsupported platform %q", c.platform)
	}
	stop()

	fmt.Fprintln(out)
	if err != nil {
		fmt.Fprintf(errOut, "Setup did not finish: %v\n", err)
	} else {
		fmt.Fprintln(out, "Setup complete.")
	}
	fmt.Fprint(out, "Press Enter to return to chatvault… ")
	_, _ = bufio.NewReader(in).ReadString('\n')
	return err
}

// inspectHelperTools reports the external helper directories under
// ~/Library/Application Support/chatvault/tools/ so the Storage screen can
// explain and clean them transparently.
func inspectHelperTools() []StorageEntry {
	wxTools, err := wxkeyextract.ToolsDir()
	if err != nil {
		return nil
	}
	qqTools, _ := qqkeyextract.ToolsDir()
	return inspectHelperToolsAt(wxTools, qqTools)
}

func inspectHelperToolsAt(wxTools, qqTools string) []StorageEntry {
	var out []StorageEntry

	if qqTools != "" {
		b, n := pathUsageNoFollow(qqTools)
		out = append(out, StorageEntry{
			ID:          "tool:qq",
			Group:       StorageTools,
			Label:       "QQ temporary debug copy",
			Path:        tilde(qqTools),
			Bytes:       b,
			Files:       n,
			Cleanable:   b > 0 || n > 0,
			SafeAuto:    true,
			AutoCleaned: true,
			Summary:     "Temporary copy-on-write clone of QQ.app used only during one-time QQ key setup.",
			Impact:      "Auto-deleted after successful QQ setup. If an interrupted run left it behind, deleting it is safe; it takes ~2s to recreate if needed again.",
		})
	}

	if wxTools != "" {
		venvPath := filepath.Join(wxTools, "venv")
		scriptPath := filepath.Join(wxTools, "extract_key.py")
		b1, n1 := pathUsageNoFollow(venvPath)
		b2, n2 := pathUsageNoFollow(scriptPath)
		b, n := b1+b2, n1+n2
		out = append(out, StorageEntry{
			ID:        "tool:wechat-helper",
			Group:     StorageTools,
			Label:     "WeChat key helper",
			Path:      tilde(venvPath),
			Bytes:     b,
			Files:     n,
			Cleanable: b > 0 || n > 0,
			SafeAuto:  false,
			Summary:   "Private Python virtual environment used when reading WeChat database keys.",
			Impact:    "Safe to delete once your WeChat keys are saved in the vault. Re-downloaded (~40 MB) automatically if you ever re-run WeChat key setup.",
		})
	}
	return out
}

func removeHelperTool(id string) CleanResult {
	wxTools, err := wxkeyextract.ToolsDir()
	if err != nil {
		return CleanResult{ID: id, Err: err}
	}
	qqTools, _ := qqkeyextract.ToolsDir()
	return removeHelperToolAt(id, wxTools, qqTools)
}

func removeHelperToolAt(id, wxTools, qqTools string) CleanResult {
	switch id {
	case "tool:qq":
		res := CleanResult{ID: id, Label: "QQ temporary debug copy"}
		if qqTools == "" {
			return res
		}
		res.Bytes, res.Files = pathUsageNoFollow(qqTools)
		if res.Bytes == 0 && res.Files == 0 {
			return res
		}
		if err := qqkeyextract.RemoveIsolatedApp(qqTools); err != nil {
			res.Err = err
			return res
		}
		if wxTools != "" {
			_ = os.Remove(wxTools) // remove parent only if empty
		}
		res.Note = "recreated automatically (~2s) if you ever re-run QQ setup"
		return res

	case "tool:wechat-helper":
		res := CleanResult{ID: id, Label: "WeChat key helper"}
		if wxTools == "" {
			return res
		}
		targets := []string{
			filepath.Join(wxTools, "venv"),
			filepath.Join(wxTools, "extract_key.py"),
		}
		for _, p := range targets {
			b, n := pathUsageNoFollow(p)
			res.Bytes += b
			res.Files += n
		}
		if res.Bytes == 0 && res.Files == 0 {
			return res
		}
		var errs []error
		for _, p := range targets {
			if st, err := os.Lstat(p); err == nil {
				if st.Mode()&fs.ModeSymlink != 0 {
					errs = append(errs, fmt.Errorf("%s is a symlink; left untouched", tilde(p)))
					continue
				}
				if rerr := os.RemoveAll(p); rerr != nil {
					errs = append(errs, rerr)
				}
			}
		}
		_ = os.Remove(wxTools) // remove parent only if empty
		res.Err = errors.Join(errs...)
		res.Note = "re-downloaded automatically if you ever re-run WeChat key setup"
		return res

	default:
		return CleanResult{ID: id, Err: fmt.Errorf("unknown tool storage entry %q", id)}
	}
}
