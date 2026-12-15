// Package keyextract reads macOS NTQQ's SQLCipher database keys via LLDB.
//
// Desktop NTQQ passes its per-account SQLCipher passphrase to
// nt_sqlite3_key_v2(db, zDb, pKey, nKey) inside wrapper.node when opening
// encrypted databases (nt_msg.db, profile_info.db, group_info.db).
//
// To avoid disabling SIP, requiring sudo, or modifying /Applications/QQ.app,
// this package creates an APFS copy-on-write clone of QQ.app in a private
// working directory, ad-hoc signs that copy with com.apple.security.get-task-allow,
// locates nt_sqlite3_key_v2 dynamically via pure-Go Mach-O parsing, and runs
// macOS's built-in /usr/bin/lldb to capture the passphrase when the user logs
// in. Captured candidates are written directly to a 0600 file and verified
// against the account's nt_msg.db; key bytes are never printed.
package keyextract

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/vault"
)

//go:embed lldb_capture.py
var lldbScript []byte

// ErrNoQQApp means QQ.app is not installed in /Applications or ~/Applications.
var ErrNoQQApp = errors.New("QQ.app not found in /Applications")

// ErrNoQQProcess means no QQ process is currently running.
var ErrNoQQProcess = errors.New("QQ is not running")

// ToolsDir is where chatvault stores its isolated debug copy of QQ.app and
// helper script.
func ToolsDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "chatvault", "tools", "qq"), nil
}

// App finds the installed macOS QQ application bundle.
func App() (string, error) {
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		"/Applications/QQ.app",
		filepath.Join(home, "Applications", "QQ.app"),
	} {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("%w; install QQ for Mac (NTQQ) first", ErrNoQQApp)
}

// LLDB finds a working macOS lldb binary (verifying it is not the uninstalled
// Xcode Command Line Tools stub).
func LLDB(ctx context.Context) (string, error) {
	p, err := exec.LookPath("lldb")
	if err != nil {
		return "", errors.New("lldb not found; install Xcode Command Line Tools with `xcode-select --install`")
	}
	out, err := exec.CommandContext(ctx, p, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("lldb is not ready (%w); run `xcode-select --install`%s", err, tail(out))
	}
	return p, nil
}

// Codesign finds /usr/bin/codesign.
func Codesign() (string, error) {
	p, err := exec.LookPath("codesign")
	if err != nil {
		return "", errors.New("codesign not found")
	}
	return p, nil
}

// PIDs returns all running main QQ / QQUpdate process IDs, deduplicated in order.
func PIDs() ([]int, error) {
	seen := map[int]bool{}
	var pids []int
	for _, name := range []string{"QQ", "QQUpdate"} {
		out, err := exec.Command("pgrep", "-x", name).Output()
		if err != nil {
			continue
		}
		for _, f := range strings.Fields(string(out)) {
			if pid, err := strconv.Atoi(f); err == nil && pid > 0 && !seen[pid] {
				seen[pid] = true
				pids = append(pids, pid)
			}
		}
	}
	if len(pids) == 0 {
		return nil, ErrNoQQProcess
	}
	return pids, nil
}

// ActiveAccountPIDs inspects open files of running QQ processes via lsof
// (read-only, no sudo) and maps each active QQ account ID to the PID holding it
// open. Best-effort: returns nil if lsof fails or finds no match.
func ActiveAccountPIDs(ctx context.Context, accts []qq.Account) map[string]int {
	if len(accts) == 0 {
		return nil
	}
	pids, err := PIDs()
	if err != nil {
		return nil
	}
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	out, err := exec.CommandContext(ctx, "lsof", "-Fn", "-p", strings.Join(parts, ",")).Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return parseLsofAccounts(out, accts)
}

