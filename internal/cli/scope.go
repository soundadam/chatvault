package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

// addCatalogFlag adds `sync --catalog`.
func addCatalogFlag(cmd *cobra.Command, opt *pipeline.Options) {
	cmd.Flags().BoolVar(&opt.Catalog, "catalog", false,
		"store contacts and the chat list only, no messages, so `chatvault scope` can pick the chats to sync first")
}

func (app *App) newScopeCommand() *cobra.Command {
	var scope accountScope
	var all bool
	cmd := &cobra.Command{
		Use:   "scope",
		Short: "Choose which chats sync stores, per account (selective sync)",
		Long: `scope shows and sets which chats of an account sync stores messages of.

In mode "all" (the default) sync stores every chat except the excluded ones;
in mode "selected" it stores only the included ones, and still not the
excluded ones. Contacts and the chat list are stored whatever the scope.

To choose before any message is synced, run ` + "`chatvault sync --catalog`" + ` first:
it stores contacts and the chat list only.

The vault only ever grows: excluding a chat stops new messages of it from
being stored, but what the vault already has of it stays. Including a chat
again, or going back to mode "all", makes the next sync read the account's
databases in full once, so the messages missed meanwhile are stored too.`,
		Example: `  chatvault sync --catalog              # contacts and chat list, no messages
  chatvault scope --all                 # every chat, numbered, with its scope
  chatvault scope mode selected
  chatvault scope include "Family" 3 wxid_abc
  chatvault scope exclude "Noisy group"
  chatvault scope clear "Family"        # back to the mode's default
  chatvault sync`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withScope(cmd.Context(), &scope, func(v *vault.Vault, src vault.Source, chats []vault.ScopeChat) error {
				printScope(app.Out, &scope, src, chats, all)
				return app.scopeNotes(cmd.Context(), v, src)
			})
		},
	}
	cmd.PersistentFlags().StringVar(&scope.name, "account", "",
		"the account: its directory ID, username, <platform>:<account> or source number (needed when the vault has several)")
	cmd.Flags().BoolVar(&all, "all", false, "list every known chat, not only the marked ones")

	mode := &cobra.Command{
		Use:       "mode all|selected",
		Short:     "Sync every chat but the excluded (all), or only the included (selected)",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{vault.ScopeAll, vault.ScopeSelected},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			return app.withScope(ctx, &scope, func(v *vault.Vault, src vault.Source, chats []vault.ScopeChat) error {
				if err := v.SetScopeMode(ctx, src.ID, args[0]); err != nil {
					return err
				}
				fmt.Fprintf(app.Out, "%s: mode %s\n", scope.label(src.ID), args[0])
				s, err := v.SyncScope(ctx, src.ID)
				if err != nil {
					return err
				}
				if s.Mode == vault.ScopeSelected && len(s.Include) == 0 {
					fmt.Fprintln(app.Out, "no chat is included yet: sync stores no messages of this account until you run `chatvault scope include <chat>`")
				}
				return app.scopeNotes(ctx, v, src)
			})
		},
	}
	mark := func(use, short, m string) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <chat>...",
			Short: short,
			Long: short + `. A chat is its number in ` + "`chatvault scope --all`" + `, its
username or id, or (part of) its name.`,
			Args: cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				ctx := cmd.Context()
				return app.withScope(ctx, &scope, func(v *vault.Vault, src vault.Source, chats []vault.ScopeChat) error {
					ids, names, err := resolveScopeChats(ctx, v, &scope, src, chats, args)
					if err != nil {
						return err
					}
					if err := v.MarkChats(ctx, src.ID, m, ids); err != nil {
						return err
					}
					verb := map[string]string{vault.MarkInclude: "included", vault.MarkExclude: "excluded", "": "cleared"}[m]
					fmt.Fprintf(app.Out, "%s %d %s: %s\n", verb, len(ids), "chat"+plural(len(ids)), strings.Join(names, ", "))
					return app.scopeNotes(ctx, v, src)
				})
			},
		}
	}
	cmd.AddCommand(mode,
		mark("include", "Sync these chats (in mode selected, only the included ones are synced)", vault.MarkInclude),
		mark("exclude", "Stop syncing these chats; what the vault has of them stays", vault.MarkExclude),
		mark("clear", "Drop these chats' include or exclude mark", ""),
	)
	return cmd
}

// withScope opens the vault, picks the one account the command is about and
// lists its chats with their scope.
func (app *App) withScope(ctx context.Context, scope *accountScope, fn func(*vault.Vault, vault.Source, []vault.ScopeChat) error) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	if err := scope.load(ctx, v); err != nil {
		return err
	}
	src, err := scopeSource(scope)
	if err != nil {
		return err
	}
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		return err
	}
	return fn(v, src, chats)
}

