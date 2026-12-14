package keyextract

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	lcFunctionStarts = 0x26
)

// keyFuncMarkers are diagnostic format strings embedded inside NTQQ's
// nt_sqlite3_key_v2(db, zDb, pKey, nKey) wrapper in wrapper.node.
var keyFuncMarkers = [][]byte{
	[]byte("nt_sqlite3_key_v2: db=%p zDb=%s\x00"),
	[]byte("nt_sqlite3_key_v2: no key provided\x00"),
}

// WrapperOffset records the resolved virtual-address offset of nt_sqlite3_key_v2
// inside one wrapper.node Mach-O binary for a specific CPU architecture.
type WrapperOffset struct {
	Path   string `json:"path"`
	Arch   string `json:"arch"`
	Offset uint64 `json:"offset"`
}

// FindKeyFuncOffset parses the Mach-O binary at path (thin or universal/fat)
// and returns the __TEXT-relative offset of nt_sqlite3_key_v2 for goarch
// ("arm64" or "amd64"/"x86_64").
func FindKeyFuncOffset(path, goarch string) (uint64, error) {
	wantCPU, err := machoCPU(goarch)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return 0, err
	}

	var (
		mf    *macho.File
		slice *io.SectionReader
	)
	if fat, ferr := macho.NewFatFile(f); ferr == nil {
		defer fat.Close()
		for _, a := range fat.Arches {
			if a.Cpu == wantCPU {
				mf = a.File
				slice = io.NewSectionReader(f, int64(a.Offset), int64(a.Size))
				break
			}
		}
		if mf == nil {
			return 0, fmt.Errorf("%s: no %s slice in universal binary", path, goarch)
		}
	} else {
		mf, err = macho.NewFile(f)
		if err != nil {
			return 0, fmt.Errorf("%s: not a Mach-O binary: %w", path, err)
		}
		defer mf.Close()
		if mf.Cpu != wantCPU {
			return 0, fmt.Errorf("%s: binary arch %v does not match %s", path, mf.Cpu, goarch)
		}
		slice = io.NewSectionReader(f, 0, st.Size())
	}

	return findKeyFuncOffsetInFile(mf, slice)
}

func machoCPU(goarch string) (macho.Cpu, error) {
	switch strings.ToLower(goarch) {
	case "arm64", "aarch64":
		return macho.CpuArm64, nil
	case "amd64", "x86_64":
		return macho.CpuAmd64, nil
	default:
		return 0, fmt.Errorf("unsupported macOS architecture %q", goarch)
	}
}

func findKeyFuncOffsetInFile(mf *macho.File, slice io.ReaderAt) (uint64, error) {
	textSeg := mf.Segment("__TEXT")
	if textSeg == nil {
		return 0, errors.New("missing __TEXT segment")
	}
	textSec := mf.Section("__text")
	if textSec == nil {
		return 0, errors.New("missing __TEXT,__text section")
	}
	cstringSec := mf.Section("__cstring")
	if cstringSec == nil {
		return 0, errors.New("missing __TEXT,__cstring section")
	}

	cstrings, err := cstringSec.Data()
	if err != nil {
		return 0, fmt.Errorf("read __cstring: %w", err)
	}
	textData, err := textSec.Data()
	if err != nil {
		return 0, fmt.Errorf("read __text: %w", err)
	}

	starts, err := readFunctionStarts(mf, slice, textSeg.Addr)
	if err != nil {
		return 0, err
	}
	if len(starts) == 0 {
		return 0, errors.New("empty LC_FUNCTION_STARTS table")
	}

	for _, marker := range keyFuncMarkers {
		idx := bytes.Index(cstrings, marker)
		if idx < 0 {
			continue
		}
		strVA := cstringSec.Addr + uint64(idx)
		var xrefPC uint64
		var ok bool
		switch mf.Cpu {
		case macho.CpuArm64:
			xrefPC, ok = findARM64StringXref(textData, textSec.Addr, strVA)
		case macho.CpuAmd64:
			xrefPC, ok = findAMD64StringXref(textData, textSec.Addr, strVA)
		default:
			return 0, fmt.Errorf("unsupported Mach-O CPU %v", mf.Cpu)
		}
		if !ok {
			continue
		}
		fnStart, ok := containingFunction(starts, xrefPC)
		if !ok {
			return 0, fmt.Errorf("no function start <= xref 0x%x", xrefPC)
		}
		if fnStart < textSeg.Addr {
			return 0, fmt.Errorf("function start 0x%x precedes __TEXT base 0x%x", fnStart, textSeg.Addr)
		}
		return fnStart - textSeg.Addr, nil
	}

	return 0, errors.New("nt_sqlite3_key_v2 marker not found in wrapper.node")
}

// readFunctionStarts decodes the ULEB128 delta-encoded LC_FUNCTION_STARTS table.
func readFunctionStarts(mf *macho.File, slice io.ReaderAt, textBase uint64) ([]uint64, error) {
	for _, load := range mf.Loads {
		raw := load.Raw()
		if len(raw) < 16 {
			continue
		}
		if binary.LittleEndian.Uint32(raw[0:4]) != lcFunctionStarts {
			continue
		}
		dataOff := binary.LittleEndian.Uint32(raw[8:12])
		dataSize := binary.LittleEndian.Uint32(raw[12:16])
		if dataSize == 0 {
			return nil, nil
		}
		buf := make([]byte, dataSize)
		if _, err := slice.ReadAt(buf, int64(dataOff)); err != nil {
			return nil, fmt.Errorf("read LC_FUNCTION_STARTS: %w", err)
		}
		return decodeFunctionStarts(buf, textBase), nil
	}
	return nil, errors.New("missing LC_FUNCTION_STARTS load command")
}

