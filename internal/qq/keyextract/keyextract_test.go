package keyextract

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/qq"
)

func TestDecodeFunctionStarts(t *testing.T) {
	// Delta sequence: +0x100, +0x20, +0x80 (ULEB128 0x80 0x01), terminator 0x00.
	buf := []byte{0x80, 0x02, 0x20, 0x80, 0x01, 0x00}
	got := decodeFunctionStarts(buf, 0x1000)
	want := []uint64{0x1100, 0x1120, 0x11a0}
	if len(got) != len(want) {
		t.Fatalf("len = %d (%x), want %d (%x)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("starts[%d] = 0x%x, want 0x%x", i, got[i], want[i])
		}
	}
	if fn, ok := containingFunction(got, 0x1138); !ok || fn != 0x1120 {
		t.Fatalf("containingFunction(0x1138) = (0x%x, %v), want (0x1120, true)", fn, ok)
	}
	if _, ok := containingFunction(got, 0x1050); ok {
		t.Fatal("expected false before first function")
	}
}

func TestFindARM64StringXref(t *testing.T) {
	// Construct ADRP x1, page(0x357b1be) at PC=0x2f7da5c followed by ADD x1, x1, #0x1be.
	const (
		baseVA = uint64(0x2f7da50)
		pc     = uint64(0x2f7da5c) // offset 12
		strVA  = uint64(0x357b1be)
	)
	pageDelta := int64((strVA&^0xfff)-(pc&^0xfff)) >> 12
	immlo := uint32(pageDelta&0x3) << 29
	immhi := uint32((pageDelta>>2)&0x7ffff) << 5
	adrp := uint32(0x90000000) | immlo | immhi | 1 // rd = x1
	add := uint32(0x91000000) | (uint32(strVA&0xfff) << 10) | (1 << 5) | 1

	code := make([]byte, 32)
	binary.LittleEndian.PutUint32(code[12:], adrp)
	binary.LittleEndian.PutUint32(code[16:], add)

	got, ok := findARM64StringXref(code, baseVA, strVA)
	if !ok || got != pc {
		t.Fatalf("findARM64StringXref = (0x%x, %v), want (0x%x, true)", got, ok, pc)
	}
}

func TestFindAMD64StringXref(t *testing.T) {
	// LEA rsi, [rip + disp32] at PC=0x397d526 targeting 0x3fccaa3.
	const (
		baseVA = uint64(0x397d520)
		pc     = uint64(0x397d526) // offset 6
		strVA  = uint64(0x3fccaa3)
	)
	disp := int32(strVA - (pc + 7))
	code := make([]byte, 20)
	code[6] = 0x48
	code[7] = 0x8d
	code[8] = 0x35 // mod=00 reg=rsi(6) rm=101
	binary.LittleEndian.PutUint32(code[9:], uint32(disp))

	got, ok := findAMD64StringXref(code, baseVA, strVA)
	if !ok || got != pc {
		t.Fatalf("findAMD64StringXref = (0x%x, %v), want (0x%x, true)", got, ok, pc)
	}
}

func TestFindKeyFuncOffsetInstalledQQ(t *testing.T) {
	wrapper := "/Applications/QQ.app/Contents/Resources/app/wrapper.node"
	if _, err := os.Stat(wrapper); err != nil {
		t.Skip("QQ.app not installed on this machine")
	}
	for _, arch := range []string{"arm64", "amd64"} {
		off, err := FindKeyFuncOffset(wrapper, arch)
		if err != nil {
			t.Fatalf("FindKeyFuncOffset(%s): %v", arch, err)
		}
		if off == 0 {
			t.Fatalf("FindKeyFuncOffset(%s) returned 0", arch)
		}
	}
}

func TestPrepareIsolatedAppInstalledQQ(t *testing.T) {
	srcApp, err := App()
	if err != nil {
		t.Skip("QQ.app not installed on this machine")
	}
	workDir := t.TempDir()
	ctx := context.Background()
	dst, err := PrepareIsolatedApp(ctx, srcApp, workDir, nil)
	if err != nil {
		t.Fatalf("PrepareIsolatedApp: %v", err)
	}
	ok, err := Debuggable(ctx, dst)
	if err != nil {
		t.Fatalf("Debuggable(%s): %v", dst, err)
	}
	if !ok {
		t.Fatalf("isolated copy %s is not debuggable", dst)
	}
	// Second call must reuse the up-to-date stamped copy.
	dst2, err := PrepareIsolatedApp(ctx, srcApp, workDir, nil)
	if err != nil || dst2 != dst {
		t.Fatalf("PrepareIsolatedApp reuse = (%q, %v), want (%q, nil)", dst2, err, dst)
	}
}

func TestParseLsofAccounts(t *testing.T) {
	accts := []qq.Account{
		{Dir: "/tmp/qq/nt_qq_aaaa"},
		{Dir: "/tmp/qq/nt_qq_bbbb"},
	}
	out := []byte("p1234\nn/tmp/qq/nt_qq_bbbb/nt_db/nt_msg.db\np5678\nn/other/file\n")
	got := parseLsofAccounts(out, accts)
	if got["nt_qq_bbbb"] != 1234 || got["nt_qq_aaaa"] != 0 {
		t.Fatalf("parseLsofAccounts = %v", got)
	}
}

func TestRedactorScrubsHexKey(t *testing.T) {
	var buf bytes.Buffer
	r := NewRedactor(&buf)
	secret := strings.Repeat("ab", 32)
	_, _ = r.Write([]byte("line " + secret[:20]))
	_, _ = r.Write([]byte(secret[20:] + " done\n"))
	_ = r.Flush()
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("secret leaked: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "<key>") {
		t.Fatalf("expected <key> marker, got %q", buf.String())
	}
}
