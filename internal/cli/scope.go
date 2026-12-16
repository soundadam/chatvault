package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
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

Each kind of chat (direct, group, openim, official, system, other) is a
track that can set its own mode, which overrides the account's for unmarked
chats of that kind: ` + "`chatvault scope kind group selected`" + `. A chat's own include or
exclude mark wins over both. ` + "`chatvault scope preset pick`" + ` is mode selected with no
kind override, a pure whitelist: only the chats you include sync.
` + "`chatvault scope preset curated`" + ` is mode selected with direct chats all, so groups
and the rest wait to be picked one by one; ` + "`chatvault scope preset full`" + ` is mode
all with no kind override. Presets keep the chats' marks.

To choose before any message is synced, run ` + "`chatvault sync --catalog`" + ` first:
it stores contacts and the chat list only.

The vault only ever grows: excluding a chat stops new messages of it from
being stored, but what the vault already has of it stays. Including a chat
again, or going back to mode "all", makes the next sync read the account's
databases in full once, so the messages missed meanwhile are stored too.`,
		Example: `  chatvault sync --catalog              # contacts and chat list, no messages
  chatvault scope --all                 # every chat, numbered, with its scope
  chatvault scope preset pick           # only the chats you include sync
  chatvault scope preset curated        # one-to-one chats in, the rest picked
  chatvault scope kind official selected
  chatvault scope mode selected
  chatvault scope include "Family" 3 wxid_abc
  chatvault scope exclude "Noisy group"
  chatvault scope clear "Family"        # back to the mode's default
  chatvault sync`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.withScope(cmd.Context(), &scope, func(v *vault.Vault, src vault.Source, chats []vault.ScopeChat) error {
				ss, err := v.SyncScope(cmd.Context(), src.ID)
				if err != nil {
					return err
				}
				printScope(app.Out, &scope, src, ss, chats, all)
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
				if s.Mode == vault.ScopeSelected && len(s.Include) == 0 && !slices.Contains(slices.Collect(maps.Values(s.KindModes)), vault.ScopeAll) {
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
	kind := &cobra.Command{
		Use:   "kind <kind> all|selected|clear",
		Short: "Set the mode one kind of chat follows (a track), or clear it back to the account's",
		Long: `kind sets the mode unmarked chats of one kind follow, overriding the
account's mode: all syncs every chat of the kind but the excluded ones,
selected only the included ones, and clear drops the override so the kind
follows the account's mode again. The kinds are ` + strings.Join(vault.ScopeKinds, ", ") + `.

