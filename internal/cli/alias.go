package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
)

var aliasCSVHeader = []string{"chat", "kind", "messages", "alias", "folder", "hidden", "remark", "nickname", "history", "source"}

func (app *App) newAliasCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "alias",
		Short: "Export and bulk-import canonical chat aliases and folders as CSV",
		Long: `Export active chats with their current remarks, nicknames and name history
to CSV, edit canonical names in a spreadsheet or script, and import them
back into chat_prefs. Once a chat or contact has an alias, upstream renames
in WeChat will not change its display name in direct or group exports.`,
		GroupID: groupBrowse,
	}

	var (
		outPath     string
		kind        string
		top         int
		all         bool
		unaliased   bool
		fillCurrent bool
	)
	exp := &cobra.Command{
		Use:   "export",
		Short: "Write chats and their upstream names to CSV (most active first)",
		Example: `  chatvault alias export --top 200 --out aliases.csv
  chatvault alias export --kind direct --unaliased --fill-current -o aliases.csv`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.aliasExport(cmd.Context(), outPath, kind, top, all, unaliased, fillCurrent)
		},
	}
	exp.Flags().StringVarP(&outPath, "out", "o", "", "output CSV file (default stdout)")
	exp.Flags().StringVar(&kind, "kind", "", "only chats of this kind: direct, group, official, openim")
	exp.Flags().IntVar(&top, "top", 0, "limit to the top N chats by message count (0 = all)")
	exp.Flags().BoolVarP(&all, "all", "a", false, "include hidden chats")
	exp.Flags().BoolVar(&unaliased, "unaliased", false, "only include chats without an alias")
	exp.Flags().BoolVar(&fillCurrent, "fill-current", false, "pre-fill empty alias cells with the current upstream name")

	var dryRun bool
	imp := &cobra.Command{
		Use:   "import <file>",
		Short: "Apply aliases, folders and hidden flags from a CSV file (use - for stdin)",
		Long: `Reads a CSV file produced by 'alias export' (or any CSV with a 'chat'
column and at least one of 'alias', 'folder', 'hidden') and updates only
rows whose values changed. Informational columns (kind, messages, remark,
nickname, history) are ignored on import.`,
		Example: `  chatvault alias import aliases.csv --dry-run
  chatvault alias import aliases.csv && chatvault export`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.aliasImport(cmd.Context(), args[0], dryRun)
		},
	}
	imp.Flags().BoolVar(&dryRun, "dry-run", false, "show what would change without modifying the vault")

	cmd.AddCommand(exp, imp)
	return cmd
}

