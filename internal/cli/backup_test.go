package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupMediaCLI(t *testing.T) {
	dir := seedMissingVault(t) // holds one stored media file
	drive := filepath.Join(t.TempDir(), "drive")
	key := filepath.Join(t.TempDir(), "backup.key")
	cli := func(args ...string) string {
		t.Helper()
		code, out, errOut := runCLI(dir, "", args...)
		if code != 0 {
			t.Fatalf("%v failed (%d): %s", args, code, errOut)
		}
		return out
	}

	cli("backup", "keygen", key)
	cli("backup", "add", "usb", "--dir", filepath.Join(drive, "usb"), "--plain", "--include-media")
	cli("backup", "add", "cloud", "--dir", filepath.Join(drive, "cloud"), "--recipients-file", key, "--include-media")
	if out := cli("backup", "list"); !strings.Contains(out, "MEDIA") || strings.Count(out, "yes") != 3 {
		t.Fatalf("backup list:\n%s", out)
	}
	out := cli("backup")
	if strings.Count(out, "media +1 files") != 2 {
		t.Fatalf("first backup:\n%s", out)
	}
	if out := cli("backup"); strings.Count(out, "up to date; media up to date") != 2 {
		t.Fatalf("second backup:\n%s", out)
	}

	if out := cli("backup", "verify", "usb"); !strings.Contains(out, "media     1 good") || !strings.Contains(out, "is intact") {
		t.Fatalf("verify usb:\n%s", out)
	}
	if out := cli("backup", "verify", filepath.Join(drive, "cloud")); !strings.Contains(out, "1 encrypted files not checked") {
		t.Fatalf("verify cloud without identity:\n%s", out)
	}
	if out := cli("backup", "verify", "cloud", "--identity", key); !strings.Contains(out, "media     1 good") {
		t.Fatalf("verify cloud:\n%s", out)
	}

	copies, _ := filepath.Glob(filepath.Join(drive, "cloud", "vault-*.age"))
	if len(copies) != 1 {
		t.Fatalf("copies: %v", copies)
	}
	if code, _, errOut := runCLI(dir, "", "backup", "restore", copies[0], "--to", filepath.Join(t.TempDir(), "r")); code == 0 || !strings.Contains(errOut, "identity") {
		t.Fatalf("restore without identity: %d %s", code, errOut)
	}
	to := filepath.Join(t.TempDir(), "restored")
	if out := cli("backup", "restore", copies[0], "--to", to, "--identity", key); !strings.Contains(out, "restored 1 media files") {
		t.Fatalf("restore:\n%s", out)
	}
	media, _ := filepath.Glob(filepath.Join(to, "media", "*", "*.pdf"))
	if len(media) != 1 {
		t.Fatalf("restored media: %v", media)
	}

	// A damaged media file fails verify.
	plain, _ := filepath.Glob(filepath.Join(drive, "usb", "media", "*", "*.pdf"))
	os.WriteFile(plain[0], []byte("PDF"), 0o600)
	code, out, _ := runCLI(dir, "", "backup", "verify", "usb")
	if code == 0 || !strings.Contains(out, "damaged: media/") {
		t.Fatalf("verify damaged: %d\n%s", code, out)
	}
}
