package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

type stubTranscoder struct {
	calls int
	err   error
}

func (s *stubTranscoder) Transcode(_ context.Context, src, ext, dst, format string) error {
	s.calls++
	if s.err != nil {
		return s.err
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, append([]byte(format+" from "+ext+":"), b...), 0o600)
}

func voiceVault(t *testing.T) (*vault.Vault, vault.Attachment) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, _ := v.EnsureSource(ctx, "wechat", "me_0001", "wxid_me")
	sync(t, v, src, "wxid_alice",
		vault.Message{ServerID: 1, LocalType: 34, Time: at("2026-09-10 10:00"), Sender: "wxid_alice",
			Content: []byte(`<msg><voicemsg voicelength="2100"/></msg>`)},
		vault.Message{ServerID: 2, LocalType: 34, Time: at("2026-09-10 10:01"), Sender: "wxid_alice",
			Content: []byte(`<msg><voicemsg voicelength="1100"/></msg>`)},
	)
	var atts []vault.Attachment
	for i, id := range []int64{1, 2} {
		var msgID int64
		if err := v.DB.QueryRowContext(ctx, "SELECT id FROM messages WHERE server_id = ?", id).Scan(&msgID); err != nil {
			t.Fatal(err)
		}
		sha, rel, size, err := v.StoreMediaBytes([]byte("\x02#!SILK_V3 voice "+string(rune('a'+i))), "silk")
		if err != nil {
			t.Fatal(err)
		}
		atts = append(atts, vault.Attachment{MessageID: msgID, SourceID: src.ID, Role: "voice", Variant: "orig",
			Status: vault.MediaStored, SHA256: sha, Ext: "silk", Size: size, RelPath: rel})
	}
	if _, err := v.UpsertAttachments(ctx, atts); err != nil {
		t.Fatal(err)
	}
	return v, atts[0]
}

func useTranscoder(t *testing.T, tc Transcoder) {
	old := transcoder
	transcoder = tc
	t.Cleanup(func() { transcoder = old })
}