func (app *App) aliasExport(ctx context.Context, outPath, kind string, top int, all, unaliased, fillCurrent bool) error {
	if top < 0 {
		return errors.New("--top must be >= 0")
	}
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()

	rows, err := v.AliasRows(ctx)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	if err := cw.Write(aliasCSVHeader); err != nil {
		return err
	}
	written := 0
	for _, r := range rows {
		if (r.Hidden && !all) || (kind != "" && r.Kind != kind) || (unaliased && r.Alias != "") {
			continue
		}
		if top > 0 && written >= top {
			break
		}
		alias := r.Alias
		if alias == "" && fillCurrent {
			alias = r.ContactName
		}
		rec := []string{
			r.Chat,
			r.Kind,
			strconv.Itoa(r.Messages),
			alias,
			r.Folder,
			strconv.FormatBool(r.Hidden),
			r.Remark,
			r.Nickname,
			strings.Join(r.History, " | "),
			strconv.FormatInt(r.SourceID, 10),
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

	if outPath == "" {
		_, err := app.Out.Write(buf.Bytes())
		return err
	}
	if strings.HasPrefix(outPath, "~/") {
		home, _ := os.UserHomeDir()
		outPath = home + outPath[1:]
	}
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
	fmt.Fprintf(app.Out, "wrote %d chats to %s\n", written, outPath)
	return nil
}

func (app *App) aliasImport(ctx context.Context, path string, dryRun bool) error {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(app.In)
	} else {
		if strings.HasPrefix(path, "~/") {
			home, _ := os.UserHomeDir()
			path = home + path[1:]
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	// Strip UTF-8 BOM if saved by Excel / Numbers.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})

	cr := csv.NewReader(bytes.NewReader(data))
	records, err := cr.ReadAll()
	if err != nil {
		return fmt.Errorf("parse CSV: %w", err)
	}
	if len(records) == 0 {
		return errors.New("CSV is empty")
	}

	col := map[string]int{}
	for i, h := range records[0] {
		name := strings.ToLower(strings.TrimSpace(h))
		if name != "" {
			col[name] = i
		}
	}
	chatCol, ok := col["chat"]
	if !ok {
		return errors.New("CSV header must include a 'chat' column")
	}
	aliasCol, hasAlias := col["alias"]
	folderCol, hasFolder := col["folder"]
	hiddenCol, hasHidden := col["hidden"]
	sourceCol, hasSource := col["source"]
	if !hasAlias && !hasFolder && !hasHidden {
		return errors.New("CSV header must include at least one of 'alias', 'folder', 'hidden'")
	}

	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()

	sources, err := v.Sources(ctx)
	if err != nil {
		return err
	}
	validSources := map[int64]bool{}
	for _, s := range sources {
		validSources[s.ID] = true
	}
	if len(sources) == 0 {
		return errors.New("vault has no sources yet; run `chatvault sync` first")
	}

	existing, err := v.Prefs(ctx)
	if err != nil {
		return err
	}

	seen := map[vault.PrefID]int{}
	var updates []vault.PrefUpdate
	var diffs []string
	unchanged := 0

	for i, rec := range records[1:] {
		lineNo := i + 2
		chat := strings.TrimSpace(rec[chatCol])
		if chat == "" {
			continue
		}
		var sourceID int64
		if hasSource && strings.TrimSpace(rec[sourceCol]) != "" {
			id, err := strconv.ParseInt(strings.TrimSpace(rec[sourceCol]), 10, 64)
			if err != nil || !validSources[id] {
				return fmt.Errorf("line %d: unknown source %q", lineNo, rec[sourceCol])
			}
			sourceID = id
		} else if len(sources) == 1 {
			sourceID = sources[0].ID
		} else {
			return fmt.Errorf("line %d: vault has %d sources; 'source' column is required", lineNo, len(sources))
		}

		pid := vault.PrefID{SourceID: sourceID, Chat: chat}
		if prevLine, dup := seen[pid]; dup {
			return fmt.Errorf("line %d: duplicate entry for %s (first seen on line %d)", lineNo, chat, prevLine)
		}
		seen[pid] = lineNo

		cur := existing[pid]
		var pref vault.Pref
		var changes []string

		if hasAlias {
			val := strings.TrimSpace(rec[aliasCol])
			if val != cur.Alias {
				pref.Alias = &val
				changes = append(changes, fmt.Sprintf("alias %q → %q", cur.Alias, val))
			}
		}
		if hasFolder {
			val := strings.Trim(strings.TrimSpace(rec[folderCol]), "/")
			if val != cur.Folder {
				pref.Folder = &val
				changes = append(changes, fmt.Sprintf("folder %q → %q", cur.Folder, val))
			}
		}
		if hasHidden {
			val, err := parseBoolCell(rec[hiddenCol])
			if err != nil {
				return fmt.Errorf("line %d (%s): %w", lineNo, chat, err)
			}
			if val != cur.Hidden {
				pref.Hidden = &val
				changes = append(changes, fmt.Sprintf("hidden %v → %v", cur.Hidden, val))
			}
		}

		if len(changes) == 0 {
			unchanged++
			continue
		}
		updates = append(updates, vault.PrefUpdate{SourceID: sourceID, Chat: chat, Pref: pref})
		diffs = append(diffs, fmt.Sprintf("  %s: %s", chat, strings.Join(changes, ", ")))
	}

	if dryRun {
		for _, d := range diffs {
			fmt.Fprintln(app.Out, d)
		}
		fmt.Fprintf(app.Out, "dry run: %d would update, %d unchanged\n", len(updates), unchanged)
		return nil
	}
	if err := v.SetPrefs(ctx, updates); err != nil {
		return err
	}
	if len(updates) == 0 {
		fmt.Fprintf(app.Out, "0 updated, %d unchanged\n", unchanged)
		return nil
	}
	fmt.Fprintf(app.Out, "%d updated, %d unchanged; run `chatvault export` to apply\n", len(updates), unchanged)
	return nil
}

func parseBoolCell(s string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "false", "0", "no", "n":
		return false, nil
	case "true", "1", "yes", "y":
		return true, nil
	default:
		return false, fmt.Errorf("invalid hidden value %q (expected true/false)", s)
	}
}
