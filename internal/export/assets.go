package export

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/soundadam/chatvault/internal/vault"
)

// Media modes: how a target's files link archived attachments.
const (
	// MediaRelative links into <vault>/media/ by relative path: nothing is
	// copied, but the links leave the target's directory.
	MediaRelative = "relative"
	// MediaClone materialises every linked attachment under
	// <target>/_assets/ (an APFS clone where it can, else a copy), so the
	// target is self-contained, as an Obsidian vault wants.
	MediaClone = "clone"
	// MediaNone links nothing: messages keep their [图片] / [文件] text.
	MediaNone = "none"
)

// MediaModes are the values Config.MediaMode takes; empty is relative.
var MediaModes = []string{MediaRelative, MediaClone, MediaNone}

// AssetsDir is the folder of a clone-mode target that holds its attachments.
// chatvault owns it: files there it did not make may be removed.
const AssetsDir = "_assets"

// assets decides, for one export run, what a file links an archived
// attachment as, materialising it first in clone mode.
type assets struct {
	ctx       context.Context
	vaultDir  string
	exportDir string
	mode      string
	voice     string // Config.Voice
	voiceErr  error  // set once the voice tools are found missing

	Transcoded    int   // playable voice copies made
	VoiceFallback int   // voice notes linked as recorded for want of a copy
	Cloned        int   // files materialised under _assets/
	Unavailable   int   // attachments not linked: their archived file is gone
	firstErr      error // why the first of those was not linked
}

func newAssets(ctx context.Context, v *vault.Vault, t Target) *assets {
	mode := t.Config.MediaMode
	if mode == "" {
		mode = MediaRelative
	}
	return &assets{ctx: ctx, vaultDir: v.Dir, exportDir: t.Dir, mode: mode, voice: t.Config.Voice}
}

// place returns the absolute path a file should link for the vault file at
// vaultRel, which in clone mode is first materialised at cloneRel under the
// target's directory. ok is false when nothing is to be linked.
func (s *assets) place(vaultRel, cloneRel string) (abs string, ok bool) {
	src := filepath.Join(s.vaultDir, filepath.FromSlash(vaultRel))
	switch s.mode {
	case MediaNone:
		return "", false
	case MediaClone:
		dst := filepath.Join(s.exportDir, filepath.FromSlash(cloneRel))
		if err := s.materialise(src, dst); err != nil {
			s.Unavailable++
			if s.firstErr == nil {
				s.firstErr = err
			}
			return "", false
		}
		return dst, true
	}
	return src, true
}

// materialise puts a copy of src at dst unless one of the same size is
// there already; archived files never change, so the size is enough.
func (s *assets) materialise(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if d, err := os.Stat(dst); err == nil && d.Mode().IsRegular() && d.Size() == st.Size() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := vault.CloneFile(src, dst, 0o644); err != nil {
		return err
	}
	s.Cloned++
	return nil
}

// Buckets of _assets/, one per kind of attachment, so a folder of a few
// thousand photos does not bury the documents.
const (
	bucketImages = "images" // image, thumb
	bucketFiles  = "files"  // file
	bucketVideos = "videos" // video
	bucketVoice  = "voice"  // voice notes and their playable copies
	bucketOther  = "other"  // any role not above
)

var assetBuckets = []string{bucketImages, bucketFiles, bucketVideos, bucketVoice, bucketOther}

// bucketOf is the _assets/ bucket of an attachment role.
func bucketOf(role string) string {
	switch role {
	case "image", "thumb":
		return bucketImages
	case "file":
		return bucketFiles
	case "video":
		return bucketVideos
	case "voice":
		return bucketVoice
	}
	return bucketOther
}

// cloneRel is where clone mode puts an attachment, relative to the target's
// directory: files/<sha256[:8]>-<original name> for a file with a name, so
// it opens under that name, else <bucket>/<sha256[:2]>/<sha256>.<ext>.
func cloneRel(a vault.Attachment) string {
	if a.Role == "file" {
		if name := assetName(a.Filename, a.Ext); name != "" && len(a.SHA256) >= 8 {
			return AssetsDir + "/" + bucketFiles + "/" + a.SHA256[:8] + "-" + name
		}
	}
	return hashedAssetRel(bucketOf(a.Role), a.SHA256, a.Ext)
}

