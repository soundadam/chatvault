package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newChatsCommand() *cobra.Command {
	var all bool
	var kind string
	var scope accountScope
	cmd := &cobra.Command{
		Use:     "chats [filter]",
		Short:   "List chats, newest first",
		GroupID: groupBrowse,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := scope.load(cmd.Context(), v); err != nil {
				return err
			}
			chats, err := v.Chats(cmd.Context())
			if err != nil {
				return err
			}
			chats = scope.chats(chats)
			q := ""
			if len(args) > 0 {
				q = args[0]
			}
			tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
			head := "#\tNAME\tKIND\tMESSAGES\tLAST\tFOLDER\tCHAT"
			if scope.multi() {
				head += "\tACCOUNT"
			}
			fmt.Fprintln(tw, head)
			for i, c := range chats {
				if (c.Hidden && !all) || (kind != "" && c.Kind != kind) || !matches(&c, q) {
					continue
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\t%s\t%s", i+1, c.Name(), c.Kind, c.Count,
					time.Unix(c.Last, 0).Format("2006-01-02"), c.Folder, c.Chat)
				if scope.multi() {
					fmt.Fprintf(tw, "\t%s", scope.label(c.SourceID))
				}
				fmt.Fprintln(tw)
			}
			return tw.Flush()
		},
	}
	scope.flag(cmd)
	cmd.Flags().BoolVarP(&all, "all", "a", false, "include hidden chats")
	cmd.Flags().StringVar(&kind, "kind", "", "only chats of this kind: direct, group, official, openim")
	return cmd
}

func matches(c *vault.Chat, q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	for _, s := range []string{c.Name(), c.ContactName, c.Chat, c.Folder} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	return false
}

// findChat resolves a chat by its number in `chats`, its username, or a
// name that only one chat has or contains; scope names the accounts of
// chats that match in several.
func findChat(chats []vault.Chat, q string, scope *accountScope) (*vault.Chat, error) {
	if n, err := strconv.Atoi(q); err == nil && n >= 1 && n <= len(chats) {
		return &chats[n-1], nil
	}
	for _, exact := range []func(*vault.Chat) bool{
		func(c *vault.Chat) bool { return c.Chat == q },
		func(c *vault.Chat) bool { return c.Name() == q || c.ContactName == q },
	} {
		var hit []*vault.Chat
		for i := range chats {
			if exact(&chats[i]) {
				hit = append(hit, &chats[i])
			}
		}
		if len(hit) == 1 {
			return hit[0], nil
		}
		if len(hit) > 1 {
			return nil, ambiguousChat(hit, q, scope)
		}
	}
	var hit []*vault.Chat
	for i := range chats {
		if matches(&chats[i], q) {
			hit = append(hit, &chats[i])
		}
	}
	switch len(hit) {
	case 1:
		return hit[0], nil
	case 0:
		return nil, fmt.Errorf("no chat matches %q", q)
	}
	return nil, ambiguousChat(hit, q, scope)
}

func (app *App) newShowCommand() *cobra.Command {
	var month string
	var scope accountScope
	cmd := &cobra.Command{
		Use:     "show <chat>",
		Short:   "Print a chat's messages (one month, the latest by default)",
		GroupID: groupBrowse,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			c, err := scope.findChat(ctx, v, args[0])
			if err != nil {
				return err
			}
			var from time.Time
			if month != "" {
				from, err = time.ParseInLocation("2006-01", month, time.Local)
				if err != nil {
					return fmt.Errorf("--month wants YYYY-MM: %w", err)
				}
			} else {
				from = vault.Month(c.Last)
			}
			names, err := v.Names(ctx, c.SourceID)
			if err != nil {
				return err
			}
			src, err := v.Source(ctx, c.SourceID)
			if err != nil {
				return err
			}
			return v.EntriesWithMedia(ctx, c.SourceID, c.Chat, from.Unix(), from.AddDate(0, 1, 0).Unix(), func(e *vault.Entry) error {
				_, err := fmt.Fprintln(app.Out, formatEntry(e, c, names, src.Self, nil))
				return err
			})
		},
	}
	cmd.Flags().StringVar(&month, "month", "", "month to show, YYYY-MM")
	scope.flag(cmd)
	return cmd
}

