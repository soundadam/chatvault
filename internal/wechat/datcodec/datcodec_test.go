package datcodec

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/soundadam/chatvault/internal/wechat"
)

func encryptV4(t *testing.T, magic, key, plain []byte, aesSize, xorSize int, xk byte) []byte {
	t.Helper()
	if aesSize > len(plain) {
		aesSize = len(plain)
	}
	if xorSize > len(plain)-aesSize {
		xorSize = len(plain) - aesSize
	}
	var out bytes.Buffer
	out.Write(magic)
	var hdr [9]byte
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(aesSize))
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(xorSize))
	hdr[8] = 0x01
	out.Write(hdr[:])

	if aesSize > 0 {
		blk, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		pad := 16 - (aesSize % 16)
		padded := make([]byte, aesSize+pad)
		copy(padded, plain[:aesSize])
		for i := aesSize; i < len(padded); i++ {
			padded[i] = byte(pad)
		}
		enc := make([]byte, len(padded))
		for i := 0; i < len(padded); i += 16 {
			blk.Encrypt(enc[i:i+16], padded[i:i+16])
		}
		out.Write(enc)
	}
	midEnd := len(plain) - xorSize
	if midEnd > aesSize {
		out.Write(plain[aesSize:midEnd])
	}
	if xorSize > 0 {
		for _, b := range plain[midEnd:] {
			out.WriteByte(b ^ xk)
		}
	}
	return out.Bytes()
}

func sampleJPEG(size int) []byte {
	b := make([]byte, max(size, 32))
	copy(b, []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00})
	for i := 11; i < len(b)-2; i++ {
		b[i] = byte(i*31 + 7)
	}
	b[len(b)-2] = 0xff
	b[len(b)-1] = 0xd9
	return b
}