Turning a kind to selected keeps what the vault has of its chats
(append-only); turning it back to all makes the next sync backfill them.`,
		Example: `  chatvault scope kind group selected   # groups only when included
  chatvault scope kind direct all
  chatvault scope kind group clear      # groups follow the account's mode`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(2)(cmd, args); err != nil {
				return err
			}
			if !vault.IsScopeKind(args[0]) {
				return fmt.Errorf("scope kind %q: want one of %s", args[0], strings.Join(vault.ScopeKinds, ", "))
			}
			if _, ok := kindModeArg(args[1]); !ok {
				return fmt.Errorf("mode %q for %s: want %s, %s or clear", args[1], args[0], vault.ScopeAll, vault.ScopeSelected)
			}
			return nil
		},
		ValidArgs: vault.ScopeKinds,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			k := args[0]
			m, _ := kindModeArg(args[1])
			return app.withScope(ctx, &scope, func(v *vault.Vault, src vault.Source, _ []vault.ScopeChat) error {
				if err := v.SetScopeKindMode(ctx, src.ID, k, m); err != nil {
					return err
				}
				s, err := v.SyncScope(ctx, src.ID)
				if err != nil {
					return err
				}
				chats, err := v.ScopeChats(ctx, src.ID)
				if err != nil {
					return err
				}
				eff := s.EffectiveKindMode(k)
				if m == "" {
					fmt.Fprintf(app.Out, "%s: %s chats follow the account's mode (%s) again\n", scope.label(src.ID), k, eff)
				} else {
					fmt.Fprintf(app.Out, "%s: %s chats follow mode %s\n", scope.label(src.ID), k, eff)
				}
				t := kindTrack(s, chats, k)
				fmt.Fprintf(app.Out, "%s: %d of %d known %s in scope\n", k, t.in, t.total, "chat"+plural(t.total))
				if eff == vault.ScopeSelected && t.in == 0 {
					fmt.Fprintf(app.Out, "no %s chat is included yet: sync stores none of them until you run `chatvault scope include <chat>`\n", k)
				}
				return app.scopeNotes(ctx, v, src)
			})
		},
	}
	preset := &cobra.Command{
		Use:   "preset pick|curated|full",
		Short: "Set the account's mode and kind tracks at once: pick, curated or full",
		Long: `preset sets the account's mode and every kind track in one step:

  pick     mode selected with no kind override: a pure whitelist, only the
           chats included one by one are synced, of every kind
  curated  mode selected with direct chats all: one-to-one chats are synced,
           groups, openim, official accounts and system chats only when
           included one by one
  full     mode all with no kind override: every chat but the excluded ones

The chats' own include and exclude marks are kept either way.`,
		Example: `  chatvault scope preset pick           # then: chatvault scope include "Family" "Alice"
  chatvault scope preset curated
  chatvault scope preset full           # back to everything`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return err
			}
			if !slices.Contains(vault.ScopePresets, args[0]) {
				return fmt.Errorf("scope preset %q: want %s, %s or %s", args[0], vault.ScopePresetPick, vault.ScopePresetCurated, vault.ScopePresetFull)
			}
			return nil
		},
		ValidArgs: vault.ScopePresets,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			return app.withScope(ctx, &scope, func(v *vault.Vault, src vault.Source, _ []vault.ScopeChat) error {
				if err := v.ApplyScopePreset(ctx, src.ID, args[0]); err != nil {
					return err
				}
				s, err := v.SyncScope(ctx, src.ID)
				if err != nil {
					return err
				}
				chats, err := v.ScopeChats(ctx, src.ID)
				if err != nil {
					return err
				}
				fmt.Fprintf(app.Out, "%s: preset %s, mode %s\n", scope.label(src.ID), args[0], s.Mode)
				printTracks(app.Out, src, s, chats)
				if args[0] == vault.ScopePresetPick && len(s.Include) == 0 {
					fmt.Fprintln(app.Out, "no chat is included yet: sync stores no messages of this account until you run `chatvault scope include <chat>`")
				}
				return app.scopeNotes(ctx, v, src)
			})
		},
	}
	cmd.AddCommand(mode, kind, preset,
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
		fmt.Fprintf(w, "%d out-of-scope %s keep the %d %s the vault has (append-only); new ones are not stored\n",
			kept, "chat"+plural(kept), msgs, "message"+plural(msgs))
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

// kindModeArg maps `scope kind`'s mode argument to SetScopeKindMode's:
// clear is "".
func kindModeArg(arg string) (string, bool) {
	switch arg {
	case vault.ScopeAll, vault.ScopeSelected:
		return arg, true
	case "clear":
		return "", true
	}
	return "", false
}

// track is one kind of chat of an account: the mode its unmarked chats
// follow and how many of its known chats are in scope.
type track struct {
	kind, mode string
	in, total  int
}

func kindTrack(s *vault.SyncScope, chats []vault.ScopeChat, kind string) track {
	t := track{kind: kind, mode: s.EffectiveKindMode(kind)}
	for i := range chats {
		if chats[i].Kind == kind {
			t.total++
			if chats[i].InScope {
				t.in++
			}
		}
	}
	return t
}

// platformKinds are the tracks shown for a platform even with no chat:
// other ones show only when they have a chat or an override.
var platformKinds = map[string][]string{
	"wechat": {"direct", "group", "openim", "official"},
	"qq":     {"direct", "group", "system"},
}

// scopeTracks lists the account's tracks in vault.ScopeKinds order: the
// platform's own kinds, and any other kind that has a chat or an override.
func scopeTracks(src vault.Source, s *vault.SyncScope, chats []vault.ScopeChat) []track {
	base, ok := platformKinds[src.Platform]
	if !ok {
		base = []string{"direct", "group"}
	}
	var out []track
	for _, k := range vault.ScopeKinds {
		t := kindTrack(s, chats, k)
		if t.total == 0 && s.KindModes[k] == "" && !slices.Contains(base, k) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func tracksLine(ts []track) string {
	parts := make([]string, len(ts))
	for i, t := range ts {
		parts[i] = fmt.Sprintf("%s:%s (%d/%d)", t.kind, t.mode, t.in, t.total)
	}
	return strings.Join(parts, "  ")
}

// printTracks lists each track on a line of its own, saying whether its mode
// is its own or the account's.
func printTracks(w io.Writer, src vault.Source, s *vault.SyncScope, chats []vault.ScopeChat) {
	for _, t := range scopeTracks(src, s, chats) {
		from := "account's mode"
		if s.KindModes[t.kind] != "" {
			from = "own mode"
		}
		fmt.Fprintf(w, "  %-9s %-8s  %-14s  %d/%d in scope\n", t.kind, t.mode, from, t.in, t.total)
	}
}

func printScope(w io.Writer, scope *accountScope, src vault.Source, ss *vault.SyncScope, chats []vault.ScopeChat, all bool) {
	s := ss.Mode
	if s == "" {
		s = vault.ScopeAll
	}
	what := map[string]string{
		vault.ScopeAll:      "every chat but the excluded ones",
		vault.ScopeSelected: "only the included chats",
	}[s]
	if len(ss.KindModes) > 0 {
		what += ", except where a kind's own mode (tracks) says otherwise"
	}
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
	fmt.Fprintf(w, "tracks    %s\n", tracksLine(scopeTracks(src, ss, chats)))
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
			fmt.Fprintf(w, "\n%5s  %-8s  %-8s  %-7s  %8s  %s\n", "#", "state", "kind", "mark", "messages", "chat")
		}
		shown++
		name := c.Name()
		if name != c.Chat.Chat {
			name += " (" + c.Chat.Chat + ")"
		}
		fmt.Fprintf(w, "%5d  %-8s  %-8s  %-7s  %8d  %s\n", i+1, scopeState(c), or(c.Kind, "-"), or(c.Mark, "-"), c.Count, name)
	}
	if !all && shown < len(chats) {
		fmt.Fprintf(w, "\n%d more; `chatvault scope --all` lists every chat\n", len(chats)-shown)
	}
	fmt.Fprintln(w)
}