func TestPlayableVoiceExport(t *testing.T) {
	ctx := context.Background()
	v, att := voiceVault(t)
	tc := &stubTranscoder{}
	useTranscoder(t, tc)
	if err := Save(ctx, v, "md", "", Config{Format: "md", Voice: "m4a"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "jsonl", "", Config{Format: "jsonl", Voice: "m4a"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, v, "bad", "", Config{Format: "md", Voice: "flac"}); err == nil {
		t.Fatal("unknown voice format accepted")
	}
	orig, _ := os.ReadFile(filepath.Join(v.Dir, filepath.FromSlash(att.RelPath)))
	ts, _ := Targets(ctx, v)
	var made int
	for _, tgt := range ts {
		r, err := Run(ctx, v, tgt, nil)
		if err != nil {
			t.Fatal(err)
		}
		made += r.Transcoded
		if r.VoiceFallback != 0 {
			t.Fatalf("%s: fallback %d", tgt.Name, r.VoiceFallback)
		}
	}
	if made != 2 || tc.calls != 2 {
		t.Fatalf("made %d copies in %d calls, want 2 (the second target reuses them)", made, tc.calls)
	}
	cache := voiceCacheRel(att.SHA256, "m4a")
	md, _ := os.ReadFile(filepath.Join(v.Dir, "export", "md", "wechat", "me_0001", "direct", "wxid_alice", "2026-09.md"))
	if !strings.Contains(string(md), "([音频](<../../../../../../"+cache+">))") {
		t.Fatalf("md does not link the playable copy %s:\n%s", cache, md)
	}
	jl, _ := os.ReadFile(filepath.Join(v.Dir, "export", "jsonl", "wechat", "me_0001", "direct", "wxid_alice", "2026-09.jsonl"))
	var rec struct {
		Attachments []exportAttachment `json:"attachments"`
	}
	if err := json.Unmarshal(bytes.SplitN(jl, []byte("\n"), 2)[0], &rec); err != nil {
		t.Fatal(err)
	}
	if a := rec.Attachments; len(a) != 1 || a[0].VaultPath != att.RelPath || a[0].PlayablePath != "../../../../../../"+cache {
		t.Fatalf("jsonl attachment = %+v", a)
	}
	if now, _ := os.ReadFile(filepath.Join(v.Dir, filepath.FromSlash(att.RelPath))); !bytes.Equal(now, orig) {
		t.Fatal("archived recording changed")
	}
}

func TestPlayableVoiceFallsBackWithoutTools(t *testing.T) {
	ctx := context.Background()
	v, att := voiceVault(t)
	tc := &stubTranscoder{err: ErrNoTranscoder}
	useTranscoder(t, tc)
	if err := Save(ctx, v, "md", "", Config{Format: "md", Voice: "mp3"}); err != nil {
		t.Fatal(err)
	}
	r := exportAll(t, v)
	if r.VoiceFallback != 2 || r.Transcoded != 0 || tc.calls != 1 {
		t.Fatalf("result %+v after %d calls; want 2 fallbacks from 1 try", r, tc.calls)
	}
	md, _ := os.ReadFile(filepath.Join(v.Dir, "export", "md", "wechat", "me_0001", "direct", "wxid_alice", "2026-09.md"))
	if !strings.Contains(string(md), "../../../../../../"+att.RelPath) {
		t.Fatalf("md does not fall back to the recording:\n%s", md)
	}

	// Tools installed later: a rebuild picks the copies up.
	tc.err = nil
	if r := exportAll(t, v); r.Written != 0 {
		t.Fatalf("export without changes = %+v", r)
	}
	if err := Rebuild(ctx, v, "md"); err != nil {
		t.Fatal(err)
	}
	if r := exportAll(t, v); r.Transcoded != 2 || !r.Full {
		t.Fatalf("rebuild = %+v", r)
	}
}

// The real transcoder, testing both built-in pure-Go SILK decoding and the
// optional $CHATVAULT_SILK_DECODER override.
func TestToolTranscoder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	noTools := func(string) (string, error) { return "", exec.ErrNotFound }
	tt := toolTranscoder{look: noTools}
	dir := t.TempDir()

	// 1. Built-in pure-Go SILK v3 -> WAV works with zero external tools.
	t.Setenv("CHATVAULT_SILK_DECODER", "")
	silkBytes := makeTestSILK(t, true)
	src := filepath.Join(dir, "builtin.silk")
	if err := os.WriteFile(src, silkBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	wav := filepath.Join(dir, "builtin.wav")
	if err := tt.Transcode(context.Background(), src, "silk", wav, "wav"); err != nil {
		t.Fatalf("built-in SILK->WAV failed: %v", err)
	}
	b, _ := os.ReadFile(wav)
	if len(b) <= 44 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("invalid wav output: len=%d", len(b))
	}
	if err := tt.Transcode(context.Background(), src, "silk", filepath.Join(dir, "v.m4a"), "m4a"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("m4a without ffmpeg/afconvert = %v, want ErrNoTranscoder", err)
	}
	if err := tt.Transcode(context.Background(), src, "amr", filepath.Join(dir, "a.wav"), "wav"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("amr without ffmpeg = %v, want ErrNoTranscoder", err)
	}
	if err := tt.Transcode(context.Background(), src, "opus", filepath.Join(dir, "o.wav"), "wav"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("opus without ffmpeg = %v, want ErrNoTranscoder", err)
	}

	// 2. Explicit $CHATVAULT_SILK_DECODER override still takes precedence.
	bin := t.TempDir()
	decoder := filepath.Join(bin, "custom_silk_decoder")
	if err := os.WriteFile(decoder, []byte("#!/bin/sh\nprintf 'ABCD' > \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHATVAULT_SILK_DECODER", decoder)
	ovWav := filepath.Join(dir, "override.wav")
	if err := tt.Transcode(context.Background(), src, "silk", ovWav, "wav"); err != nil {
		t.Fatalf("override SILK->WAV failed: %v", err)
	}
	b, _ = os.ReadFile(ovWav)
	if len(b) != 48 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || string(b[44:]) != "ABCD" {
		t.Fatalf("override wav = %q", b)
	}
}

// testSILKSilenceHex is a synthetic 60 ms silence stream (3 x 20 ms frames)
// encoded as Tencent SILK v3 (\x02#!SILK_V3) at 24 kHz.
const testSILKSilenceHex = "02232153494c4b5f5633" +
	"0c00a72b74f7843694059c2addc7" +
	"0c00a72b74f7843694059c2addc7" +
	"0c00a72b74f7843694059c2addc7"

func makeTestSILK(t *testing.T, tencent bool) []byte {
	t.Helper()
	b, err := hex.DecodeString(testSILKSilenceHex)
	if err != nil {
		t.Fatal(err)
	}
	if tencent {
		return b
	}
	// Standard SILK v3: strip leading 0x02 and append int16(-1) EOF sentinel.
	out := append([]byte(nil), b[1:]...)
	return append(out, 0xff, 0xff)
}

func TestDecodeSILKToPCM(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tencent bool
	}{
		{"tencent_header", true},
		{"standard_header_with_eof_marker", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enc := makeTestSILK(t, tc.tencent)
			pcm, err := decodeSILKToPCM(enc, silkRate)
			if err != nil {
				t.Fatalf("decodeSILKToPCM: %v", err)
			}
			// 80 ms at 24 kHz = 1920 samples = 3840 bytes (SILK may drop/keep 1 frame).
			if len(pcm) < 960*2 {
				t.Fatalf("decoded PCM too short: %d bytes", len(pcm))
			}
		})
	}
	if _, err := decodeSILKToPCM([]byte("not silk"), silkRate); !errors.Is(err, ErrInvalidSILK) {
		t.Fatalf("invalid input err = %v, want ErrInvalidSILK", err)
	}
}

