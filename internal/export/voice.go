package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// VoiceFormats are what a target can link voice notes as: orig, the archived
// recording as WeChat stored it (SILK, raw Opus, AMR), which few players open;
// or a playable copy: m4a, mp3 or wav.
var VoiceFormats = []string{"orig", "m4a", "mp3", "wav"}

// ErrNoTranscoder means the tools to make a playable copy are not installed;
// the export links the original recording instead.
var ErrNoTranscoder = errors.New("no voice transcoder")

// Transcoder makes a playable audio file at dst, in format, from an archived
// voice note at src with extension ext (silk, opus, amr, ...).
type Transcoder interface {
	Transcode(ctx context.Context, src, ext, dst, format string) error
}

// transcoder is what exports and on-demand playback use; tests replace it.
var transcoder Transcoder = toolTranscoder{look: exec.LookPath}

// voiceCacheRel is where the playable copy of an archived voice note lives,
// relative to the vault: derived data, named by the original's hash, so it
// is made once and can always be deleted and made again. Layer 1 (media/)
// is never touched.
func voiceCacheRel(sha, format string) string {
	return "cache/audio/" + sha[:2] + "/" + sha + "." + format
}

// EnsurePlayableVoice returns the absolute path to a playable copy of voice
// attachment a under vaultDir/cache/audio, creating it on demand. It tries
// formats in order (defaulting to m4a, then wav) when a format returns
// ErrNoTranscoder. Already-playable extensions (m4a, mp3, wav) return the
// archived file directly.
func EnsurePlayableVoice(ctx context.Context, vaultDir string, a vault.Attachment, formats ...string) (string, error) {
	if a.RelPath == "" {
		return "", errors.New("attachment has no archived path")
	}
	orig := filepath.Join(vaultDir, filepath.FromSlash(a.RelPath))
	if a.Role != "voice" || len(a.SHA256) < 2 {
		return orig, nil
	}
	switch a.Ext {
	case "m4a", "mp3", "wav":
		return orig, nil
	}
	if len(formats) == 0 {
		formats = []string{"m4a", "wav"}
	}
	var lastErr error
	for _, format := range formats {
		if a.Ext == format {
			return orig, nil
		}
		rel := voiceCacheRel(a.SHA256, format)
		dst := filepath.Join(vaultDir, filepath.FromSlash(rel))
		if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
			return dst, nil
		}
		if err := transcodeToCache(ctx, orig, a.Ext, dst, format); err != nil {
			lastErr = err
			if errors.Is(err, ErrNoTranscoder) {
				continue
			}
			return "", err
		}
		return dst, nil
	}
	if lastErr != nil {
		return "", lastErr
	}
	return orig, nil
}

func transcodeToCache(ctx context.Context, src, ext, dst, format string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp." + format
	tctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := transcoder.Transcode(tctx, src, ext, tmp, format)
	cancel()
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// playableVoice returns the vault-relative path of a playable copy of a, in
// format, making it if need be; "" means link the original.
func (s *assets) playableVoice(a vault.Attachment) string {
	if s.voice == "" || s.voice == "orig" || a.Role != "voice" || len(a.SHA256) < 2 || a.RelPath == "" {
		return ""
	}
	if a.Ext == s.voice {
		return ""
	}
	rel := voiceCacheRel(a.SHA256, s.voice)
	dst := filepath.Join(s.vaultDir, filepath.FromSlash(rel))
	if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
		return rel
	}
	if s.voiceErr != nil {
		s.VoiceFallback++
		return ""
	}
	err := transcodeToCache(s.ctx, filepath.Join(s.vaultDir, filepath.FromSlash(a.RelPath)), a.Ext, dst, s.voice)
	if err != nil {
		s.VoiceFallback++
		if errors.Is(err, ErrNoTranscoder) {
			// Missing tools stay missing for this run: do not try again
			// for every voice note.
			s.voiceErr = err
		}
		return ""
	}
	s.Transcoded++
	return rel
}

// toolTranscoder decodes SILK v3 natively in pure Go (unless overridden with
// $CHATVAULT_SILK_DECODER), remuxes WeChat's #!OPUS_RAW_V1 voice containers to
// standard Ogg Opus in pure Go, writes wav directly for SILK, and uses ffmpeg
// (or macOS afconvert for m4a) for compressed output and non-SILK codecs.
type toolTranscoder struct {
	look func(string) (string, error)
}

// silkRate is the sample rate WeChat's SILK voice notes are decoded at.
const silkRate = 24000

