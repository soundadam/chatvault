// Package sqlcipher decrypts SQLCipher databases (WeChat 4 / WCDB and NTQQ)
// into plain SQLite files, in pure Go: no sqlcipher binary, no cgo.
//
// Each database page ends in a reserved area starting with IV(16) followed by
// the per-page HMAC tag (and optional AES-block alignment padding). Page 1
// starts with the 16-byte KDF salt where SQLite's header would be; NTQQ also
// prepends a 1024-byte custom file header before page 1. Decrypting a page
// keeps the reserved area (zeroed), so the plain file has the same page size
// and layout and SQLite reads it as is.
package sqlcipher

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
)

const (
	PageSize = 4096
	SaltLen  = 16
	ivLen    = 16
	hmacLen  = 64
	reserve  = ivLen + hmacLen
	// KDFIter is SQLCipher 4's PBKDF2 iteration count for the passphrase key.
	KDFIter = 256_000
)

// HashAlgo names the digest algorithm used for PBKDF2 or per-page HMAC.
type HashAlgo int

const (
	HashSHA512 HashAlgo = iota
	HashSHA256
	HashSHA1
)

func (h HashAlgo) newHash() func() hash.Hash {
	switch h {
	case HashSHA1:
		return sha1.New
	case HashSHA256:
		return sha256.New
	default:
		return sha512.New
	}
}

func (h HashAlgo) size() int {
	switch h {
	case HashSHA1:
		return sha1.Size
	case HashSHA256:
		return sha256.Size
	default:
		return sha512.Size
	}
}

// Profile describes one SQLCipher format variant.
type Profile struct {
	PageSize     int      // database page size in bytes (typically 4096)
	HeaderOffset int64    // custom prefix before page 1 (0 for WeChat4, 1024 for NTQQ)
	SaltLen      int      // salt length at start of page 1 (16)
	IVLen        int      // AES-CBC IV length (16)
	HMACLen      int      // HMAC tag length (64 SHA512, 32 SHA256, 20 SHA1)
	Reserve      int      // total reserved bytes at end of each page (multiple of 16)
	KDFIter      int      // PBKDF2 iteration count for passphrase -> page key
	KDFHash      HashAlgo // PBKDF2 digest for both page key and MAC key
	HMACHash     HashAlgo // per-page HMAC digest
}

// Preset SQLCipher profiles.
var (
	// WeChat4 is the default SQLCipher 4 layout used by WCDB in WeChat 4.x.
	WeChat4 = Profile{
		PageSize:     PageSize,
		HeaderOffset: 0,
		SaltLen:      SaltLen,
		IVLen:        ivLen,
		HMACLen:      hmacLen,
		Reserve:      reserve,
		KDFIter:      KDFIter,
		KDFHash:      HashSHA512,
		HMACHash:     HashSHA512,
	}

	// NTQQ is the default NTQQ layout: 1024-byte custom file header, 4096-byte
	// pages, PBKDF2-HMAC-SHA512 with 4000 iterations, and HMAC-SHA1 (48-byte
	// AES-aligned reserve: 16-byte IV + 20-byte tag + 12-byte padding).
	NTQQ = Profile{
		PageSize:     4096,
		HeaderOffset: 1024,
		SaltLen:      16,
		IVLen:        16,
		HMACLen:      20,
		Reserve:      48,
		KDFIter:      4000,
		KDFHash:      HashSHA512,
		HMACHash:     HashSHA1,
	}

	// NTQQSHA256 is the NTQQ variant when the custom header specifies HMAC_SHA256.
	NTQQSHA256 = Profile{
		PageSize:     4096,
		HeaderOffset: 1024,
		SaltLen:      16,
		IVLen:        16,
		HMACLen:      32,
		Reserve:      48,
		KDFIter:      4000,
		KDFHash:      HashSHA512,
		HMACHash:     HashSHA256,
	}

	// NTQQSHA512 is the NTQQ variant when the custom header specifies HMAC_SHA512.
	NTQQSHA512 = Profile{
		PageSize:     4096,
		HeaderOffset: 1024,
		SaltLen:      16,
		IVLen:        16,
		HMACLen:      64,
		Reserve:      80,
		KDFIter:      4000,
		KDFHash:      HashSHA512,
		HMACHash:     HashSHA512,
	}

	// NTQQKDFSHA1 is the SQLCipher 3-style NTQQ variant using PBKDF2-HMAC-SHA1
	// and HMAC-SHA1 (4000 iterations, 48-byte reserve).
	NTQQKDFSHA1 = Profile{
		PageSize:     4096,
		HeaderOffset: 1024,
		SaltLen:      16,
		IVLen:        16,
		HMACLen:      20,
		Reserve:      48,
		KDFIter:      4000,
		KDFHash:      HashSHA1,
		HMACHash:     HashSHA1,
	}

	// NTQQKDFSHA256 is the NTQQ variant using PBKDF2-HMAC-SHA256 and HMAC-SHA256.
	NTQQKDFSHA256 = Profile{
		PageSize:     4096,
		HeaderOffset: 1024,
		SaltLen:      16,
		IVLen:        16,
		HMACLen:      32,
		Reserve:      48,
		KDFIter:      4000,
		KDFHash:      HashSHA256,
		HMACHash:     HashSHA256,
	}
)

