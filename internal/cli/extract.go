package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/qq"
	qqkeyextract "github.com/soundadam/chatvault/internal/qq/keyextract"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/view"
	"github.com/soundadam/chatvault/internal/wechat"
	"github.com/soundadam/chatvault/internal/wechat/keyextract"
)

func (app *App) newKeysExtractCommand() *cobra.Command {
	var (
		platform string
		account  string
		wait     int
		resign   bool
		pid      int
		allDBs   bool
	)
	cmd := &cobra.Command{
		Use:   "extract",
		Short: "Read the account's database keys on this Mac",
		Long: `Reads the account's database keys and stores them in the vault. macOS only;
run it in a terminal.

For WeChat (--platform wechat, default): prepares a private helper environment
on first run and captures keys from the running WeChat process. Capture stops
shortly after essential databases are keyed, or on Ctrl-C.

For QQ (--platform qq): creates an isolated copy-on-write clone of QQ.app (the
installed /Applications/QQ.app is never modified, and neither sudo nor SIP
changes are needed), launches it under macOS lldb, and stops automatically as
soon as nt_msg.db is unlocked after you log in.`,
		Example: `  chatvault keys extract
  chatvault keys extract --account wxid_abc_1a2b
  chatvault keys extract --platform qq
  chatvault keys extract --platform qq --account nt_qq_1a2b3c4d`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p := strings.ToLower(strings.TrimSpace(platform))
			acct := account
			if rp, ra := source.ParseRef(acct); rp != "" {
				if p != "" && p != rp {
					return fmt.Errorf("conflicting --platform %q and --account %q", platform, account)
				}
				p, acct = rp, ra
			}
			if p == "" {
				var err error
				p, err = app.resolveExtractPlatform(wechat.Root(), qq.Root(), acct)
				if err != nil {
					return err
				}
			}
			switch p {
			case "wechat":
				return app.extractKeys(cmd.Context(), acct, wait, resign, pid, allDBs)
			case "qq":
				return app.extractQQKeys(cmd.Context(), acct, wait, pid)
			default:
				return fmt.Errorf("unsupported --platform %q (supported: wechat, qq)", platform)
			}
		},
	}
	cmd.Flags().StringVar(&platform, "platform", "", "platform: wechat (default), qq")
	cmd.Flags().StringVar(&account, "account", "", "account directory, username, or <platform>:<account>")
	cmd.Flags().IntVar(&wait, "wait", 180, "maximum seconds to keep reading")
	cmd.Flags().BoolVar(&resign, "resign", false, "WeChat: prepare the app without asking first (quit and reopen it afterwards)")
	cmd.Flags().IntVar(&pid, "pid", 0, "specific process ID to attach to (WeChat: multi-instance; QQ: attach to a debuggable PID instead of launching an isolated copy)")
	cmd.Flags().BoolVar(&allDBs, "all-dbs", false, "WeChat: keep reading for auxiliary databases too instead of stopping once essential DBs are keyed")
	return cmd
}

