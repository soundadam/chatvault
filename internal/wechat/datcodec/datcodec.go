// Package datcodec decodes WeChat 4.x .dat image cache files into standard
// image bytes (JPEG, PNG, GIF, WebP, BMP) without modifying source files.
//
// Supported container variants:
//   - Plaintext images (JPEG, PNG, GIF, WebP, BMP, WXGF)
//   - WeChat 4.x V1 (\x07\x08V1\x08\x07): AES-128-ECB + tail XOR
//   - WeChat 4.x V2 (\x07\x08V2\x08\x07): per-account AES-128-ECB + tail XOR,
//     with offline key derivation from local kvcomm *.statistic filenames
//   - Legacy single-byte XOR .dat images
//   - WXGF (HEVC Annex-B) frames transcoded to JPEG via ffmpeg when available
//
// Derived keys are kept only in memory and never logged or included in errors.
package datcodec

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soundadam/chatvault/internal/wechat"
)

var (
	v1Magic  = []byte{0x07, 0x08, 'V', '1', 0x08, 0x07}
	v2Magic  = []byte{0x07, 0x08, 'V', '2', 0x08, 0x07}
	v1AESKey = []byte("cfcd208495d565ef")

	kvcommKeyRe = regexp.MustCompile(`^key_(\d+)_`)
)

// Option configures a Decoder (primarily for tests or custom paths).
type Option func(*Decoder)

// WithKVCommRoots overrides the directories scanned for kvcomm *.statistic files.
func WithKVCommRoots(roots []string) Option {
	return func(d *Decoder) {
		d.kvRoots = append([]string(nil), roots...)
		d.kvRootsSet = true
	}
}

// WithV2Key pre-configures the 16-byte V2 AES key and tail XOR byte, bypassing
// kvcomm discovery.
func WithV2Key(aesKey []byte, xorKey byte) Option {
	return func(d *Decoder) {
		if blk, err := aes.NewCipher(aesKey); err == nil {
			d.v2Block = blk
			d.v2XOR = xorKey
			d.v2Ready = true
		}
	}
}

// WithFFmpeg sets the ffmpeg binary path used for WXGF/HEVC transcoding.
// Passing an empty string disables ffmpeg lookup (WXGF returns ErrAssetPending).
func WithFFmpeg(path string) Option {
	return func(d *Decoder) {
		d.ffmpegPath = path
		d.ffmpegSet = true
	}
}

// Decoder implements wechat.AssetDecoder and is safe for concurrent use.
type Decoder struct {
	acct       wechat.Account
	kvRoots    []string
	kvRootsSet bool

	mu        sync.RWMutex
	v2Block   cipher.Block
	v2XOR     byte
	v2Ready   bool
	codesOnce bool
	codes     []uint64

	ffmpegOnce sync.Once
	ffmpegPath string
	ffmpegSet  bool
}

// New constructs a Decoder for acct. Key derivation happens lazily on the first
// V2 .dat file so non-V2 or empty syncs do zero extra filesystem work.
func New(acct wechat.Account, opts ...Option) *Decoder {
	d := &Decoder{acct: acct}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	return d
}

// DecodeImage reads srcPath and returns decoded standard image bytes and
// lowercase extension (jpg, png, gif, webp, bmp).
//
// Special errors:
//   - wechat.ErrAssetEmpty: source decoded cleanly to an all-zero placeholder
//   - wechat.ErrAssetPending: V2 key unavailable or WXGF requires ffmpeg
func (d *Decoder) DecodeImage(ctx context.Context, srcPath string) ([]byte, string, error) {
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 || isAllZero(raw) {
		return nil, "", wechat.ErrAssetEmpty
	}

	// 1. Already plaintext image or plaintext WXGF.
	if ext := detectExt(raw); ext != "" {
		return d.finalize(ctx, raw, ext)
	}

	// 2. WeChat 4.x V1 container (fixed AES key).
	if bytes.HasPrefix(raw, v1Magic) {
		return d.decodeV1(ctx, raw)
	}

	// 3. WeChat 4.x V2 container (per-account AES key + XOR).
	if bytes.HasPrefix(raw, v2Magic) {
		return d.decodeV2(ctx, raw)
	}

	// 4. Legacy single-byte XOR .dat container.
	if data, ext, ok := decodeLegacyXOR(raw); ok {
		return d.finalize(ctx, data, ext)
	}

	return nil, "", fmt.Errorf("unrecognized image container header")
}

