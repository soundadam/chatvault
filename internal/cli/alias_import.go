package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

// aliasImport applies the alias, folder, hidden, tags and note columns of a
// CSV; columns that are missing leave their prefs alone. With an account
// (scope), rows without a source are that account's and rows of other
// accounts are skipped.
func (app *App) aliasImport(ctx context.Context, path string, dryRun bool, scope *accountScope) error {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(app.In)
	} else {
		data, err = os.ReadFile(view.ExpandHome(path))
	}
	if err != nil {
		return err
	}
	// Strip UTF-8 BOM if saved by Excel / Numbers.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})

	cr := csv.NewReader(bytes.NewReader(data))
	cr.FieldsPerRecord = -1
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
		if _, dup := col[name]; name != "" && !dup {
			col[name] = i
		}
	}
	if _, ok := col["chat"]; !ok {
		return errors.New("CSV header must include a 'chat' column")
	}
	editable := []string{"alias", "folder", "hidden", "tags", "note"}
	has := false
	for _, c := range editable {
		_, ok := col[c]
		has = has || ok
	}
	if !has {
		return errors.New("CSV header must include at least one of 'alias', 'folder', 'hidden', 'tags', 'note'")
	}
	cell := func(rec []string, name string) (string, bool) {
		i, ok := col[name]
		if !ok {
			return "", false
		}
		if i >= len(rec) {
			return "", true
		}
		return strings.TrimSpace(rec[i]), true
	}

	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()

	if err := scope.load(ctx, v); err != nil {
		return err
	}
	sources := scope.sources
	if len(sources) == 0 {
		return errors.New("vault has no sources yet; run `chatvault sync` first")
	}
	validSources := map[int64]bool{}
	for _, s := range sources {
		validSources[s.ID] = true
	}

	existing, err := v.Prefs(ctx)
	if err != nil {
		return err
	}

	seen := map[vault.PrefID]int{}
	var updates []vault.PrefUpdate
	var diffs []string
	unchanged, skipped, exportsChange := 0, 0, false

	for i, rec := range records[1:] {
		lineNo := i + 2
		chat, _ := cell(rec, "chat")
		if chat == "" {
			continue
		}
		var sourceID int64
		if src, ok := cell(rec, "source"); ok && src != "" {
			id, err := strconv.ParseInt(src, 10, 64)
			if err != nil || !validSources[id] {
				return fmt.Errorf("line %d: unknown source %q", lineNo, src)
			}
			sourceID = id
		} else if scope.only != 0 {
			sourceID = scope.only
		} else if len(sources) == 1 {
			sourceID = sources[0].ID
		} else {
			return fmt.Errorf("line %d: vault has %d sources; 'source' column (or --account) is required", lineNo, len(sources))
		}
		if !scope.has(sourceID) {
			skipped++
			continue
		}

		pid := vault.PrefID{SourceID: sourceID, Chat: chat}
		if prevLine, dup := seen[pid]; dup {
			return fmt.Errorf("line %d: duplicate entry for %s (first seen on line %d)", lineNo, chat, prevLine)
		}
		seen[pid] = lineNo

		cur := existing[pid]
		var pref vault.Pref
		var changes []string
		str := func(name, old string, val string, dst **string) {
			if val != old {
				*dst = &val
				changes = append(changes, fmt.Sprintf("%s %q → %q", name, old, val))
			}
		}
		if val, ok := cell(rec, "alias"); ok {
			str("alias", cur.Alias, val, &pref.Alias)
		}
		if val, ok := cell(rec, "folder"); ok {
			str("folder", cur.Folder, strings.Trim(val, "/"), &pref.Folder)
		}
		if val, ok := cell(rec, "hidden"); ok {
			b, err := parseBoolCell(val)
			if err != nil {
				return fmt.Errorf("line %d (%s): %w", lineNo, chat, err)
			}
			if b != cur.Hidden {
				pref.Hidden = &b
				changes = append(changes, fmt.Sprintf("hidden %v → %v", cur.Hidden, b))
			}
		}
		if val, ok := cell(rec, "tags"); ok {
			str("tags", cur.Tags, vault.NormalizeTags(val), &pref.Tags)
		}
		if val, ok := cell(rec, "note"); ok {
			str("note", cur.Note, val, &pref.Note)
		}

		if len(changes) == 0 {
			unchanged++
			continue
		}
		if pref.Alias != nil || pref.Folder != nil || pref.Hidden != nil {
			exportsChange = true
		}
		updates = append(updates, vault.PrefUpdate{SourceID: sourceID, Chat: chat, Pref: pref})
		diffs = append(diffs, fmt.Sprintf("  %s: %s", chat, strings.Join(changes, ", ")))
	}

	if skipped > 0 {
		fmt.Fprintf(app.Out, "skipped %d rows of other accounts than %s\n", skipped, scope.label(scope.only))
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
	fmt.Fprintf(app.Out, "%d updated, %d unchanged", len(updates), unchanged)
	if exportsChange {
		fmt.Fprint(app.Out, "; run `chatvault export` to apply")
	}
	fmt.Fprintln(app.Out)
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
