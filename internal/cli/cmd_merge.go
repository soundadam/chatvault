package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

type mergeFlags struct {
	dryRun, noMedia, json bool
}

func (app *App) newMergeCommand() *cobra.Command {
	var f mergeFlags
	cmd := &cobra.Command{
		Use:   "merge <from-vault-dir>",
		Short: "Merge another vault (e.g. from a second Mac) into this one, losing nothing",
		Long: `merge copies into this vault everything another vault has that this one
lacks: accounts, messages, older forms of messages, contacts and their
history, attachments with their media files, and chat aliases, folders, tags
and notes for chats that have none here. Nothing already in this vault is
overwritten or deleted; a message the two vaults hold in different forms keeps
both. The other vault is opened read-only and is never changed.

Before writing, a snapshot of this vault is kept in <vault>/.migrations.
Merging the same vault again adds nothing. --dry-run only counts what would be
added. --no-media leaves media files behind: their attachments are recorded
as pending, and a later merge without --no-media fills them in. Sync
selections and the chat catalog are per machine and are
not merged.`,
		Example: `  chatvault merge /Volumes/USB/ChatVault --dry-run
  chatvault merge /Volumes/USB/ChatVault`,
		GroupID: groupSetup,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.merge(cmd.Context(), args[0], f)
		},
	}
	cmd.Flags().BoolVarP(&f.dryRun, "dry-run", "n", false, "only count what would be added; write nothing")
	cmd.Flags().BoolVar(&f.noMedia, "no-media", false, "do not copy media files (their attachments stay pending)")
	cmd.Flags().BoolVar(&f.json, "json", false, "print the counts as JSON")
	return cmd
}

func (app *App) merge(ctx context.Context, from string, f mergeFlags) error {
	if !vault.Exists(from) {
		return fmt.Errorf("%s: %w", from, vault.ErrNoVault)
	}
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	rep, err := v.Merge(ctx, from, vault.MergeOptions{
		DryRun: f.dryRun, NoMedia: f.noMedia, ToolVersion: app.Identity.Version,
	})
	if errors.Is(err, vault.ErrMergeSelf) {
		return fmt.Errorf("%s is this vault: %w", from, err)
	}
	if rep == nil {
		return err
	}
	if f.json {
		out := struct {
			From   string `json:"from"`
			DryRun bool   `json:"dry_run"`
			Total  int    `json:"total"`
			*vault.MergeReport
			Error string `json:"error,omitempty"`
		}{From: from, DryRun: f.dryRun, Total: rep.Total(), MergeReport: rep}
		if err != nil {
			out.Error = err.Error()
		}
		if werr := writeJSON(app.Out, out); werr != nil {
			return werr
		}
		return err
	}
	verb := "added"
	if f.dryRun {
		verb = "would add"
	}
	if err == nil && rep.Total() == 0 {
		fmt.Fprintf(app.Out, "nothing to merge: this vault already has everything in %s\n", from)
		return nil
	}
	lines := []struct {
		n    int
		what string
	}{
		{rep.SourcesAdded, "account"},
		{rep.MessagesAdded, "message"},
		{rep.RevisionsAdded, "earlier message form"},
		{rep.ContactsAdded, "contact"},
		{rep.ContactsUpdated, "contact updated to a newer form"},
		{rep.ContactHistoryAdded, "contact history entr"},
		{rep.AttachmentsAdded, "attachment"},
		{rep.AttachmentsUpgraded, "attachment filled in"},
		{rep.PrefsAdded, "chat setting"},
	}
	for _, ln := range lines {
		if ln.n == 0 {
			continue
		}
		what := ln.what
		switch {
		case what == "contact history entr":
			what += pluralY(ln.n)
		case what == "contact updated to a newer form":
			if ln.n != 1 {
				what = "contacts updated to a newer form"
			}
		case what == "attachment filled in":
			if ln.n != 1 {
				what = "attachments filled in"
			}
		default:
			what += view.Plural(ln.n)
		}
		fmt.Fprintf(app.Out, "%-9s %d %s\n", verb, ln.n, what)
	}
	if rep.MediaFilesCopied > 0 {
		copied := "copied"
		if f.dryRun {
			copied = "would copy"
		}
		fmt.Fprintf(app.Out, "%-9s %d media file%s (%s)\n", copied, rep.MediaFilesCopied,
			view.Plural(rep.MediaFilesCopied), view.HumanSize(rep.MediaBytesCopied))
	}
	if rep.MediaUnavailable > 0 {
		fmt.Fprintf(app.Out, "note      %d media file%s missing or damaged in %s: left pending here\n",
			rep.MediaUnavailable, view.Plural(rep.MediaUnavailable), from)
	}
	if rep.Snapshot != "" {
		fmt.Fprintf(app.Out, "snapshot  %s\n", rep.Snapshot)
	}
	if err != nil {
		if rep.Snapshot != "" {
			return fmt.Errorf("merge stopped: %w\nthe vault as it was before is in %s", err, rep.Snapshot)
		}
		return fmt.Errorf("merge stopped: %w", err)
	}
	if f.dryRun {
		fmt.Fprintln(app.Out, "dry run: nothing was written")
	}
	return nil
}
