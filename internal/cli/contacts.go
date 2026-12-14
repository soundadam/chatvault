package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newContactsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "contacts",
		Short: "Audit, inspect and name contacts, including people who only speak in groups",
		Long: `Contacts are the vault's chats plus the people who only ever speak in group
chats. 'audit' lists what needs attention (unaliased active chats, upstream
renames since you last reviewed a name, names shared by several accounts,
busy group speakers without an alias); 'show' prints everything that helps
recognise someone; 'set' names, files, tags and annotates them.`,
		GroupID: groupBrowse,
	}
	cmd.AddCommand(app.newContactsAuditCommand(), app.newContactsShowCommand(), app.newContactsSetCommand())
	return cmd
}

func (app *App) newContactsAuditCommand() *cobra.Command {
	var format string
	var o vault.AuditOptions
	var scope accountScope
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "List unaliased chats, upstream name drift, name collisions and unaliased group speakers",
		Example: `  chatvault contacts audit
  chatvault contacts audit --top 0 --include-group-members --format json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "table" && format != "json" {
				return fmt.Errorf("--format must be table or json, not %q", format)
			}
			if o.Top < 0 {
				return errors.New("--top must be >= 0")
			}
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := scope.load(cmd.Context(), v); err != nil {
				return err
			}
			o.Sources = scope.ids()
			a, err := v.ContactAudit(cmd.Context(), o)
			if err != nil {
				return err
			}
			if format == "json" {
				enc := json.NewEncoder(app.Out)
				enc.SetIndent("", "  ")
				return enc.Encode(a)
			}
			return printAudit(app.Out, a)
		},
	}
	cmd.Flags().StringVar(&format, "format", "table", "output format: table or json")
	cmd.Flags().IntVar(&o.Top, "top", 20, "at most N entries per section (0 = all)")
	cmd.Flags().BoolVar(&o.IncludeGroupMembers, "include-group-members", false,
		"check every group-only speaker for name collisions, not only aliased ones")
	scope.flag(cmd)
	return cmd
}

func printAudit(w io.Writer, a *vault.Audit) error {
	fmt.Fprintf(w, "%d unaliased chats, %d drifted names, %d name collisions, %d unaliased group speakers\n",
		a.UnaliasedTotal, a.DriftedTotal, a.CollisionsTotal, a.SpeakersTotal)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	section := func(title string, shown, total int, header string) bool {
		if shown == 0 {
			return false
		}
		more := ""
		if total > shown {
			more = fmt.Sprintf(" (top %d of %d)", shown, total)
		}
		tw.Flush()
		fmt.Fprintf(w, "\n%s%s\n", title, more)
		fmt.Fprintln(tw, header)
		return true
	}
	if section("Unaliased active chats", len(a.Unaliased), a.UnaliasedTotal, "NAME\tKIND\tMESSAGES\tLAST\tCHAT") {
		for _, c := range a.Unaliased {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", c.Name, c.Kind, c.DirectMessages, day(c.Last), c.Username)
		}
	}
	if section("Upstream names that changed since review", len(a.Drifted), a.DriftedTotal, "ALIAS\tUPSTREAM\tCHAT") {
		for _, c := range a.Drifted {
			old := c.ReviewedName
			if c.ReviewedAt == 0 {
				old = "(not reviewed)"
			}
			fmt.Fprintf(tw, "%s\t%s → %s\t%s\n", orDash(c.Alias), orDash(old), orDash(c.UpstreamName), c.Username)
		}
	}
	if section("Names shared by several accounts", len(a.Collisions), a.CollisionsTotal, "NAME\tKIND\tMESSAGES\tCHAT") {
		for _, col := range a.Collisions {
			for _, c := range col.Members {
				fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", c.Name, c.Kind, c.Messages(), c.Username)
			}
		}
	}
	if section("Unaliased group speakers", len(a.Speakers), a.SpeakersTotal, "NAME\tGROUP MESSAGES\tLAST\tUSERNAME") {
		for _, c := range a.Speakers {
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", c.Name, c.GroupMessages, day(c.Last), c.Username)
		}
	}
	return tw.Flush()
}

func (app *App) newContactsShowCommand() *cobra.Command {
	var scope accountScope
	cmd := &cobra.Command{
		Use:   "show <chat-or-username>",
		Short: "Show a contact's upstream names, your settings, name history, groups and recent messages",
		Example: `  chatvault contacts show wxid_abc123
  chatvault contacts show 老张`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			src, user, err := scope.resolveContact(ctx, v, args[0])
			if err != nil {
				return err
			}
			d, err := v.ContactDetail(ctx, src, user)
			if err != nil {
				return err
			}
			printContact(app.Out, d)
			return nil
		},
	}
	scope.flag(cmd)
	return cmd
}

func printContact(w io.Writer, d *vault.ContactDetail) {
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(w, "%-10s %s\n", k, v)
		}
	}
	kind := d.Kind
	if d.GroupOnly {
		kind = "member (speaks only in groups)"
	}
	fmt.Fprintf(w, "%s (%s)\n", d.Name, d.Username)
	line("kind", kind)
	line("remark", d.Remark)
	line("nickname", d.Nickname)
	line("wechat id", d.PlatformID)
	line("alias", d.Alias)
	line("folder", d.Folder)
	line("tags", strings.Join(d.Tags, ", "))
	line("note", d.Note)
	if d.Hidden {
		line("hidden", "yes")
	}
	if d.ReviewedAt > 0 {
		r := time.Unix(d.ReviewedAt, 0).Format("2006-01-02 15:04")
		if d.ReviewedName != "" {
			r += fmt.Sprintf(" as %q", d.ReviewedName)
		}
		line("reviewed", r)
	}
	if d.Drifted {
		line("drift", fmt.Sprintf("upstream name is now %q: check the alias, then `contacts set --reviewed`", d.UpstreamName))
	}
	if d.Collides {
		line("collision", "another account has the same name")
	}
	line("history", strings.Join(d.History, " | "))
	act := fmt.Sprintf("%d messages in its chat, %d sent in groups", d.DirectMessages, d.GroupMessages)
	if d.GroupOnly {
		act = fmt.Sprintf("%d messages sent in groups", d.GroupMessages)
	}
	if d.Last > 0 {
		act += fmt.Sprintf(", %s – %s", day(d.First), day(d.Last))
	}
	line("activity", act)
	if len(d.Groups) > 0 {
		fmt.Fprintf(w, "\nshared groups\n")
		for _, g := range d.Groups[:min(len(d.Groups), 10)] {
			fmt.Fprintf(w, "  %s (%d, last %s)\n", g.Name, g.Messages, day(g.Last))
		}
		if len(d.Groups) > 10 {
			fmt.Fprintf(w, "  … and %d more\n", len(d.Groups)-10)
		}
	}
	if len(d.Recent) > 0 {
		fmt.Fprintf(w, "\nrecent messages\n")
		for _, s := range d.Recent {
			fmt.Fprintf(w, "  %s  %s: %s\n", time.Unix(s.Time, 0).Format("2006-01-02 15:04"), s.ChatName, s.Text)
		}
	}
}

func (app *App) newContactsSetCommand() *cobra.Command {
	var alias, folder, tags, note string
	var hide, unhide, reviewed bool
	var scope accountScope
	cmd := &cobra.Command{
		Use:   "set <chat-or-username>",
		Short: "Set a contact's alias, folder, tags, note or visibility, or mark its name reviewed",
		Long: `Changes only the settings whose flags are given. Works for chats and for
people who only speak in groups: an alias names them in every group export.
Setting --alias, or --reviewed, records the current upstream name, so
'contacts audit' notices when it changes again.`,
		Example: `  chatvault contacts set wxid_abc123 --alias "Li Lei" --tags work,college
  chatvault contacts set 老张 --note "met at the 2019 offsite" --folder friends
  chatvault contacts set wxid_abc123 --reviewed`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			f := cmd.Flags()
			var p vault.Pref
			var changed []string
			if f.Changed("alias") {
				p.Alias = &alias
				changed = append(changed, fmt.Sprintf("alias %q", strings.TrimSpace(alias)))
			}
			if f.Changed("folder") {
				folder = strings.Trim(strings.TrimSpace(folder), "/")
				p.Folder = &folder
				changed = append(changed, fmt.Sprintf("folder %q", folder))
			}
			if hide || unhide {
				p.Hidden = &hide
				changed = append(changed, fmt.Sprintf("hidden %v", hide))
			}
			if f.Changed("tags") {
				tags = vault.NormalizeTags(tags)
				p.Tags = &tags
				changed = append(changed, fmt.Sprintf("tags %q", tags))
			}
			if f.Changed("note") {
				p.Note = &note
				changed = append(changed, fmt.Sprintf("note %q", strings.TrimSpace(note)))
			}
			if reviewed {
				p.Reviewed = true
				changed = append(changed, "reviewed")
			}
			if len(changed) == 0 {
				return errors.New("nothing to set: give --alias, --folder, --tags, --note, --hide, --unhide or --reviewed")
			}
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			src, user, err := scope.resolveContact(ctx, v, args[0])
			if err != nil {
				return err
			}
			if err := v.SetPref(ctx, src, user, p); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "%s: %s\n", user, strings.Join(changed, ", "))
			if p.Alias != nil || p.Folder != nil || p.Hidden != nil {
				fmt.Fprintln(app.Out, "exports follow on the next sync/export")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&alias, "alias", "", `name to use instead of the upstream one ("" = back to upstream)`)
	cmd.Flags().StringVar(&folder, "folder", "", "folder in exports, e.g. family or work/team")
	cmd.Flags().StringVar(&tags, "tags", "", "comma-separated tags, replacing the current ones")
	cmd.Flags().StringVar(&note, "note", "", "short note: who they are, how you met")
	cmd.Flags().BoolVar(&hide, "hide", false, "leave out of lists and exports")
	cmd.Flags().BoolVar(&unhide, "unhide", false, "undo --hide")
	cmd.Flags().BoolVar(&reviewed, "reviewed", false, "acknowledge the current upstream name (clears drift)")
	cmd.MarkFlagsMutuallyExclusive("hide", "unhide")
	scope.flag(cmd)
	return cmd
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
