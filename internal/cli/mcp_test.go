package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	appkit "github.com/soundadam/appkit/go"
)

// TestMCPServesOnlyJSONRPC drives `chatvault mcp` over pipes the way an agent
// does and checks that stdout carries nothing but JSON-RPC.
func TestMCPServesOnlyJSONRPC(t *testing.T) {
	dir := seedSearchVault(t)
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var errOut bytes.Buffer
	app := &App{In: stdinR, Out: stdoutW, Err: &errOut, Identity: appkit.App{Name: "chatvault", Version: "test"}}
	done := make(chan int, 1)
	go func() {
		code := app.Execute(context.Background(), []string{"--vault", dir, "mcp"})
		stdoutW.Close()
		done <- code
	}()

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(stdoutR)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	send := func(msg string) {
		t.Helper()
		if _, err := io.WriteString(stdinW, msg+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	recv := func() map[string]any {
		t.Helper()
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("stdout closed; stderr: %s", errOut.String())
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil || m["jsonrpc"] != "2.0" {
				t.Fatalf("stdout line is not JSON-RPC: %q", line)
			}
			return m
		case <-time.After(10 * time.Second):
			t.Fatal("no response")
		}
		return nil
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	init := recv()
	result, _ := init["result"].(map[string]any)
	if info, _ := result["serverInfo"].(map[string]any); info["name"] != "chatvault" || info["version"] != "test" {
		t.Fatalf("initialize: %v", init)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if tools := recv(); !strings.Contains(mustJSON(t, tools), `"search_messages"`) {
		t.Fatalf("tools/list: %v", tools)
	}
	send(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_messages","arguments":{"query":"发票"}}}`)
	if res := recv(); !strings.Contains(mustJSON(t, res), "budget 发票 for Q2") {
		t.Fatalf("tools/call: %v", res)
	}

	stdinW.Close() // the agent goes away
	for line := range lines {
		t.Fatalf("unexpected output after the last response: %q", line)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d; stderr: %s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop when stdin closed")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMCPMissingVault(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "none")
	code, out, errOut := runCLI(dir, "", "mcp")
	if code == 0 || out != "" || !strings.Contains(errOut, "no vault") || !strings.Contains(errOut, "chatvault mcp --demo") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("mcp created the vault directory")
	}
}

func TestMCPConfig(t *testing.T) {
	dir := seedSearchVault(t)
	out := mustRun(t, dir, "", "mcp", "config", "--name", "vault")
	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	exe, _ := os.Executable()
	abs, _ := filepath.Abs(dir)
	s, ok := cfg.MCPServers["vault"]
	if !ok || s.Command != exe || strings.Join(s.Args, " ") != "mcp --vault "+abs {
		t.Fatalf("config %+v", cfg)
	}

	missing := filepath.Join(t.TempDir(), "none")
	code, out, errOut := runCLI(missing, "", "mcp", "config")
	if code != 0 || !strings.Contains(out, `"chatvault"`) || !strings.Contains(errOut, "no vault yet") {
		t.Fatalf("missing vault: %d %q %q", code, out, errOut)
	}
}

// runCLINoVault runs chatvault without --vault, with $CHATVAULT_HOME at a
// folder that does not exist, so nothing can reach the real vault.
func runCLINoVault(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("CHATVAULT_HOME", filepath.Join(t.TempDir(), "no-vault-here"))
	var out, errOut bytes.Buffer
	app := &App{In: strings.NewReader(""), Out: &out, Err: &errOut, Identity: appkit.App{Name: "chatvault", Version: "test"}}
	code := app.Execute(context.Background(), args)
	return code, out.String(), errOut.String()
}

// fakeBinary makes `mcp config` and `mcp test` report exe as this binary,
// with no stable symlink to it, until the test ends.
func fakeBinary(t *testing.T, exe string) {
	t.Helper()
	old := mcpBinary
	mcpBinary = binaryResolver{
		executable: func() (string, error) { return exe, nil },
		arg0:       func() string { return "" },
		lookPath:   exec.LookPath,
		evalSymlinks: func(p string) (string, error) {
			if p == exe {
				return p, nil
			}
			return "", os.ErrNotExist
		},
		candidates: func() []string { return []string{"/opt/homebrew/bin/chatvault"} },
	}
	t.Cleanup(func() { mcpBinary = old })
}

// demoTempRoot points MCP demo vaults at a test folder.
func demoTempRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	old := mcpDemoTempRoot
	mcpDemoTempRoot = root
	t.Cleanup(func() { mcpDemoTempRoot = old })
	return root
}

func TestMCPConfigClients(t *testing.T) {
	dir := seedSearchVault(t)
	abs, _ := filepath.Abs(dir)
	const exe = "/Applications/Chat Vault/chatvault"
	fakeBinary(t, exe)
	type entry struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	parseJSON := func(out string) entry {
		t.Helper()
		var cfg struct {
			MCPServers map[string]entry `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(out), &cfg); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if len(cfg.MCPServers) != 1 {
			t.Fatalf("servers: %+v", cfg.MCPServers)
		}
		return cfg.MCPServers["chatvault"]
	}
	wantArgs := []string{"mcp", "--vault", abs}

	for _, tc := range []struct {
		client, note string
	}{
		{"", ""}, // generic, the default
		{"generic", ""},
		{"claude-desktop", "~/Library/Application Support/Claude/claude_desktop_config.json"},
		{"cursor", "~/.cursor/mcp.json"},
		{"antigravity", "Antigravity"},
		{"Cursor", "~/.cursor/mcp.json"},
	} {
		args := []string{"mcp", "config"}
		if tc.client != "" {
			args = append(args, "--client", tc.client)
		}
		code, out, errOut := runCLI(dir, "", args...)
		if code != 0 {
			t.Fatalf("%s: exit %d: %s", tc.client, code, errOut)
		}
		e := parseJSON(out)
		if e.Command != exe || !slices.Equal(e.Args, wantArgs) {
			t.Errorf("%s: entry %+v", tc.client, e)
		}
		if tc.note == "" && errOut != "" || !strings.Contains(errOut, tc.note) {
			t.Errorf("%s: stderr %q, want %q", tc.client, errOut, tc.note)
		}
	}

	code, out, errOut := runCLI(dir, "", "mcp", "config", "--client", "claude-code")
	if want := "claude mcp add chatvault -- '/Applications/Chat Vault/chatvault' mcp --vault " + shellQuote(abs) + "\n"; code != 0 || out != want {
		t.Fatalf("claude-code: %d %q, want %q (%s)", code, out, want, errOut)
	}
	if !strings.Contains(errOut, "--scope user") {
		t.Errorf("claude-code note: %q", errOut)
	}

	code, out, errOut = runCLI(dir, "", "mcp", "config", "--client", "codex", "--name", "my vault")
	want := "[mcp_servers.\"my vault\"]\ncommand = \"/Applications/Chat Vault/chatvault\"\nargs = [\"mcp\", \"--vault\", " + tomlString(abs) + "]\n"
	if code != 0 || out != want {
		t.Fatalf("codex: %d\n%s\nwant\n%s", code, out, want)
	}
	if !strings.Contains(errOut, "~/.codex/config.toml") {
		t.Errorf("codex note: %q", errOut)
	}
	if got := tomlString("a\"b\\c\nd"); got != `"a\"b\\c\u000Ad"` {
		t.Errorf("tomlString = %s", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Errorf("shellQuote = %s", got)
	}

	if code, _, errOut = runCLI(dir, "", "mcp", "config", "--client", "vscode"); code == 0 || !strings.Contains(errOut, "claude-desktop") {
		t.Fatalf("unknown client: %d %q", code, errOut)
	}
}

func TestMCPConfigDemo(t *testing.T) {
	fakeBinary(t, "/usr/local/bin/chatvault")
	code, out, errOut := runCLINoVault(t, "mcp", "config", "--demo")
	if code != 0 || errOut != "" {
		t.Fatalf("demo config: %d %q", code, errOut)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatal(err)
	}
	if e := cfg.MCPServers["chatvault"]; e.Command != "/usr/local/bin/chatvault" || !slices.Equal(e.Args, []string{"mcp", "--demo"}) {
		t.Fatalf("demo entry: %+v", e)
	}
	code, out, _ = runCLINoVault(t, "mcp", "config", "--demo", "--demo-lang", "zh", "--client", "codex")
	if code != 0 || !strings.Contains(out, `args = ["mcp", "--demo", "--demo-lang", "zh"]`) {
		t.Fatalf("zh demo codex: %d %s", code, out)
	}
	if code, _, errOut = runCLI(t.TempDir(), "", "mcp", "config", "--demo"); code == 0 || !strings.Contains(errOut, "drop --vault") {
		t.Fatalf("--demo with --vault: %d %q", code, errOut)
	}
	if code, _, errOut = runCLINoVault(t, "mcp", "config", "--demo", "--demo-lang", "fr"); code == 0 || !strings.Contains(errOut, "en or zh") {
		t.Fatalf("bad --demo-lang: %d %q", code, errOut)
	}
}

func TestBinaryResolver(t *testing.T) {
	root := t.TempDir()
	mk := func(p string) string {
		t.Helper()
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	link := func(target, p string) string {
		t.Helper()
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Homebrew-like: the real file in a versioned Cellar folder, a stable
	// symlink in bin/, and another binary elsewhere.
	real := mk("Cellar/chatvault/1.2.3/bin/chatvault")
	other := mk("other/chatvault")
	stable := link(real, "bin/chatvault")
	elsewhere := link(other, "local/bin/chatvault")
	missing := filepath.Join(root, "nowhere", "chatvault")
	noExe := func() (string, error) { return "", os.ErrNotExist }
	r := func(exe func() (string, error), arg0 string, look func(string) (string, error), cands ...string) binaryResolver {
		return binaryResolver{
			executable: exe, arg0: func() string { return arg0 }, lookPath: look,
			evalSymlinks: filepath.EvalSymlinks, candidates: func() []string { return cands },
		}
	}
	exeIs := func(p string) func() (string, error) { return func() (string, error) { return p, nil } }
	lookIs := func(p string) func(string) (string, error) { return func(string) (string, error) { return p, nil } }
	noLook := func(string) (string, error) { return "", exec.ErrNotFound }

	for _, tc := range []struct {
		name string
		r    binaryResolver
		want string
	}{
		{"stable symlink to this binary", r(exeIs(real), "", noLook, missing, elsewhere, stable), stable},
		{"first matching candidate", r(exeIs(real), "", noLook, stable, link(real, "bin2/chatvault")), stable},
		{"no stable symlink: the executable", r(exeIs(real), "", noLook, missing, elsewhere), real},
		{"a symlink to another binary is not used", r(exeIs(other), "", noLook, stable), other},
		{"started through a symlink", r(exeIs(stable), "", noLook, stable), stable},
		{"found through arg0 on PATH", r(noExe, "chatvault", lookIs(elsewhere), stable, elsewhere), elsewhere},
		{"arg0 only", r(noExe, "chatvault", lookIs(real)), real},
	} {
		got, err := tc.r.resolve()
		if err != nil || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
	if _, err := r(noExe, "chatvault", noLook, stable).resolve(); err == nil {
		t.Error("nothing found: no error")
	}
	if len(stableBinaryPaths()) < 2 || stableBinaryPaths()[0] != "/opt/homebrew/bin/chatvault" {
		t.Errorf("stable paths %v", stableBinaryPaths())
	}
}

// mcpPipe drives `chatvault <args>` over pipes, the way an agent does.
type mcpPipe struct {
	t      *testing.T
	stdin  *io.PipeWriter
	lines  chan string
	done   chan int
	errOut *bytes.Buffer
	id     int
}

func startMCP(t *testing.T, args ...string) *mcpPipe {
	t.Helper()
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	p := &mcpPipe{t: t, stdin: stdinW, lines: make(chan string), done: make(chan int, 1), errOut: &bytes.Buffer{}}
	app := &App{In: stdinR, Out: stdoutW, Err: p.errOut, Identity: appkit.App{Name: "chatvault", Version: "test"}}
	go func() {
		code := app.Execute(context.Background(), args)
		stdoutW.Close()
		p.done <- code
	}()
	go func() {
		sc := bufio.NewScanner(stdoutR)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			p.lines <- sc.Text()
		}
		close(p.lines)
	}()
	return p
}

// call sends a request and returns its result.
func (p *mcpPipe) call(method string, params any) map[string]any {
	p.t.Helper()
	p.id++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": p.id, "method": method, "params": params})
	if _, err := p.stdin.Write(append(b, '\n')); err != nil {
		p.t.Fatal(err)
	}
	select {
	case line, ok := <-p.lines:
		if !ok {
			p.t.Fatalf("stdout closed; stderr: %s", p.errOut)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil || m["error"] != nil {
			p.t.Fatalf("%s: %q", method, line)
		}
		res, _ := m["result"].(map[string]any)
		return res
	case <-time.After(30 * time.Second):
		p.t.Fatalf("%s: no response", method)
	}
	return nil
}

func (p *mcpPipe) notify(method string) {
	p.t.Helper()
	if _, err := io.WriteString(p.stdin, `{"jsonrpc":"2.0","method":"`+method+`","params":{}}`+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

// stop closes stdin, as an agent going away does, and returns the exit code.
func (p *mcpPipe) stop() int {
	p.t.Helper()
	p.stdin.Close()
	for line := range p.lines {
		p.t.Fatalf("unexpected output after the last response: %q", line)
	}
	select {
	case code := <-p.done:
		return code
	case <-time.After(30 * time.Second):
		p.t.Fatal("server did not stop when stdin closed")
	}
	return -1
}

func TestMCPDemoServe(t *testing.T) {
	root := demoTempRoot(t)
	t.Setenv("CHATVAULT_HOME", filepath.Join(t.TempDir(), "no-vault-here"))
	p := startMCP(t, "mcp", "--demo", "--demo-lang", "zh")
	init := p.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	if info, _ := init["serverInfo"].(map[string]any); info["name"] != "chatvault" {
		t.Fatalf("initialize: %v", init)
	}
	p.notify("notifications/initialized")

	// While serving, the demo vault lives in one temporary folder.
	ents, err := os.ReadDir(root)
	if err != nil || len(ents) != 1 || !strings.HasPrefix(ents[0].Name(), mcpDemoPrefix) {
		t.Fatalf("temp root while serving: %v %v", ents, err)
	}
	vaultDir := filepath.Join(root, ents[0].Name(), "vault")
	if _, err := os.Stat(filepath.Join(vaultDir, "vault.sqlite")); err != nil {
		t.Fatal(err)
	}

	res := p.call("tools/call", map[string]any{"name": "list_sources", "arguments": map[string]any{}})
	if s := mustJSON(t, res); !strings.Contains(s, `"demo_wechat"`) || !strings.Contains(s, `"demo_qq"`) || !strings.Contains(s, `"sync_scope_mode"`) {
		t.Fatalf("list_sources: %s", s)
	}
	// The demo excludes one group from sync scope.
	res = p.call("tools/call", map[string]any{"name": "list_chats", "arguments": map[string]any{"out_of_scope_only": true}})
	if s := mustJSON(t, res); !strings.Contains(s, `"in_scope":false`) {
		t.Fatalf("list_chats out of scope: %s", s)
	}
	// By default only the curated active context is listed; the cold
	// archive needs include_out_of_scope.
	res = p.call("tools/call", map[string]any{"name": "list_chats", "arguments": map[string]any{"limit": 100}})
	if s := mustJSON(t, res); strings.Contains(s, `"in_scope":false`) || !strings.Contains(s, `"in_scope":true`) {
		t.Fatalf("default list_chats has cold-archive chats: %s", s)
	}
	res = p.call("tools/call", map[string]any{"name": "list_chats", "arguments": map[string]any{"limit": 100, "include_out_of_scope": true}})
	if s := mustJSON(t, res); !strings.Contains(s, `"in_scope":false`) || !strings.Contains(s, `"in_scope":true`) {
		t.Fatalf("list_chats include_out_of_scope: %s", s)
	}
	res = p.call("tools/call", map[string]any{"name": "list_sources", "arguments": map[string]any{}})
	if s := mustJSON(t, res); !strings.Contains(s, `"active_chats"`) || !strings.Contains(s, `"cold_archive_chats"`) {
		t.Fatalf("list_sources lacks the curation summary: %s", s)
	}

	if code := p.stop(); code != 0 {
		t.Fatalf("exit %d; stderr: %s", code, p.errOut)
	}
	if !strings.Contains(p.errOut.String(), "demo vault") {
		t.Errorf("stderr: %q", p.errOut)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Fatalf("demo vault left behind: %v", ents)
	}
	if _, err := os.Stat(os.Getenv("CHATVAULT_HOME")); err == nil {
		t.Fatal("--demo created the default vault")
	}
}

func TestMCPTestCommand(t *testing.T) {
	fakeBinary(t, "/opt/homebrew/bin/chatvault")
	dir := seedSearchVault(t)
	db := filepath.Join(dir, "vault.sqlite")
	before, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, dir, "", "mcp", "test")
	abs, _ := filepath.Abs(dir)
	for _, want := range []string{"chatvault MCP self-test", abs, "/opt/homebrew/bin/chatvault", "chatvault test", "v9",
		"1 accounts", "search index", "ok  initialize", "ok  tools/list", "ok  resources/list", "resources/read chatvault://overview",
		"resources/read chatvault://guide", "ok  prompts/list", "ok  tools/call list_sources", "checks passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("mcp test lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "FAIL") {
		t.Errorf("mcp test failed a check:\n%s", out)
	}

	out = mustRun(t, dir, "", "mcp", "test", "--json")
	var rep mcpTestReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !rep.OK || rep.Vault != abs || rep.Demo || rep.SchemaVersion != 9 || rep.Accounts != 1 || rep.Messages == 0 ||
		rep.Server != "chatvault" || rep.ServerVersion != "test" || rep.Binary != "/opt/homebrew/bin/chatvault" || len(rep.Checks) < 8 {
		t.Fatalf("report %+v", rep)
	}
	for _, c := range rep.Checks {
		if !c.OK {
			t.Errorf("check %+v", c)
		}
	}
	after, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("mcp test changed vault.sqlite")
	}
}

func TestMCPTestDemo(t *testing.T) {
	root := demoTempRoot(t)
	code, out, errOut := runCLINoVault(t, "mcp", "test", "--demo", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	var rep mcpTestReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !rep.OK || !rep.Demo || rep.Accounts != 2 || rep.Chats == 0 || rep.Messages == 0 || !rep.SearchIndexComplete {
		t.Fatalf("demo report %+v", rep)
	}
	code, out, _ = runCLINoVault(t, "mcp", "test", "--demo", "--demo-lang", "zh")
	if code != 0 || !strings.Contains(out, "temporary demo vault") || !strings.Contains(out, "2 accounts") {
		t.Fatalf("zh demo: %d\n%s", code, out)
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Fatalf("demo vaults left behind: %v", ents)
	}
}

func TestMCPTestMissingVault(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "none")
	code, out, errOut := runCLI(dir, "", "mcp", "test")
	if code == 0 || !strings.Contains(out, "FAIL") || !strings.Contains(out, "open vault read-only") ||
		!strings.Contains(errOut, "chatvault mcp --demo") {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	code, out, _ = runCLI(dir, "", "mcp", "test", "--json")
	var rep mcpTestReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || code == 0 || rep.OK || len(rep.Checks) != 1 || rep.Checks[0].OK {
		t.Fatalf("json: %d %v %+v", code, err, rep)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("mcp test created the vault directory")
	}
}
