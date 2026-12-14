package qq

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/soundadam/chatvault/internal/sqlcipher"
	"github.com/soundadam/chatvault/internal/vault"
)

func makeNTQQFixtureDB(t *testing.T, dst, passphrase string, setupSQL string) {
	t.Helper()
	p := sqlcipher.NTQQ
	plain := filepath.Join(t.TempDir(), "plain.db")
	db, err := sql.Open("sqlite", "file:"+plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA page_size = 4096; CREATE TABLE _seed(x); DROP TABLE _seed; VACUUM;`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	raw, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	raw[20] = byte(p.Reserve)
	binary.BigEndian.PutUint16(raw[105:107], uint16(p.PageSize-p.Reserve))
	if err := os.WriteFile(plain, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", "file:"+plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(setupSQL); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	hdr := make([]byte, p.HeaderOffset)
	copy(hdr, "QQ_NT DB HMAC_SHA1")
	if err := sqlcipher.EncryptFileWithProfile(plain, dst, []byte(passphrase), hdr, p); err != nil {
		t.Fatal(err)
	}
}

func TestLoadKeysFormats(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"plain", "abcd1234efgh5678\n", "abcd1234efgh5678"},
		{"kv", "# comment\ndbkey = abcd1234efgh5678\n", "abcd1234efgh5678"},
		{"json-dbkey", `{"dbkey": "abcd1234efgh5678"}`, "abcd1234efgh5678"},
		{"json-keys", `{"keys": ["abcd1234efgh5678"]}`, "abcd1234efgh5678"},
		{"json-per-db", `{"nt_msg.db": {"enc_key": "abcd1234efgh5678"}}`, "abcd1234efgh5678"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := filepath.Join(t.TempDir(), "key.txt")
			if err := os.WriteFile(f, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			keys, err := LoadKeys(f)
			if err != nil {
				t.Fatalf("LoadKeys: %v", err)
			}
			found := false
			for _, k := range keys {
				if string(k) == tc.want {
					found = true
				}
			}
			if !found {
				t.Fatalf("did not parse expected key from %s", tc.name)
			}
		})
	}
}

func TestDriverImportAndPrepareNTQQ(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvRoot, root)

	acctDir := filepath.Join(root, "nt_qq_deadbeef0123456789abcdef01234567")
	msgDB := filepath.Join(acctDir, "nt_db", "nt_msg.db")
	const passphrase = "ntqq_test_key_16"
	makeNTQQFixtureDB(t, msgDB, passphrase, `
		CREATE TABLE c2c_msg_table (
			[40001] INTEGER PRIMARY KEY,
			[40030] INTEGER,
			[40033] INTEGER,
			[40050] INTEGER,
			[40800] BLOB
		);
		INSERT INTO c2c_msg_table VALUES (1, 10001, 10001, 1700000000, X'0a0568656c6c6f');
	`)

	keyFile := filepath.Join(t.TempDir(), "qq_key.txt")
	if err := os.WriteFile(keyFile, []byte(passphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	d := NewDriver()
	accts, err := d.Discover()
	if err != nil || len(accts) != 1 {
		t.Fatalf("Discover = %v, %v", accts, err)
	}

	v, err := vault.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	cov, err := d.ImportKeys(v, accts[0], keyFile)
	if err != nil || len(cov.Opened) != 1 || len(cov.Missing) != 0 {
		t.Fatalf("ImportKeys = %+v, %v", cov, err)
	}

	res, err := d.Prepare(context.Background(), v, accts[0], nil)
	if err != nil || len(res.Changed) != 1 || len(res.Failed) != 0 {
		t.Fatalf("Prepare = %+v, %v", res, err)
	}

	// Verify decrypted plain SQLite is readable.
	db, err := sql.Open("sqlite", "file:"+filepath.Join(res.PlainDir, "nt_msg.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM c2c_msg_table").Scan(&n); err != nil || n != 1 {
		t.Fatalf("decrypted nt_msg.db count = %d, %v", n, err)
	}

	// Second Prepare with unchanged DB must be a no-op.
	res2, err := d.Prepare(context.Background(), v, accts[0], nil)
	if err != nil || len(res2.Changed) != 0 {
		t.Fatalf("second Prepare = %+v, %v", res2, err)
	}
}