func parseLsofAccounts(out []byte, accts []qq.Account) map[string]int {
	dirs := make([]struct {
		id     string
		prefix string
	}, len(accts))
	for i, a := range accts {
		p := filepath.Clean(a.Dir)
		dirs[i] = struct {
			id     string
			prefix string
		}{id: a.ID(), prefix: p + string(filepath.Separator)}
	}
	res := map[string]int{}
	curPID := 0
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if p, err := strconv.Atoi(strings.TrimSpace(line[1:])); err == nil && p > 0 {
				curPID = p
			}
		case 'n':
			if curPID <= 0 {
				continue
			}
			path := strings.TrimSpace(line[1:])
			for _, d := range dirs {
				if _, ok := res[d.id]; ok {
					continue
				}
				if strings.HasPrefix(path, d.prefix) {
					res[d.id] = curPID
				}
			}
		}
	}
	return res
}

// Debuggable reports whether the app bundle has get-task-allow so LLDB may
// attach to it without disabling SIP.
func Debuggable(ctx context.Context, app string) (bool, error) {
	out, err := exec.CommandContext(ctx, "codesign", "-d", "--entitlements", "-", app).CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("codesign -d %s: %w%s", app, err, tail(out))
	}
	return hasGetTaskAllow(out), nil
}

func hasGetTaskAllow(signed []byte) bool {
	return bytes.Contains(signed, []byte("get-task-allow"))
}

// isolatedEntitlements enables LLDB debugging (get-task-allow) plus Electron's
// JIT/unsigned-dylib entitlements on an ad-hoc-signed working copy of QQ.app.
// App Sandbox and restricted entitlements (application-groups) are omitted so
// Chromium's MachPortRendezvousServer does not fail under an ad-hoc signature;
// StageAccountData provides the isolated copy with a temporary APFS clone of
// the account's real nt_msg.db and global/nt_db/login.db so QQ unwraps the real
// container's dbkey without touching the real sandbox container.
const isolatedEntitlements = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>com.apple.security.get-task-allow</key><true/>
  <key>com.apple.security.cs.allow-jit</key><true/>
  <key>com.apple.security.cs.allow-unsigned-executable-memory</key><true/>
  <key>com.apple.security.cs.disable-library-validation</key><true/>
  <key>com.apple.security.network.client</key><true/>
  <key>com.apple.security.network.server</key><true/>
