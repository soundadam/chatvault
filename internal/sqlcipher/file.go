package sqlcipher

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// WAL layout (https://www.sqlite.org/fileformat2.html#walformat): a 32-byte
// header, then frames of a 24-byte header plus one page. SQLCipher encrypts
// the page before SQLite checksums the frame, so the checksum chain can be
// checked without the key.
const (
	walHeaderLen = 32
	walFrameHdr  = 24
)

// walPages returns, for every page the WAL holds in a committed transaction,
// the file offset of its newest frame, and the database size in pages after
// the last commit (0 if nothing is committed).
func walPages(wal []byte, pageSize int) (map[uint32]int64, uint32, error) {
	pages := map[uint32]int64{}
	if len(wal) < walHeaderLen {
		return pages, 0, nil
	}
	magic := binary.BigEndian.Uint32(wal)
	if magic&^1 != 0x377f0682 {
		return nil, 0, errors.New("sqlcipher: bad WAL magic")
	}
	if ps := binary.BigEndian.Uint32(wal[8:]); ps != uint32(pageSize) {
		return nil, 0, fmt.Errorf("sqlcipher: WAL page size %d", ps)
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if magic&1 == 1 {
		order = binary.BigEndian
	}
	salt1, salt2 := binary.BigEndian.Uint32(wal[16:]), binary.BigEndian.Uint32(wal[20:])
	s0, s1 := walChecksum(order, wal[:24], 0, 0)
	if s0 != binary.BigEndian.Uint32(wal[24:]) || s1 != binary.BigEndian.Uint32(wal[28:]) {
		return pages, 0, nil
	}

	pending := map[uint32]int64{}
	var size uint32
	ps := int64(pageSize)
	for off := int64(walHeaderLen); off+walFrameHdr+ps <= int64(len(wal)); off += walFrameHdr + ps {
		h := wal[off : off+walFrameHdr]
		if binary.BigEndian.Uint32(h[8:]) != salt1 || binary.BigEndian.Uint32(h[12:]) != salt2 {
			break
		}
		s0, s1 = walChecksum(order, h[:8], s0, s1)
		s0, s1 = walChecksum(order, wal[off+walFrameHdr:off+walFrameHdr+ps], s0, s1)
		if s0 != binary.BigEndian.Uint32(h[16:]) || s1 != binary.BigEndian.Uint32(h[20:]) {
			break
		}
		pending[binary.BigEndian.Uint32(h)] = off + walFrameHdr
		if commit := binary.BigEndian.Uint32(h[4:]); commit != 0 {
			for p, o := range pending {
				pages[p] = o
			}
			clear(pending)
			size = commit
		}
	}
	return pages, size, nil
}

func walChecksum(order binary.ByteOrder, b []byte, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(b); i += 8 {
		s0 += order.Uint32(b[i:]) + s1
		s1 += order.Uint32(b[i+4:]) + s0
	}
	return s0, s1
}

// DecryptFile writes the plain form of the encrypted WeChat 4 database at src,
// with committed frames of src+"-wal" folded in, to dst.
func DecryptFile(src, dst string, key []byte) error {
	return DecryptFileWithProfile(src, dst, key, WeChat4)
}

// DecryptFileWithProfile writes the plain form of the encrypted database at
// src (using profile p, skipping p.HeaderOffset bytes before page 1), with the
// committed frames of src+"-wal" folded in, to dst (atomically, through a
// temporary file next to it). key is the 32-byte page key from MatchKeyWithProfile.
func DecryptFileWithProfile(src, dst string, key []byte, p Profile) error {
	if err := p.valid(); err != nil {
		return err
	}
	db, err := os.Open(src)
	if err != nil {
		return err
	}
	defer db.Close()
	st, err := db.Stat()
	if err != nil {
		return err
	}
	bodySize := st.Size() - p.HeaderOffset
	if bodySize < int64(p.PageSize) {
		return fmt.Errorf("%s: %w", src, io.ErrUnexpectedEOF)
	}
	page := make([]byte, p.PageSize)
	if _, err := db.ReadAt(page, p.HeaderOffset); err != nil {
		return fmt.Errorf("%s: %w", src, err)
	}
	c, err := NewWithProfile(key, page[:p.SaltLen], p)
	if err != nil {
		return err
	}

	wal, err := os.ReadFile(src + "-wal")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	walIdx, walSize, err := walPages(wal, p.PageSize)
	if err != nil {
		return fmt.Errorf("%s-wal: %w", src, err)
	}
	npages := uint32(bodySize / int64(p.PageSize))
	if walSize != 0 {
		npages = walSize
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	plain := make([]byte, p.PageSize)
	ps := int64(p.PageSize)
	for pgno := uint32(1); pgno <= npages; pgno++ {
		raw := page
		if off, ok := walIdx[pgno]; ok {
			raw = wal[off : off+ps]
		} else if _, err := db.ReadAt(page, p.HeaderOffset+int64(pgno-1)*ps); err != nil {
			out.Close()
			return fmt.Errorf("%s: page %d: %w", db.Name(), pgno, err)
		}
		if err := c.Decrypt(plain, raw, pgno); err != nil {
			out.Close()
			return fmt.Errorf("%s: %w", db.Name(), err)
		}
		if _, err := out.Write(plain); err != nil {
			out.Close()
			return err
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// EncryptFileWithProfile encrypts a plain SQLite file (whose pages already
// reserve p.Reserve bytes, i.e. header byte 20 == p.Reserve) into dst with
// optional custom header bytes of length p.HeaderOffset. Useful for fixtures
// and round-trip tests.
func EncryptFileWithProfile(src, dst string, passphrase []byte, header []byte, p Profile) error {
	if err := p.valid(); err != nil {
		return err
	}
	if int64(len(header)) != p.HeaderOffset {
		return fmt.Errorf("sqlcipher: header length %d != profile offset %d", len(header), p.HeaderOffset)
	}
	plainAll, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if len(plainAll) < p.PageSize || len(plainAll)%p.PageSize != 0 {
		return fmt.Errorf("sqlcipher: plain file size %d not a multiple of %d", len(plainAll), p.PageSize)
	}
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	pageKey := DeriveKeyWithProfile(passphrase, salt, p)
	c, err := NewWithProfile(pageKey, salt, p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if len(header) > 0 {
		if _, err := out.Write(header); err != nil {
			return err
		}
	}
	enc := make([]byte, p.PageSize)
	iv := make([]byte, p.IVLen)
	npages := len(plainAll) / p.PageSize
	for i := range npages {
		if _, err := rand.Read(iv); err != nil {
			return err
		}
		if err := c.Encrypt(enc, plainAll[i*p.PageSize:(i+1)*p.PageSize], iv, uint32(i+1)); err != nil {
			return err
		}
		if _, err := out.Write(enc); err != nil {
			return err
		}
	}
	return out.Close()
}
