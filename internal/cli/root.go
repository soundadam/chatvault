// Package cli is chatvault's command line.
package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/charmbracelet/fang"
	appkit "github.com/soundadam/appkit/go"
	appcli "github.com/soundadam/appkit/go/cli"
	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
)

// Help groups shown by `chatvault --help`, in this order. Commands set
// their own group; rootGroups below regroups them by name.
const (
	groupStart  = "start"
	groupSync   = "sync"
	groupBrowse = "browse"
	groupOutput = "output"
	groupSetup  = "setup"
)

// rootGroups files the top-level commands by name, so `--help` reads as a
// short path: start with the screen, sync into the vault, browse it, and
// only then the optional outputs. A command not named here keeps its own
// group (or lands under "Additional Commands"); names not registered are
// ignored.
var rootGroups = map[string]string{
	"ui": groupStart, "demo": groupStart, "check": groupStart, "status": groupStart,
	"sync": groupSync, "media": groupSync, "scope": groupSync,
	"chats": groupBrowse, "show": groupBrowse, "search": groupBrowse,
	"chat": groupBrowse, "contacts": groupBrowse, "alias": groupBrowse,
	"export": groupOutput, "backup": groupOutput, "mcp": groupOutput,
	"keys": groupSetup, "cache": groupSetup, "update": groupSetup, "version": groupSetup,
	"doctor": groupSetup, "merge": groupSetup,
}

// App holds the process-wide dependencies of a chatvault invocation.
type App struct {
	In        io.Reader
	Out       io.Writer
	Err       io.Writer
	StdinTTY  bool
	StdoutTTY bool
	StderrTTY bool
	Identity  appkit.App

	// VaultDir is set from --vault, else the default.
	VaultDir string
	// Lang is --lang: the interactive screen's language, en or zh; empty
	// leaves it to $CHATVAULT_LANG, the saved choice, then the locale.
	Lang string
	// Getenv reads the environment; nil is os.Getenv.
	Getenv func(string) string
}

// Execute parses args and runs the selected command, returning the process
// exit code.
func (app *App) Execute(ctx context.Context, args []string) int {
	root := app.newRootCommand()
	root.SetArgs(args)
	root.SetIn(app.In)
	root.SetOut(app.Out)
	root.SetErr(app.Err)
	if err := fang.Execute(ctx, root, fang.WithoutVersion(), fang.WithErrorHandler(errorHandler)); err != nil {
		return 1
	}
	return 0
}

// errorHandler is fang's, without title-casing the message: errors carry
// paths and chat names.
func errorHandler(w io.Writer, s fang.Styles, err error) {
	s.ErrorText = s.ErrorText.UnsetTransform()
	fang.DefaultErrorHandler(w, s, err)
}

func (app *App) newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "chatvault",
		Short: "Keep WeChat and QQ messages in one local plaintext vault; browse it in a TUI",
		Long: `chatvault reads the local WeChat and QQ archives on this machine and merges
every message into one plaintext SQLite vault that only ever grows: a message
later recalled or dropped upstream stays in the vault.

The interactive screen comes first: run chatvault with no arguments on a
terminal to browse, search and sync (piped, it prints the vault's status).
Everything else is optional: export targets keep Markdown / JSON Lines folders
up to date, backups copy the vault elsewhere, and MCP gives AI clients
read-only access. None of them is needed to use the vault.

The vault is ~/Documents/ChatVault unless --vault or $CHATVAULT_HOME says
otherwise.`,
		Example: `  # start here: the interactive screen (s syncs, ? lists the keys)
  chatvault

  # first time: see what is missing and what to do about it
  chatvault check

  # once per account: read its database keys (or: chatvault keys import keys.json)
  chatvault keys extract

  # copy, decrypt and merge what is new, from every configured source
  chatvault sync

  # optional: keep Markdown files of your chats up to date
  chatvault export add notes --format md
  chatvault export`,
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if app.VaultDir == "" {
				d, err := vault.DefaultDir()
				if err != nil {
					return err
				}
				app.VaultDir = d
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if app.StdinTTY && app.StdoutTTY {
				return app.runUI(cmd.Context())
			}
			return app.status(cmd.Context())
		},
	}
	root.PersistentFlags().StringVar(&app.VaultDir, "vault", "", "vault directory (default $CHATVAULT_HOME or ~/Documents/ChatVault)")
	root.PersistentFlags().StringVar(&app.Lang, "lang", "", "interactive screen language: en or zh (default $CHATVAULT_LANG, the saved choice, then the system locale)")
	root.AddGroup(
		&cobra.Group{ID: groupStart, Title: "start here"},
		&cobra.Group{ID: groupSync, Title: "sync into the vault"},
		&cobra.Group{ID: groupBrowse, Title: "browse and organise"},
		&cobra.Group{ID: groupOutput, Title: "optional outputs"},
		&cobra.Group{ID: groupSetup, Title: "setup and upkeep"},
	)
	root.AddCommand(
		app.newSyncCommand(),
		app.newMediaCommand(),
		app.newScopeCommand(),
		app.newExportCommand(),
		app.newBackupCommand(),
		app.newStatusCommand(),
		app.newUICommand(),
		app.newDemoCommand(),
		app.newChatsCommand(),
		app.newShowCommand(),
		app.newSearchCommand(),
		app.newChatCommand(),
		app.newAliasCommand(),
		app.newContactsCommand(),
		app.newKeysCommand(),
		app.newCheckCommand(),
		app.newCacheCommand(),
		app.newMCPCommand(),
		app.newDoctorCommand(),
		app.newMergeCommand(),
	)
	appcli.AddCommands(root, app.Identity)
	for _, command := range root.Commands() {
		if g, ok := rootGroups[command.Name()]; ok {
			command.GroupID = g
		}
	}
	root.SetHelpCommandGroupID(groupSetup)
	root.SetCompletionCommandGroupID(groupSetup)
	return root
}

// open opens the vault; with create false, a missing vault is an error.
func (app *App) open(create bool) (*vault.Vault, error) {
	if !create && !vault.Exists(app.VaultDir) {
		err := fmt.Errorf("%s: %w", app.VaultDir, vault.ErrNoVault)
		if h := app.diagnose(context.Background()).hint(); h != "" {
			err = fmt.Errorf("%w\nnext: %s", err, h)
		}
		return nil, err
	}
	return vault.Open(app.VaultDir)
}
