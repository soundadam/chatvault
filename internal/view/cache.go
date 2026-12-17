package view

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/export"
	"github.com/soundadam/chatvault/internal/vault"
)

var (
	// cachedVoice is a playable copy of the voice note whose hash it bears.
	cachedVoice = regexp.MustCompile(`^audio/([0-9a-f]{2})/([0-9a-f]{64})\.[a-z0-9]+$`)
	// cacheTemp is a transcode that never finished (<file>.tmp.<format>).
	cacheTemp = regexp.MustCompile(`\.tmp\.[a-z0-9]+$`)
)

// cacheTempAge is how old an unfinished transcode must be before prune takes
// it, so one being written by a running export is left alone.
const cacheTempAge = 10 * time.Minute

// CacheUsage is how many files, and bytes in them, a part of the cache is.
type CacheUsage struct {
	Files int
	Bytes int64
}

// PruneCache deletes from the cache folder dir what nothing needs: with all,
// every file; otherwise unfinished transcodes older than cacheTempAge and
// playable copies of voice notes v no longer holds, leaving files it does
// not recognise alone. Folders left empty go too. With dryRun nothing is
// deleted and would is told each file instead. Links are never followed:
// WalkDir does not descend into them and os.Remove unlinks.
func PruneCache(ctx context.Context, v *vault.Vault, dir string, all, dryRun bool, would func(path string)) (CacheUsage, error) {
	var removed CacheUsage
	var keep map[string]bool // hashes of stored voice notes
	if !all {
		var err error
		if keep, err = storedVoice(ctx, v); err != nil {
			return removed, err
		}
	}
	var dirs []string
	now := time.Now()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !all {
			rel, _ := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			switch m := cachedVoice.FindStringSubmatch(rel); {
			case !info.Mode().IsRegular():
				return nil
			case cacheTemp.MatchString(rel):
				if now.Sub(info.ModTime()) < cacheTempAge {
					return nil
				}
			case m != nil && m[1] == m[2][:2]:
				if keep[m[2]] {
					return nil
				}
			default:
				return nil // not ours to judge
			}
		}
		removed.Files++
		removed.Bytes += info.Size()
		if dryRun {
			if would != nil {
				would(p)
			}
			return nil
		}
		return os.Remove(p)
	})
	if err != nil {
		return removed, err
	}
	if !dryRun {
		// Deepest first, so a folder emptied by its children goes too;
		// os.Remove fails on (and so keeps) folders that still hold files.
		slices.Reverse(dirs)
		for _, d := range dirs {
			os.Remove(d)
		}
	}
	return removed, nil
}

// storedVoice returns the hashes of the voice notes the vault holds.
func storedVoice(ctx context.Context, v *vault.Vault) (map[string]bool, error) {
	rows, err := v.DB.QueryContext(ctx, `SELECT DISTINCT sha256 FROM attachments
		WHERE role = 'voice' AND status = 'stored' AND sha256 IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out[strings.ToLower(sha)] = true
	}
	return out, rows.Err()
}

// VoiceLinkingTargets are the export targets whose files link into
// <vault>/cache: relative media links with voice notes made playable.
func VoiceLinkingTargets(ctx context.Context, v *vault.Vault) ([]string, error) {
	ts, err := export.Targets(ctx, v)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range ts {
		mode := t.Config.MediaMode
		if (mode == "" || mode == export.MediaRelative) && t.Config.Voice != "" && t.Config.Voice != "orig" {
			out = append(out, t.Name)
		}
	}
	return out, nil
}