// extractKeys reads the account's database keys, then imports them the way
// `keys import` does.
func (app *App) extractKeys(ctx context.Context, account string, wait int, resign bool, targetPID int, allDBs bool) error {
	if runtime.GOOS != "darwin" {
		return errors.New("`keys extract` works on macOS only")
	}
	if wait < 10 || wait > 900 {
		return errors.New("--wait must be between 10 and 900 seconds")
	}
	if !app.StdinTTY {
		return errors.New("`keys extract` needs a terminal; run it in Terminal")
	}
	if _, err := exec.LookPath("sudo"); err != nil {
		return errors.New("sudo not found")
	}
	acct, detectedPID, err := app.resolveExtractAccount(ctx, wechat.Root(), account, keyextract.ActiveAccountPIDs)
	if err != nil {
		return err
	}
	if err := acct.CheckLayout(); err != nil {
		return err
	}
	if targetPID == 0 {
		targetPID = detectedPID
	}
	pid, err := keyextract.PID()
	if err != nil {
		return fmt.Errorf("%w; open WeChat, log in, and run this again", err)
	}
	if targetPID == 0 {
		targetPID = pid
	}
	appPath, err := keyextract.App()
	if err != nil {
		return err
	}
	debuggable, err := keyextract.Debuggable(ctx, appPath)
	if err != nil {
		return err
	}
	if !debuggable {
		fmt.Fprintln(app.Out, "WeChat needs to be prepared before chatvault can read its databases.")
		fmt.Fprintf(app.Out, "chatvault can prepare %s now. That changes the app; reinstalling WeChat\n", appPath)
		fmt.Fprintln(app.Out, "restores Apple's signature. WeChat has to be quit and reopened afterwards.")
		if !resign && !app.confirm("Prepare WeChat now?") {
			return errors.New("nothing changed; run `chatvault keys extract` again when you are ready")
		}
		if err := keyextract.Resign(ctx, appPath, app.In, app.Out, app.Err); err != nil {
			return err
		}
		fmt.Fprintln(app.Out, "Done. Quit WeChat completely (⌘Q in WeChat), open it again and log in.")
		for {
			if !app.confirm("Is WeChat open and logged in again?") {
				return errors.New("run `chatvault keys extract` again once WeChat is open again")
			}
			again, err := keyextract.PID()
			if err != nil {
				fmt.Fprintln(app.Out, "WeChat is not running yet.")
				continue
			}
			if again == pid {
				fmt.Fprintln(app.Out, "That is still the old process; quit WeChat completely and open it again.")
				continue
			}
			// Re-detect the new process ID after WeChat restarted.
			targetPID = again
			if active := keyextract.ActiveAccountPIDs(ctx, []wechat.Account{acct}); active[acct.ID()] > 0 {
				targetPID = active[acct.ID()]
			}
			break
		}
	}

	python, err := keyextract.Python(ctx)
	if err != nil {
		return err
	}
	env, err := keyextract.Prepare(ctx, python, func(format string, a ...any) {
		fmt.Fprintf(app.Out, format+"\n", a...)
	})
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "chatvault-keys-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	keysFile := filepath.Join(tmp, "keys.json")

	fmt.Fprintf(app.Out, "Reading keys for %s (up to %s). In WeChat, click a few chats and Contacts\n",
		acct.ID(), (time.Duration(wait) * time.Second).String())
	if allDBs {
		fmt.Fprintln(app.Out, "so that more databases are read (Ctrl-C saves early). sudo asks for your password now.")
	} else {
		fmt.Fprintln(app.Out, "— capture finishes automatically once essential databases are covered, or press Ctrl-C to save early. sudo asks for your password now.")
	}
	opt := keyextract.CaptureOptions{
		Wait:              wait,
		PID:               targetPID,
		StopWhenEssential: !allDBs,
	}
	if err := keyextract.CaptureWithOptions(ctx, env, acct.DBDir(), keysFile, opt, app.In, app.Out, app.Err); err != nil {
		return fmt.Errorf("%w\ncheck that WeChat stays open, that the terminal has Full Disk Access, and that WeChat was opened after it was last prepared", err)
	}

	keys, err := wechat.LoadKeys(keysFile)
	if err != nil {
		return fmt.Errorf("the extractor's output: %w", err)
	}
	opened, missing, err := wechat.KeyCoverage(acct, keys)
	if err != nil {
		return err
	}
	if len(opened) == 0 {
		return fmt.Errorf("none of the %d keys opens a database of %s; nothing imported (are they from this account?)", len(keys), acct.ID())
	}

	v, err := app.open(true)
	if err != nil {
		return err
	}
	defer v.Close()
	drv := wechat.NewDriver(nil)
	sAcct := source.Account{
		Platform: "wechat",
		ID:       acct.ID(),
		Self:     acct.Username(),
		Root:     acct.Dir,
		RecentAt: acct.LastActive(),
	}
	merged := keys
	switch old, err := wechat.LoadKeys(drv.KeysPath(v, sAcct)); {
	case err == nil:
		merged = wechat.MergeKeys(old, keys)
	case !errors.Is(err, os.ErrNotExist):
		fmt.Fprintf(app.Err, "existing keys ignored: %v\n", err)
	}
	if len(merged) != len(keys) {
		mergedFile := filepath.Join(tmp, "merged.json")
		if err := wechat.SaveKeys(mergedFile, merged); err != nil {
			return err
		}
		keysFile = mergedFile
	}
	cov, err := drv.ImportKeys(v, sAcct, keysFile)
	if err != nil {
		return err
	}
	opened, missing = cov.Opened, cov.Missing

	var essOpen, essMissing, auxMissing []string
	for _, db := range opened {
		if drv.EssentialDB(db) {
			essOpen = append(essOpen, db)
		}
	}
	for _, db := range missing {
		if drv.EssentialDB(db) {
			essMissing = append(essMissing, db)
		} else {
			auxMissing = append(auxMissing, db)
		}
	}
	fmt.Fprintf(app.Out, "%d keys stored for %s; essential databases %d/%d ready (%d/%d total)\n",
		len(merged), acct.ID(), len(essOpen), len(essOpen)+len(essMissing), len(opened), len(opened)+len(missing))
	for _, m := range essMissing {
		fmt.Fprintf(app.Out, "  no key for essential %s (open more chats/contacts in WeChat and run this again)\n", m)
	}
	if len(auxMissing) > 0 {
		fmt.Fprintf(app.Out, "  %d optional auxiliary database%s not keyed (sync does not need them)\n",
			len(auxMissing), view.Plural(len(auxMissing)))
	}
	fmt.Fprintln(app.Out, "next: chatvault sync")
	return nil
}