func (t toolTranscoder) Transcode(ctx context.Context, src, ext, dst, format string) error {
	if !slices.Contains(VoiceFormats[1:], format) {
		return fmt.Errorf("unknown voice format %q", format)
	}
	ffmpeg, _ := t.look("ffmpeg")
	switch ext {
	case "silk":
		pcmBytes, err := decodeSILKFile(ctx, src)
		if err != nil {
			return err
		}
		return t.encodePCMBytes(ctx, pcmBytes, dst, format, ffmpeg)
	case "opus":
		if ffmpeg == "" {
			return fmt.Errorf("%w: opus needs ffmpeg", ErrNoTranscoder)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if hasOpusRawV1(data) {
			ogg, err := remuxOpusRawV1ToOgg(data)
			if err != nil {
				return fmt.Errorf("opus_raw_v1: %w", err)
			}
			return runWithStdin(ctx, ogg, ffmpeg, append([]string{"-loglevel", "error", "-y", "-f", "ogg", "-i", "pipe:0"}, encodeArgs(format, dst)...)...)
		}
		return run(ctx, ffmpeg, append([]string{"-nostdin", "-loglevel", "error", "-y", "-i", src}, encodeArgs(format, dst)...)...)
	case "amr", "mp3", "m4a", "wav":
		if ffmpeg == "" {
			return fmt.Errorf("%w: %s needs ffmpeg", ErrNoTranscoder, ext)
		}
		return run(ctx, ffmpeg, append([]string{"-nostdin", "-loglevel", "error", "-y", "-i", src}, encodeArgs(format, dst)...)...)
	}
	return fmt.Errorf("%w for .%s", ErrNoTranscoder, ext)
}

func decodeSILKFile(ctx context.Context, src string) ([]byte, error) {
	if dec := os.Getenv("CHATVAULT_SILK_DECODER"); dec != "" {
		pcm := src + ".tmp.pcm"
		// Keep scratch file in temp dir so media/ stays read-only.
		f, err := os.CreateTemp("", "chatvault-silk-*.pcm")
		if err != nil {
			return nil, err
		}
		pcm = f.Name()
		f.Close()
		defer os.Remove(pcm)
		if err := run(ctx, dec, src, pcm, "-Fs_API", fmt.Sprint(silkRate), "-quiet"); err != nil {
			return nil, fmt.Errorf("silk_v3_decoder: %w", err)
		}
		data, err := os.ReadFile(pcm)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New("decoder wrote no audio")
		}
		return data, nil
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	return decodeSILKToPCM(raw, silkRate)
}

// encodePCMBytes turns 16-bit mono PCM at silkRate into format.
func (t toolTranscoder) encodePCMBytes(ctx context.Context, pcm []byte, dst, format, ffmpeg string) error {
	if len(pcm) == 0 {
		return errors.New("decoder wrote no audio")
	}
	if format == "wav" {
		return writeWAVBytes(pcm, dst, silkRate)
	}
	if ffmpeg != "" {
		args := []string{"-loglevel", "error", "-y", "-f", "s16le", "-ar", fmt.Sprint(silkRate), "-ac", "1", "-i", "pipe:0"}
		return runWithStdin(ctx, pcm, ffmpeg, append(args, encodeArgs(format, dst)...)...)
	}
	if afconvert, _ := t.look("afconvert"); afconvert != "" && format == "m4a" {
		wav := dst + ".wav"
		defer os.Remove(wav)
		if err := writeWAVBytes(pcm, wav, silkRate); err != nil {
			return err
		}
		return run(ctx, afconvert, "-f", "m4af", "-d", "aac", wav, dst)
	}
	return fmt.Errorf("%w: %s needs ffmpeg", ErrNoTranscoder, format)
}

func encodeArgs(format, dst string) []string {
	switch format {
	case "m4a":
		return []string{"-c:a", "aac", "-b:a", "48k", "-f", "ipod", dst}
	case "mp3":
		return []string{"-c:a", "libmp3lame", "-q:a", "5", "-f", "mp3", dst}
	}
	return []string{"-c:a", "pcm_s16le", "-f", "wav", dst}
}

func run(ctx context.Context, name string, args ...string) error {
	return runWithStdin(ctx, nil, name, args...)
}

func runWithStdin(ctx context.Context, stdin []byte, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) > 0 {
		if len(out) > 300 {
			out = out[len(out)-300:]
		}
		return fmt.Errorf("%w: %s", err, out)
	}
	return err
}

// writeWAVBytes wraps 16-bit mono little-endian PCM in a WAV header.
func writeWAVBytes(data []byte, dst string, rate int) error {
	if len(data) == 0 {
		return errors.New("decoder wrote no audio")
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:], 1) // mono
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(data)))
	buf := make([]byte, 0, len(h)+len(data))
	buf = append(buf, h...)
	buf = append(buf, data...)
	return os.WriteFile(dst, buf, 0o600)
}
