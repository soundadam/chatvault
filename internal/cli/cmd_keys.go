package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/wechat"
)

func (app *App) newKeysCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "keys",
		Short:   "Manage the database keys",
		GroupID: groupSetup,
	}
	var platform, account string
	imp := &cobra.Command{
		Use:   "import [keyfile]",
		Short: "Store an account's database keys in the vault",
		Long: `Checks a key file you prepared, tries it against the account's databases
(reading only), and copies it into the vault (mode 0600). Supports both
WeChat 4 (keys.json) and macOS NTQQ (qq_key.txt or JSON dbkey).

Without a path (for WeChat) it looks for keys.json in the current directory,
then in ~/Downloads, ~/Desktop, ~/Documents and ~.

WeChat forms: ` + wechat.KeyForms + `.`,
		Example: `  chatvault keys import ~/Downloads/keys.json
  chatvault keys import --account wxid_abc_1a2b keys.json
  chatvault keys import --platform qq ~/Downloads/qq_key.txt`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			from := ""
			if len(args) > 0 {
				from = args[0]
			} else {
				p, err := findKeysFile(keysCandidates())
				if err != nil {
					return err
				}
				from = p
				fmt.Fprintf(app.Out, "using %s\n", from)
			}
			if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: no such file", from)
			}
			drv, acct, err := source.FindAccount(platform, account)
			if err != nil {
				return err
			}
			v, err := app.open(true)
			if err != nil {
				return err
			}
			defer v.Close()
			cov, err := drv.ImportKeys(v, acct, from)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "%d keys stored for %s; they open %d of %d databases\n", cov.Keys, acct.ID, len(cov.Opened), len(cov.Opened)+len(cov.Missing))
			for _, m := range cov.Missing {
				fmt.Fprintf(app.Out, "  no key for %s (sync skips it)\n", m)
			}
			fmt.Fprintln(app.Out, "next: chatvault sync")
			return nil
		},
	}
	imp.Flags().StringVar(&platform, "platform", "", "platform: wechat, qq")
	imp.Flags().StringVar(&account, "account", "", "account directory, username, or <platform>:<account>")
	cmd.AddCommand(app.newKeysExtractCommand(), imp)
	return cmd
}
