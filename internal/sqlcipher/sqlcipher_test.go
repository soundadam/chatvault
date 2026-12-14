package sqlcipher

import (
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// makeReservedSQLite creates a real SQLite database whose page size is
// p.PageSize and whose header reserves p.Reserve bytes at the end of every
// page, then runs setupSQL inside it.
func makeReservedSQLite(t *testing.T, p Profile, setupSQL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plain.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA page_size = 4096; CREATE TABLE _seed(x); DROP TABLE _seed; VACUUM;`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != p.PageSize {
		t.Fatalf("seed db size = %d, want %d", len(raw), p.PageSize)
	}
	raw[20] = byte(p.Reserve)
	// Update page 1's B-tree cell content start (offset 100+5) to match usable size.
	binary.BigEndian.PutUint16(raw[105:107], uint16(p.PageSize-p.Reserve))
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err = sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(setupSQL); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRoundTripProfiles(t *testing.T) {
	cases := []struct {
		name    string
		profile Profile
		header  []byte
		pass    []byte
	}{
		{
			name:    "WeChat4",
			profile: WeChat4,
			pass:    []byte("wechat-passphrase-0123456789abcdef"),
		},
		{
			name:    "NTQQ-HMAC-SHA1",
			profile: NTQQ,
			header:  append([]byte("QQ_NT DB HMAC_SHA1"), make([]byte, 1024-len("QQ_NT DB HMAC_SHA1"))...),
			pass:    []byte("ntqq_16byte_key!"),
		},
		{
			name:    "NTQQ-HMAC-SHA256",
			profile: NTQQSHA256,
			header:  append([]byte("QQ_NT DB HMAC_SHA256"), make([]byte, 1024-len("QQ_NT DB HMAC_SHA256"))...),
			pass:    []byte("ntqq_sha256_key!"),
		},
		{
			name:    "NTQQ-HMAC-SHA512",
			profile: NTQQSHA512,
			header:  append([]byte("QQ_NT DB HMAC_SHA512"), make([]byte, 1024-len("QQ_NT DB HMAC_SHA512"))...),
			pass:    []byte("ntqq_sha512_key!"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plainSrc := makeReservedSQLite(t, tc.profile, `
				CREATE TABLE msgs (id INTEGER PRIMARY KEY, body TEXT);
				INSERT INTO msgs VALUES (1, 'hello sqlcipher'), (2, 'second row');
			`)
			encPath := filepath.Join(t.TempDir(), "enc.db")
			if err := EncryptFileWithProfile(plainSrc, encPath, tc.pass, tc.header, tc.profile); err != nil {
				t.Fatalf("EncryptFileWithProfile: %v", err)
			}

			// Verify NTQQ header detection when applicable.
			if tc.profile.HeaderOffset == 1024 {
				got := NTQQProfileForHeader(tc.header)
				if got != tc.profile {
					t.Fatalf("NTQQProfileForHeader = %+v, want %+v", got, tc.profile)
				}
			}

			// Read page 1 and match candidate keys.
			encBytes, err := os.ReadFile(encPath)
			if err != nil {
				t.Fatal(err)
			}
			page1 := encBytes[tc.profile.HeaderOffset : tc.profile.HeaderOffset+int64(tc.profile.PageSize)]
			if _, ok := MatchKeyWithProfile(page1, [][]byte{[]byte("wrong-key")}, tc.profile); ok {
				t.Fatal("wrong key should not match")
			}
			pageKey, ok := MatchKeyWithProfile(page1, [][]byte{[]byte("wrong-key"), tc.pass}, tc.profile)
			if !ok {
				t.Fatal("expected passphrase to match")
			}
			// Page key itself should also match directly (fast path).
			if direct, ok := MatchKeyWithProfile(page1, [][]byte{pageKey}, tc.profile); !ok || len(direct) != 32 {
				t.Fatal("expected derived page key to match directly")
			}

			// Decrypt back to plain SQLite and query rows.
			decPath := filepath.Join(t.TempDir(), "dec.db")
			if err := DecryptFileWithProfile(encPath, decPath, pageKey, tc.profile); err != nil {
				t.Fatalf("DecryptFileWithProfile: %v", err)
			}
			db, err := sql.Open("sqlite", "file:"+decPath+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var count int
			var body string
			if err := db.QueryRow("SELECT count(*), min(body) FROM msgs").Scan(&count, &body); err != nil {
				t.Fatalf("query decrypted db: %v", err)
			}
			if count != 2 || body != "hello sqlcipher" {
				t.Fatalf("got count=%d body=%q", count, body)
			}
		})
	}
}

func TestDecryptPreallocatedZeroPages(t *testing.T) {
	p := NTQQ
	hdr := append([]byte("QQ_NT DB HMAC_SHA1"), make([]byte, 1024-len("QQ_NT DB HMAC_SHA1"))...)
	pass := []byte("ntqq_zero_pages!")
	plainSrc := makeReservedSQLite(t, p, `
		CREATE TABLE msgs (id INTEGER PRIMARY KEY, body TEXT);
		INSERT INTO msgs VALUES (1, 'ok');
	`)
	encPath := filepath.Join(t.TempDir(), "enc.db")
	if err := EncryptFileWithProfile(plainSrc, encPath, pass, hdr, p); err != nil {
		t.Fatal(err)
	}
	// Append 3 pre-allocated all-zero pages, matching SQLITE_FCNTL_CHUNK_SIZE behavior.
	encBytes, err := os.ReadFile(encPath)
	if err != nil {
		t.Fatal(err)
	}
	encBytes = append(encBytes, make([]byte, 3*p.PageSize)...)
	if err := os.WriteFile(encPath, encBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	page1 := encBytes[p.HeaderOffset : p.HeaderOffset+int64(p.PageSize)]
	pageKey, ok := MatchKeyWithProfile(page1, [][]byte{pass}, p)
	if !ok {
		t.Fatal("passphrase did not match")
	}
	decPath := filepath.Join(t.TempDir(), "dec.db")
	if err := DecryptFileWithProfile(encPath, decPath, pageKey, p); err != nil {
		t.Fatalf("DecryptFileWithProfile with zero tail pages: %v", err)
	}
	db, err := sql.Open("sqlite", "file:"+decPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var body string
	if err := db.QueryRow("SELECT body FROM msgs WHERE id = 1").Scan(&body); err != nil || body != "ok" {
		t.Fatalf("query = (%q, %v), want (ok, nil)", body, err)
	}
}
