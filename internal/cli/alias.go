package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// aliasCSVHeader is what `alias export` writes; alias, folder, hidden, tags
// and note are read back by `alias import`, the rest is for reference.
var aliasCSVHeader = []string{"chat", "kind", "messages", "alias", "folder", "hidden", "tags", "note",
	"remark", "nickname", "history", "source"}

// aliasContextHeader is added by --with-context; import ignores it.
var aliasContextHeader = []string{"shared_groups", "last_active"}

type aliasExportOptions struct {
	outPath, kind               string
	top                         int
	all, unaliased, fillCurrent bool
	groupMembers, withContext   bool
	scope                       accountScope
}

func (app *App) newAliasCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alias",
		Short: "Export and bulk-import canonical chat aliases, folders, tags and notes as CSV",
		Long: `Export active chats with their current remarks, nicknames and name history
to CSV, edit canonical names, folders, tags and notes in a spreadsheet or
script, and import them back into chat_prefs. Once a chat or contact has an
alias, upstream renames in WeChat will not change its display name in direct
or group exports; 'chatvault contacts audit' lists the ones that drifted.`,
		GroupID: groupBrowse,
	}

	var o aliasExportOptions
	exp := &cobra.Command{
		Use:   "export",
		Short: "Write chats (and group speakers) and their upstream names to CSV, most active first",
		Long: `Writes one row per chat: chat, kind, messages, alias, folder, hidden, tags,
note, remark, nickname, history and source. --include-group-members adds the
people who only speak in group chats (kind "member", messages = what they sent
in groups): an alias set on one names them in every group export.
--with-context adds the read-only columns shared_groups (their three busiest
groups) and last_active (YYYY-MM-DD).`,
		Example: `  chatvault alias export --top 200 --out aliases.csv
  chatvault alias export --kind direct --unaliased --fill-current -o aliases.csv
  chatvault alias export --include-group-members --with-context --unaliased -o people.csv`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.aliasExport(cmd.Context(), &o)
		},
	}
	exp.Flags().StringVarP(&o.outPath, "out", "o", "", "output CSV file (default stdout)")
	exp.Flags().StringVar(&o.kind, "kind", "", "only rows of this kind: direct, group, official, openim, member")
	exp.Flags().IntVar(&o.top, "top", 0, "limit to the top N rows by message count (0 = all)")
	exp.Flags().BoolVarP(&o.all, "all", "a", false, "include hidden chats")
	exp.Flags().BoolVar(&o.unaliased, "unaliased", false, "only include rows without an alias")
	exp.Flags().BoolVar(&o.fillCurrent, "fill-current", false, "pre-fill empty alias cells with the current upstream name")
	exp.Flags().BoolVar(&o.groupMembers, "include-group-members", false, "add people who only speak in group chats (kind member)")
	exp.Flags().BoolVar(&o.withContext, "with-context", false, "add read-only shared_groups and last_active columns")
	o.scope.flag(exp)

	var dryRun bool
	var scope accountScope
	imp := &cobra.Command{
		Use:   "import <file>",
		Short: "Apply aliases, folders, hidden flags, tags and notes from a CSV file (use - for stdin)",
		Long: `Reads a CSV file produced by 'alias export' (or any CSV with a 'chat'
column and at least one of 'alias', 'folder', 'hidden', 'tags', 'note') and
updates only rows whose values changed; a column left out is left alone, so
older CSVs without tags or note still import. Informational columns (kind,
messages, remark, nickname, history, shared_groups, last_active) are ignored.
Setting an alias also records the upstream name it was reviewed against, so
'chatvault contacts audit' can tell when it later drifts.`,
		Example: `  chatvault alias import aliases.csv --dry-run
  chatvault alias import aliases.csv && chatvault export`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.aliasImport(cmd.Context(), args[0], dryRun, &scope)
		},
	}
	imp.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change without modifying the vault")
	scope.flag(imp)

	cmd.AddCommand(exp, imp)
	return cmd
}

func (app *App) aliasExport(ctx context.Context, o *aliasExportOptions) error {
	if o.top < 0 {
		return errors.New("--top must be >= 0")
	}
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	if err := o.scope.load(ctx, v); err != nil {
		return err
	}

	rows, err := v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: o.groupMembers})
	if err != nil {
		return err
	}
	hist, err := v.NameHistory(ctx)
	if err != nil {
		return err
	}
	var groups map[vault.PrefID][]vault.SharedGroup
	if o.withContext {
		if groups, err = v.GroupActivity(ctx); err != nil {
			return err
		}
	}
	messages := func(c *vault.Contact) int {
		if c.GroupOnly {
			return c.GroupMessages
		}
		return c.DirectMessages
	}
	slices.SortStableFunc(rows, func(a, b vault.Contact) int {
		if d := messages(&b) - messages(&a); d != 0 {
			return d
		}
		if a.Last != b.Last {
			return int(b.Last - a.Last)
		}
		return strings.Compare(a.Username, b.Username)
	})

	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	header := aliasCSVHeader
	if o.withContext {
		header = append(slices.Clip(header), aliasContextHeader...)
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	written := 0
	for i := range rows {
		r := &rows[i]
		if (r.Hidden && !o.all) || (o.kind != "" && r.Kind != o.kind) || (o.unaliased && r.Alias != "") || !o.scope.has(r.SourceID) {
			continue
		}
		if o.top > 0 && written >= o.top {
			break
		}
		alias := r.Alias
		if alias == "" && o.fillCurrent {
			alias = r.UpstreamName
		}
		id := vault.PrefID{SourceID: r.SourceID, Chat: r.Username}
		rec := []string{
			r.Username, r.Kind, strconv.Itoa(messages(r)), alias, r.Folder, strconv.FormatBool(r.Hidden),
			strings.Join(r.Tags, ","), r.Note, r.Remark, r.Nickname, strings.Join(hist[id], " | "),
			strconv.FormatInt(r.SourceID, 10),
		}
		if o.withContext {
			rec = append(rec, sharedGroupsCell(groups[id], 3), day(r.Last))
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
		written++
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}

	if o.outPath == "" {
		_, err := app.Out.Write(buf.Bytes())
		return err
	}
	outPath := view.ExpandHome(o.outPath)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, outPath); err != nil {
		os.Remove(tmp)
		return err
	}
	fmt.Fprintf(app.Out, "wrote %d rows to %s\n", written, outPath)
	return nil
}

// sharedGroupsCell is "Family (120); Work (30)": the first n groups.
func sharedGroupsCell(gs []vault.SharedGroup, n int) string {
	var parts []string
	for _, g := range gs[:min(n, len(gs))] {
		parts = append(parts, fmt.Sprintf("%s (%d)", g.Name, g.Messages))
	}
	return strings.Join(parts, "; ")
}

// day is t as a local YYYY-MM-DD, or "" for 0.
func day(t int64) string {
	if t == 0 {
		return ""
	}
	return time.Unix(t, 0).Format("2006-01-02")
}
