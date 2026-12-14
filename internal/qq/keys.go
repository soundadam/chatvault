package qq

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/soundadam/chatvault/internal/sqlcipher"
)

// KeyForms describes the key file layouts accepted by LoadKeys.
const KeyForms = `plain text key file (qq_key.txt with 16+ char dbkey), {"dbkey": "..."}, {"keys": ["..."]}, or {"nt_msg.db": "..."}`

// LoadKeys parses one or more candidate NTQQ database keys from path.
// Key bytes are never logged or embedded in returned errors.
func LoadKeys(path string) ([][]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%s: empty key file", path)
	}

	var rawStrings []string
	if trimmed[0] == '{' || trimmed[0] == '[' {
		var err error
		rawStrings, err = parseJSONKeys(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%s: invalid JSON key file (%w); accepted forms: %s", path, err, KeyForms)
		}
	} else {
		sc := bufio.NewScanner(bytes.NewReader(trimmed))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			// Support "dbkey=..." or "key: ..." lines from community key tools.
			if k, v, ok := strings.Cut(line, "="); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "key", "dbkey", "db_key", "passphrase", "password":
					line = strings.TrimSpace(v)
				}
			} else if k, v, ok := strings.Cut(line, ":"); ok {
				switch strings.ToLower(strings.TrimSpace(k)) {
				case "key", "dbkey", "db_key", "passphrase", "password":
					line = strings.TrimSpace(v)
				}
			}
			line = strings.Trim(line, `"'`)
			if line != "" {
				rawStrings = append(rawStrings, line)
			}
		}
	}

	seen := map[string]bool{}
	var out [][]byte
	add := func(b []byte) {
		if len(b) == 0 {
			return
		}
		k := string(b)
		if !seen[k] {
			seen[k] = true
			out = append(out, b)
		}
	}

	for _, s := range rawStrings {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		// If it's a 64-char hex string, try it as a raw 32-byte page key too.
		if len(s) == 64 {
			if dec, err := hex.DecodeString(s); err == nil && len(dec) == 32 {
				add(dec)
			}
		}
		// Always keep the literal passphrase bytes (standard NTQQ dbkey is a 16-byte ASCII string).
		add([]byte(s))
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no database keys found; accepted forms: %s", path, KeyForms)
	}
	return out, nil
}

func parseJSONKeys(data []byte) ([]string, error) {
	if data[0] == '[' {
		var list []string
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, err
		}
		return list, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	var out []string
	for _, val := range obj {
		v := bytes.TrimSpace(val)
		if len(v) == 0 {
			continue
		}
		switch v[0] {
		case '"':
			var s string
			if err := json.Unmarshal(v, &s); err == nil && s != "" {
				out = append(out, s)
			}
		case '[':
			var ss []string
			if err := json.Unmarshal(v, &ss); err == nil {
				out = append(out, ss...)
			}
		case '{':
			var sub struct {
				EncKey string `json:"enc_key"`
				Key    string `json:"key"`
				DBKey  string `json:"dbkey"`
			}
			if err := json.Unmarshal(v, &sub); err == nil {
				for _, s := range []string{sub.EncKey, sub.Key, sub.DBKey} {
					if s != "" {
						out = append(out, s)
					}
				}
			}
		}
	}
	return out, nil
}

// probeDB inspects an NTQQ database file's custom header + page 1 and matches
// candidates against it, returning the detected profile and matched 32-byte
// page key.
func probeDB(path string, candidates [][]byte) (sqlcipher.Profile, []byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return sqlcipher.Profile{}, nil, false, err
	}
	defer f.Close()

	// Read 1024-byte NTQQ header + 4096-byte page 1.
	buf := make([]byte, sqlcipher.NTQQ.HeaderOffset+int64(sqlcipher.NTQQ.PageSize))
	n, err := io.ReadFull(f, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		// Too small to be an encrypted NTQQ database; check if it's plain SQLite.
		if n >= 16 && bytes.HasPrefix(buf[:n], []byte("SQLite format 3\x00")) {
			return sqlcipher.Profile{}, nil, true, nil
		}
		return sqlcipher.Profile{}, nil, false, nil
	}
	if err != nil {
		return sqlcipher.Profile{}, nil, false, err
	}
	// Some auxiliary DBs in nt_db may be unencrypted standard SQLite.
	if bytes.HasPrefix(buf, []byte("SQLite format 3\x00")) {
		return sqlcipher.Profile{}, nil, true, nil
	}

	header := buf[:sqlcipher.NTQQ.HeaderOffset]
	page1 := buf[sqlcipher.NTQQ.HeaderOffset:]
	profile := sqlcipher.NTQQProfileForHeader(header)
	if key, ok := sqlcipher.MatchKeyWithProfile(page1, candidates, profile); ok {
		return profile, key, true, nil
	}
	// Fallback: try alternative NTQQ HMAC/KDF profiles in case the header omits the label.
	for _, alt := range []sqlcipher.Profile{
		sqlcipher.NTQQ,
		sqlcipher.NTQQSHA256,
		sqlcipher.NTQQSHA512,
		sqlcipher.NTQQKDFSHA1,
		sqlcipher.NTQQKDFSHA256,
	} {
		if alt == profile {
			continue
		}
		if key, ok := sqlcipher.MatchKeyWithProfile(page1, candidates, alt); ok {
			return alt, key, true, nil
		}
	}
	return profile, nil, false, nil
}

// MergeKeys combines existing and newly captured keys, deduplicating by value
// while preserving order (fresh keys first so newest keys match fastest).
func MergeKeys(old, fresh [][]byte) [][]byte {
	seen := map[string]bool{}
	var out [][]byte
	add := func(list [][]byte) {
		for _, k := range list {
			if len(k) == 0 {
				continue
			}
			s := string(k)
			if !seen[s] {
				seen[s] = true
				out = append(out, append([]byte(nil), k...))
			}
		}
	}
	add(fresh)
	add(old)
	return out
}

// SaveKeys writes keys as a JSON file (`{"keys": [...]}`) atomically with mode
// 0600. Raw 32-byte keys are hex-encoded (64 chars); ASCII passphrases are
// written as strings. Key bytes are never logged.
func SaveKeys(path string, keys [][]byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	strs := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		if len(k) == 0 {
			continue
		}
		var s string
		if len(k) == 32 && !isPrintableASCII(k) {
			s = hex.EncodeToString(k)
		} else {
			s = string(k)
		}
		if !seen[s] {
			seen[s] = true
			strs = append(strs, s)
		}
	}
	payload, err := json.MarshalIndent(struct {
		Keys []string `json:"keys"`
	}{Keys: strs}, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, payload, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func isPrintableASCII(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

// KeyCoverage checks (read-only) which NTQQ databases under acct's nt_db are
// opened by keys.
func KeyCoverage(acct Account, keys [][]byte) (opened, missing []string, err error) {
	dbs, err := ListDBs(acct.DBDir())
	if err != nil {
		return nil, nil, err
	}
	for _, rel := range dbs {
		_, _, ok, perr := probeDB(filepath.Join(acct.DBDir(), rel), keys)
		if perr != nil {
			return nil, nil, perr
		}
		if ok {
			opened = append(opened, rel)
		} else {
			missing = append(missing, rel)
		}
	}
	return opened, missing, nil
}
