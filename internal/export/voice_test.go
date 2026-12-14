package export

import (
	"bytes"
	"context"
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
	md, _ := os.ReadFile(filepath.Join(v.Dir, "export", "md", "wxid_alice", "2026-09.md"))
	if !strings.Contains(string(md), "([音频](<../../../"+cache+">))") {
		t.Fatalf("md does not link the playable copy %s:\n%s", cache, md)
	}
	jl, _ := os.ReadFile(filepath.Join(v.Dir, "export", "jsonl", "wxid_alice", "2026-09.jsonl"))
	var rec struct {
		Attachments []exportAttachment `json:"attachments"`
	}
	if err := json.Unmarshal(bytes.SplitN(jl, []byte("\n"), 2)[0], &rec); err != nil {
		t.Fatal(err)
	}
	if a := rec.Attachments; len(a) != 1 || a[0].VaultPath != att.RelPath || a[0].PlayablePath != "../../../"+cache {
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
	md, _ := os.ReadFile(filepath.Join(v.Dir, "export", "md", "wxid_alice", "2026-09.md"))
	if !strings.Contains(string(md), "../../../"+att.RelPath) {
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

// The real transcoder, with stand-ins for the tools it finds on PATH.
func TestToolTranscoder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stand-ins")
	}
	bin := t.TempDir()
	decoder := filepath.Join(bin, "silk_v3_decoder")
	// Writes four bytes of PCM to its second argument.
	if err := os.WriteFile(decoder, []byte("#!/bin/sh\nprintf 'ABCD' > \"$2\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHATVAULT_SILK_DECODER", "")
	tools := map[string]string{"silk_v3_decoder": decoder}
	tt := toolTranscoder{look: func(name string) (string, error) {
		if p, ok := tools[name]; ok {
			return p, nil
		}
		return "", exec.ErrNotFound
	}}
	dir := t.TempDir()
	src := filepath.Join(dir, "v.silk")
	os.WriteFile(src, []byte("\x02#!SILK_V3"), 0o600)

	wav := filepath.Join(dir, "v.wav")
	if err := tt.Transcode(context.Background(), src, "silk", wav, "wav"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(wav)
	if len(b) != 48 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" || string(b[44:]) != "ABCD" {
		t.Fatalf("wav = %q", b)
	}
	if _, err := os.Stat(wav + ".pcm"); !os.IsNotExist(err) {
		t.Fatal("pcm scratch file left behind")
	}
	if err := tt.Transcode(context.Background(), src, "silk", filepath.Join(dir, "v.m4a"), "m4a"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("m4a without ffmpeg = %v, want ErrNoTranscoder", err)
	}
	if err := tt.Transcode(context.Background(), src, "amr", filepath.Join(dir, "a.wav"), "wav"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("amr without ffmpeg = %v, want ErrNoTranscoder", err)
	}
	delete(tools, "silk_v3_decoder")
	if err := tt.Transcode(context.Background(), src, "silk", filepath.Join(dir, "x.wav"), "wav"); !errors.Is(err, ErrNoTranscoder) {
		t.Fatalf("silk without a decoder = %v, want ErrNoTranscoder", err)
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
	md, _ := os.ReadFile(filepath.Join(out, "wxid_alice", "2026-09.md"))
	want := "../" + hashedAssetRel(att.SHA256, "m4a")
	if !strings.Contains(string(md), "([音频](<"+want+">))") {
		t.Fatalf("md does not link the cloned playable copy %s:\n%s", want, md)
	}
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(hashedAssetRel(att.SHA256, "m4a")))); err != nil {
		t.Fatal(err)
	}
}