// NTQQProfileForHeader selects the NTQQ SQLCipher profile matching the custom
// 1024-byte file header when it advertises an HMAC/KDF algorithm; defaults to NTQQ.
func NTQQProfileForHeader(header []byte) Profile {
	var p Profile
	switch {
	case bytes.Contains(header, []byte("HMAC_SHA512")):
		p = NTQQSHA512
	case bytes.Contains(header, []byte("HMAC_SHA256")):
		p = NTQQSHA256
	default:
		p = NTQQ
	}
	switch {
	case bytes.Contains(header, []byte("PBKDF2_HMAC_SHA1")):
		p.KDFHash = HashSHA1
	case bytes.Contains(header, []byte("PBKDF2_HMAC_SHA256")):
		p.KDFHash = HashSHA256
	case bytes.Contains(header, []byte("PBKDF2_HMAC_SHA512")):
		p.KDFHash = HashSHA512
	}
	return p
}

func (p Profile) valid() error {
	if p.PageSize <= 0 || p.PageSize%aes.BlockSize != 0 {
		return fmt.Errorf("sqlcipher: invalid page size %d", p.PageSize)
	}
	if p.SaltLen <= 0 || p.IVLen != aes.BlockSize || p.HMACLen != p.HMACHash.size() {
		return errors.New("sqlcipher: invalid profile lengths")
	}
	if p.Reserve < p.IVLen+p.HMACLen || p.Reserve%aes.BlockSize != 0 || p.Reserve >= p.PageSize {
		return fmt.Errorf("sqlcipher: invalid reserve %d", p.Reserve)
	}
	return nil
}

var sqliteHeader = []byte("SQLite format 3\x00")

// ErrMAC means a page failed its HMAC check: wrong key, or a torn copy.
var ErrMAC = errors.New("sqlcipher: page HMAC mismatch")

// Salt returns the KDF salt, the first 16 bytes of page 1.
func Salt(page1 []byte) []byte { return page1[:SaltLen] }

// DeriveKey turns an account (passphrase) key into the page key for one
// WeChat 4 database's salt. It is slow on purpose (256k rounds of PBKDF2).
func DeriveKey(passphrase, salt []byte) []byte {
	return DeriveKeyWithProfile(passphrase, salt, WeChat4)
}

// DeriveKeyWithProfile derives the 32-byte AES page key using p's KDF settings.
func DeriveKeyWithProfile(passphrase, salt []byte, p Profile) []byte {
	k, _ := pbkdf2.Key(p.KDFHash.newHash(), string(passphrase), salt, p.KDFIter, 32)
	return k
}

// Cipher encrypts or decrypts the pages of one database.
type Cipher struct {
	p     Profile
	salt  []byte
	block cipher.Block
	mac   hash.Hash
}

// New returns a WeChat 4 Cipher for the page key of a database with salt.
func New(key, salt []byte) (*Cipher, error) {
	return NewWithProfile(key, salt, WeChat4)
}

// NewWithProfile returns a Cipher configured for profile p.
func NewWithProfile(key, salt []byte, p Profile) (*Cipher, error) {
	if err := p.valid(); err != nil {
		return nil, err
	}
	if len(salt) < p.SaltLen {
		return nil, errors.New("sqlcipher: short salt")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	saltCopy := append([]byte(nil), salt[:p.SaltLen]...)
	macSalt := make([]byte, p.SaltLen)
	for i, b := range saltCopy {
		macSalt[i] = b ^ 0x3a
	}
	macKey, err := pbkdf2.Key(p.KDFHash.newHash(), string(key), macSalt, 2, 32)
	if err != nil {
		return nil, err
	}
	return &Cipher{
		p:     p,
		salt:  saltCopy,
		block: block,
		mac:   hmac.New(p.HMACHash.newHash(), macKey),
	}, nil
}

// Profile returns the cipher's profile.
func (c *Cipher) Profile() Profile { return c.p }

// Verify reports whether page passes its HMAC check as page number pgno.
func (c *Cipher) Verify(page []byte, pgno uint32) bool {
	if len(page) != c.p.PageSize {
		return false
	}
	off := 0
	if pgno == 1 {
		off = c.p.SaltLen
	}
	size := c.p.PageSize - c.p.Reserve
	hmacStart := size + c.p.IVLen
	c.mac.Reset()
	c.mac.Write(page[off:hmacStart])
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], pgno)
	c.mac.Write(n[:])
	return hmac.Equal(c.mac.Sum(nil), page[hmacStart:hmacStart+c.p.HMACLen])
}

