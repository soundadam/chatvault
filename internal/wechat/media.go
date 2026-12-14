package wechat

import (
	"bytes"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// ErrAssetPending signals that an AssetDecoder intentionally deferred an asset
// (for example, missing key or optional transcoder) without failing media sync.
var ErrAssetPending = errors.New("asset pending")

// ErrAssetEmpty signals that a candidate file decoded cleanly to an empty or
// all-zero placeholder, so resolution should fall back to lower-resolution
// candidates or mark the attachment missing.
var ErrAssetEmpty = errors.New("asset empty placeholder")

// AssetDecoder converts a platform-specific image asset file into standard
// image bytes and a lowercase extension (e.g. jpg, png, gif, webp).
// Implementations must be safe for concurrent use.
type AssetDecoder interface {
	DecodeImage(ctx context.Context, srcPath string) (data []byte, ext string, err error)
}

type hardlinkEntry struct {
	dir1     string
	dir2     string
	fileName string
	typ      int
}

type voiceLoc struct {
	dbIdx int
	rowid int64
}

type voiceFallbackKey struct {
	chat       string
	localID    int64
	createTime int64
}

// MediaIndex holds read-only indexes over WeChat's decrypted hardlink.db and
// media_*.db files so media resolution across thousands of messages stays fast.
type MediaIndex struct {
	acct       Account
	fileByMD5  map[string][]hardlinkEntry
	videoByMD5 map[string][]hardlinkEntry
	imageByMD5 map[string][]hardlinkEntry

	voiceDBs    []*sql.DB
	voiceBySvr  map[int64]voiceLoc
	voiceByMeta map[voiceFallbackKey]voiceLoc
}

// OpenMediaIndex builds a MediaIndex from acct's msg/ tree and the decrypted
// databases under plainDir. Missing optional DBs (hardlink.db, media_*.db)
// are tolerated so partial setups still archive what is on disk.
func OpenMediaIndex(ctx context.Context, acct Account, plainDir string) (*MediaIndex, error) {
	idx := &MediaIndex{
		acct:        acct,
		fileByMD5:   map[string][]hardlinkEntry{},
		videoByMD5:  map[string][]hardlinkEntry{},
		imageByMD5:  map[string][]hardlinkEntry{},
		voiceBySvr:  map[int64]voiceLoc{},
		voiceByMeta: map[voiceFallbackKey]voiceLoc{},
	}
	if err := idx.loadHardlink(ctx, filepath.Join(plainDir, "hardlink", "hardlink.db")); err != nil {
		idx.Close()
		return nil, err
	}
	if err := idx.loadVoiceDBs(ctx, filepath.Join(plainDir, "message")); err != nil {
		idx.Close()
		return nil, err
	}
	return idx, nil
}

// Close releases any open read-only SQLite handles.
func (m *MediaIndex) Close() error {
	var errs []error
	for _, db := range m.voiceDBs {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	m.voiceDBs = nil
	return errors.Join(errs...)
}

func (m *MediaIndex) loadHardlink(ctx context.Context, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	db, err := openPlain(path)
	if err != nil {
		return err
	}
	defer db.Close()

	dirs := map[int64]string{}
	rows, err := db.QueryContext(ctx, "SELECT rowid, username FROM dir2id")
	if err != nil {
		return nil // older or empty DB without dir2id
	}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		dirs[id] = name
	}
	rows.Close()

	loadTable := func(table string, dst map[string][]hardlinkEntry) error {
		r, err := db.QueryContext(ctx, "SELECT md5, file_name, coalesce(dir1, 0), coalesce(dir2, 0), coalesce(type, 0) FROM "+table)
		if err != nil {
			return nil // table optional
		}
		defer r.Close()
		for r.Next() {
			var md5Str, fname string
			var d1, d2 int64
			var typ int
			if err := r.Scan(&md5Str, &fname, &d1, &d2, &typ); err != nil {
				return err
			}
			k := strings.ToLower(strings.TrimSpace(md5Str))
			if k == "" || fname == "" {
				continue
			}
			dst[k] = append(dst[k], hardlinkEntry{
				dir1:     dirs[d1],
				dir2:     dirs[d2],
				fileName: fname,
				typ:      typ,
			})
		}
		return r.Err()
	}
	if err := loadTable("file_hardlink_info_v4", m.fileByMD5); err != nil {
		return err
	}
	if err := loadTable("video_hardlink_info_v4", m.videoByMD5); err != nil {
		return err
	}
	return loadTable("image_hardlink_info_v4", m.imageByMD5)
}

func (m *MediaIndex) loadVoiceDBs(ctx context.Context, msgDir string) error {
	matches, err := filepath.Glob(filepath.Join(msgDir, "media_*.db"))
	if err != nil {
		return err
	}
	slices.Sort(matches)
	for _, path := range matches {
		db, err := openPlain(path)
		if err != nil {
			continue
		}
		names := map[int64]string{}
		if nr, err := db.QueryContext(ctx, "SELECT rowid, user_name FROM Name2Id"); err == nil {
			for nr.Next() {
				var id int64
				var u string
				if nr.Scan(&id, &u) == nil {
					names[id] = u
				}
			}
			nr.Close()
		}
		vr, err := db.QueryContext(ctx, "SELECT rowid, chat_name_id, create_time, local_id, svr_id FROM VoiceInfo")
		if err != nil {
			db.Close()
			continue
		}
		dbIdx := len(m.voiceDBs)
		m.voiceDBs = append(m.voiceDBs, db)
		for vr.Next() {
			var rowid, chatID, createTime, localID, svrID int64
			if err := vr.Scan(&rowid, &chatID, &createTime, &localID, &svrID); err != nil {
				vr.Close()
				return err
			}
			loc := voiceLoc{dbIdx: dbIdx, rowid: rowid}
			if svrID != 0 {
				if _, exists := m.voiceBySvr[svrID]; !exists {
					m.voiceBySvr[svrID] = loc
				}
			}
			if chat := names[chatID]; chat != "" && localID != 0 {
				k := voiceFallbackKey{chat: chat, localID: localID, createTime: createTime}
				if _, exists := m.voiceByMeta[k]; !exists {
					m.voiceByMeta[k] = loc
				}
			}
		}
		vr.Close()
	}
	return nil
}

func (m *MediaIndex) readVoice(ctx context.Context, cand vault.MediaCandidate) ([]byte, string, bool) {
	loc, ok := m.voiceBySvr[cand.ServerID]
	if !ok || cand.ServerID == 0 {
		loc, ok = m.voiceByMeta[voiceFallbackKey{chat: cand.Chat, localID: cand.LocalID, createTime: cand.Time}]
	}
	if !ok {
		return nil, "", false
	}
	var blob []byte
	err := m.voiceDBs[loc.dbIdx].QueryRowContext(ctx, "SELECT voice_data FROM VoiceInfo WHERE rowid = ?", loc.rowid).Scan(&blob)
	if err != nil || len(blob) == 0 || isAllZero(blob) {
		return nil, "", false
	}
	return blob, fmt.Sprintf("media_%d.db#%d", loc.dbIdx, loc.rowid), true
}

// Resolve archives (or audits) the media assets for one vault message.
func (m *MediaIndex) Resolve(ctx context.Context, v *vault.Vault, cand vault.MediaCandidate, dec AssetDecoder) ([]vault.Attachment, error) {
	switch cand.Kind {
	case "file":
		att, err := m.resolveFile(v, cand)
		if err != nil {
			return nil, err
		}
		return []vault.Attachment{att}, nil
	case "video":
		return m.resolveVideo(v, cand)
	case "voice":
		att, err := m.resolveVoice(ctx, v, cand)
		if err != nil {
			return nil, err
		}
		return []vault.Attachment{att}, nil
	case "image":
		att, err := m.resolveImage(ctx, v, cand, dec)
		if cand.StoredVariant != "" && att.Status != vault.MediaStored {
			// An upgrade that found nothing better leaves the stored
			// image as it is.
			return nil, err
		}
		if err != nil {
			if att.Status != "" {
				return []vault.Attachment{att}, err
			}
			return nil, err
		}
		return []vault.Attachment{att}, nil
	default:
		return nil, nil
	}
}

func (m *MediaIndex) resolveFile(v *vault.Vault, cand vault.MediaCandidate) (vault.Attachment, error) {
	var meta struct {
		Title string `json:"title"`
		Ext   string `json:"ext"`
		MD5   string `json:"md5"`
	}
	_ = json.Unmarshal(cand.Data, &meta)

	packedName := PackedFileName(cand.PackedInfo)
	displayName := firstNonEmpty(meta.Title, packedName)
	months := candidateMonths(cand.Time)

	var foundAbs, foundRel string
	tryRel := func(rel string) bool {
		abs := filepath.Join(m.acct.Dir, filepath.FromSlash(rel))
		if isRegularFile(abs) {
			foundAbs, foundRel = abs, rel
			return true
		}
		return false
	}

	if packedName != "" {
		for _, mo := range months {
			if tryRel("msg/file/" + mo + "/" + packedName) {
				break
			}
		}
	}
	if foundAbs == "" && meta.MD5 != "" {
		for _, h := range m.fileByMD5[strings.ToLower(meta.MD5)] {
			if h.dir1 != "" && h.dir2 == "" && tryRel("msg/file/"+h.dir1+"/"+h.fileName) {
				break
			}
			if h.dir1 != "" && h.dir2 != "" {
				if tryRel("msg/attach/"+h.dir1+"/"+h.dir2+"/"+h.fileName) ||
					tryRel("msg/attach/"+h.dir1+"/"+h.dir2+"/Rec/"+h.fileName) ||
					tryRel("msg/attach/"+h.dir1+"/"+h.dir2+"/File/"+h.fileName) {
					break
				}
			}
		}
	}
	if foundAbs == "" && meta.Title != "" && filepath.Base(meta.Title) == meta.Title {
		for _, mo := range months {
			if tryRel("msg/file/" + mo + "/" + meta.Title) {
				break
			}
		}
	}

	att := vault.Attachment{
		MessageID: cand.MessageID,
		SourceID:  cand.SourceID,
		Role:      "file",
		Filename:  displayName,
		Ext:       vault.CleanExt(firstNonEmpty(meta.Ext, filepath.Ext(displayName))),
	}
	if foundAbs == "" {
		att.Status = vault.MediaMissing
		return att, nil
	}
	ext := vault.CleanExt(firstNonEmpty(filepath.Ext(foundAbs), meta.Ext, filepath.Ext(displayName)))
	shaHex, relPath, size, err := v.StoreMediaFile(foundAbs, ext)
	if err != nil {
		return att, err
	}
	att.Variant = "orig"
	att.Status = vault.MediaStored
	att.SHA256 = shaHex
	att.Ext = ext
	att.Size = size
	att.RelPath = relPath
	att.SourcePath = foundRel
	return att, nil
}

func (m *MediaIndex) resolveVideo(v *vault.Vault, cand vault.MediaCandidate) ([]vault.Attachment, error) {
	var meta struct {
		MD5 string `json:"md5"`
	}
	_ = json.Unmarshal(cand.Data, &meta)

	stem := PackedVideoStem(cand.PackedInfo)
	months := candidateMonths(cand.Time)

	var mp4Abs, mp4Rel, thumbAbs, thumbRel string
	check := func(rel string) (string, bool) {
		abs := filepath.Join(m.acct.Dir, filepath.FromSlash(rel))
		if isRegularFile(abs) {
			return abs, true
		}
		return "", false
	}

	if stem != "" {
		for _, mo := range months {
			if mp4Abs == "" {
				rel := "msg/video/" + mo + "/" + stem + ".mp4"
				if abs, ok := check(rel); ok {
					mp4Abs, mp4Rel = abs, rel
				}
			}
			if !cand.HasThumb && thumbAbs == "" {
				for _, suf := range []string{"_thumb.jpg", ".jpg"} {
					rel := "msg/video/" + mo + "/" + stem + suf
					if abs, ok := check(rel); ok {
						thumbAbs, thumbRel = abs, rel
						break
					}
				}
			}
		}
	}
	if (mp4Abs == "" || (!cand.HasThumb && thumbAbs == "")) && meta.MD5 != "" {
		for _, h := range m.videoByMD5[strings.ToLower(meta.MD5)] {
			if h.dir1 == "" {
				continue
			}
			rel := "msg/video/" + h.dir1 + "/" + h.fileName
			abs, ok := check(rel)
			if !ok {
				continue
			}
			lower := strings.ToLower(h.fileName)
			if mp4Abs == "" && strings.HasSuffix(lower, ".mp4") {
				mp4Abs, mp4Rel = abs, rel
			} else if !cand.HasThumb && thumbAbs == "" && (strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg")) {
				thumbAbs, thumbRel = abs, rel
			}
		}
	}

	var out []vault.Attachment
	vid := vault.Attachment{
		MessageID: cand.MessageID,
		SourceID:  cand.SourceID,
		Role:      "video",
	}
	if mp4Abs != "" {
		shaHex, relPath, size, err := v.StoreMediaFile(mp4Abs, "mp4")
		if err != nil {
			return nil, err
		}
		vid.Variant = "orig"
		vid.Status = vault.MediaStored
		vid.SHA256 = shaHex
		vid.Ext = "mp4"
		vid.Filename = filepath.Base(mp4Abs)
		vid.Size = size
		vid.RelPath = relPath
		vid.SourcePath = mp4Rel
	} else {
		vid.Status = vault.MediaMissing
	}
	out = append(out, vid)

	if thumbAbs != "" {
		shaHex, relPath, size, err := v.StoreMediaFile(thumbAbs, "jpg")
		if err != nil {
			return nil, err
		}
		out = append(out, vault.Attachment{
			MessageID:  cand.MessageID,
			SourceID:   cand.SourceID,
			Role:       "thumb",
			Variant:    "thumb",
			Status:     vault.MediaStored,
			SHA256:     shaHex,
			Ext:        "jpg",
			Filename:   filepath.Base(thumbAbs),
			Size:       size,
			RelPath:    relPath,
			SourcePath: thumbRel,
		})
	}
	return out, nil
}

func (m *MediaIndex) resolveVoice(ctx context.Context, v *vault.Vault, cand vault.MediaCandidate) (vault.Attachment, error) {
	att := vault.Attachment{
		MessageID: cand.MessageID,
		SourceID:  cand.SourceID,
		Role:      "voice",
	}
	blob, srcRef, ok := m.readVoice(ctx, cand)
	if !ok {
		att.Status = vault.MediaMissing
		return att, nil
	}
	ext := detectVoiceExt(blob)
	shaHex, relPath, size, err := v.StoreMediaBytes(blob, ext)
	if err != nil {
		return att, err
	}
	att.Variant = "orig"
	att.Status = vault.MediaStored
	att.SHA256 = shaHex
	att.Ext = ext
	att.Size = size
	att.RelPath = relPath
	att.SourcePath = srcRef
	return att, nil
}

func (m *MediaIndex) resolveImage(ctx context.Context, v *vault.Vault, cand vault.MediaCandidate, dec AssetDecoder) (vault.Attachment, error) {
	var meta struct {
		MD5 string `json:"md5"`
	}
	_ = json.Unmarshal(cand.Data, &meta)

	stem := PackedImageStem(cand.PackedInfo)
	chatHash := md5Hex(cand.Chat)
	months := candidateMonths(cand.Time)

	type candidateFile struct {
		rel     string
		variant string
	}
	var cands []candidateFile
	seenRel := map[string]bool{}
	addCand := func(rel, variant string) {
		if seenRel[rel] {
			return
		}
		seenRel[rel] = true
		cands = append(cands, candidateFile{rel: rel, variant: variant})
	}
	if stem != "" {
		for _, mo := range months {
			base := "msg/attach/" + chatHash + "/" + mo + "/Img/" + stem
			addCand(base+"_h.dat", "hd")
			addCand(base+".dat", "std")
			addCand(base+"_t.dat", "thumb")
		}
	}
	if meta.MD5 != "" {
		for _, h := range m.imageByMD5[strings.ToLower(meta.MD5)] {
			if h.dir1 != "" && h.dir2 != "" {
				addCand(
					"msg/attach/"+h.dir1+"/"+h.dir2+"/Img/"+h.fileName,
					imageVariant(h.fileName),
				)
			}
		}
	}

	att := vault.Attachment{
		MessageID: cand.MessageID,
		SourceID:  cand.SourceID,
		Role:      "image",
	}

	var firstErr error
	var firstErrCand candidateFile
	for _, c := range cands {
		if cand.StoredVariant != "" && vault.VariantRank(c.variant) <= vault.VariantRank(cand.StoredVariant) {
			// Upgrading: what is archived is already this good; do not
			// decode it again.
			continue
		}
		abs := filepath.Join(m.acct.Dir, filepath.FromSlash(c.rel))
		if !isRegularFile(abs) {
			continue
		}
		if dec == nil {
			att.Variant = c.variant
			att.SourcePath = c.rel
			att.Status = vault.MediaPending
			return att, nil
		}
		data, ext, err := dec.DecodeImage(ctx, abs)
		if err != nil {
			if errors.Is(err, ErrAssetEmpty) {
				continue // placeholder file; fall through to std/thumb candidate
			}
			if errors.Is(err, ErrAssetPending) {
				att.Variant = c.variant
				att.SourcePath = c.rel
				att.Status = vault.MediaPending
				return att, nil
			}
			if firstErr == nil {
				firstErr = err
				firstErrCand = c
			}
			continue
		}
		shaHex, relPath, size, err := v.StoreMediaBytes(data, ext)
		if err != nil {
			return att, err
		}
		att.Variant = c.variant
		att.SourcePath = c.rel
		att.Status = vault.MediaStored
		att.SHA256 = shaHex
		att.Ext = vault.CleanExt(ext)
		att.Size = size
		att.RelPath = relPath
		return att, nil
	}

	if firstErr != nil {
		att.Variant = firstErrCand.variant
		att.SourcePath = firstErrCand.rel
		att.Status = vault.MediaPending
		return att, firstErr
	}
	att.Status = vault.MediaMissing
	return att, nil
}

func candidateMonths(ts int64) []string {
	t := time.Unix(ts, 0)
	raw := []string{
		t.Format("2006-01"),
		t.AddDate(0, 0, -1).Format("2006-01"),
		t.AddDate(0, 0, 1).Format("2006-01"),
	}
	var out []string
	for _, mo := range raw {
		if !slices.Contains(out, mo) {
			out = append(out, mo)
		}
	}
	return out
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func imageVariant(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, "_h.dat"):
		return "hd"
	case strings.HasSuffix(lower, "_t.dat"):
		return "thumb"
	default:
		return "std"
	}
}

func detectVoiceExt(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x02#!SILK_V3")), bytes.HasPrefix(b, []byte("#!SILK_V3")):
		return "silk"
	case bytes.HasPrefix(b, []byte("#!OPUS_RAW")):
		return "opus"
	case bytes.HasPrefix(b, []byte("#!AMR")):
		return "amr"
	default:
		return "bin"
	}
}

func isAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func isRegularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}