</dict></plist>
`

// PrepareIsolatedApp creates (or reuses an up-to-date) APFS copy-on-write clone
// of srcApp inside workDir and ad-hoc signs it with get-task-allow so LLDB can
// launch and inspect it without sudo, SIP changes, or modifying /Applications/QQ.app.
func PrepareIsolatedApp(ctx context.Context, srcApp, workDir string, logf func(string, ...any)) (string, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if _, err := Codesign(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", err
	}
	dstApp := filepath.Join(workDir, "QQ.app")
	stampFile := filepath.Join(workDir, "stamp.txt")
	wantStamp, err := appStamp(srcApp)
	if err != nil {
		return "", err
	}
	if cur, err := os.ReadFile(stampFile); err == nil && string(bytes.TrimSpace(cur)) == wantStamp {
		if ok, derr := Debuggable(ctx, dstApp); derr == nil && ok {
			return dstApp, nil
		}
	}

	logf("preparing isolated debug copy of %s (original app is untouched)", srcApp)
	_ = os.RemoveAll(dstApp)

	// Prefer APFS copy-on-write clone (`cp -cR`) so copying takes <1s and ~0 extra disk space.
	if out, err := exec.CommandContext(ctx, "cp", "-cR", srcApp, dstApp).CombinedOutput(); err != nil {
		_ = os.RemoveAll(dstApp)
		if out2, err2 := exec.CommandContext(ctx, "cp", "-R", srcApp, dstApp).CombinedOutput(); err2 != nil {
			return "", fmt.Errorf("copy %s: %w%s%s", srcApp, err2, tail(out), tail(out2))
		}
	}

	// Best-effort clear quarantine attributes so Gatekeeper does not block launch.
	_ = exec.CommandContext(ctx, "xattr", "-cr", dstApp).Run()

	entFile, err := os.CreateTemp(workDir, "entitlements-*.plist")
	if err != nil {
		return "", err
	}
	defer os.Remove(entFile.Name())
	if _, err := entFile.WriteString(isolatedEntitlements); err != nil {
		entFile.Close()
		return "", err
	}
	if err := entFile.Close(); err != nil {
		return "", err
	}

	// Ad-hoc sign inner Electron helper bundles, frameworks, and main bundle
	// with matching ad-hoc identity and disable-library-validation so Electron's
	// GPU/Network/Renderer helpers can communicate with the main process cleanly.
	signTargets := []string{}
	if matches, err := filepath.Glob(filepath.Join(dstApp, "Contents", "Frameworks", "*.framework")); err == nil {
		signTargets = append(signTargets, matches...)
	}
	if matches, err := filepath.Glob(filepath.Join(dstApp, "Contents", "Frameworks", "*.app")); err == nil {
		signTargets = append(signTargets, matches...)
	}
	if matches, err := filepath.Glob(filepath.Join(dstApp, "Contents", "Resources", "app", "*.app")); err == nil {
		signTargets = append(signTargets, matches...)
	}
	signTargets = append(signTargets, dstApp)
	for _, target := range signTargets {
		if out, err := exec.CommandContext(ctx, "codesign", "--force", "--sign", "-", "--entitlements", entFile.Name(), target).CombinedOutput(); err != nil {
			return "", fmt.Errorf("ad-hoc signing %s: %w%s", target, err, tail(out))
		}
	}

	if err := os.WriteFile(stampFile, []byte(wantStamp+"\n"), 0o600); err != nil {
		return "", err
	}
	return dstApp, nil
}

// RemoveIsolatedApp deletes the temporary QQ.app copy and stamp inside workDir
// (removing workDir itself if empty). Safe to call when already absent.
func RemoveIsolatedApp(workDir string) error {
	if workDir == "" {
		return nil
	}
	var errs []error
	for _, name := range []string{"QQ.app", "stamp.txt"} {
		if err := os.RemoveAll(filepath.Join(workDir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	_ = os.Remove(workDir) // succeeds only if empty
	return errors.Join(errs...)
}

func appStamp(appPath string) (string, error) {
	infoPlist := filepath.Join(appPath, "Contents", "Info.plist")
	st, err := os.Stat(infoPlist)
	if err != nil {
		return "", err
	}
	wrapper := filepath.Join(appPath, "Contents", "Resources", "app", "wrapper.node")
	wst, err := os.Stat(wrapper)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("v4|%s|%d:%d|%d:%d", appPath, st.Size(), st.ModTime().UnixNano(), wst.Size(), wst.ModTime().UnixNano()), nil
}

// stageAccountData temporarily places APFS copy-on-write clones of the real
// container's global/nt_db/login.db and <acctID>/nt_db/nt_msg.db into
// ~/Library/Application Support/QQ (where unsandboxed QQ looks) so QQ unwraps
// the exact dbkey for the user's real nt_msg.db without modifying the real
// container. Pre-existing entries (such as third-party tooling folders) are
// preserved, while all newly created Electron cache/config/log artifacts and
// staged directories are removed automatically by the returned cleanup func.
func stageAccountData(dataRoot, acctID string) (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	stageRoot := filepath.Join(home, "Library", "Application Support", "QQ")
	return stageAccountDataAt(dataRoot, stageRoot, acctID)
}

func stageAccountDataAt(dataRoot, stageRoot, acctID string) (func(), error) {
	if filepath.Clean(stageRoot) == filepath.Clean(dataRoot) {
		return func() {}, nil
	}
	_, statErr := os.Stat(stageRoot)
	existedBefore := statErr == nil
	if err := os.MkdirAll(stageRoot, 0o700); err != nil {
		return nil, err
	}

	preExisting := map[string]bool{}
	if entries, err := os.ReadDir(stageRoot); err == nil {
		for _, e := range entries {
			preExisting[e.Name()] = true
		}
	}

	type backup struct {
		orig string
		bak  string
	}
	var backups []backup
	var created []string
	stamp := strconv.FormatInt(time.Now().UnixNano(), 10)

	restore := func() {
		for _, p := range created {
			_ = os.RemoveAll(p)
		}
		for i := len(backups) - 1; i >= 0; i-- {
			_ = os.RemoveAll(backups[i].orig)
			_ = os.Rename(backups[i].bak, backups[i].orig)
		}
		// Remove any extra Electron/Chromium files created during the brief
		// capture run (Cache, Cookies, Preferences, Trust Tokens, logs, etc.)
		// while leaving every pre-existing entry untouched.
		if entries, err := os.ReadDir(stageRoot); err == nil {
			for _, e := range entries {
				if !preExisting[e.Name()] {
					_ = os.RemoveAll(filepath.Join(stageRoot, e.Name()))
				}
			}
		}
		if !existedBefore {
			_ = os.Remove(stageRoot)
		}
	}

	moveAside := func(name string) error {
		orig := filepath.Join(stageRoot, name)
		if _, err := os.Stat(orig); err == nil {
			bak := filepath.Join(stageRoot, "."+name+".chatvault-bak-"+stamp)
			if err := os.Rename(orig, bak); err != nil {
				return err
			}
			backups = append(backups, backup{orig: orig, bak: bak})
		} else {
			created = append(created, orig)
		}
		return nil
	}

	cloneIfPresent := func(src, dst string) error {
		if _, err := os.Stat(src); err != nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		return vault.CloneFile(src, dst, 0o600)
	}

	for _, name := range []string{"global", acctID} {
		if err := moveAside(name); err != nil {
			restore()
			return nil, fmt.Errorf("stage %s: %w", name, err)
		}
	}

	// Clone global/nt_db/login.db (+ optional wal/shm) so QQ recognizes the
	// existing device/account ticket.
	for _, f := range []string{"login.db", "login.db-wal", "login.db-shm"} {
		src := filepath.Join(dataRoot, "global", "nt_db", f)
		dst := filepath.Join(stageRoot, "global", "nt_db", f)
		if err := cloneIfPresent(src, dst); err != nil {
			restore()
			return nil, fmt.Errorf("clone %s: %w", f, err)
		}
	}
	// Clone <acctID>/nt_db/nt_msg.db (+ optional wal/shm) so QQ unwraps the
	// real database's existing 16-byte dbkey from its 1024-byte header.
	for _, f := range []string{"nt_msg.db", "nt_msg.db-wal", "nt_msg.db-shm"} {
		src := filepath.Join(dataRoot, acctID, "nt_db", f)
		dst := filepath.Join(stageRoot, acctID, "nt_db", f)
		if err := cloneIfPresent(src, dst); err != nil {
			restore()
			return nil, fmt.Errorf("clone %s: %w", f, err)
		}
	}

	return restore, nil
}

// CaptureOptions configures an LLDB key capture session for macOS NTQQ.
type CaptureOptions struct {
	AppPath   string                // isolated (or debuggable) QQ.app path
	DataRoot  string                // QQ data root (for hot-updated wrapper.node & staging)
	AccountID string                // target account directory name (e.g. nt_qq_<md5>)
	OutFile   string                // 0600 JSON output file written by LLDB script
	Wait      int                   // maximum capture seconds
	PID       int                   // if > 0, attach to existing debuggable PID instead of launching AppPath
	Offsets   []WrapperOffset       // pre-resolved wrapper.node offsets
	VerifyFn  func(out string) bool // optional live verifier; stops LLDB early once true
	PollEvery time.Duration         // poll interval for VerifyFn (defaults to 400ms)
}

type lldbConfig struct {
	OutPath       string            `json:"out_path"`
	WaitSec       int               `json:"wait_sec"`
	Mode          string            `json:"mode"`
	ExePath       string            `json:"exe_path,omitempty"`
	UserDataDir   string            `json:"user_data_dir,omitempty"`
	PID           int               `json:"pid,omitempty"`
	Offsets       map[string]uint64 `json:"offsets"`
	DefaultOffset uint64            `json:"default_offset"`
}

// Capture runs macOS /usr/bin/lldb with the embedded lldb_capture.py script to
// intercept nt_sqlite3_key_v2 and write candidate keys to opt.OutFile.
// When opt.VerifyFn is provided and returns true, Capture stops LLDB early.
func Capture(ctx context.Context, lldbBin string, opt CaptureOptions, stdin io.Reader, stdout, stderr io.Writer) error {
	if opt.OutFile == "" {
		return errors.New("missing output file path")
	}
	if len(opt.Offsets) == 0 {
		return errors.New("no wrapper.node offsets resolved")
	}
	if opt.Wait <= 0 {
		opt.Wait = 180
	}
	if opt.PollEvery <= 0 {
		opt.PollEvery = 400 * time.Millisecond
	}

	if opt.PID == 0 && opt.DataRoot != "" && opt.AccountID != "" {
		cleanupStage, serr := stageAccountData(opt.DataRoot, opt.AccountID)
		if serr != nil {
			return fmt.Errorf("stage QQ account data: %w", serr)
		}
		defer cleanupStage()
	}

	tmpDir, err := os.MkdirTemp("", "chatvault-qq-lldb-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	scriptPath := filepath.Join(tmpDir, "lldb_capture.py")
	if err := os.WriteFile(scriptPath, lldbScript, 0o600); err != nil {
		return err
	}

	offMap := make(map[string]uint64, len(opt.Offsets))
	for _, w := range opt.Offsets {
		offMap[w.Path] = w.Offset
	}
	cfg := lldbConfig{
		OutPath:       opt.OutFile,
		WaitSec:       opt.Wait,
		Mode:          "launch",
		ExePath:       filepath.Join(opt.AppPath, "Contents", "MacOS", "QQ"),
		Offsets:       offMap,
		DefaultOffset: opt.Offsets[0].Offset,
	}
	if opt.PID > 0 {
		cfg.Mode = "attach"
		cfg.PID = opt.PID
		cfg.ExePath = ""
	}
	cfgBytes, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(tmpDir, "config.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o600); err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	redactOut := NewRedactor(stdout)
	defer redactOut.Flush()
	redactErr := NewRedactor(stderr)
	defer redactErr.Flush()

	cmd := exec.CommandContext(runCtx, lldbBin,
		"--batch",
		"--no-lldbinit",
		"-o", "command script import "+scriptPath,
		"-o", "chatvault_qq_capture",
		"-o", "quit",
	)
	cmd.Env = append(os.Environ(), "CHATVAULT_QQ_CONFIG="+cfgPath)
	cmd.Stdin = stdin
	cmd.Stdout = redactOut
	cmd.Stderr = redactErr
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		return nil
	}
	cmd.WaitDelay = 6 * time.Second

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start lldb: %w", err)
	}

	verified := false
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	if opt.VerifyFn != nil {
		ticker := time.NewTicker(opt.PollEvery)
		defer ticker.Stop()
	poll:
		for {
			select {
			case err = <-doneCh:
				break poll
			case <-ticker.C:
				if opt.VerifyFn(opt.OutFile) {
					verified = true
					cancel()
					err = <-doneCh
					break poll
				}
			}
		}
	} else {
		err = <-doneCh
	}

	if verified {
		return nil
	}
	if err != nil {
		if ctx.Err() != nil {
			if st, serr := os.Stat(opt.OutFile); serr == nil && st.Size() > 2 {
				return nil
			}
			return ctx.Err()
		}
		if st, serr := os.Stat(opt.OutFile); serr == nil && st.Size() > 2 {
			return nil
		}
		return fmt.Errorf("lldb capture failed: %w", err)
	}
	return nil
}

func tail(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return ""
	}
	const max = 1500
	if len(s) > max {
		s = "..." + s[len(s)-max:]
	}
	return "\n" + s
}

// keyLike matches 64-char hex keys as defense-in-depth redaction on LLDB output.
var keyLike = regexp.MustCompile(`\b[0-9a-fA-F]{64}\b`)

// Redactor scrubs any accidental 64-char hex keys from subprocess output.
type Redactor struct {
	mu  sync.Mutex
	w   io.Writer
	buf []byte
}

func NewRedactor(w io.Writer) *Redactor { return &Redactor{w: w} }

func (r *Redactor) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	for {
		i := bytes.IndexByte(r.buf, '\n')
		if i < 0 {
			break
		}
		line := r.buf[:i+1]
		r.buf = r.buf[i+1:]
		if _, err := r.w.Write(keyLike.ReplaceAll(line, []byte("<key>"))); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (r *Redactor) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) == 0 {
		return nil
	}
	line := r.buf
	r.buf = nil
	_, err := r.w.Write(keyLike.ReplaceAll(line, []byte("<key>")))
	return err
}