func (d *Decoder) decodeV1(ctx context.Context, raw []byte) ([]byte, string, error) {
	blk, err := aes.NewCipher(v1AESKey)
	if err != nil {
		return nil, "", err
	}
	guessed := guessXORFromJPEG(raw)
	cands := []byte{guessed, 0x37, 0x1c}
	seen := map[byte]bool{}
	for _, xk := range cands {
		if seen[xk] {
			continue
		}
		seen[xk] = true
		dec, ok := decryptV4(raw, blk, xk)
		if !ok {
			continue
		}
		if isAllZero(dec) {
			return nil, "", wechat.ErrAssetEmpty
		}
		if ext := detectExt(dec); ext != "" {
			return d.finalize(ctx, dec, ext)
		}
	}
	return nil, "", fmt.Errorf("v1 image container decode failed")
}

func (d *Decoder) decodeV2(ctx context.Context, raw []byte) ([]byte, string, error) {
	blk, xk, ok := d.v2Key(raw)
	if !ok {
		return nil, "", wechat.ErrAssetPending
	}
	dec, ok := decryptV4(raw, blk, xk)
	if !ok {
		return nil, "", fmt.Errorf("v2 image container malformed")
	}
	if isAllZero(dec) {
		return nil, "", wechat.ErrAssetEmpty
	}
	ext := detectExt(dec)
	if ext == "" {
		return nil, "", fmt.Errorf("v2 image payload has unrecognized format")
	}
	return d.finalize(ctx, dec, ext)
}

func (d *Decoder) v2Key(sample []byte) (cipher.Block, byte, bool) {
	d.mu.RLock()
	if d.v2Ready {
		blk, xk := d.v2Block, d.v2XOR
		d.mu.RUnlock()
		return blk, xk, true
	}
	d.mu.RUnlock()

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.v2Ready {
		return d.v2Block, d.v2XOR, true
	}

	if !d.codesOnce {
		d.codes = d.discoverKVCommCodes()
		d.codesOnce = true
	}
	if len(d.codes) == 0 || len(sample) < 31 {
		return nil, 0, false
	}

	wxids := candidateWxids(d.acct)
	if len(wxids) == 0 {
		return nil, 0, false
	}
	blk0 := sample[15:31]
	dec0 := make([]byte, 16)

	for _, code := range d.codes {
		xk := byte(code & 0xff)
		for _, w := range wxids {
			sum := md5.Sum([]byte(strconv.FormatUint(code, 10) + w))
			keyASCII := []byte(hex.EncodeToString(sum[:])[:16])
			blk, err := aes.NewCipher(keyASCII)
			if err != nil {
				continue
			}
			blk.Decrypt(dec0, blk0)
			if detectExt(dec0) != "" {
				if full, ok := decryptV4(sample, blk, xk); ok && detectExt(full) != "" {
					d.v2Block = blk
					d.v2XOR = xk
					d.v2Ready = true
					return blk, xk, true
				}
			} else if isAllZero(dec0) {
				// Probability of random AES decryption producing 16 zero bytes is 2^-128;
				// verify the full payload is all-zero (WeChat placeholder) before caching.
				if full, ok := decryptV4(sample, blk, xk); ok && isAllZero(full) {
					d.v2Block = blk
					d.v2XOR = xk
					d.v2Ready = true
					return blk, xk, true
				}
			}
		}
	}
	return nil, 0, false
}

