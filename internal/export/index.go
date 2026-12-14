package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

type indexEntry struct {
	Chat     string `json:"chat"`
	Source   int64  `json:"source"`
	Platform string `json:"platform,omitempty"`
	Account  string `json:"account,omitempty"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Folder   string `json:"folder,omitempty"`
	Path     string `json:"path"`
	Messages int    `json:"messages"`
	First    string `json:"first,omitempty"`
	Last     string `json:"last,omitempty"`
}

// writeIndex writes chats.json, a list of the exported chats and where
// their files are.
func writeIndex(ctx context.Context, v *vault.Vault, t Target, chats []vault.Chat, paths map[string]string, include func(*vault.Chat) bool) error {
	var idx []indexEntry
	for i := range chats {
		c := &chats[i]
		if !include(c) {
			continue
		}
		e := indexEntry{Chat: c.Chat, Source: c.SourceID, Platform: platformOf(c), Account: c.Account,
			Name: c.Name(), Kind: c.Kind, Folder: c.Folder,
			Path: filepath.ToSlash(paths[key(c.SourceID, c.Chat)]), Messages: c.Count}
		if c.First > 0 {
			e.First = time.Unix(c.First, 0).Format(time.RFC3339)
			e.Last = time.Unix(c.Last, 0).Format(time.RFC3339)
		}
		idx = append(idx, e)
	}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(t.Dir, "chats.json")
	if err := os.WriteFile(p+".tmp", append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}
