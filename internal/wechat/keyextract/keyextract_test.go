package keyextract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/wechat"
)

func TestCapture(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs shell scripts")
	}
	dir := t.TempDir()
	key := strings.Repeat("ab", 32)
	// A stand-in for sudo that drops the "--" and runs the extractor.
	sudo := filepath.Join(dir, "sudo")
	if err := os.WriteFile(sudo, []byte("#!/bin/sh\n[ \"$1\" = \"--\" ] && shift\nexec \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A stand-in for the extractor: writes a keys file and prints the key,
	// as the real one does.
	python := filepath.Join(dir, "python")
	fake := "#!/bin/sh\n" +
		"out=\"\"\n" +
		"while [ $# -gt 0 ]; do\n" +
		"  case \"$1\" in --output) out=\"$2\"; shift 2 ;; *) shift ;; esac\n" +
		"done\n" +
		"printf '{\"keys\":[\"" + key + "\"]}' > \"$out\"\n" +
		"echo \"[FOUND] message/message_0.db enc_key=" + key + "\"\n"
	if err := os.WriteFile(python, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	outFile := filepath.Join(dir, "keys.json")
	var stdout, stderr bytes.Buffer
	if err := Capture(context.Background(), &Env{Python: python, Script: "extract_key.py"}, "/db", outFile, 30, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), key) {
		t.Fatalf("capture printed the key: %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "enc_key=<key>") {
		t.Fatalf("capture output = %q, want the key redacted", stdout.String())
	}
	if _, err := os.Stat(outFile); err != nil {
		t.Fatalf("the keys file was not written: %v", err)
	}
}

func TestVendoredScriptIsTheUpstreamCopy(t *testing.T) {
	sum := sha256.Sum256(script)
	if got := hex.EncodeToString(sum[:]); got != UpstreamSHA256 {
		t.Fatalf("extract_key.py hashes to %s, want %s; update UpstreamSHA256, UPSTREAM.md and the commit if the vendored copy changed", got, UpstreamSHA256)
	}
	upstream, err := os.ReadFile("UPSTREAM.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{UpstreamCommit, UpstreamSHA256, Upstream} {
		if !strings.Contains(string(upstream), want) {
			t.Errorf("UPSTREAM.md does not mention %s", want)
		}
	}
}

func TestRedactor(t *testing.T) {
	key := strings.Repeat("ab", 32)
	salt := strings.Repeat("cd", 16)
	line := "[FOUND] message/message_0.db enc_key=" + key + " salt=" + salt + "\n"
	cut := strings.Index(line, key) + 20 // inside the key
	var out bytes.Buffer
	r := NewRedactor(&out)
	if _, err := r.Write([]byte(line[:cut])); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Fatalf("wrote a partial line: %q", out.String())
	}
	if _, err := r.Write([]byte(line[cut:])); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, key) {
		t.Fatalf("key leaked: %q", got)
	}
	if !strings.Contains(got, "enc_key=<key>") {
		t.Fatalf("key not replaced: %q", got)
	}
	if !strings.Contains(got, "salt="+salt) {
		t.Fatalf("salt should stay readable: %q", got)
	}
}

func TestRedactorFlushesWithoutNewline(t *testing.T) {
	key := strings.Repeat("0f", 32)
	var out bytes.Buffer
	r := NewRedactor(&out)
	if _, err := r.Write([]byte("key " + key)); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Contains(got, key) || !strings.Contains(got, "key <key>") {
		t.Fatalf("flushed %q", got)
	}
}

func TestHasGetTaskAllow(t *testing.T) {
	if !hasGetTaskAllow([]byte(`<key>com.apple.security.get-task-allow</key><true/>`)) {
		t.Error("signed app with get-task-allow not recognized")
	}
	if hasGetTaskAllow([]byte(`<key>com.apple.security.app-sandbox</key><true/>`)) {
		t.Error("app without get-task-allow recognized as debuggable")
	}
}

func TestPythonVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "python3")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '3 14'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	v, err := pythonVersion(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if v.String() != "3.14" || !v.atLeast(3, 8) || v.atLeast(3, 15) {
		t.Fatalf("version = %v", v)
	}
}

func TestCaptureWithOptionsPassesFlagsAndHandlesInterruptSave(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs POSIX signals and shell scripts")
	}
	dir := t.TempDir()
	key := strings.Repeat("cd", 32)
	argsLog := filepath.Join(dir, "args.txt")
	sudo := filepath.Join(dir, "sudo")
	if err := os.WriteFile(sudo, []byte("#!/bin/sh\n[ \"$1\" = \"--\" ] && shift\nexec \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulates python catching SIGINT, flushing keys.json, and exiting 0.
	python := filepath.Join(dir, "python")
	fake := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"" + argsLog + "\"\n" +
		"out=\"\"\n" +
		"while [ $# -gt 0 ]; do\n" +
		"  case \"$1\" in --output) out=\"$2\"; shift 2 ;; *) shift ;; esac\n" +
		"done\n" +
		"bg=\"\"\n" +
		"save() {\n" +
		"  [ -n \"$bg\" ] && kill \"$bg\" 2>/dev/null || true\n" +
		"  printf '{\"keys\":[\"" + key + "\"]}\\n' > \"$out\"\n" +
		"  exit 0\n" +
		"}\n" +
		"trap save INT\n" +
		"echo ready\n" +
		"sleep 10 &\n" +
		"bg=$!\n" +
		"wait \"$bg\"\n"
	if err := os.WriteFile(python, []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Cancel as soon as the child prints "ready" so the trap is guaranteed active.
	readyW := &triggerWriter{
		substr: "ready",
		onHit:  cancel,
	}

	outFile := filepath.Join(dir, "keys.json")
	var stderr bytes.Buffer
	opt := CaptureOptions{Wait: 60, PID: 9876, StopWhenEssential: true}
	if err := CaptureWithOptions(ctx, &Env{Python: python, Script: "extract_key.py"}, "/db", outFile, opt, strings.NewReader(""), readyW, &stderr); err != nil {
		t.Fatalf("CaptureWithOptions after SIGINT save failed: %v (stderr=%q)", err, stderr.String())
	}
	data, err := os.ReadFile(outFile)
	if err != nil || !strings.Contains(string(data), key) {
		t.Fatalf("keys.json missing saved key: err=%v data=%q", err, string(data))
	}
	logged, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := string(logged)
	for _, want := range []string{"-u", "--pid\n9876", "--stop-when-essential"} {
		if !strings.Contains(gotArgs, want) {
			t.Errorf("python args missing %q:\n%s", want, gotArgs)
		}
	}
}

type triggerWriter struct {
	buf    bytes.Buffer
	substr string
	fired  bool
	onHit  func()
}

func (w *triggerWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	if !w.fired && strings.Contains(w.buf.String(), w.substr) {
		w.fired = true
		go func() {
			time.Sleep(20 * time.Millisecond)
			w.onHit()
		}()
	}
	return len(p), nil
}

func TestParseLsofAccounts(t *testing.T) {
	accts := []wechat.Account{
		{Dir: "/Users/me/xwechat_files/wxid_personal_1111"},
		{Dir: "/Users/me/xwechat_files/wxid_work_2222"},
	}
	lsofOut := strings.Join([]string{
		"p1010",
		"n/Applications/WeChat.app/Contents/MacOS/WeChat",
		"n/Users/me/xwechat_files/wxid_personal_1111/db_storage/message/message_0.db",
		"p2020",
		"n/Users/me/xwechat_files/wxid_work_2222/db_storage/contact/contact.db",
	}, "\n")
	got := parseLsofAccounts([]byte(lsofOut), accts)
	if got["wxid_personal_1111"] != 1010 || got["wxid_work_2222"] != 2020 {
		t.Fatalf("parseLsofAccounts = %v, want personal=1010 work=2020", got)
	}
}
