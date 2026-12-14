package export

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// ErrInvalidOpusRaw indicates the input is not a valid #!OPUS_RAW_V1 stream.
var ErrInvalidOpusRaw = errors.New("invalid OPUS_RAW_V1 stream")

var opusRawV1Magic = []byte("#!OPUS_RAW_V1")

// hasOpusRawV1 reports whether data uses WeChat 4.x's raw Opus voice container.
func hasOpusRawV1(data []byte) bool {
	return bytes.HasPrefix(data, opusRawV1Magic)
}

// remuxOpusRawV1ToOgg wraps a #!OPUS_RAW_V1 stream (13-byte magic + 3-byte
// header + repeated [uint16_le length][raw Opus packet]) into a standard
// RFC 7845 Ogg Opus stream that ffmpeg and standard players accept.
func remuxOpusRawV1ToOgg(src []byte) ([]byte, error) {
	const headerLen = 16 // len("#!OPUS_RAW_V1") + 3 header bytes
	if !hasOpusRawV1(src) || len(src) < headerLen {
		return nil, ErrInvalidOpusRaw
	}

	inputRate := opusRawInputRate(src[13])
	channels := uint8(src[14])
	if channels < 1 || channels > 2 {
		channels = 1
	}

	type opusPacket struct {
		data    []byte
		samples uint64 // duration in 48 kHz samples per RFC 7845
	}
	var pkts []opusPacket
	pos := headerLen
	for pos < len(src) {
		if pos+2 > len(src) {
			return nil, fmt.Errorf("%w: truncated frame length at offset %d", ErrInvalidOpusRaw, pos)
		}
		n := int(binary.LittleEndian.Uint16(src[pos : pos+2]))
		pos += 2
		if n == 0 || pos+n > len(src) {
			return nil, fmt.Errorf("%w: invalid frame length %d at offset %d", ErrInvalidOpusRaw, n, pos-2)
		}
		pkt := src[pos : pos+n]
		pos += n
		samples, err := opusPacketSamples48k(pkt)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidOpusRaw, err)
		}
		pkts = append(pkts, opusPacket{data: pkt, samples: samples})
	}
	if len(pkts) == 0 {
		return nil, fmt.Errorf("%w: no audio frames", ErrInvalidOpusRaw)
	}

	const serial uint32 = 0x63766f70 // "cvop"
	var out bytes.Buffer
	var seq uint32

	// Page 0: OpusHead (BOS).
	var head [19]byte
	copy(head[0:8], "OpusHead")
	head[8] = 1                                   // version
	head[9] = channels                            // channel count
	binary.LittleEndian.PutUint16(head[10:12], 0) // pre-skip
	binary.LittleEndian.PutUint32(head[12:16], inputRate)
	binary.LittleEndian.PutUint16(head[16:18], 0) // output gain
	head[18] = 0                                  // channel mapping family
	writeOggPage(&out, 0x02, 0, serial, seq, [][]byte{head[:]})
	seq++

	// Page 1: OpusTags.
	const vendor = "chatvault"
	tags := make([]byte, 8+4+len(vendor)+4)
	copy(tags[0:8], "OpusTags")
	binary.LittleEndian.PutUint32(tags[8:12], uint32(len(vendor)))
	copy(tags[12:12+len(vendor)], vendor)
	binary.LittleEndian.PutUint32(tags[12+len(vendor):], 0) // user comment count
	writeOggPage(&out, 0x00, 0, serial, seq, [][]byte{tags})
	seq++

	// Audio pages: pack up to 50 packets (~1s) or 255 lacing segments per page.
	var (
		batch    [][]byte
		batchSeg int
		granule  uint64
	)
	flush := func(eos bool) {
		if len(batch) == 0 {
			return
		}
		var htype byte
		if eos {
			htype = 0x04
		}
		writeOggPage(&out, htype, granule, serial, seq, batch)
		seq++
		batch = batch[:0]
		batchSeg = 0
	}

	for i, p := range pkts {
		segs := len(p.data)/255 + 1
		if len(batch) > 0 && (len(batch) >= 50 || batchSeg+segs > 255) {
			flush(false)
		}
		batch = append(batch, p.data)
		batchSeg += segs
		granule += p.samples
		if i == len(pkts)-1 {
			flush(true)
		}
	}
	return out.Bytes(), nil
}

func opusRawInputRate(code byte) uint32 {
	switch code {
	case 0:
		return 8000
	case 1:
		return 16000
	case 2:
		return 24000
	case 3:
		return 48000
	default:
		return 24000
	}
}

// opusPacketSamples48k returns the duration of an RFC 6716 Opus packet in
// 48 kHz samples.
func opusPacketSamples48k(pkt []byte) (uint64, error) {
	if len(pkt) == 0 {
		return 0, errors.New("empty opus packet")
	}
	toc := pkt[0]
	cfg := toc >> 3
	var frameSamples uint64
	switch {
	case cfg < 12: // SILK-only
		switch cfg % 4 {
		case 0:
			frameSamples = 480 // 10 ms
		case 1:
			frameSamples = 960 // 20 ms
		case 2:
			frameSamples = 1920 // 40 ms
		case 3:
			frameSamples = 2880 // 60 ms
		}
	case cfg < 16: // Hybrid
		if cfg%2 == 0 {
			frameSamples = 480 // 10 ms
		} else {
			frameSamples = 960 // 20 ms
		}
	default: // CELT-only (16..31)
		switch cfg % 4 {
		case 0:
			frameSamples = 120 // 2.5 ms
		case 1:
			frameSamples = 240 // 5 ms
		case 2:
			frameSamples = 480 // 10 ms
		case 3:
			frameSamples = 960 // 20 ms
		}
	}

	var count uint64
	switch toc & 0x03 {
	case 0:
		count = 1
	case 1, 2:
		count = 2
	case 3:
		if len(pkt) < 2 {
			return 0, errors.New("truncated code-3 opus packet")
		}
		count = uint64(pkt[1] & 0x3f)
		if count == 0 {
			return 0, errors.New("zero-frame code-3 opus packet")
		}
	}
	return frameSamples * count, nil
}

// writeOggPage appends one complete Ogg page (RFC 3533) with a valid CRC-32.
func writeOggPage(dst *bytes.Buffer, headerType byte, granule uint64, serial, seq uint32, packets [][]byte) {
	var lace []byte
	bodyLen := 0
	for _, p := range packets {
		rem := len(p)
		for rem >= 255 {
			lace = append(lace, 255)
			rem -= 255
		}
		lace = append(lace, byte(rem))
		bodyLen += len(p)
	}

	page := make([]byte, 27+len(lace)+bodyLen)
	copy(page[0:4], "OggS")
	page[4] = 0 // capture_pattern version
	page[5] = headerType
	binary.LittleEndian.PutUint64(page[6:14], granule)
	binary.LittleEndian.PutUint32(page[14:18], serial)
	binary.LittleEndian.PutUint32(page[18:22], seq)
	// bytes 22..26 are CRC, zeroed while computing checksum.
	page[26] = byte(len(lace))
	copy(page[27:], lace)
	off := 27 + len(lace)
	for _, p := range packets {
		copy(page[off:], p)
		off += len(p)
	}
	binary.LittleEndian.PutUint32(page[22:26], oggCRC32(page))
	dst.Write(page)
}

var oggCRCTable = func() [256]uint32 {
	var t [256]uint32
	for i := range 256 {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = (r << 1) ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
}()

func oggCRC32(data []byte) uint32 {
	var crc uint32
	for _, b := range data {
		crc = (crc << 8) ^ oggCRCTable[byte(crc>>24)^b]
	}
	return crc
}