// resolveExtractAccount picks which account to extract keys for. When --account
// is empty and multiple accounts exist on disk, it auto-selects the sole active
// WeChat account if detectable via activeFn, else prompts the user to pick.
func (app *App) resolveExtractAccount(
	ctx context.Context,
	root, account string,
	activeFn func(context.Context, []wechat.Account) map[string]int,
) (wechat.Account, int, error) {
	if account != "" {
		acct, err := wechat.FindAccount(root, account)
		if err != nil {
			return wechat.Account{}, 0, err
		}
		var pid int
		if activeFn != nil {
			pid = activeFn(ctx, []wechat.Account{acct})[acct.ID()]
		}
		return acct, pid, nil
	}
	accts, err := wechat.Accounts(root)
	if err != nil {
		return wechat.Account{}, 0, err
	}
	var active map[string]int
	if activeFn != nil {
		active = activeFn(ctx, accts)
	}
	if len(accts) == 1 {
		return accts[0], active[accts[0].ID()], nil
	}
	var activeList []wechat.Account
	for _, a := range accts {
		if active[a.ID()] > 0 {
			activeList = append(activeList, a)
		}
	}
	if len(activeList) == 1 {
		chosen := activeList[0]
		pid := active[chosen.ID()]
		fmt.Fprintf(app.Out, "detected active WeChat account: %s (PID %d)\n", chosen.ID(), pid)
		return chosen, pid, nil
	}
	fmt.Fprintf(app.Out, "Found %d WeChat accounts on this Mac:\n", len(accts))
	for i, a := range accts {
		tag := ""
		if p := active[a.ID()]; p > 0 {
			tag = fmt.Sprintf("  [active, PID %d]", p)
		}
		fmt.Fprintf(app.Out, "  %d) %s%s\n", i+1, a.ID(), tag)
	}
	fmt.Fprintf(app.Out, "Select account [1-%d]: ", len(accts))
	line, _ := bufio.NewReader(app.In).ReadString('\n')
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(accts) {
		return wechat.Account{}, 0, fmt.Errorf("invalid selection %q; re-run with --account <id>", strings.TrimSpace(line))
	}
	chosen := accts[n-1]
	return chosen, active[chosen.ID()], nil
}