func (d *Decoder) discoverKVCommCodes() []uint64 {
	roots := d.kvRoots
	if !d.kvRootsSet {
		roots = defaultKVCommRoots(d.acct)
	}
	var codes []uint64
	seen := map[uint64]bool{}
	for _, root := range roots {
		if root == "" {
			continue
		}
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if entry.IsDir() {
				// Avoid walking huge media/database trees under account directories.
				base := entry.Name()
				if base == "msg" || base == "db_storage" || base == "temp" {
					return filepath.SkipDir
				}
				return nil
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".statistic") {
				return nil
			}
			if m := kvcommKeyRe.FindStringSubmatch(name); m != nil {
				if c, err := strconv.ParseUint(m[1], 10, 64); err == nil && c > 0 && !seen[c] {
					seen[c] = true
					codes = append(codes, c)
				}
			}
			return nil
		})
	}
	return codes
}

func defaultKVCommRoots(acct wechat.Account) []string {
	var raw []string
	if acct.Dir != "" {
		raw = append(raw, acct.Dir, filepath.Dir(acct.Dir))
		// On macOS, acct.Dir is .../Data/Documents/xwechat_files/<id>,
		// and app_data/ sits beside xwechat_files/ under Data/Documents/.
		docs := filepath.Dir(filepath.Dir(acct.Dir))
		raw = append(raw, filepath.Join(docs, "app_data"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		container := filepath.Join(home, "Library", "Containers", "com.tencent.xinWeChat", "Data")
		raw = append(raw,
			filepath.Join(container, "Documents", "app_data"),
			filepath.Join(container, "Documents", "xwechat_files"),
			filepath.Join(container, "Library", "Application Support", "com.tencent.xinWeChat"),
			filepath.Join(container, "Library", "Caches", "com.tencent.xinWeChat"),
		)
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		c := filepath.Clean(r)
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func candidateWxids(acct wechat.Account) []string {
	var out []string
	for _, s := range []string{acct.Username(), acct.ID()} {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		dup := false
		for _, prev := range out {
			if prev == s {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, s)
		}
	}
	return out
}

func decryptV4(raw []byte, blk cipher.Block, xk byte) ([]byte, bool) {
	if len(raw) < 15 {
		return nil, false
	}
	aesSize := int(binary.LittleEndian.Uint32(raw[6:10]))
	xorSize := int(binary.LittleEndian.Uint32(raw[10:14]))
	aesPadded := 0
	if aesSize > 0 {
		aesPadded = ((aesSize / 16) + 1) * 16
		if 15+aesPadded > len(raw) {
			if aesSize%16 == 0 && 15+aesSize <= len(raw) {
				aesPadded = aesSize
			} else {
				return nil, false
			}
		}
	}

	off := 15
	out := make([]byte, 0, len(raw))
	if aesPadded > 0 {
		dec := make([]byte, aesPadded)
		for i := 0; i < aesPadded; i += 16 {
			blk.Decrypt(dec[i:i+16], raw[off+i:off+i+16])
		}
		dec = unpadPKCS7(dec)
		out = append(out, dec...)
		off += aesPadded
	}

	midEnd := len(raw) - xorSize
	if midEnd < off {
		midEnd = off
	}
	if midEnd > off {
		out = append(out, raw[off:midEnd]...)
		off = midEnd
	}
	if xorSize > 0 && off < len(raw) {
		for _, b := range raw[off:] {
			out = append(out, b^xk)
		}
	}
	return out, len(out) > 0
}

func unpadPKCS7(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	pad := int(b[len(b)-1])
	if pad < 1 || pad > 16 || pad > len(b) {
		return b
	}
	for i := len(b) - pad; i < len(b); i++ {
		if b[i] != byte(pad) {
			return b
		}
	}
	return b[:len(b)-pad]
}

func guessXORFromJPEG(raw []byte) byte {
	if len(raw) >= 2 {
		k1 := raw[len(raw)-2] ^ 0xff
		k2 := raw[len(raw)-1] ^ 0xd9
		if k1 == k2 {
			return k1
		}
	}
	return 0x1c
}

var legacyMagics = []struct {
	sig []byte
	ext string
}{
	{[]byte{0xff, 0xd8, 0xff}, "jpg"},
	{[]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, "png"},
	{[]byte("GIF87a"), "gif"},
	{[]byte("GIF89a"), "gif"},
	{[]byte("wxgf"), "wxgf"},
}

func decodeLegacyXOR(raw []byte) ([]byte, string, bool) {
	if len(raw) < 4 {
		return nil, "", false
	}
	for _, m := range legacyMagics {
		if len(raw) < len(m.sig) {
			continue
		}
		k := raw[0] ^ m.sig[0]
		match := true
		for i := 1; i < len(m.sig); i++ {
			if (raw[i] ^ k) != m.sig[i] {
				match = false
				break
			}
		}
		if match {
			out := make([]byte, len(raw))
			for i, b := range raw {
				out[i] = b ^ k
			}
			return out, m.ext, true
		}
	}
	// Check RIFF....WEBP separately since bytes 4..7 vary.
	if len(raw) >= 12 {
		k := raw[0] ^ 'R'
		if (raw[1]^k) == 'I' && (raw[2]^k) == 'F' && (raw[3]^k) == 'F' &&
			(raw[8]^k) == 'W' && (raw[9]^k) == 'E' && (raw[10]^k) == 'B' && (raw[11]^k) == 'P' {
			out := make([]byte, len(raw))
			for i, b := range raw {
				out[i] = b ^ k
			}
			return out, "webp", true
		}
	}
	return nil, "", false
}

func detectExt(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "jpg"
	case len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "png"
	case len(b) >= 6 && (bytes.Equal(b[:6], []byte("GIF87a")) || bytes.Equal(b[:6], []byte("GIF89a"))):
		return "gif"
	case len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "webp"
	case len(b) >= 4 && bytes.Equal(b[:4], []byte("wxgf")):
		return "wxgf"
	case len(b) >= 2 && b[0] == 'B' && b[1] == 'M':
		return "bmp"
	default:
		return ""
	}
}

func (d *Decoder) finalize(ctx context.Context, data []byte, ext string) ([]byte, string, error) {
	if ext != "wxgf" {
		return data, ext, nil
	}
	return d.decodeWXGF(ctx, data)
}

func (d *Decoder) findFFmpeg() string {
	d.ffmpegOnce.Do(func() {
		if d.ffmpegSet {
			return
		}
		if p, err := exec.LookPath("ffmpeg"); err == nil {
			d.ffmpegPath = p
		}
	})
	return d.ffmpegPath
}

func (d *Decoder) decodeWXGF(ctx context.Context, data []byte) ([]byte, string, error) {
	ffmpeg := d.findFFmpeg()
	if ffmpeg == "" {
		return nil, "", wechat.ErrAssetPending
	}
	idx := bytes.Index(data, []byte{0x00, 0x00, 0x00, 0x01, 0x40, 0x01})
	if idx < 0 {
		idx = bytes.Index(data, []byte{0x00, 0x00, 0x00, 0x01, 0x42, 0x01})
	}
	if idx < 0 {
		idx = bytes.Index(data, []byte{0x00, 0x00, 0x00, 0x01})
	}
	if idx < 0 {
		return nil, "", errors.New("wxgf container missing HEVC Annex-B start code")
	}

	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(tctx, ffmpeg,
		"-hide_banner", "-loglevel", "error",
		"-f", "hevc", "-i", "pipe:0",
		"-frames:v", "1", "-q:v", "2",
		"-f", "image2pipe", "-vcodec", "mjpeg", "pipe:1",
	)
	cmd.Stdin = bytes.NewReader(data[idx:])
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, "", fmt.Errorf("wxgf transcode failed: %w", err)
		}
		return nil, "", fmt.Errorf("wxgf transcode failed: %s", msg)
	}
	out := stdout.Bytes()
	if len(out) < 3 || out[0] != 0xff || out[1] != 0xd8 || out[2] != 0xff {
		return nil, "", fmt.Errorf("wxgf transcode produced non-JPEG output (%d bytes)", len(out))
	}
	return out, "jpg", nil
}

func isAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
