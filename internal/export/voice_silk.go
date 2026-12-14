package export

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/wdvxdr1123/go-silk/sdk"
	"modernc.org/libc"
	"modernc.org/libc/sys/types"
)

// ErrInvalidSILK indicates the input is not a valid SILK v3 stream.
var ErrInvalidSILK = errors.New("invalid SILK v3 stream")

const (
	silkMaxPacketBytes = 1024
	silkMaxFrames      = 5

	// SDK_DecControlStruct layout: five contiguous int32 fields (20 bytes):
	// FAPI_sampleRate, FframeSize, FframesPerPacket,
	// FmoreInternalDecoderFrames, FinBandFECOffset.
	silkDecControlSize            = 20
	silkDecControlOffSampleRate   = 0
	silkDecControlOffFramesPerPkt = 8
	silkDecControlOffMoreFrames   = 12
)

// decodeSILKToPCM decodes a Tencent ("\x02#!SILK_V3") or standard ("#!SILK_V3")
// SILK v3 voice payload into signed 16-bit little-endian mono PCM at sampleRate.
// All pointers passed into the ccgo-translated SILK SDK live in libc.Xmalloc
// memory accessed via libc.GoBytes so the call is safe under Go's GC, go vet,
// and -race / checkptr.
func decodeSILKToPCM(src []byte, sampleRate int) ([]byte, error) {
	if sampleRate <= 0 {
		return nil, fmt.Errorf("invalid sample rate %d", sampleRate)
	}
	payload, ok := stripSILKHeader(src)
	if !ok {
		return nil, ErrInvalidSILK
	}

	tls := libc.NewTLS()
	defer tls.Close()

	decSizePtr := libc.Xmalloc(tls, 4)
	defer libc.Xfree(tls, decSizePtr)
	sdk.SDK_Get_Decoder_Size(tls, decSizePtr)
	decSize := int32(binary.NativeEndian.Uint32(libc.GoBytes(decSizePtr, 4)))
	if decSize <= 0 {
		return nil, errors.New("silk decoder returned invalid state size")
	}

	dec := libc.Xmalloc(tls, types.Size_t(decSize))
	defer libc.Xfree(tls, dec)
	if ret := sdk.Init_decoder(tls, dec); ret != 0 {
		return nil, fmt.Errorf("silk init decoder failed (%d)", ret)
	}

	ctrlPtr := libc.Xmalloc(tls, silkDecControlSize)
	defer libc.Xfree(tls, ctrlPtr)
	ctrlBytes := libc.GoBytes(ctrlPtr, silkDecControlSize)
	clear(ctrlBytes)
	binary.NativeEndian.PutUint32(ctrlBytes[silkDecControlOffSampleRate:], uint32(sampleRate))
	binary.NativeEndian.PutUint32(ctrlBytes[silkDecControlOffFramesPerPkt:], 1)

	// Each decoded internal frame is at most 20 ms; reserve room for a full
	// 5-frame packet (100 ms) of 16-bit mono samples.
	maxOutSamples := (sampleRate / 1000) * 20 * silkMaxFrames
	inBuf := libc.Xmalloc(tls, types.Size_t(silkMaxPacketBytes))
	defer libc.Xfree(tls, inBuf)
	outBuf := libc.Xmalloc(tls, types.Size_t(maxOutSamples*2))
	defer libc.Xfree(tls, outBuf)
	nSamplesPtr := libc.Xmalloc(tls, 2)
	defer libc.Xfree(tls, nSamplesPtr)

	inSlice := libc.GoBytes(inBuf, silkMaxPacketBytes)
	outSlice := libc.GoBytes(outBuf, maxOutSamples*2)
	nSamplesBytes := libc.GoBytes(nSamplesPtr, 2)

	r := bytes.NewReader(payload)
	var out bytes.Buffer
	for {
		var nBytes int16
		err := binary.Read(r, binary.LittleEndian, &nBytes)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		// Standard SILK streams terminate with a -1 (0xFFFF) frame length.
		if nBytes < 0 {
			break
		}
		if int(nBytes) > silkMaxPacketBytes {
			return nil, fmt.Errorf("%w: frame length %d exceeds %d", ErrInvalidSILK, nBytes, silkMaxPacketBytes)
		}
		lost := int32(0)
		if nBytes == 0 {
			lost = 1
		} else {
			if _, err := io.ReadFull(r, inSlice[:nBytes]); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					break
				}
				return nil, err
			}
		}

		frames := 0
		for {
			binary.NativeEndian.PutUint16(nSamplesBytes, 0)
			ret := sdk.SDK_Decode(tls, dec, ctrlPtr, lost, inBuf, int32(nBytes), outBuf, nSamplesPtr)
			if ret != 0 {
				return nil, fmt.Errorf("silk decode failed (%d)", ret)
			}
			nSamples := int(int16(binary.NativeEndian.Uint16(nSamplesBytes)))
			if nSamples < 0 || nSamples > maxOutSamples {
				return nil, fmt.Errorf("silk decoded invalid sample count %d", nSamples)
			}
			if nSamples > 0 {
				out.Write(outSlice[:nSamples*2])
			}
			frames++
			more := binary.NativeEndian.Uint32(ctrlBytes[silkDecControlOffMoreFrames:])
			if lost != 0 || more == 0 || frames >= silkMaxFrames {
				break
			}
		}
	}

	if out.Len() == 0 {
		return nil, fmt.Errorf("%w: decoded no audio", ErrInvalidSILK)
	}
	return out.Bytes(), nil
}

func stripSILKHeader(src []byte) ([]byte, bool) {
	switch {
	case bytes.HasPrefix(src, []byte("\x02#!SILK_V3")):
		return src[10:], true
	case bytes.HasPrefix(src, []byte("#!SILK_V3")):
		return src[9:], true
	default:
		return nil, false
	}
}