func TestRemuxOpusRawV1ToOgg(t *testing.T) {
	// Build a synthetic #!OPUS_RAW_V1 stream with 3 minimal 20 ms CELT WB frames (TOC 0xb8).
	var raw bytes.Buffer
	raw.WriteString("#!OPUS_RAW_V1")
	raw.Write([]byte{0x02, 0x01, 0x00}) // 24 kHz input rate code, mono, flags
	for i := range 3 {
		pkt := []byte{0xb8, byte(i + 1), 0xaa, 0xbb}
		_ = binary.Write(&raw, binary.LittleEndian, uint16(len(pkt)))
		raw.Write(pkt)
	}
	if !hasOpusRawV1(raw.Bytes()) {
		t.Fatal("hasOpusRawV1 returned false")
	}
	ogg, err := remuxOpusRawV1ToOgg(raw.Bytes())
	if err != nil {
		t.Fatalf("remuxOpusRawV1ToOgg: %v", err)
	}
	// Verify all Ogg pages have valid headers, sequence numbers, and CRC32.
	pos, pages := 0, 0
	var lastGranule uint64
	var lastType byte
	for pos < len(ogg) {
		if string(ogg[pos:pos+4]) != "OggS" {
			t.Fatalf("page %d missing OggS capture at %d", pages, pos)
		}
		nSegs := int(ogg[pos+26])
		bodyLen := 0
		for _, s := range ogg[pos+27 : pos+27+nSegs] {
			bodyLen += int(s)
		}
		end := pos + 27 + nSegs + bodyLen
		page := append([]byte(nil), ogg[pos:end]...)
		gotCRC := binary.LittleEndian.Uint32(page[22:26])
		page[22], page[23], page[24], page[25] = 0, 0, 0, 0
		if wantCRC := oggCRC32(page); gotCRC != wantCRC {
			t.Fatalf("page %d crc = %#x, want %#x", pages, gotCRC, wantCRC)
		}
		if seq := binary.LittleEndian.Uint32(ogg[pos+18 : pos+22]); int(seq) != pages {
			t.Fatalf("page %d seq = %d", pages, seq)
		}
		lastType = ogg[pos+5]
		lastGranule = binary.LittleEndian.Uint64(ogg[pos+6 : pos+14])
		if pages == 0 && !bytes.HasPrefix(ogg[pos+27+nSegs:end], []byte("OpusHead")) {
			t.Fatal("page 0 is not OpusHead")
		}
		if pages == 1 && !bytes.HasPrefix(ogg[pos+27+nSegs:end], []byte("OpusTags")) {
			t.Fatal("page 1 is not OpusTags")
		}
		pos = end
		pages++
	}
	if pages != 3 {
		t.Fatalf("pages = %d, want 3", pages)
	}
	if lastType&0x04 == 0 {
		t.Fatalf("last page missing EOS flag: %#x", lastType)
	}
	if lastGranule != 3*960 {
		t.Fatalf("last granule = %d, want %d (3 x 20ms @ 48kHz)", lastGranule, 3*960)
	}

	if _, err := remuxOpusRawV1ToOgg([]byte("OggS")); !errors.Is(err, ErrInvalidOpusRaw) {
		t.Fatalf("non-raw-opus err = %v, want ErrInvalidOpusRaw", err)
	}
}

