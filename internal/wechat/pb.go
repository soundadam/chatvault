package wechat

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type pbField struct {
	num   int
	wire  int
	bytes []byte
}

// parseProtoFields parses top-level protobuf wire fields without failing on
// unknown schemas; malformed tails stop cleanly.
func parseProtoFields(buf []byte) []pbField {
	var out []pbField
	for i := 0; i < len(buf); {
		tag, n := readVarint(buf[i:])
		if n == 0 {
			break
		}
		i += n
		num := int(tag >> 3)
		wire := int(tag & 7)
		if num <= 0 {
			break
		}
		switch wire {
		case 0: // varint
			_, vn := readVarint(buf[i:])
			if vn == 0 {
				return out
			}
			i += vn
			out = append(out, pbField{num: num, wire: wire})
		case 1: // 64-bit
			if i+8 > len(buf) {
				return out
			}
			out = append(out, pbField{num: num, wire: wire, bytes: buf[i : i+8]})
			i += 8
		case 2: // length-delimited
			ln, lnBytes := readVarint(buf[i:])
			if lnBytes == 0 || ln > uint64(len(buf)-i-lnBytes) {
				return out
			}
			i += lnBytes
			end := i + int(ln)
			out = append(out, pbField{num: num, wire: wire, bytes: buf[i:end]})
			i = end
		case 5: // 32-bit
			if i+4 > len(buf) {
				return out
			}
			out = append(out, pbField{num: num, wire: wire, bytes: buf[i : i+4]})
			i += 4
		default:
			return out
		}
	}
	return out
}

func readVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		v |= uint64(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// PackedFileName extracts the on-disk filename from a file message's
// packed_info_data protobuf (path 7 -> 1 -> 2).
func PackedFileName(packed []byte) string {
	for _, f1 := range parseProtoFields(packed) {
		if f1.num != 7 || f1.wire != 2 {
			continue
		}
		for _, f2 := range parseProtoFields(f1.bytes) {
			if f2.num != 1 || f2.wire != 2 {
				continue
			}
			for _, f3 := range parseProtoFields(f2.bytes) {
				if f3.num == 2 && f3.wire == 2 && utf8.Valid(f3.bytes) {
					name := strings.TrimSpace(string(f3.bytes))
					if name != "" && filepath.Base(name) == name {
						return name
					}
				}
			}
		}
	}
	return ""
}

// PackedVideoStem extracts the local video file stem from packed_info_data
// (field 4, either nested protobuf string or direct ASCII token).
func PackedVideoStem(packed []byte) string {
	for _, f := range parseProtoFields(packed) {
		if f.num != 4 || f.wire != 2 {
			continue
		}
		if s := extractStem(f.bytes); s != "" {
			return s
		}
	}
	return ""
}

// PackedImageStem extracts the local image asset stem from packed_info_data
// (field 3, nested protobuf string).
func PackedImageStem(packed []byte) string {
	for _, f := range parseProtoFields(packed) {
		if f.num != 3 || f.wire != 2 {
			continue
		}
		if s := extractStem(f.bytes); s != "" {
			return s
		}
	}
	return ""
}

func extractStem(b []byte) string {
	for _, sub := range parseProtoFields(b) {
		if sub.wire == 2 && isASCIIStem(sub.bytes) {
			return string(sub.bytes)
		}
	}
	if isASCIIStem(b) {
		return string(b)
	}
	return ""
}

func isASCIIStem(b []byte) bool {
	if len(b) < 16 || len(b) > 64 {
		return false
	}
	for _, c := range b {
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}
