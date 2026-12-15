package keyextract

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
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

func TestStageAccountDataCleansResidualsAndPreservesPreexisting(t *testing.T) {
	dataRoot := t.TempDir()
	stageRoot := t.TempDir()
	acctID := "nt_qq_testacct"

	// Populate real container data.
	if err := os.MkdirAll(filepath.Join(dataRoot, "global", "nt_db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataRoot, "global", "nt_db", "login.db"), []byte("login"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataRoot, acctID, "nt_db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataRoot, acctID, "nt_db", "nt_msg.db"), []byte("msgdb"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-existing third-party folder & pre-existing global folder in stageRoot.
	if err := os.MkdirAll(filepath.Join(stageRoot, "NapCat"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageRoot, "NapCat", "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stageRoot, "global"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageRoot, "global", "old.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	restore, err := stageAccountDataAt(dataRoot, stageRoot, acctID)
	if err != nil {
		t.Fatalf("stageAccountDataAt: %v", err)
	}

	// Verify staged files exist.
	if got, err := os.ReadFile(filepath.Join(stageRoot, acctID, "nt_db", "nt_msg.db")); err != nil || string(got) != "msgdb" {
		t.Fatalf("staged nt_msg.db = %q, %v", got, err)
	}

	// Simulate Electron creating cache/config/log artifacts while running.
	for _, dir := range []string{"Cache", "Code Cache", "Local Storage", "dynamic_package", "log", "versions"} {
		if err := os.MkdirAll(filepath.Join(stageRoot, dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stageRoot, dir, "junk"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"Preferences", "Cookies", "Trust Tokens"} {
		if err := os.WriteFile(filepath.Join(stageRoot, file), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	restore()

	// Pre-existing entries must remain untouched.
	if got, err := os.ReadFile(filepath.Join(stageRoot, "NapCat", "keep.txt")); err != nil || string(got) != "keep" {
		t.Fatalf("NapCat damaged: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(stageRoot, "global", "old.txt")); err != nil || string(got) != "old" {
		t.Fatalf("pre-existing global not restored: %q, %v", got, err)
	}

	// Staged account and all Electron artifacts must be gone.
	entries, err := os.ReadDir(stageRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("leftover entries in stageRoot: %v, want only [NapCat global]", names)
	}
}

func TestStageAccountDataRemovesNewStageRoot(t *testing.T) {
	dataRoot := t.TempDir()
	stageRoot := filepath.Join(t.TempDir(), "QQ-new")
	acctID := "nt_qq_new"

	if err := os.MkdirAll(filepath.Join(dataRoot, acctID, "nt_db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataRoot, acctID, "nt_db", "nt_msg.db"), []byte("msg"), 0o600); err != nil {
		t.Fatal(err)
	}

	restore, err := stageAccountDataAt(dataRoot, stageRoot, acctID)
	if err != nil {
		t.Fatalf("stageAccountDataAt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stageRoot, "Preferences"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore()

	if _, err := os.Stat(stageRoot); !os.IsNotExist(err) {
		t.Fatalf("expected newly-created stageRoot to be removed, stat err = %v", err)
	}
}

func TestRemoveIsolatedApp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "qq-tools")
	if err := os.MkdirAll(filepath.Join(dir, "QQ.app", "Contents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stamp.txt"), []byte("v4"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveIsolatedApp(dir); err != nil {
		t.Fatalf("RemoveIsolatedApp: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected empty tools dir removed, stat err = %v", err)
	}
}
