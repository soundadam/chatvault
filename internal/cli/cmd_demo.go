package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/demo"
	"github.com/soundadam/chatvault/internal/tui"
)

func (app *App) newDemoCommand() *cobra.Command {
	var opt tui.DemoOptions
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Try the interactive screen on a small made-up vault (reads nothing on this computer)",
		Long: `demo opens the interactive screen on a small vault of made-up chats: one
WeChat and one QQ account, six chats, a recalled message the vault kept,
quotes, files (some missing), name history, a chat left out of sync and a
little cache to clean. A guided tour walks the seven screens.

Nothing on this computer is read, and your own vault is not opened. The demo
vault is built in a temporary folder and removed when you quit, unless --keep
or --dir says otherwise. Sync, setup and exports are switched off in it.`,
		Example: `  chatvault demo
  chatvault demo --lang zh --no-tour
  chatvault demo --dir /tmp/cv-demo     # build it there and keep it
  chatvault demo create /tmp/cv-demo    # only build it`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if opt.Dir == "" && cmd.Flags().Changed("vault") {
				opt.Dir = app.VaultDir
			}
			if !app.StdinTTY || !app.StdoutTTY {
				return errors.New("demo needs a terminal; to only build the demo vault: chatvault demo create <folder>")
			}
			return tui.RunDemo(cmd.Context(), app.tuiConfig(), opt)
		},
	}
	cmd.Flags().StringVar(&opt.Dir, "dir", "", "build the demo vault in this folder (new or empty) and keep it, or reopen one built before")
	cmd.Flags().BoolVar(&opt.Keep, "keep", false, "keep the temporary demo folder after quitting and print where it is")
	cmd.Flags().BoolVar(&opt.NoTour, "no-tour", false, "do not open the guided tour (T opens it)")
	cmd.AddCommand(&cobra.Command{
		Use:   "create <folder>",
		Short: "Build the demo vault in a new or empty folder and print where it is",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, err := demo.Build(cmd.Context(), args[0], tui.DemoLang(app.tuiConfig()))
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "demo vault: %s (%d messages, %d KB)\nopen it: chatvault demo --dir %s\n", info.Dir, info.Messages, (info.Bytes+1023)/1024, info.Dir)
			return nil
		},
	})
	return cmd
}
