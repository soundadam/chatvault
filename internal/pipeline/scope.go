package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/soundadam/chatvault/internal/vault"
)

// Selective sync. Which chats a sync stores is the source's scope in the
// vault (vault.SyncScope); the vault enforces it in Run.Messages, so every
// driver follows it without knowing. What the pipeline adds is backfill.
//
// Drivers sync incrementally by database: state.json marks each decrypted
// database merged once read, and only databases that changed are read
// again. Messages of a chat left out while it was out of scope sit in
// databases already marked merged, so re-including the chat would not bring
// them back. The vault remembers such chats (chat_catalog.skipped); when one
// is in scope again, scopeMerge marks every database of the source unmerged
// before Merge, so the source is read in full once. The vault keys messages
// by chat and message key, so what is already there is not added twice.

// catalogMode readies a catalog-only sync (Options.Catalog): contacts and
// the chat list, no messages, so nothing to parse, archive, export or back
// up.
func catalogMode(ctx context.Context, opt Options) (context.Context, Options) {
	if !opt.Catalog {
		return ctx, opt
	}
	opt.NoMedia, opt.NoExport, opt.NoBackup = true, true, true
	return vault.CatalogOnly(ctx), opt
}

// scopeMerge runs before a source's Merge. When chats in scope had
// messages left out, it marks the source's databases unmerged so Merge reads
// them all, and returns a done func to call once Merge succeeded.
func scopeMerge(ctx context.Context, v *vault.Vault, src vault.Source, progress func(Event)) (func() error, error) {
	nop := func() error { return nil }
	if vault.IsCatalogOnly(ctx) {
		return nop, nil
	}
	n, err := v.PendingBackfill(ctx, src.ID)
	if err != nil || n == 0 {
		return nop, err
	}
	path := filepath.Join(v.SourceDir(src.Platform, src.Account), "state.json")
	reset, err := unmergeState(path)
	if err != nil {
		return nil, fmt.Errorf("backfill: %w", err)
	}
	progress(Event{Stage: StageMerge, Item: fmt.Sprintf("backfill: %d chats back in scope, reading %d databases again", n, reset)})
	return func() error { return v.ClearSkipped(ctx, src.ID) }, nil
}

// unmergeState sets every "merged" flag in a driver's state file to false
// and reports how many it set. The file is read and rewritten in place
// (atomically, 0600); nothing of it is printed. A missing file has nothing
// merged.
func unmergeState(path string) (int, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // keep sizes and times exact
	var st any
	if err := dec.Decode(&st); err != nil {
		return 0, fmt.Errorf("%s: not JSON", filepath.Base(path))
	}
	n := unmerge(st)
	if n == 0 {
		return 0, nil
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.json")
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return 0, err
	}
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return n, os.Rename(tmp.Name(), path)
}

// unmerge sets each "merged": true below x to false, counting them.
func unmerge(x any) int {
	n := 0
	switch x := x.(type) {
	case map[string]any:
		for k, val := range x {
			if b, ok := val.(bool); ok && k == "merged" {
				if b {
					x[k] = false
					n++
				}
				continue
			}
			n += unmerge(val)
		}
	case []any:
		for _, val := range x {
			n += unmerge(val)
		}
	}
	return n
}
