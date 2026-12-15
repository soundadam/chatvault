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

func probeText(zh bool, en, cn string) string {
	if zh {
		return cn
	}
	return en
}

func probeVersionText(p PlatformOverview, zh bool) string {
	switch {
	case !p.Installed:
		return probeText(zh, "not installed", "未安装")
	case p.AppVersion != "" && p.AppBuild != "" && p.AppBuild != p.AppVersion:
		return "v" + p.AppVersion + " (" + p.AppBuild + ")"
	case p.AppVersion != "":
		return "v" + p.AppVersion
	case p.AppBuild != "":
		return probeText(zh, "build ", "构建 ") + p.AppBuild
	default:
		return probeText(zh, "installed", "已安装")
	}
}

func probeWeChatPlatform(ctx context.Context, v *vault.Vault, statsByRef map[string]vault.SourceStat) PlatformOverview {
	zh := uiLangFromContext(ctx) == UILangZH
	p := PlatformOverview{
		Platform:    "wechat",
		DisplayName: probeText(zh, "WeChat", "微信"),
		SetupLabel:  probeText(zh, "Read WeChat keys", "读取微信密钥"),
		Steps: []string{
			probeText(zh,
				"Keep WeChat open and signed in to the account you want to archive.",
				"保持微信打开，并登录你想要归档的账号。",
			),
			probeText(zh,
				"On first run, chatvault creates a private helper environment and (if needed) prepares WeChat.app once; reinstalling WeChat restores Apple's signature.",
				"首次运行时，chatvault 会创建独立的辅助环境，并在需要时对 WeChat.app 做一次性准备；重装微信即可恢复官方签名。",
			),
			probeText(zh,
				"Reads the account's database keys (asks for your macOS password via sudo); click a few chats and Contacts until essential databases are covered.",
				"读取该账号的数据库密钥（需通过 sudo 输入 macOS 密码）；在微信里点开几个聊天和通讯录，直到核心数据库全部覆盖。",
			),
			probeText(zh,
				"Keys are saved inside the vault (0600). All daily syncs are read-only and never need sudo again.",
				"密钥会保存在归档库内（权限 0600）。之后每次日常同步均为只读操作，不再需要 sudo。",
			),
		},
		ReconfigureNote: probeText(zh,
			"Re-run if WeChat creates a new message shard, you add another account, or essential databases show incomplete coverage.",
			"如果微信新增了消息分库、你添加了新账号，或核心数据库显示覆盖不完整，可以随时重新运行。",
		),
	}

	if runtime.GOOS != "darwin" {
		p.Checks = append(p.Checks, EnvCheck{
			Label:  probeText(zh, "Platform", "运行平台"),
			Status: "warn",
			Detail: probeText(zh,
				"macOS only for automatic key reading; use `chatvault keys import` elsewhere",
				"自动读取密钥仅支持 macOS；其他系统请使用 `chatvault keys import`",
			),
		})
	} else {
		if appPath, err := wxkeyextract.App(); err == nil {
			p.Installed = true
			p.AppPath = appPath
			p.AppVersion, p.AppBuild = readAppBundleVersion(ctx, appPath)
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "App version", "应用版本"),
				Status: "ok",
				Detail: probeVersionText(p, zh) + " · " + appPath,
			})
			if dbg, derr := wxkeyextract.Debuggable(ctx, appPath); derr == nil {
				if dbg {
					p.Checks = append(p.Checks, EnvCheck{
						Label:  probeText(zh, "App status", "应用状态"),
						Status: "ok",
						Detail: probeText(zh, "prepared for key reading", "已就绪，可直接读取密钥"),
					})
				} else {
					p.Checks = append(p.Checks, EnvCheck{
						Label:  probeText(zh, "App status", "应用状态"),
						Status: "warn",
						Detail: probeText(zh,
							"will ask to prepare WeChat.app once before reading keys",
							"首次读取密钥前会提示对 WeChat.app 做一次性准备",
						),
					})
				}
			}
		} else {
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "App version", "应用版本"),
				Status: "muted",
				Detail: probeText(zh, "WeChat.app not found in /Applications", "在 /Applications 中未找到 WeChat.app"),
			})
		}

		if pids, err := wxkeyextract.PIDs(); err == nil && len(pids) > 0 {
			p.Running = true
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Process", "运行进程"),
				Status: "ok",
				Detail: fmt.Sprintf(probeText(zh, "running (PID %d)", "运行中（PID %d）"), pids[0]),
			})
		} else if p.Installed {
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Process", "运行进程"),
				Status: "warn",
				Detail: probeText(zh,
					"not running — open WeChat and sign in before reading keys",
					"未运行 — 读取密钥前请先打开微信并登录",
				),
			})
		}

		_, sudoErr := exec.LookPath("sudo")
		hasSudo := sudoErr == nil
		_, pyErr := wxkeyextract.Python(ctx)
		switch {
		case hasSudo && pyErr == nil:
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Tools", "依赖工具"),
				Status: "ok",
				Detail: probeText(zh, "Python 3.8+ and sudo ready", "Python 3.8+ 与 sudo 已就绪"),
			})
		case !hasSudo:
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Tools", "依赖工具"),
				Status: "error",
				Detail: probeText(zh, "sudo not found", "未找到 sudo"),
			})
		default:
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Tools", "依赖工具"),
				Status: "error",
				Detail: pyErr.Error(),
			})
		}
		p.CanSetup = p.Installed && hasSudo && pyErr == nil
	}

	drv, _ := source.Get("wechat")
	p.Accounts = collectPlatformAccounts(zh, v, drv, "wechat", statsByRef)
	p.Summary = summarizePlatform(p, zh)
	return p
}