// decodeFunctionStarts decodes Mach-O LC_FUNCTION_STARTS ULEB128 deltas.
func decodeFunctionStarts(buf []byte, textBase uint64) []uint64 {
	var starts []uint64
	cur := textBase
	i := 0
	for i < len(buf) {
		var val uint64
		var shift uint
		for i < len(buf) {
			b := buf[i]
			i++
			val |= uint64(b&0x7f) << shift
			if b&0x80 == 0 {
				break
			}
			shift += 7
		}
		if val == 0 && len(starts) > 0 {
			break
		}
		cur += val
		starts = append(starts, cur)
	}
	return starts
}

// containingFunction returns the largest function start <= pc.
func containingFunction(starts []uint64, pc uint64) (uint64, bool) {
	i := sort.Search(len(starts), func(i int) bool { return starts[i] > pc }) - 1
	if i < 0 {
		return 0, false
	}
	return starts[i], true
}

// findARM64StringXref scans ARM64 machine code for an ADRP + ADD (immediate)
// pair that computes strVA, returning the PC of the ADRP instruction.
func findARM64StringXref(code []byte, baseVA, strVA uint64) (uint64, bool) {
	targetPage := strVA &^ 0xfff
	targetOff := uint32(strVA & 0xfff)
	for off := 0; off+8 <= len(code); off += 4 {
		insn := binary.LittleEndian.Uint32(code[off:])
		// ADRP Xd, label: op=1 (bit 31), bits 28..24 = 10000
		if insn&0x9f000000 != 0x90000000 {
			continue
		}
		immlo := uint64((insn >> 29) & 0x3)
		immhi := uint64((insn >> 5) & 0x7ffff)
		imm := (immhi << 2) | immlo
		if imm&(1<<20) != 0 {
			// Sign-extend 21-bit signed page offset.
			imm |= ^uint64((1 << 21) - 1)
		}
		pc := baseVA + uint64(off)
		page := (pc &^ 0xfff) + (imm << 12)
		if page != targetPage {
			continue
		}
		rd := insn & 0x1f
		// Look ahead up to 8 instructions for ADD Xm, Xd, #targetOff (64-bit, unshifted).
		for j := 1; j <= 8 && off+j*4+4 <= len(code); j++ {
			insn2 := binary.LittleEndian.Uint32(code[off+j*4:])
			if insn2&0xffc00000 == 0x91000000 {
				rn := (insn2 >> 5) & 0x1f
				imm12 := (insn2 >> 10) & 0xfff
				if rn == rd && imm12 == targetOff {
					return pc, true
				}
			}
		}
	}
	return 0, false
}

// findAMD64StringXref scans x86_64 machine code for a RIP-relative LEA
// (`48 8d ...` or `4c 8d ...`) targeting strVA, returning the instruction PC.
func findAMD64StringXref(code []byte, baseVA, strVA uint64) (uint64, bool) {
	for off := 0; off+7 <= len(code); off++ {
		b0 := code[off]
		if (b0 != 0x48 && b0 != 0x4c) || code[off+1] != 0x8d {
			continue
		}
		// ModRM: mod == 00 (bits 7..6) and rm == 101 (bits 2..0) => RIP-relative.
		if code[off+2]&0xc7 != 0x05 {
			continue
		}
		disp := int64(int32(binary.LittleEndian.Uint32(code[off+3:])))
		rip := baseVA + uint64(off+7)
		if uint64(int64(rip)+disp) == strVA {
			return baseVA + uint64(off), true
		}
	}
	return 0, false
}

// FindWrapperNodes discovers wrapper.node inside appPath and any hot-update
// copies under dataRoot (e.g. QQ/versions/.../wrapper.node) and computes the
// exact nt_sqlite3_key_v2 offset for each one on the current CPU architecture.
func FindWrapperNodes(appPath, dataRoot string) ([]WrapperOffset, error) {
	return FindWrapperNodesForArch(appPath, dataRoot, runtime.GOARCH)
}

// FindWrapperNodesForArch is like FindWrapperNodes for an explicit GOARCH.
func FindWrapperNodesForArch(appPath, dataRoot, goarch string) ([]WrapperOffset, error) {
	candidates := []string{
		filepath.Join(appPath, "Contents", "Resources", "app", "wrapper.node"),
	}
	if dataRoot != "" {
		patterns := []string{
			filepath.Join(dataRoot, "versions", "*", "wrapper.node"),
			filepath.Join(dataRoot, "versions", "*", "*.app", "Contents", "Resources", "app", "wrapper.node"),
		}
		for _, pat := range patterns {
			if matches, err := filepath.Glob(pat); err == nil {
				candidates = append(candidates, matches...)
			}
		}
	}

	seen := map[string]bool{}
	var out []WrapperOffset
	var firstErr error
	for _, p := range candidates {
		realPath := p
		if rp, err := filepath.EvalSymlinks(p); err == nil {
			realPath = rp
		}
		if seen[realPath] {
			continue
		}
		seen[realPath] = true
		if _, err := os.Stat(realPath); err != nil {
			continue
		}
		off, err := FindKeyFuncOffset(realPath, goarch)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", realPath, err)
			}
			continue
		}
		out = append(out, WrapperOffset{
			Path:   realPath,
			Arch:   goarch,
			Offset: off,
		})
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("wrapper.node not found under %s", appPath)
	}
	return out, nil
}