// confirm asks a yes/no question on the terminal; an empty answer is no.
func (app *App) confirm(question string) bool {
	fmt.Fprintf(app.Out, "%s [y/N] ", question)
	line, _ := bufio.NewReader(app.In).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// extractQQKeys captures macOS NTQQ's SQLCipher passphrase via LLDB using an
// isolated ad-hoc-signed copy of QQ.app (without sudo, SIP changes, or
// modifying /Applications/QQ.app) and stores the verified key in the vault.
func (app *App) extractQQKeys(ctx context.Context, account string, wait int, targetPID int) error {
	if runtime.GOOS != "darwin" {
		return errors.New("`keys extract --platform qq` works on macOS only")
	}
	if wait < 10 || wait > 900 {
		return errors.New("--wait must be between 10 and 900 seconds")
	}
	if !app.StdinTTY {
		return errors.New("`keys extract` needs a terminal; run it in Terminal")
	}

	acct, _, err := app.resolveQQExtractAccount(ctx, qq.Root(), account, qqkeyextract.ActiveAccountPIDs)
	if err != nil {
		return err
	}
	if err := acct.CheckLayout(); err != nil {
		return err
	}

	lldbBin, err := qqkeyextract.LLDB(ctx)
	if err != nil {
		return err
	}
	srcApp, err := qqkeyextract.App()
	if err != nil {
		return err
	}

	launchApp := srcApp
	toolsDir := ""
	if targetPID == 0 {
		var terr error
		toolsDir, terr = qqkeyextract.ToolsDir()
		if terr != nil {
			return terr
		}
		isolated, err := qqkeyextract.PrepareIsolatedApp(ctx, srcApp, toolsDir, func(format string, a ...any) {
			fmt.Fprintf(app.Out, format+"\n", a...)
		})
		if err != nil {
			return err
		}
		launchApp = isolated
	}

	offsets, err := qqkeyextract.FindWrapperNodes(launchApp, qq.Root())
	if err != nil && launchApp != srcApp {
		offsets, err = qqkeyextract.FindWrapperNodes(srcApp, qq.Root())
	}
	if err != nil {
		return fmt.Errorf("locate nt_sqlite3_key_v2 in QQ wrapper.node: %w", err)
	}

	tmp, err := os.MkdirTemp("", "chatvault-qq-keys-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	keysFile := filepath.Join(tmp, "keys.json")

	if targetPID > 0 {
		fmt.Fprintf(app.Out, "Attaching LLDB to QQ PID %d for %s (up to %s).\n",
			targetPID, acct.ID(), (time.Duration(wait) * time.Second).String())
	} else {
		fmt.Fprintf(app.Out, "Launching an isolated debug copy of QQ for %s (up to %s; %s is untouched).\n",
			acct.ID(), (time.Duration(wait) * time.Second).String(), srcApp)
		fmt.Fprintln(app.Out, "Log in to this account in the QQ window that opens — capture finishes automatically")
		fmt.Fprintln(app.Out, "once nt_msg.db is unlocked, or press Ctrl-C to stop early.")
	}

	opt := qqkeyextract.CaptureOptions{
		AppPath:   launchApp,
		DataRoot:  qq.Root(),
		AccountID: acct.ID(),
		OutFile:   keysFile,
		Wait:      wait,
		PID:       targetPID,
		Offsets:   offsets,
		VerifyFn: func(out string) bool {
			cands, err := qq.LoadKeys(out)
			if err != nil || len(cands) == 0 {
				return false
			}
			opened, _, err := qq.KeyCoverage(acct, cands)
			if err != nil {
				return false
			}
			for _, db := range opened {
				if qq.EssentialDB(db) {
					return true
				}
			}
			return false
		},
	}
	if err := qqkeyextract.Capture(ctx, lldbBin, opt, app.In, app.Out, app.Err); err != nil {
		return fmt.Errorf("%w\ncheck that Xcode Command Line Tools are installed and that you completed login in the QQ window", err)
	}

	keys, err := qq.LoadKeys(keysFile)
	if err != nil {
		return fmt.Errorf("no keys captured (%w); log in to QQ before capture times out", err)
	}
	opened, missing, err := qq.KeyCoverage(acct, keys)
	if err != nil {
		return err
	}
	if len(opened) == 0 {
		return fmt.Errorf("none of the %d captured keys opens an NTQQ database of %s; nothing imported (did you log into the matching QQ account?)", len(keys), acct.ID())
	}

	v, err := app.open(true)
	if err != nil {
		return err
	}
	defer v.Close()

	drv := qq.NewDriver()
	sAcct := source.Account{
		Platform: "qq",
		ID:       acct.ID(),
		Root:     acct.Dir,
		RecentAt: acct.LastActive(),
	}
	merged := keys
	switch old, err := qq.LoadKeys(drv.KeysPath(v, sAcct)); {
	case err == nil:
		merged = qq.MergeKeys(old, keys)
	case !errors.Is(err, os.ErrNotExist):
		fmt.Fprintf(app.Err, "existing keys ignored: %v\n", err)
	}
	importFile := keysFile
	if len(merged) != len(keys) {
		mergedFile := filepath.Join(tmp, "merged.json")
		if err := qq.SaveKeys(mergedFile, merged); err != nil {
			return err
		}
		importFile = mergedFile
		if opened, missing, err = qq.KeyCoverage(acct, merged); err != nil {
			return err
		}
	}
	if _, err := drv.ImportKeys(v, sAcct, importFile); err != nil {
		return err
	}
	if toolsDir != "" {
		_ = qqkeyextract.RemoveIsolatedApp(toolsDir)
	}

	var essOpen, essMissing, auxMissing []string
	for _, db := range opened {
		if qq.EssentialDB(db) {
			essOpen = append(essOpen, db)
		}
	}
	for _, db := range missing {
		if qq.EssentialDB(db) {
			essMissing = append(essMissing, db)
		} else {
			auxMissing = append(auxMissing, db)
		}
	}
	fmt.Fprintf(app.Out, "%d key%s stored for qq:%s; essential databases %d/%d ready (%d/%d total)\n",
		len(merged), view.Plural(len(merged)), acct.ID(), len(essOpen), len(essOpen)+len(essMissing), len(opened), len(opened)+len(missing))
	for _, m := range essMissing {
		fmt.Fprintf(app.Out, "  no key for essential %s\n", m)
	}
	if len(auxMissing) > 0 {
		fmt.Fprintf(app.Out, "  %d optional auxiliary database%s not keyed (sync does not need them)\n",
			len(auxMissing), view.Plural(len(auxMissing)))
	}
	fmt.Fprintln(app.Out, "next: chatvault sync --platform qq")
	return nil
}

// resolveQQExtractAccount picks which local NTQQ account to extract keys for.
func (app *App) resolveQQExtractAccount(
	ctx context.Context,
	root, account string,
	activeFn func(context.Context, []qq.Account) map[string]int,
) (qq.Account, int, error) {
	if account != "" {
		acct, err := qq.FindAccount(root, account)
		if err != nil {
			return qq.Account{}, 0, err
		}
		var pid int
		if activeFn != nil {
			pid = activeFn(ctx, []qq.Account{acct})[acct.ID()]
		}
		return acct, pid, nil
	}
	accts, err := qq.Accounts(root)
	if err != nil {
		return qq.Account{}, 0, err
	}
	var active map[string]int
	if activeFn != nil {
		active = activeFn(ctx, accts)
	}
	if len(accts) == 1 {
		return accts[0], active[accts[0].ID()], nil
	}
	var activeList []qq.Account
	for _, a := range accts {
		if active[a.ID()] > 0 {
			activeList = append(activeList, a)
		}
	}
	if len(activeList) == 1 {
		chosen := activeList[0]
		pid := active[chosen.ID()]
		fmt.Fprintf(app.Out, "detected active QQ account: %s (PID %d)\n", chosen.ID(), pid)
		return chosen, pid, nil
	}
	fmt.Fprintf(app.Out, "Found %d QQ accounts on this Mac:\n", len(accts))
	for i, a := range accts {
		tag := ""
		if p := active[a.ID()]; p > 0 {
			tag = fmt.Sprintf("  [active, PID %d]", p)
		}
		fmt.Fprintf(app.Out, "  %d) %s%s\n", i+1, a.ID(), tag)
	}
	fmt.Fprintf(app.Out, "Select account [1-%d]: ", len(accts))
	line, _ := bufio.NewReader(app.In).ReadString('\n')
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(accts) {
		return qq.Account{}, 0, fmt.Errorf("invalid selection %q; re-run with --platform qq --account <id>", strings.TrimSpace(line))
	}
	chosen := accts[n-1]
	return chosen, active[chosen.ID()], nil
}

// resolveExtractPlatform chooses "wechat" or "qq" when `keys extract` is run
// without --platform. If only one platform has accounts on this machine, it is
// chosen directly; if --account matches a single platform, that platform wins;
// if both platforms are present on a terminal, the user is prompted to choose.
func (app *App) resolveExtractPlatform(wxRoot, qqRoot, account string) (string, error) {
	wxAccts, _ := wechat.Accounts(wxRoot)
	qqAccts, _ := qq.Accounts(qqRoot)
	if len(wxAccts) == 0 && len(qqAccts) > 0 {
		return "qq", nil
	}
	if len(qqAccts) == 0 {
		return "wechat", nil
	}
	if account != "" {
		_, wxErr := wechat.FindAccount(wxRoot, account)
		_, qqErr := qq.FindAccount(qqRoot, account)
		switch {
		case wxErr == nil && qqErr != nil:
			return "wechat", nil
		case qqErr == nil && wxErr != nil:
			return "qq", nil
		}
	}
	if !app.StdinTTY {
		return "wechat", nil
	}
	fmt.Fprintln(app.Out, "Found accounts on multiple platforms on this Mac:")
	fmt.Fprintf(app.Out, "  1) WeChat (%d account%s)\n", len(wxAccts), view.Plural(len(wxAccts)))
	fmt.Fprintf(app.Out, "  2) QQ (NTQQ) (%d account%s)\n", len(qqAccts), view.Plural(len(qqAccts)))
	fmt.Fprint(app.Out, "Select platform [1-2]: ")
	line, _ := bufio.NewReader(app.In).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "1", "wechat", "wx":
		return "wechat", nil
	case "2", "qq", "ntqq":
		return "qq", nil
	default:
		return "", fmt.Errorf("invalid selection %q; re-run with --platform wechat or --platform qq", strings.TrimSpace(line))
	}
}