func probeQQPlatform(ctx context.Context, v *vault.Vault, statsByRef map[string]vault.SourceStat) PlatformOverview {
	zh := uiLangFromContext(ctx) == UILangZH
	p := PlatformOverview{
		Platform:    "qq",
		DisplayName: "QQ (NTQQ)",
		SetupLabel:  probeText(zh, "Read QQ keys", "读取 QQ 密钥"),
		Steps: []string{
			probeText(zh,
				"No sudo, no SIP changes, and /Applications/QQ.app is never modified.",
				"无需 sudo、无需改动 SIP，也不会修改 /Applications/QQ.app。",
			),
			probeText(zh,
				"chatvault creates a temporary APFS copy-on-write clone of QQ.app and borrows two files (login.db & nt_msg.db) for a few seconds — never your media library.",
				"chatvault 会创建 QQ.app 的 APFS 写时复制临时副本，并仅在几秒内借用 login.db 与 nt_msg.db 两个文件——绝不碰你的媒体目录。",
			),
			probeText(zh,
				"Sign in to the target QQ account in the window that opens (your regular QQ may briefly sign out once). Capture stops automatically once nt_msg.db unlocks.",
				"在弹出的窗口中登录目标 QQ 账号（原 QQ 可能会短暂下线一次）。一旦 nt_msg.db 解锁，采集会自动停止。",
			),
			probeText(zh,
				"The temporary QQ closes and its clone & staging files are auto-cleaned. Every future sync reads your real QQ container read-only.",
				"临时 QQ 会自动关闭，副本与暂存文件同步自动清理。之后每次同步都会只读读取你原本的 QQ 数据目录。",
			),
		},
		ReconfigureNote: probeText(zh,
			"Re-run only if you add another QQ account or cleanly reinstall QQ with a newly encrypted database.",
			"仅当你添加新的 QQ 账号，或彻底重装 QQ 生成了新的加密数据库时才需要重新运行。",
		),
	}

	if runtime.GOOS != "darwin" {
		p.Checks = append(p.Checks, EnvCheck{
			Label:  probeText(zh, "Platform", "运行平台"),
			Status: "warn",
			Detail: probeText(zh,
				"macOS only for automatic key reading; use `chatvault keys import --platform qq` elsewhere",
				"自动读取密钥仅支持 macOS；其他系统请使用 `chatvault keys import --platform qq`",
			),
		})
	} else {
		compatOK := true
		if appPath, err := qqkeyextract.App(); err == nil {
			p.Installed = true
			p.AppPath = appPath
			p.AppVersion, p.AppBuild = readAppBundleVersion(ctx, appPath)
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "App version", "应用版本"),
				Status: "ok",
				Detail: probeVersionText(p, zh) + " · " + appPath,
			})

			if offs, oerr := qqkeyextract.FindWrapperNodes(appPath, qq.Root()); oerr == nil && len(offs) > 0 {
				p.Checks = append(p.Checks, EnvCheck{
					Label:  probeText(zh, "Compatibility", "版本兼容"),
					Status: "ok",
					Detail: fmt.Sprintf(probeText(zh, "NTQQ binary verified (%d wrapper.node ready)", "NTQQ 二进制已验证（检测到 %d 个 wrapper.node）"), len(offs)),
				})
			} else {
				compatOK = false
				detail := probeText(zh, "wrapper.node symbol check failed", "wrapper.node 符号检查未通过")
				if oerr != nil {
					detail = oneLine(oerr.Error())
				}
				p.Checks = append(p.Checks, EnvCheck{
					Label:  probeText(zh, "Compatibility", "版本兼容"),
					Status: "error",
					Detail: detail,
				})
			}
		} else {
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "App version", "应用版本"),
				Status: "muted",
				Detail: probeText(zh, "QQ.app not found in /Applications", "在 /Applications 中未找到 QQ.app"),
			})
		}

		if pids, err := qqkeyextract.PIDs(); err == nil && len(pids) > 0 {
			p.Running = true
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Process", "运行进程"),
				Status: "ok",
				Detail: fmt.Sprintf(probeText(zh, "running (PID %d; isolated copy used during setup)", "运行中（PID %d；配置时使用隔离副本）"), pids[0]),
			})
		} else if p.Installed {
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Process", "运行进程"),
				Status: "muted",
				Detail: probeText(zh,
					"not running (isolated copy launches automatically for setup)",
					"未运行（配置时会自动启动隔离副本）",
				),
			})
		}

		lldbBin, lerr := qqkeyextract.LLDB(ctx)
		if lerr == nil && lldbBin != "" {
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Debugger", "调试工具"),
				Status: "ok",
				Detail: probeText(zh, "Xcode Command Line Tools lldb ready", "Xcode 命令行工具 lldb 已就绪"),
			})
		} else {
			detail := probeText(zh, "lldb not ready; run `xcode-select --install`", "lldb 未就绪；请运行 `xcode-select --install`")
			if lerr != nil {
				detail = oneLine(lerr.Error())
			}
			p.Checks = append(p.Checks, EnvCheck{
				Label:  probeText(zh, "Debugger", "调试工具"),
				Status: "error",
				Detail: detail,
			})
		}

		p.CanSetup = p.Installed && lerr == nil && compatOK
	}

	drv, _ := source.Get("qq")
	p.Accounts = collectPlatformAccounts(zh, v, drv, "qq", statsByRef)
	p.Summary = summarizePlatform(p, zh)
	return p
}

