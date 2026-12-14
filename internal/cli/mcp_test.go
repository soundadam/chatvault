package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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
	if code == 0 || out != "" || !strings.Contains(errOut, "no vault") {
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
