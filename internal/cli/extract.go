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

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/wechat"
	"github.com/soundadam/chatvault/internal/wechat/keyextract"
)

func (app *App) newKeysExtractCommand() *cobra.Command {
	var (
		account string
		wait    int
		resign  bool
		pid     int
		allDBs  bool
	)
	cmd := &cobra.Command{
		Use:   "extract",
		Short: "Read the account's database keys on this Mac",
		Long: `Reads the account's database keys and stores them in the vault. macOS only;
run it in a terminal. The first run prepares a private helper environment.

By default capture stops shortly after all essential databases (contacts,
messages, media and hardlink) are keyed, or whenever you press Ctrl-C after
at least one key is captured.`,
		Example: `  chatvault keys extract
  chatvault keys extract --account wxid_abc_1a2b`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.extractKeys(cmd.Context(), account, wait, resign, pid, allDBs)
		},
	}
	cmd.Flags().StringVar(&account, "account", "", "WeChat account directory or username")
	cmd.Flags().IntVar(&wait, "wait", 180, "maximum seconds to keep reading")
	cmd.Flags().BoolVar(&resign, "resign", false, "prepare the app without asking first (quit and reopen it afterwards)")
	cmd.Flags().IntVar(&pid, "pid", 0, "specific WeChat process ID to attach to (for multiple running instances)")
	cmd.Flags().BoolVar(&allDBs, "all-dbs", false, "keep reading for auxiliary databases too instead of stopping once essential DBs are keyed")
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
	merged := keys
	switch old, err := wechat.LoadKeys(pipeline.KeysPath(v, acct)); {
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
		if opened, missing, err = wechat.KeyCoverage(acct, merged); err != nil {
			return err
		}
	}
	if _, err := pipeline.ImportKeys(v, acct, keysFile); err != nil {
		return err
	}

	var essOpen, essMissing, auxMissing []string
	for _, db := range opened {
		if pipeline.EssentialDB(db) {
			essOpen = append(essOpen, db)
		}
	}
	for _, db := range missing {
		if pipeline.EssentialDB(db) {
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
			len(auxMissing), plural(len(auxMissing)))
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