// Decrypt writes the plain form of the encrypted page src into dst. Both are
// p.PageSize long and may not overlap. Pre-allocated all-zero pages (pgno > 1,
// written by SQLITE_FCNTL_CHUNK_SIZE chunk allocation before SQLCipher encrypts
// them) pass through as all-zero plain pages, matching SQLCipher's own behavior.
func (c *Cipher) Decrypt(dst, src []byte, pgno uint32) error {
	if pgno > 1 && isAllZero(src) {
		clear(dst)
		return nil
	}
	if !c.Verify(src, pgno) {
		return fmt.Errorf("%w (page %d)", ErrMAC, pgno)
	}
	off := 0
	if pgno == 1 {
		off = c.p.SaltLen
		copy(dst, sqliteHeader)
	}
	size := c.p.PageSize - c.p.Reserve
	iv := src[size : size+c.p.IVLen]
	cipher.NewCBCDecrypter(c.block, iv).CryptBlocks(dst[off:size], src[off:size])
	clear(dst[size:])
	if pgno == 1 {
		// File format read/write versions 2 mean WAL mode. The plain copy has
		// no WAL (it is folded in), so mark it rollback-journal: readers then
		// need no -shm and can open it read-only.
		dst[18], dst[19] = 1, 1
	}
	return nil
}

func isAllZero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// Encrypt writes the encrypted form of plain page src into dst using iv.
// Both dst and src must be p.PageSize long and may not overlap.
func (c *Cipher) Encrypt(dst, src, iv []byte, pgno uint32) error {
	if len(dst) != c.p.PageSize || len(src) != c.p.PageSize {
		return errors.New("sqlcipher: invalid page buffer length")
	}
	if len(iv) != c.p.IVLen {
		return errors.New("sqlcipher: invalid iv length")
	}
	off := 0
	if pgno == 1 {
		off = c.p.SaltLen
		copy(dst[:c.p.SaltLen], c.salt)
	}
	size := c.p.PageSize - c.p.Reserve
	cipher.NewCBCEncrypter(c.block, iv).CryptBlocks(dst[off:size], src[off:size])
	copy(dst[size:size+c.p.IVLen], iv)
	hmacStart := size + c.p.IVLen
	clear(dst[hmacStart:])
	c.mac.Reset()
	c.mac.Write(dst[off:hmacStart])
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], pgno)
	c.mac.Write(n[:])
	copy(dst[hmacStart:hmacStart+c.p.HMACLen], c.mac.Sum(nil))
	return nil
}

// MatchKey finds the candidate that opens a WeChat 4 database whose first page
// is page1.
func MatchKey(page1 []byte, candidates [][]byte) ([]byte, bool) {
	return MatchKeyWithProfile(page1, candidates, WeChat4)
}

// MatchKeyWithProfile finds the candidate that opens a database with profile p
// whose first page is page1. A candidate is either the database's own 32-byte
// page key or a passphrase that derives it; the 32-byte page key is returned.
// Page keys are tried first, for all candidates, because deriving is slow.
func MatchKeyWithProfile(page1 []byte, candidates [][]byte, p Profile) ([]byte, bool) {
	if len(page1) < p.PageSize || bytes.Equal(page1[:len(sqliteHeader)], sqliteHeader) {
		return nil, false
	}
	salt := page1[:p.SaltLen]
	for _, k := range candidates {
		if len(k) == 32 {
			if c, err := NewWithProfile(k, salt, p); err == nil && c.Verify(page1[:p.PageSize], 1) {
				return k, true
			}
		}
	}
	for _, k := range candidates {
		d := DeriveKeyWithProfile(k, salt, p)
		if c, err := NewWithProfile(d, salt, p); err == nil && c.Verify(page1[:p.PageSize], 1) {
			return d, true
		}
	}
	return nil, false
}
