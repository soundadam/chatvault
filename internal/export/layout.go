package export

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/soundadam/chatvault/internal/vault"
)

// Layouts: how a target files its chats' folders.
const (
	// LayoutTiered files each chat under <platform>/<account>/<kind>/, then
	// the user's folder, if any, then the chat. Platform and account are
	// always there, so adding an account or a platform moves nothing.
	LayoutTiered = "tiered"
	// LayoutFlat files each chat under the user's folder, if any, then the
	// chat, as before tiered layouts; the same chat ID in two sources gets
	// the source number added.
	LayoutFlat = "flat"
)

// Layouts are the values Config.Layout takes; empty is tiered.
var Layouts = []string{LayoutTiered, LayoutFlat}

// kindDirs are the chat kinds a tiered layout has a folder for; any other
// kind is filed under other.
var kindDirs = []string{"direct", "group", "official", "openim", "system", "other"}

// chatPaths gives each chat a directory, unique among all chats: in a tiered
// layout platform/account/kind/folder/username, in a flat one
// folder/username. The username never changes, unlike the chat's name, so a
// chat's files stay put when it is renamed; chats.json and each file's title
// give the name. Chats that would share a directory (in a flat layout, the
// same username in two sources) get the source ID added.
func chatPaths(chats []vault.Chat, layout string) map[string]string {
	sorted := make([]*vault.Chat, len(chats))
	for i := range chats {
		sorted[i] = &chats[i]
	}
	slices.SortFunc(sorted, func(a, b *vault.Chat) int {
		if a.SourceID != b.SourceID {
			return int(a.SourceID - b.SourceID)
		}
		return strings.Compare(a.Chat, b.Chat)
	})
	byName := map[string][]*vault.Chat{}
	for _, c := range sorted {
		p := chatDir(c, layout)
		byName[strings.ToLower(p)] = append(byName[strings.ToLower(p)], c)
	}
	out := map[string]string{}
	for _, cs := range byName {
		for i, c := range cs {
			p := chatDir(c, layout)
			if i > 0 || len(cs) > 1 {
				p += fmt.Sprintf(" (%d)", c.SourceID)
			}
			out[key(c.SourceID, c.Chat)] = p
		}
	}
	return out
}

func chatDir(c *vault.Chat, layout string) string {
	var parts []string
	if layout != LayoutFlat {
		parts = append(parts, Clean(platformOf(c)), Clean(c.Account), kindDir(c.Kind))
	}
	for _, p := range strings.Split(c.Folder, "/") {
		if p = Clean(p); p != "" && p != "_" {
			parts = append(parts, p)
		}
	}
	parts = append(parts, Clean(c.Chat))
	if strings.EqualFold(parts[0], AssetsDir) {
		parts[0] += "_" // _assets/ holds clone mode's attachments
	}
	return filepath.Join(parts...)
}

// platformOf is the chat's platform; a chat without one is WeChat's, the
// only platform before there were several.
func platformOf(c *vault.Chat) string { return cmp.Or(c.Platform, "wechat") }

// kindDir is the tiered layout's folder for a chat kind.
func kindDir(kind string) string {
	if slices.Contains(kindDirs, kind) {
		return kind
	}
	return "other"
}

// Clean makes s safe as one path element.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f:
			return -1
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}
		return r
	}, s)
	s = strings.TrimSpace(strings.Trim(s, ". "))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	if s == "" {
		return "_"
	}
	return s
}

func removeEmptyDirs(root string) {
	var dirs []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, d := range slices.Backward(dirs) {
		os.Remove(d) // fails, as wanted, unless empty
	}
}