// playableRel is where clone mode puts the playable copy, in format, of the
// voice note whose hash is sha.
func playableRel(sha, format string) string { return hashedAssetRel(bucketVoice, sha, format) }

func hashedAssetRel(bucket, sha, ext string) string {
	name := sha
	if e := vault.CleanExt(ext); e != "" {
		name += "." + e
	}
	return AssetsDir + "/" + bucket + "/" + sha[:2] + "/" + name
}

// maxAssetName bounds an asset's name in bytes, well under the 255 most
// file systems allow, leaving room for the hash prefix.
const maxAssetName = 150

// assetName makes a file's original name safe as one path element and as a
// Markdown link: no directories, no characters file systems or Markdown
// readers treat specially, no leading dot, at most maxAssetName bytes cut
// on a character boundary, and ending in ext. "" means there is no usable
// name.
func assetName(name, ext string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20, r == 0x7f, r == utf8.RuneError:
			return -1
		case strings.ContainsRune(`/\:*?"<>|#%^[]{}`+"`", r):
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, ". "))
	ext = vault.CleanExt(ext)
	stem := name
	if e := filepath.Ext(name); e != "" {
		if ce := vault.CleanExt(e); ext == "" || ce == ext {
			stem, ext = strings.TrimSuffix(name, e), ce
		}
	}
	stem = strings.TrimSpace(strings.Trim(stem, ". "))
	if stem == "" {
		return ""
	}
	limit := maxAssetName
	if ext != "" {
		limit -= len(ext) + 1
	}
	for len(stem) > limit {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	stem = strings.TrimRight(stem, ". ")
	if ext == "" {
		return stem
	}
	return stem + "." + ext
}

// assetPattern matches what clone mode writes under _assets/: in a bucket
// now, and, so they can be pruned, at the top as before buckets.
var assetPattern = regexp.MustCompile(`^(?:(?:` + strings.Join(assetBuckets, "|") + `)/)?` +
	`(?:[0-9a-f]{2}/[0-9a-f]{64}(?:\.[a-z0-9]+)?|[0-9a-f]{8}-[^/]+)$`)

var (
	legacyHashDir  = regexp.MustCompile(`^[0-9a-f]{2}$`)
	legacyHashFile = regexp.MustCompile(`^[0-9a-f]{64}(?:\.[a-z0-9]+)?$`)
	legacyNamed    = regexp.MustCompile(`^[0-9a-f]{8}-.+$`)
)

// hasLegacyAssets says whether the target's _assets/ still holds attachments
// cloned before it was split into buckets: <sha256[:8]>-<name> files or
// <sha256[:2]>/<sha256>.<ext> folders at its top.
func hasLegacyAssets(dir string) bool {
	root := filepath.Join(dir, AssetsDir)
	ents, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, e := range ents {
		switch {
		case e.Type().IsRegular() && legacyNamed.MatchString(e.Name()):
			return true
		case e.IsDir() && legacyHashDir.MatchString(e.Name()):
			sub, _ := os.ReadDir(filepath.Join(root, e.Name()))
			for _, f := range sub {
				if f.Type().IsRegular() && legacyHashFile.MatchString(f.Name()) {
					return true
				}
			}
		}
	}
	return false
}

// pruneAssets removes the files under the target's _assets/, at any depth,
// that keep does not list, and the folders left empty, returning how many
// files it removed. Only names clone mode could have written are touched,
// including those it wrote before _assets/ had buckets.
func pruneAssets(dir string, keep map[string]bool) (int, error) {
	root := filepath.Join(dir, AssetsDir)
	n := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if keep[AssetsDir+"/"+rel] || !assetPattern.MatchString(rel) {
			return nil
		}
		if err := os.Remove(p); err != nil {
			return err
		}
		n++
		return nil
	})
	if n > 0 {
		removeEmptyDirs(root)
		os.Remove(root)
	}
	return n, err
}