func samplePNG(size int) []byte {
	b := make([]byte, max(size, 32))
	copy(b, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	for i := 8; i < len(b); i++ {
		b[i] = byte(i*17 + 3)
	}
	return b
}

func TestDecodePlaintextAndLegacyXOR(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dec := New(wechat.Account{Dir: filepath.Join(dir, "wxid_test_1234")}, WithKVCommRoots(nil), WithFFmpeg(""))

	// Plaintext PNG
	pngBytes := samplePNG(128)
	pngPath := filepath.Join(dir, "plain.dat")
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ext, err := dec.DecodeImage(ctx, pngPath)
	if err != nil {
		t.Fatalf("plain png: %v", err)
	}
	if ext != "png" || !bytes.Equal(got, pngBytes) {
		t.Fatalf("plain png mismatch: ext=%q len=%d", ext, len(got))
	}

	// Legacy single-byte XOR JPEG
	jpgBytes := sampleJPEG(256)
	xorBytes := make([]byte, len(jpgBytes))
	for i, b := range jpgBytes {
		xorBytes[i] = b ^ 0x5a
	}
	xorPath := filepath.Join(dir, "legacy.dat")
	if err := os.WriteFile(xorPath, xorBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ext, err = dec.DecodeImage(ctx, xorPath)
	if err != nil {
		t.Fatalf("legacy xor: %v", err)
	}
	if ext != "jpg" || !bytes.Equal(got, jpgBytes) {
		t.Fatalf("legacy xor mismatch: ext=%q len=%d", ext, len(got))
	}

	// Legacy single-byte XOR WebP
	webpBytes := append([]byte("RIFF\x12\x00\x00\x00WEBP"), bytes.Repeat([]byte{0x42}, 32)...)
	xorWebp := make([]byte, len(webpBytes))
	for i, b := range webpBytes {
		xorWebp[i] = b ^ 0xa3
	}
	webpPath := filepath.Join(dir, "webp.dat")
	if err := os.WriteFile(webpPath, xorWebp, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ext, err = dec.DecodeImage(ctx, webpPath)
	if err != nil || ext != "webp" || !bytes.Equal(got, webpBytes) {
		t.Fatalf("legacy webp: err=%v ext=%q", err, ext)
	}
}

func TestDecodeV1(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dec := New(wechat.Account{Dir: filepath.Join(dir, "wxid_test_1234")}, WithKVCommRoots(nil), WithFFmpeg(""))

	jpg := sampleJPEG(2048)
	enc := encryptV4(t, v1Magic, v1AESKey, jpg, 1024, 512, 0x37)
	p := filepath.Join(dir, "v1.dat")
	if err := os.WriteFile(p, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ext, err := dec.DecodeImage(ctx, p)
	if err != nil {
		t.Fatalf("v1 decode: %v", err)
	}
	if ext != "jpg" || !bytes.Equal(got, jpg) {
		t.Fatalf("v1 payload mismatch: ext=%q got=%d want=%d", ext, len(got), len(jpg))
	}
}

func TestDecodeV2WithKVCommAndAllZeroPlaceholder(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	wxid := "wxid_alice"
	acct := wechat.Account{Dir: filepath.Join(dir, "xwechat_files", wxid+"_ab12")}

	const code uint64 = 987654321
	kvDir := filepath.Join(dir, "app_data", "net", "kvcomm")
	if err := os.MkdirAll(kvDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kvDir, "key_"+strconv.FormatUint(code, 10)+"_1_2_3_4_input.statistic"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	sum := md5.Sum([]byte(strconv.FormatUint(code, 10) + wxid))
	aesKey := []byte(hex.EncodeToString(sum[:])[:16])
	xorKey := byte(code & 0xff)

	// 1. All-zero V2 placeholder encountered FIRST must still lock in the key and return ErrAssetEmpty.
	zeros := make([]byte, 2048)
	zeroPath := filepath.Join(dir, "zero.dat")
	if err := os.WriteFile(zeroPath, encryptV4(t, v2Magic, aesKey, zeros, 1024, 1024, xorKey), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Real V2 PNG and JPEG files (with aes + raw middle + xor tail).
	png := samplePNG(3000)
	pngPath := filepath.Join(dir, "v2_png.dat")
	if err := os.WriteFile(pngPath, encryptV4(t, v2Magic, aesKey, png, 1024, 512, xorKey), 0o600); err != nil {
		t.Fatal(err)
	}
	jpg := sampleJPEG(1500)
	jpgPath := filepath.Join(dir, "v2_jpg.dat")
	if err := os.WriteFile(jpgPath, encryptV4(t, v2Magic, aesKey, jpg, 1024, 476, xorKey), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. WXGF without ffmpeg returns ErrAssetPending.
	wxgf := append([]byte("wxgf\x00\x00\x00\x01\x40\x01"), bytes.Repeat([]byte{0x11}, 64)...)
	wxgfPath := filepath.Join(dir, "v2_wxgf.dat")
	if err := os.WriteFile(wxgfPath, encryptV4(t, v2Magic, aesKey, wxgf, 64, 10, xorKey), 0o600); err != nil {
		t.Fatal(err)
	}

	dec := New(acct, WithKVCommRoots([]string{filepath.Join(dir, "app_data")}), WithFFmpeg(""))

	if _, _, err := dec.DecodeImage(ctx, zeroPath); !errors.Is(err, wechat.ErrAssetEmpty) {
		t.Fatalf("zero placeholder err = %v, want ErrAssetEmpty", err)
	}
	if _, _, err := dec.DecodeImage(ctx, wxgfPath); !errors.Is(err, wechat.ErrAssetPending) {
		t.Fatalf("wxgf without ffmpeg err = %v, want ErrAssetPending", err)
	}

	// Concurrent decoding check (verified under -race).
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			got, ext, err := dec.DecodeImage(ctx, pngPath)
			if err != nil || ext != "png" || !bytes.Equal(got, png) {
				t.Errorf("concurrent png: err=%v ext=%q len=%d", err, ext, len(got))
			}
		}()
		go func() {
			defer wg.Done()
			got, ext, err := dec.DecodeImage(ctx, jpgPath)
			if err != nil || ext != "jpg" || !bytes.Equal(got, jpg) {
				t.Errorf("concurrent jpg: err=%v ext=%q len=%d", err, ext, len(got))
			}
		}()
	}
	wg.Wait()
}

func TestDecodeV2MissingKeyReturnsPending(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dec := New(wechat.Account{Dir: filepath.Join(dir, "wxid_nobody_0000")}, WithKVCommRoots([]string{dir}), WithFFmpeg(""))

	jpg := sampleJPEG(1200)
	enc := encryptV4(t, v2Magic, []byte("0123456789abcdef"), jpg, 1024, 176, 0x22)
	p := filepath.Join(dir, "nokey.dat")
	if err := os.WriteFile(p, enc, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := dec.DecodeImage(ctx, p); !errors.Is(err, wechat.ErrAssetPending) {
		t.Fatalf("missing key err = %v, want ErrAssetPending", err)
	}
}

func TestDecodeV2MultiAccountIsolation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	appData := filepath.Join(root, "app_data", "kvcomm")
	if err := os.MkdirAll(appData, 0o700); err != nil {
		t.Fatal(err)
	}

	type acctSpec struct {
		dir  string
		wxid string
		code uint64
		img  []byte
		ext  string
	}
	specs := []acctSpec{
		{dir: filepath.Join(root, "xwechat_files", "wxid_personal_1111"), wxid: "wxid_personal", code: 10000123, img: sampleJPEG(1536), ext: "jpg"},
		{dir: filepath.Join(root, "xwechat_files", "wxid_work_2222"), wxid: "wxid_work", code: 20000456, img: samplePNG(1536), ext: "png"},
	}

	var datPaths []string
	for _, sp := range specs {
		if err := os.MkdirAll(sp.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		statFile := filepath.Join(appData, "key_"+strconv.FormatUint(sp.code, 10)+"_1234.statistic")
		if err := os.WriteFile(statFile, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		sum := md5.Sum([]byte(strconv.FormatUint(sp.code, 10) + sp.wxid))
		aesKey := []byte(hex.EncodeToString(sum[:])[:16])
		xk := byte(sp.code & 0xff)
		enc := encryptV4(t, v2Magic, aesKey, sp.img, 1024, 256, xk)
		p := filepath.Join(sp.dir, "img.dat")
		if err := os.WriteFile(p, enc, 0o600); err != nil {
			t.Fatal(err)
		}
		datPaths = append(datPaths, p)
	}

	// Both decoders share appData containing both accounts' statistic files;
	// each must derive its own account's V2 key independently.
	for i, sp := range specs {
		dec := New(wechat.Account{Dir: sp.dir}, WithKVCommRoots([]string{appData}), WithFFmpeg(""))
		got, ext, err := dec.DecodeImage(ctx, datPaths[i])
		if err != nil {
			t.Fatalf("account %s decode: %v", sp.wxid, err)
		}
		if ext != sp.ext || !bytes.Equal(got, sp.img) {
			t.Fatalf("account %s mismatch: ext=%q want=%q", sp.wxid, ext, sp.ext)
		}
		// Decoding the other account's .dat with this decoder must NOT falsely succeed.
		other := 1 - i
		if _, _, err := dec.DecodeImage(ctx, datPaths[other]); err == nil {
			t.Fatalf("account %s unexpectedly decoded %s's image", sp.wxid, specs[other].wxid)
		}
	}
}
