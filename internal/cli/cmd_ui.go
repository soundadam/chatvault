package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/tui"
)

func (app *App) newUICommand() *cobra.Command {
	return &cobra.Command{
		Use:     "ui",
		Short:   "Browse, organise and sync in an interactive screen (the default on a terminal)",
		GroupID: groupBrowse,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runUI(cmd.Context())
		},
	}
}

// runUI opens the vault and runs the interactive screen on it.
func (app *App) runUI(ctx context.Context) error {
	v, err := app.open(true)
	if err != nil {
		return err
	}
	defer v.Close()
	return tui.Run(ctx, app.tuiConfig(), v)
}

// tuiConfig is what the interactive screen gets to see of the App.
func (app *App) tuiConfig() tui.Config {
	cfg := tui.Config{
		Identity: app.Identity,
		In:       app.In,
		Out:      app.Out,
		Err:      app.Err,
		Lang:     app.Lang,
		Getenv:   app.Getenv,
	}
	if app.StdinTTY {
		cfg.RunSetup = app.runPlatformSetup
	}
	return cfg
}