// scopeSource is the account --account names, or the vault's only one.
func scopeSource(scope *accountScope) (vault.Source, error) {
	switch {
	case scope.only != 0:
		for _, s := range scope.sources {
			if s.ID == scope.only {
				return s, nil
			}
		}
	case len(scope.sources) == 1:
		return scope.sources[0], nil
	case len(scope.sources) == 0:
		return vault.Source{}, errors.New("the vault has no account yet; run `chatvault sync --catalog` to list its chats without syncing messages")
	}
	return vault.Source{}, fmt.Errorf("the scope is per account: pass --account <id> (%s)", accountList(scope.sources))
}

// resolveScopeChats finds each argument among the account's chats as
// findChat does, else among its contacts (a group or friend never synced).
func resolveScopeChats(ctx context.Context, v *vault.Vault, scope *accountScope, src vault.Source, chats []vault.ScopeChat, args []string) (ids, names []string, err error) {
	plain := make([]vault.Chat, len(chats))
	for i := range chats {
		plain[i] = chats[i].Chat
	}
	seen := map[string]bool{}
	for _, q := range args {
		var id, name string
		if c, ferr := findChat(plain, q, scope); ferr == nil {
			id, name = c.Chat, c.Name()
		} else if _, u, cerr := v.ResolveContactIn(ctx, q, []int64{src.ID}); cerr == nil {
			id, name = u, u
		} else {
			if len(chats) == 0 {
				ferr = fmt.Errorf("%w; the vault knows no chat of this account yet: run `chatvault sync --catalog` first", ferr)
			}
			return nil, nil, ferr
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
			if name != id {
				name += " (" + id + ")"
			}
			names = append(names, name)
		}
	}
	return ids, names, nil
}

// scopeNotes prints what the account's scope means for the next sync.
func (app *App) scopeNotes(ctx context.Context, v *vault.Vault, src vault.Source) error {
	chats, err := v.ScopeChats(ctx, src.ID)
	if err != nil {
		return err
	}
	printScopeNotes(app.Out, chats)
	n, err := v.PendingBackfill(ctx, src.ID)
	if err == nil && n > 0 {
		fmt.Fprintf(app.Out, "the next sync reads this account in full once to backfill %d %s\n", n, "chat"+plural(n))
	}
	return err
}

func printScopeNotes(w io.Writer, chats []vault.ScopeChat) {
	kept, msgs := 0, 0
	for i := range chats {
		if chats[i].Kept() {
			kept++
			msgs += chats[i].Count
		}
	}
	if kept > 0 {
		fmt.Fprintf(w, "%d out-of-scope %s keep the %d messages the vault has (append-only); new ones are not stored\n",
			kept, "chat"+plural(kept), msgs)
	}
}

// scopeState is a chat's column in the listings: in, out, or out with
// messages kept.
func scopeState(c *vault.ScopeChat) string {
	switch {
	case c.InScope && c.Skipped:
		return "backfill"
	case c.InScope:
		return "in"
	case c.Kept():
		return "out·kept"
	}
	return "out"
}

func printScope(w io.Writer, scope *accountScope, src vault.Source, chats []vault.ScopeChat, all bool) {
	s := vault.ScopeAll
	if len(chats) > 0 {
		s = chats[0].Mode
	}
	what := map[string]string{
		vault.ScopeAll:      "every chat but the excluded ones",
		vault.ScopeSelected: "only the included chats",
	}[s]
	in, marked := 0, 0
	for i := range chats {
		if chats[i].InScope {
			in++
		}
		if chats[i].Mark != "" {
			marked++
		}
	}
	fmt.Fprintf(w, "account   %s (%s)\n", scope.label(src.ID), src.Platform)
	fmt.Fprintf(w, "mode      %s: sync stores %s\n", s, what)
	fmt.Fprintf(w, "chats     %d known, %d in scope, %d marked\n", len(chats), in, marked)
	if len(chats) == 0 {
		fmt.Fprintln(w, "no chat known yet: `chatvault sync --catalog` lists them without syncing messages")
		return
	}
	shown := 0
	for i := range chats {
		c := &chats[i]
		if !all && c.Mark == "" && !(c.InScope && c.Skipped) {
			continue
		}
		if shown == 0 {
			fmt.Fprintf(w, "\n%5s  %-8s  %-7s  %8s  %s\n", "#", "state", "mark", "messages", "chat")
		}
		shown++
		name := c.Name()
		if name != c.Chat.Chat {
			name += " (" + c.Chat.Chat + ")"
		}
		fmt.Fprintf(w, "%5d  %-8s  %-7s  %8d  %s\n", i+1, scopeState(c), or(c.Mark, "-"), c.Count, name)
	}
	if !all && shown < len(chats) {
		fmt.Fprintf(w, "\n%d more; `chatvault scope --all` lists every chat\n", len(chats)-shown)
	}
	fmt.Fprintln(w)
}