func TestEnsurePlayableVoiceFallback(t *testing.T) {
	v, att := voiceVault(t)
	// Replace the dummy silk payload with a real SILK stream.
	realSILK := makeTestSILK(t, true)
	if err := os.WriteFile(filepath.Join(v.Dir, filepath.FromSlash(att.RelPath)), realSILK, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHATVAULT_SILK_DECODER", "")
	useTranscoder(t, toolTranscoder{look: func(string) (string, error) { return "", exec.ErrNotFound }})

	// Request m4a then wav: without ffmpeg/afconvert, falls back to pure-Go wav.
	got, err := EnsurePlayableVoice(context.Background(), v.Dir, att, "m4a", "wav")
	if err != nil {
		t.Fatalf("EnsurePlayableVoice: %v", err)
	}
	if !strings.HasSuffix(got, ".wav") {
		t.Fatalf("got %s, want .wav fallback", got)
	}
	st, err := os.Stat(got)
	if err != nil || st.Size() <= 44 {
		t.Fatalf("cached wav invalid: err=%v size=%d", err, st.Size())
	}
	// Second call hits the cache cleanly.
	got2, err := EnsurePlayableVoice(context.Background(), v.Dir, att, "m4a", "wav")
	if err != nil || got2 != got {
		t.Fatalf("second call = %q, %v; want %q", got2, err, got)
	}
}

func TestPlayableVoiceInCloneMode(t *testing.T) {
	ctx := context.Background()
	v, att := voiceVault(t)
	useTranscoder(t, &stubTranscoder{})
	out := t.TempDir()
	if err := Save(ctx, v, "obs", out, Config{Format: "md", Voice: "m4a", MediaMode: MediaClone}); err != nil {
		t.Fatal(err)
	}
	r := exportAll(t, v)
	if r.AssetsCloned != 4 || r.Transcoded != 2 || r.AssetsRemoved != 0 {
		t.Fatalf("export = %+v; want 2 recordings and 2 playable copies cloned", r)
	}
	md, _ := os.ReadFile(filepath.Join(out, "wechat", "me_0001", "direct", "wxid_alice", "2026-09.md"))
	want := "../../../../" + playableRel(att.SHA256, "m4a")
	if !strings.Contains(string(md), "([音频](<"+want+">))") {
		t.Fatalf("md does not link the cloned playable copy %s:\n%s", want, md)
	}
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(playableRel(att.SHA256, "m4a")))); err != nil {
		t.Fatal(err)
	}
}