func collectPlatformAccounts(zh bool, v *vault.Vault, drv source.Driver, platform string, statsByRef map[string]vault.SourceStat) []AccountStatus {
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
					st.StateLabel = probeText(zh, "no local DB", "缺少本地数据库")
					st.Issue = oneLine(lerr.Error())
				} else if v != nil && drv.HasKeys(v, a) {
					st.Configured = true
					cov, cerr := drv.CheckKeys(v, a)
					if cerr != nil {
						st.Status = "error"
						st.StateLabel = probeText(zh, "key check failed", "密钥校验失败")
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
							st.StateLabel = fmt.Sprintf(probeText(zh, "incomplete (%d/%d DBs)", "覆盖不完整（%d/%d 个库）"), st.ReadyDBs, st.TotalDBs)
							st.Issue = probeText(zh, "missing key for ", "缺少以下数据库的密钥：") + strings.Join(missEss, ", ")
						case st.TotalDBs > 0:
							st.Status = "ok"
							st.StateLabel = fmt.Sprintf(probeText(zh, "ready (%d/%d DBs)", "已就绪（%d/%d 个库）"), st.ReadyDBs, st.TotalDBs)
						default:
							st.Status = "ok"
							st.StateLabel = probeText(zh, "ready", "已就绪")
						}
					}
				} else {
					st.Status = "warn"
					st.StateLabel = probeText(zh, "not set up", "未配置")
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
			StateLabel: probeText(zh, "not on this Mac", "仅在库中（本机未找到）"),
		})
	}
	return out
}

