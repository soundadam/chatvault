package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	tea "charm.land/bubbletea/v2"

	"github.com/soundadam/chatvault/internal/tui"
)

// runPlatformSetup is the interactive screen's tui.Config.RunSetup. It
// suspends the screen with tea.Exec, runs the same terminal flow as
// `chatvault keys extract` for platform/accountID, waits for the user to
// press Enter after reading the outcome, and resumes the screen with
// tui.SetupFinishedMsg.
func (app *App) runPlatformSetup(ctx context.Context, platform, accountID string) tea.Cmd {
	run := &setupExec{app: app, platform: platform, accountID: accountID, lang: tui.LangFromContext(ctx)}
	return tea.Exec(run, func(err error) tea.Msg {
		return tui.SetupFinishedMsg{Platform: platform, AccountID: accountID, Err: err}
	})
}

// setupExec is the tea.ExecCommand behind runPlatformSetup.
type setupExec struct {
	app       *App
	platform  string
	accountID string
	lang      string
	in        io.Reader
	out       io.Writer
	errOut    io.Writer
}

func (c *setupExec) SetStdin(r io.Reader)  { c.in = r }
func (c *setupExec) SetStdout(w io.Writer) { c.out = w }
func (c *setupExec) SetStderr(w io.Writer) { c.errOut = w }

func (c *setupExec) Run() error {
	zh := c.lang == tui.UILangZH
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

	label := setupText(zh, "WeChat", "微信")
	if c.platform == "qq" {
		label = "QQ (NTQQ)"
	}
	fmt.Fprintf(out, setupText(zh, "\n═══ chatvault · %s setup", "\n═══ chatvault · %s 配置"), label)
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
		err = fmt.Errorf(setupText(zh, "unsupported platform %q", "不支持的平台 %q"), c.platform)
	}
	stop()

	fmt.Fprintln(out)
	if err != nil {
		fmt.Fprintf(errOut, setupText(zh, "Setup did not finish: %v\n", "配置未完成：%v\n"), err)
	} else {
		fmt.Fprintln(out, setupText(zh, "Setup complete.", "配置已完成。"))
	}
	fmt.Fprint(out, setupText(zh, "Press Enter to return to chatvault… ", "按回车键返回 chatvault… "))
	_, _ = bufio.NewReader(in).ReadString('\n')
	return err
}

// setupText is the copy in the screen's language.
func setupText(zh bool, en, cn string) string {
	if zh {
		return cn
	}
	return en
}
