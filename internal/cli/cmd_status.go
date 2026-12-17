package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/view"
)

func (app *App) newStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Short:   "Show what the vault holds and when it last synced",
		GroupID: groupSync,
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return app.status(cmd.Context()) },
	}
}

func (app *App) status(ctx context.Context) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	s, err := v.Stats(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(app.Out, "vault     %s\n", v.Dir)
	fmt.Fprintf(app.Out, "messages  %d in %d chats (%d revised forms kept)\n", s.Messages, s.Chats, s.Revisions)
	fmt.Fprintf(app.Out, "contacts  %d\n", s.Contacts)
	if s.MediaStored+s.MediaPending+s.MediaMissing > 0 {
		fmt.Fprintf(app.Out, "media     %d stored (%s), %d pending, %d missing\n",
			s.MediaStored, view.HumanSize(s.MediaBytes), s.MediaPending, s.MediaMissing)
	}
	last := "never"
	if s.LastRun > 0 {
		last = time.Unix(s.LastRun, 0).Format("2006-01-02 15:04")
	}
	fmt.Fprintf(app.Out, "synced    %s (%d runs)\n", last, s.Runs)
	if s.Runs == 0 {
		if h := setupHint(app.diagnose(ctx)); h != "" {
			fmt.Fprintf(app.Out, "next      %s\n", h)
		}
	}
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return err
	}
	for _, t := range ts {
		fmt.Fprintf(app.Out, "export    %s → %s\n", t.Name, t.Dir)
	}
	bs, err := backup.Targets(ctx, v)
	if err != nil {
		return err
	}
	for _, b := range bs {
		last := "never"
		if b.Updated > 0 {
			last = time.Unix(b.Updated, 0).Format("2006-01-02 15:04")
		}
		fmt.Fprintf(app.Out, "backup    %s → %s (last %s)\n", b.Name, b.Dir, last)
	}
	return nil
}