func summarizePlatform(p PlatformOverview, zh bool) string {
	if !p.Installed && len(p.Accounts) == 0 {
		return probeText(zh, "not installed", "未安装")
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
		if zh {
			return fmt.Sprintf("库中已归档 %d 个账号", len(p.Accounts))
		}
		return fmt.Sprintf("%d archived in vault", len(p.Accounts))
	case local == 0:
		return probeText(zh, "installed · no local account data yet", "已安装 · 尚未发现本地账号数据")
	case ready == local:
		if zh {
			return fmt.Sprintf("%d/%d 个账号已就绪", ready, local)
		}
		return fmt.Sprintf("%d/%d account%s ready", ready, local, plural(local))
	case ready > 0:
		if zh {
			return fmt.Sprintf("%d/%d 已就绪 · %d 个待配置", ready, local, local-ready)
		}
		return fmt.Sprintf("%d/%d ready · %d need setup", ready, local, local-ready)
	default:
		if zh {
			return fmt.Sprintf("发现 %d 个账号 · 需完成一次性配置", local)
		}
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
func launchPlatformSetup(ctx context.Context, app *App, platform, accountID string) tea.Cmd {
	lang := uiLangFromContext(ctx)
	zh := lang == UILangZH
	if app == nil || !app.StdinTTY {
		return func() tea.Msg {
			return setupFinishedMsg{
				Platform:  platform,
				AccountID: accountID,
				Err: errors.New(probeText(zh,
					"interactive setup needs a terminal; run `chatvault keys extract` in Terminal",
					"交互式配置需要在终端中运行；请在「终端」里执行 `chatvault keys extract`",
				)),
			}
		}
	}
	execCmd := &tuiSetupExec{app: app, platform: platform, accountID: accountID, lang: lang}
	return tea.Exec(execCmd, func(err error) tea.Msg {
		return setupFinishedMsg{Platform: platform, AccountID: accountID, Err: err}
	})
}

type tuiSetupExec struct {
	app       *App
	platform  string
	accountID string
	lang      string
	in        io.Reader
	out       io.Writer
	errOut    io.Writer
}

func (c *tuiSetupExec) SetStdin(r io.Reader)  { c.in = r }
func (c *tuiSetupExec) SetStdout(w io.Writer) { c.out = w }
func (c *tuiSetupExec) SetStderr(w io.Writer) { c.errOut = w }

func (c *tuiSetupExec) Run() error {
	zh := c.lang == UILangZH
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

	label := probeText(zh, "WeChat", "微信")
	if c.platform == "qq" {
		label = "QQ (NTQQ)"
	}
	fmt.Fprintf(out, probeText(zh, "\n═══ chatvault · %s setup", "\n═══ chatvault · %s 配置"), label)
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
		err = fmt.Errorf(probeText(zh, "unsupported platform %q", "不支持的平台 %q"), c.platform)
	}
	stop()

	fmt.Fprintln(out)
	if err != nil {
		fmt.Fprintf(errOut, probeText(zh, "Setup did not finish: %v\n", "配置未完成：%v\n"), err)
	} else {
		fmt.Fprintln(out, probeText(zh, "Setup complete.", "配置已完成。"))
	}
	fmt.Fprint(out, probeText(zh, "Press Enter to return to chatvault… ", "按回车键返回 chatvault… "))
	_, _ = bufio.NewReader(in).ReadString('\n')
	return err
}

// inspectHelperTools reports the external helper directories under
// ~/Library/Application Support/chatvault/tools/ so the Storage screen can
// explain and clean them transparently.
func inspectHelperTools(ctx context.Context) []StorageEntry {
	wxTools, err := wxkeyextract.ToolsDir()
	if err != nil {
		return nil
	}
	qqTools, _ := qqkeyextract.ToolsDir()
	return inspectHelperToolsAt(uiLangFromContext(ctx) == UILangZH, wxTools, qqTools)
}

func inspectHelperToolsAt(zh bool, wxTools, qqTools string) []StorageEntry {
	var out []StorageEntry

	if qqTools != "" {
		b, n := pathUsageNoFollow(qqTools)
		out = append(out, StorageEntry{
			ID:          "tool:qq",
			Group:       StorageTools,
			Label:       probeText(zh, "QQ temporary debug copy", "QQ 临时调试副本"),
			Path:        tilde(qqTools),
			Bytes:       b,
			Files:       n,
			Cleanable:   b > 0 || n > 0,
			SafeAuto:    true,
			AutoCleaned: true,
			Summary: probeText(zh,
				"Temporary copy-on-write clone of QQ.app used only during one-time QQ key setup.",
				"仅在一次性读取 QQ 密钥时创建的 QQ.app 写时复制临时副本。",
			),
			Impact: probeText(zh,
				"Auto-deleted after successful QQ setup. If an interrupted run left it behind, deleting it is safe; it takes ~2s to recreate if needed again.",
				"QQ 配置成功后会自动删除。如因中断残留，可安全删除；后续如需再次使用约 2 秒即可重建。",
			),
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
			Label:     probeText(zh, "WeChat key helper", "微信密钥读取助手"),
			Path:      tilde(venvPath),
			Bytes:     b,
			Files:     n,
			Cleanable: b > 0 || n > 0,
			SafeAuto:  false,
			Summary: probeText(zh,
				"Private Python virtual environment used when reading WeChat database keys.",
				"读取微信数据库密钥时使用的独立 Python 虚拟环境。",
			),
			Impact: probeText(zh,
				"Safe to delete once your WeChat keys are saved in the vault. Re-downloaded (~40 MB) automatically if you ever re-run WeChat key setup.",
				"微信密钥已保存入库后即可安全删除。以后如再次运行微信配置，会自动重新准备（约 40 MB）。",
			),
		})
	}
	return out
}

func removeHelperTool(ctx context.Context, id string) CleanResult {
	wxTools, err := wxkeyextract.ToolsDir()
	if err != nil {
		return CleanResult{ID: id, Err: err}
	}
	qqTools, _ := qqkeyextract.ToolsDir()
	return removeHelperToolAt(uiLangFromContext(ctx) == UILangZH, id, wxTools, qqTools)
}

func removeHelperToolAt(zh bool, id, wxTools, qqTools string) CleanResult {
	switch id {
	case "tool:qq":
		res := CleanResult{ID: id, Label: probeText(zh, "QQ temporary debug copy", "QQ 临时调试副本")}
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
		res.Note = probeText(zh,
			"recreated automatically (~2s) if you ever re-run QQ setup",
			"之后如再次运行 QQ 配置，会自动重建（约 2 秒）",
		)
		return res

	case "tool:wechat-helper":
		res := CleanResult{ID: id, Label: probeText(zh, "WeChat key helper", "微信密钥读取助手")}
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
					errs = append(errs, fmt.Errorf(probeText(zh, "%s is a symlink; left untouched", "%s 是符号链接，已跳过"), tilde(p)))
					continue
				}
				if rerr := os.RemoveAll(p); rerr != nil {
					errs = append(errs, rerr)
				}
			}
		}
		_ = os.Remove(wxTools) // remove parent only if empty
		res.Err = errors.Join(errs...)
		res.Note = probeText(zh,
			"re-downloaded automatically if you ever re-run WeChat key setup",
			"之后如再次运行微信配置，会自动重新准备",
		)
		return res

	default:
		return CleanResult{ID: id, Err: fmt.Errorf(probeText(zh, "unknown tool storage entry %q", "未知的辅助工具存储项 %q"), id)}
	}
}
