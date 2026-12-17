package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// chatSelector picks chats for a bulk hide or unhide. Every selector given
// must hold: --kind any of its kinds, --match every word, --max-messages at
// most that many messages.
type chatSelector struct {
	kinds       []string
	match       string
	maxMessages int
	hasMax      bool
}

func (s *chatSelector) validate() error {
	for i, k := range s.kinds {
		s.kinds[i] = strings.ToLower(strings.TrimSpace(k))
		if !slices.Contains(view.ChatKinds, s.kinds[i]) {
			return fmt.Errorf("unknown --kind %q (want %s)", k, strings.Join(view.ChatKinds, ", "))
		}
	}
	if s.hasMax && s.maxMessages < 0 {
		return errors.New("--max-messages must be 0 or more")
	}
	if len(s.kinds) == 0 && strings.TrimSpace(s.match) == "" && !s.hasMax {
		return errors.New("say which chats: give --kind, --match or --max-messages")
	}
	return nil
}

// pick returns the chats the selector matches; history holds the names
// contacts went by before, which --match also searches.
func (s *chatSelector) pick(chats []vault.Chat, history map[vault.PrefID][]string) []vault.Chat {
	terms := view.QueryTerms(s.match)
	var out []vault.Chat
	for i := range chats {
		c := &chats[i]
		if len(s.kinds) > 0 && !slices.Contains(s.kinds, c.Kind) {
			continue
		}
		if s.hasMax && c.Count > s.maxMessages {
			continue
		}
		if !view.TermsMatch(view.ChatHaystack(c, history[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}]), terms) {
			continue
		}
		out = append(out, *c)
	}
	return out
}

// newChatVisibilityCommand is `chat hide` (hide true) or `chat unhide`:
// hide or show every chat a selector picks, previewed with --dry-run.
func (app *App) newChatVisibilityCommand(hide bool) *cobra.Command {
	verb, undo := "hide", "unhide"
	if !hide {
		verb, undo = "unhide", "hide"
	}
	var sel chatSelector
	var scope accountScope
	var dryRun bool
	cmd := &cobra.Command{
		Use:   verb + " --kind K | --match WORDS | --max-messages N",
		Short: map[bool]string{true: "Hide many chats at once (reversible with `chat unhide`)", false: "Show chats hidden earlier, many at once"}[hide],
		Long: fmt.Sprintf(`%s every chat the selectors pick. Selectors combine: a chat must be of one
of the --kind values, contain every word of --match (in its name, alias,
upstream or earlier names, folder or username), and have at most
--max-messages messages.

Hidden chats leave lists and exports but stay in the vault; nothing is
deleted. %s with the same selectors undoes it,
and --dry-run shows what would change without changing it.`, strings.ToUpper(verb[:1])+verb[1:], "`chatvault chat "+undo+"`"),
		Example: fmt.Sprintf(`  chatvault chat %[1]s --kind openim --dry-run
  chatvault chat %[1]s --kind official --kind openim
  chatvault chat %[1]s --kind group --max-messages 1
  chatvault chat %[1]s --match "store bot"`, verb),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sel.hasMax = cmd.Flags().Changed("max-messages")
			if err := sel.validate(); err != nil {
				return err
			}
			ctx := cmd.Context()
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := scope.load(ctx, v); err != nil {
				return err
			}
			chats, err := v.Chats(ctx)
			if err != nil {
				return err
			}
			chats = scope.chats(chats)
			var history map[vault.PrefID][]string
			if strings.TrimSpace(sel.match) != "" {
				if history, err = v.NameHistory(ctx); err != nil {
					return err
				}
			}
			picked := sel.pick(chats, history)
			var change []vault.Chat
			var updates []vault.PrefUpdate
			for _, c := range picked {
				if c.Hidden == hide {
					continue // already as asked: leave its updated_at alone
				}
				change = append(change, c)
				updates = append(updates, vault.PrefUpdate{SourceID: c.SourceID, Chat: c.Chat, Pref: vault.Pref{Hidden: &hide}})
			}
			if len(change) > 0 {
				tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
				if scope.multi() {
					fmt.Fprintln(tw, "ACCOUNT\tNAME\tKIND\tMESSAGES\tCHAT")
					for _, c := range change {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", scope.label(c.SourceID), c.Name(), c.Kind, c.Count, c.Chat)
					}
				} else {
					fmt.Fprintln(tw, "NAME\tKIND\tMESSAGES\tCHAT")
					for _, c := range change {
						fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", c.Name(), c.Kind, c.Count, c.Chat)
					}
				}
				if err := tw.Flush(); err != nil {
					return err
				}
			}
			already := len(picked) - len(change)
			state := map[bool]string{true: "hidden", false: "shown"}[hide]
			if dryRun {
				fmt.Fprintf(app.Out, "dry run: would %s %s (%d matched, %d already %s); nothing changed\n",
					verb, fmt.Sprintf("%d chat%s", len(change), view.Plural(len(change))), len(picked), already, state)
				return nil
			}
			if err := v.SetPrefs(ctx, updates); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "%s %s (%d already %s)", strings.ToUpper(state[:1])+state[1:], fmt.Sprintf("%d chat%s", len(change), view.Plural(len(change))), already, state)
			if len(change) > 0 {
				fmt.Fprintf(app.Out, "; `chatvault chat %s` with the same selectors undoes it, `chatvault export` updates the files", undo)
			}
			fmt.Fprintln(app.Out)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringSliceVar(&sel.kinds, "kind", nil, "chat kinds: "+strings.Join(view.ChatKinds, ", ")+" (repeat or comma-separate)")
	f.StringVar(&sel.match, "match", "", "words that must all appear in the chat's names, folder or username (case-insensitive)")
	f.IntVar(&sel.maxMessages, "max-messages", 0, "only chats with at most this many messages")
	f.BoolVarP(&dryRun, "dry-run", "n", false, "show what would change and change nothing")
	scope.flag(cmd)
	return cmd
}