// formatEntry is one message on one line, as "01-02 15:04  who: text",
// followed by a badge per attachment drawn with style (nil: plain text).
func formatEntry(e *vault.Entry, c *vault.Chat, names map[string]string, self string, style badgeStyle) string {
	return formatEntryIn(nil, e, c, names, self, style)
}

// formatEntryIn is formatEntry in the interactive screen's language; nil
// keeps the command line's words ("我", "[已撤回]"), which scripts read.
func formatEntryIn(l *loc, e *vault.Entry, c *vault.Chat, names map[string]string, self string, style badgeStyle) string {
	bl, me, recalled := loc{}, "我", " [已撤回]"
	if l != nil {
		bl, me, recalled = *l, l.T("me"), l.T(" [recalled]")
	}
	who := e.Sender
	switch {
	case e.Sender == "":
		who = "?"
	case e.Sender == self:
		who = me
	case e.Sender == c.Chat:
		who = c.Name()
	case names[e.Sender] != "":
		who = names[e.Sender]
	}
	t := time.Unix(e.Time, 0).Format("01-02 15:04")
	text := strings.ReplaceAll(e.Text, "\n", " ⏎ ")
	if e.Kind == "system" || e.Kind == "recall" {
		return fmt.Sprintf("%s  · %s", t, text)
	}
	if b := attachmentBadges(bl, e.Attachments, e.Text, style); b != "" {
		text += " " + b
	}
	if e.Recalled {
		text += recalled
	}
	return fmt.Sprintf("%s  %s: %s", t, who, text)
}

func (app *App) newChatCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "chat",
		Short:   "Name, file and hide chats (kept across syncs, used by exports)",
		GroupID: groupBrowse,
	}
	var alias, folder string
	var hide, show bool
	var scope accountScope
	set := &cobra.Command{
		Use:   "set <chat>",
		Short: "Set a chat's alias, export folder, or visibility",
		Example: `  chatvault chat set 张三 --alias 老张 --folder friends/college
  chatvault chat set 某某公众号 --hide
  chatvault chat set 老张 --alias "" --folder ""   # back to defaults`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			c, err := scope.findChat(ctx, v, args[0])
			if err != nil {
				return err
			}
			var p vault.Pref
			if cmd.Flags().Changed("alias") {
				p.Alias = &alias
			}
			if cmd.Flags().Changed("folder") {
				f := strings.Trim(folder, "/")
				p.Folder = &f
			}
			if hide || show {
				p.Hidden = &hide
			}
			if p == (vault.Pref{}) {
				return errors.New("nothing to set: give --alias, --folder, --hide or --show/--unhide")
			}
			if err := v.SetPref(ctx, c.SourceID, c.Chat, p); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "%s (%s) updated; `chatvault export` moves its files\n", c.Name(), c.Chat)
			return nil
		},
	}
	set.Flags().StringVar(&alias, "alias", "", "name to use instead of the contact's")
	set.Flags().StringVar(&folder, "folder", "", "folder in exports, e.g. family or work/team")
	set.Flags().BoolVar(&hide, "hide", false, "leave out of lists and exports")
	set.Flags().BoolVar(&show, "show", false, "undo --hide")
	set.Flags().BoolVar(&show, "unhide", false, "same as --show")
	set.MarkFlagsMutuallyExclusive("hide", "show")
	set.MarkFlagsMutuallyExclusive("hide", "unhide")
	scope.flag(set)
	cmd.AddCommand(set, app.newChatVisibilityCommand(true), app.newChatVisibilityCommand(false))
	return cmd
}
