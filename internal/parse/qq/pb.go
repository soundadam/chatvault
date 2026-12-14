package qq

import (
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// field is one protobuf wire field. For varint and fixed-width fields the
// value is in v; for length-delimited fields the payload is in b (a slice of
// the input, never copied).
type field struct {
	num  int
	wire int
	v    uint64
	b    []byte
}

// maxFields bounds how many fields one buffer may yield, so a hostile blob
// cannot make the parser allocate without limit.
const maxFields = 1 << 16

// fields parses the top-level protobuf wire fields of buf without a schema.
// It never fails: a malformed or truncated tail stops the scan, and ok
// reports whether the whole buffer was consumed cleanly.
func fields(buf []byte) (out []field, ok bool) {
	for i := 0; i < len(buf); {
		if len(out) >= maxFields {
			return out, false
		}
		tag, n := varint(buf[i:])
		if n == 0 {
			return out, false
		}
		i += n
		num, wire := tag>>3, int(tag&7)
		if num == 0 || num > 1<<29-1 {
			return out, false
		}
		f := field{num: int(num), wire: wire}
		switch wire {
		case 0:
			v, vn := varint(buf[i:])
			if vn == 0 {
				return out, false
			}
			f.v = v
			i += vn
		case 1:
			if len(buf)-i < 8 {
				return out, false
			}
			for k := 7; k >= 0; k-- {
				f.v = f.v<<8 | uint64(buf[i+k])
			}
			i += 8
		case 2:
			ln, ln0 := varint(buf[i:])
			if ln0 == 0 || ln > uint64(len(buf)-i-ln0) {
				return out, false
			}
			i += ln0
			f.b = buf[i : i+int(ln)]
			i += int(ln)
		case 5:
			if len(buf)-i < 4 {
				return out, false
			}
			for k := 3; k >= 0; k-- {
				f.v = f.v<<8 | uint64(buf[i+k])
			}
			i += 4
		default: // groups (3, 4) and invalid wire types
			return out, false
		}
		out = append(out, f)
	}
	return out, true
}

func varint(b []byte) (uint64, int) {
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

// msg is one decoded protobuf message: its fields in wire order.
type msg []field

func (m msg) first(num int) (field, bool) {
	for _, f := range m {
		if f.num == num {
			return f, true
		}
	}
	return field{}, false
}

func (m msg) has(num int) bool {
	_, ok := m.first(num)
	return ok
}

func (m msg) all(num int) []field {
	var out []field
	for _, f := range m {
		if f.num == num {
			out = append(out, f)
		}
	}
	return out
}

// uint returns a numeric field: a varint or fixed-width value, or a
// length-delimited decimal string.
func (m msg) uint(num int) uint64 {
	f, ok := m.first(num)
	if !ok {
		return 0
	}
	if f.wire == 2 {
		var v uint64
		s := strings.TrimSpace(string(f.b))
		if s == "" || len(s) > 19 {
			return 0
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return 0
			}
			v = v*10 + uint64(c-'0')
		}
		return v
	}
	return f.v
}

// str returns a length-delimited field as valid UTF-8 text, or "".
func (m msg) str(num int) string {
	f, ok := m.first(num)
	if !ok || f.wire != 2 || !utf8.Valid(f.b) {
		return ""
	}
	return string(f.b)
}

// sub decodes a length-delimited field as a nested message.
func (m msg) sub(num int) msg {
	f, ok := m.first(num)
	if !ok || f.wire != 2 {
		return nil
	}
	fs, _ := fields(f.b)
	return fs
}

// hexOf renders a digest field: 16/20/32 raw bytes as lowercase hex, or a
// string that already is hex.
func (m msg) hexOf(num int) string {
	f, ok := m.first(num)
	if !ok || f.wire != 2 || len(f.b) == 0 {
		return ""
	}
	if isHex(f.b) {
		return strings.ToLower(string(f.b))
	}
	switch len(f.b) {
	case 16, 20, 32:
		return hex.EncodeToString(f.b)
	}
	return ""
}

func isHex(b []byte) bool {
	if len(b) < 16 || len(b)%2 != 0 {
		return false
	}
	for _, c := range b {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// readable reports whether b is UTF-8 text a person would read: valid, not
// empty, and without control characters other than line breaks and tabs.
func readable(b []byte) bool {
	if len(b) == 0 || !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}
