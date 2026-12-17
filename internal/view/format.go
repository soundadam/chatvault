package view

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// ChatKinds are the values of chats.kind a filter can ask for.
var ChatKinds = []string{"direct", "group", "official", "openim", "other"}

// HumanSize is n bytes as "1.2 MB".
func HumanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Plural is the s that makes an English noun plural, or "" when n is 1.
func Plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Or is s, else def when s is empty.
func Or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// ExpandHome is p with a leading ~ made the user's home folder.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return home + p[1:]
	}
	return p
}

// MultiPlatformSources says whether sources are of more than one platform.
func MultiPlatformSources(sources []vault.Source) bool {
	var first string
	for _, s := range sources {
		if first == "" {
			first = s.Platform
		} else if s.Platform != first {
			return true
		}
	}
	return false
}

// SourceLabel names a source by its account directory ID, else its
// username, else its number. When the vault holds multiple platforms, it
// prefixes the platform tag ("WX · ", "QQ · ").
func SourceLabel(sources []vault.Source, id int64) string {
	if i := slices.IndexFunc(sources, func(s vault.Source) bool { return s.ID == id }); i >= 0 {
		s := sources[i]
		name := s.Account
		if name == "" {
			name = s.Self
		}
		if name != "" {
			if MultiPlatformSources(sources) {
				return source.PlatformTag(s.Platform) + ":" + name
			}
			return name
		}
	}
	return "source " + strconv.FormatInt(id, 10)
}
