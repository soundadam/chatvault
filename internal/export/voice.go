package export

import (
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
// recording as WeChat stored it (SILK, AMR), which few players open; or a
// playable copy made with local tools: m4a, mp3 or wav.
var VoiceFormats = []string{"orig", "m4a", "mp3", "wav"}

// ErrNoTranscoder means the tools to make a playable copy are not installed;
// the export links the original recording instead.
var ErrNoTranscoder = errors.New("no voice transcoder")

// Transcoder makes a playable audio file at dst, in format, from an archived
// voice note at src with extension ext (silk, amr, ...).
type Transcoder interface {
	Transcode(ctx context.Context, src, ext, dst, format string) error
}

// transcoder is what exports use; tests replace it.
var transcoder Transcoder = toolTranscoder{look: exec.LookPath}

// voiceCacheRel is where the playable copy of an archived voice note lives,
// relative to the vault: derived data, named by the original's hash, so it
// is made once and can always be deleted and made again. Layer 1 (media/)
// is never touched.
func voiceCacheRel(sha, format string) string {
	return "cache/audio/" + sha[:2] + "/" + sha + "." + format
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
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		s.voiceErr = err
		s.VoiceFallback++
		return ""
	}
	tmp := dst + ".tmp." + s.voice
	ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
	err := transcoder.Transcode(ctx, filepath.Join(s.vaultDir, filepath.FromSlash(a.RelPath)), a.Ext, tmp, s.voice)
	cancel()
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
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

// toolTranscoder uses tools found on PATH: silk_v3_decoder (or
// $CHATVAULT_SILK_DECODER) to decode SILK, ffmpeg to decode AMR and to
// encode m4a and mp3, and on macOS afconvert for m4a when ffmpeg is absent.
// wav needs nothing beyond the decoder.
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
		dec := os.Getenv("CHATVAULT_SILK_DECODER")
		if dec == "" {
			dec, _ = t.look("silk_v3_decoder")
		}
		if dec == "" {
			return fmt.Errorf("%w: SILK needs silk_v3_decoder", ErrNoTranscoder)
		}
		pcm := dst + ".pcm"
		defer os.Remove(pcm)
		if err := run(ctx, dec, src, pcm, "-Fs_API", fmt.Sprint(silkRate), "-quiet"); err != nil {
			return fmt.Errorf("silk_v3_decoder: %w", err)
		}
		return t.encodePCM(ctx, pcm, dst, format, ffmpeg)
	case "amr", "mp3", "m4a", "wav", "opus":
		if ffmpeg == "" {
			return fmt.Errorf("%w: %s needs ffmpeg", ErrNoTranscoder, ext)
		}
		return run(ctx, ffmpeg, append([]string{"-nostdin", "-loglevel", "error", "-y", "-i", src}, encodeArgs(format, dst)...)...)
	}
	return fmt.Errorf("%w for .%s", ErrNoTranscoder, ext)
}

// encodePCM turns 16-bit mono PCM at silkRate into format.
func (t toolTranscoder) encodePCM(ctx context.Context, pcm, dst, format, ffmpeg string) error {
	if format == "wav" {
		return writeWAV(pcm, dst, silkRate)
	}
	if ffmpeg != "" {
		args := []string{"-nostdin", "-loglevel", "error", "-y", "-f", "s16le", "-ar", fmt.Sprint(silkRate), "-ac", "1", "-i", pcm}
		return run(ctx, ffmpeg, append(args, encodeArgs(format, dst)...)...)
	}
	if afconvert, _ := t.look("afconvert"); afconvert != "" && format == "m4a" {
		wav := dst + ".wav"
		defer os.Remove(wav)
		if err := writeWAV(pcm, wav, silkRate); err != nil {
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
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil && len(out) > 0 {
		if len(out) > 300 {
			out = out[len(out)-300:]
		}
		return fmt.Errorf("%w: %s", err, out)
	}
	return err
}

// writeWAV wraps 16-bit mono little-endian PCM in a WAV header.
func writeWAV(pcm, dst string, rate int) error {
	data, err := os.ReadFile(pcm)
	if err != nil {
		return err
	}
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
	return os.WriteFile(dst, append(h, data...), 0o600)
}
