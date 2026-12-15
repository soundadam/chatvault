package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/demo"
	vaultmcp "github.com/soundadam/chatvault/internal/mcp"
	"github.com/soundadam/chatvault/internal/vault"
)

// mcpDemoOptions selects the throwaway demo vault instead of the real one.
type mcpDemoOptions struct {
	on   bool
	lang string
}

func (o *mcpDemoOptions) flags(cmd *cobra.Command, what string) {
	cmd.Flags().BoolVar(&o.on, "demo", false, what)
	cmd.Flags().StringVar(&o.lang, "demo-lang", "en", "the demo vault's language: en or zh")
}

// check validates the options; with --demo, an explicit --vault is a mistake.
func (o *mcpDemoOptions) check(cmd *cobra.Command) error {
	if o.lang != "en" && o.lang != "zh" {
		return fmt.Errorf("--demo-lang %q: want en or zh", o.lang)
	}
	if o.on && cmd.Flags().Changed("vault") {
		return errors.New("--demo serves a temporary demo vault; drop --vault")
	}
	return nil
}

func (app *App) newMCPCommand() *cobra.Command {
	var opt mcpDemoOptions
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the vault read-only to AI agents over MCP (stdio)",
		Long: `mcp runs a Model Context Protocol server on stdin/stdout, for an agent
(Claude Code, Claude Desktop, Cursor, Codex, Antigravity, ...) to look people
up, search and read messages and find archived files.

It opens the vault read-only: it never writes, never syncs, and reads nothing
but vault.sqlite and the archived files in media/. Hidden chats stay out of
results unless the agent asks for them by name.

Agents start it themselves: add the output of ` + "`chatvault mcp config --client <agent>`" + `
to the agent's MCP settings, then check the setup with ` + "`chatvault mcp test`" + `.

With --demo it serves a synthetic demo vault (made-up people and messages)
built in a temporary folder and removed when the agent disconnects: a way to
try an agent before setting up your own vault.`,
		Example: `  # the settings entry for an agent (generic, claude-desktop, claude-code, cursor, codex, antigravity)
  chatvault mcp config --client claude-desktop

  # check that the server answers, the way an agent talks to it
  chatvault mcp test

  # Claude Code
  claude mcp add chatvault -- chatvault mcp --vault ~/Documents/ChatVault

  # try it on made-up data first
  chatvault mcp config --client cursor --demo`,
		GroupID: groupBrowse,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opt.check(cmd); err != nil {
				return err
			}
			return app.serveMCP(cmd.Context(), opt)
		},
	}
	opt.flags(cmd, "serve a temporary demo vault with made-up data instead of yours")
	cmd.AddCommand(app.newMCPConfigCommand(), app.newMCPTestCommand())
	return cmd
}

// mcpDemoTempRoot is where demo vaults for MCP are built ("" is the system
// temporary folder); tests point it elsewhere.
var mcpDemoTempRoot = ""

// mcpDemoPrefix names the temporary folders MCP demo vaults live in; it
// differs from the TUI demo's so its stale-demo sweep never removes the vault
// of a server still running.
const mcpDemoPrefix = "chatvault-mcp-demo-"

// openMCP opens the MCP server over the vault, or over a fresh demo vault.
// cleanup closes the server and removes the demo vault; it is never nil.
func (app *App) openMCP(ctx context.Context, opt mcpDemoOptions) (srv *vaultmcp.Server, dir string, cleanup func(), err error) {
	cleanup = func() {}
	vopts := vaultmcp.Options{
		Version: app.Identity.Version,
		Logger:  slog.New(slog.NewTextHandler(app.Err, &slog.HandlerOptions{Level: slog.LevelWarn})),
	}
	if !opt.on {
		srv, err = vaultmcp.Open(app.VaultDir, vopts)
		if errors.Is(err, vault.ErrNoVault) {
			err = fmt.Errorf("%w\nnext: run `chatvault` to set up the vault and sync your messages (or point --vault at an existing vault), "+
				"or try `chatvault mcp --demo` to serve a demo vault with made-up data", err)
		}
		return srv, app.VaultDir, cleanup, err
	}
	tmp, err := os.MkdirTemp(mcpDemoTempRoot, mcpDemoPrefix)
	if err != nil {
		return nil, "", cleanup, err
	}
	removeTmp := func() { _ = os.RemoveAll(tmp) }
	dir = filepath.Join(tmp, "vault")
	if _, err := demo.Build(ctx, dir, opt.lang); err != nil {
		removeTmp()
		return nil, "", cleanup, fmt.Errorf("demo: %w", err)
	}
	if srv, err = vaultmcp.Open(dir, vopts); err != nil {
		removeTmp()
		return nil, "", cleanup, err
	}
	return srv, dir, func() { srv.Close(); removeTmp() }, nil
}

// serveMCP serves until the client disconnects or ctx ends. stdout carries
// only JSON-RPC; diagnostics go to stderr.
func (app *App) serveMCP(ctx context.Context, opt mcpDemoOptions) error {
	stdio := app.In == os.Stdin && app.Out == os.Stdout
	if opt.on && stdio {
		// Agents stop servers with SIGTERM: end cleanly so the demo vault
		// is removed.
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	srv, dir, cleanup, err := app.openMCP(ctx, opt)
	if err != nil {
		return err
	}
	defer cleanup()
	if opt.on {
		fmt.Fprintf(app.Err, "chatvault: serving a demo vault with made-up data (%s); it is removed when the client disconnects\n", dir)
	}
	var t sdk.Transport
	if stdio {
		t = &sdk.StdioTransport{}
	} else {
		t = &sdk.IOTransport{Reader: io.NopCloser(app.In), Writer: nopWriteCloser{app.Out}}
	}
	err = srv.Run(ctx, t)
	if errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// binaryResolver finds the path agents should start chatvault by: a stable
// symlink (Homebrew's /opt/homebrew/bin/chatvault, ...) to this very binary
// when there is one, so upgrades that move the real file do not break agent
// settings; else this binary's own path.
type binaryResolver struct {
	executable   func() (string, error)
	arg0         func() string
	lookPath     func(string) (string, error)
	evalSymlinks func(string) (string, error)
	candidates   func() []string // stable paths to try, in order
}

// mcpBinary is the resolver commands use; tests replace its parts.
var mcpBinary = binaryResolver{
	executable:   os.Executable,
	arg0:         func() string { return os.Args[0] },
	lookPath:     exec.LookPath,
	evalSymlinks: filepath.EvalSymlinks,
	candidates:   stableBinaryPaths,
}

func stableBinaryPaths() []string {
	paths := []string{"/opt/homebrew/bin/chatvault", "/usr/local/bin/chatvault"}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".local", "bin", "chatvault"))
	}
	return paths
}

// resolve returns the path to put in agent settings.
func (r binaryResolver) resolve() (string, error) {
	var self []string // this binary's real path(s)
	exe, exeErr := r.executable()
	if exeErr == nil {
		if p, err := r.evalSymlinks(exe); err == nil {
			self = append(self, p)
		}
	}
	var viaPath string
	if a := r.arg0(); a != "" {
		if p, err := r.lookPath(a); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				viaPath = abs
				if real, err := r.evalSymlinks(abs); err == nil {
					self = append(self, real)
				}
			}
		}
	}
	for _, c := range r.candidates() {
		real, err := r.evalSymlinks(c)
		if err == nil && slices.Contains(self, real) {
			return c, nil
		}
	}
	switch {
	case exeErr == nil:
		return exe, nil
	case viaPath != "":
		return viaPath, nil
	}
	return "", exeErr
}

// mcpClients are the agents `mcp config --client` writes settings for.
var mcpClients = []string{"generic", "claude-desktop", "claude-code", "cursor", "codex", "antigravity"}

func (app *App) newMCPConfigCommand() *cobra.Command {
	var (
		name   string
		client string
		opt    mcpDemoOptions
	)
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print the MCP server entry to add to an agent's settings",
		Long: `config prints the settings entry that starts this chatvault binary as a
read-only MCP server on this vault, in the form the agent named by --client
expects:

  generic         a standard "mcpServers" JSON entry (the default)
  claude-desktop  JSON for ~/Library/Application Support/Claude/claude_desktop_config.json
  claude-code     the ` + "`claude mcp add`" + ` command to run
  cursor          JSON for ~/.cursor/mcp.json (or a project's .cursor/mcp.json)
  codex           a TOML [mcp_servers] table for ~/.codex/config.toml
  antigravity     JSON for Antigravity's MCP config

Where the entry goes is printed on stderr. The binary path is a stable
symlink (such as /opt/homebrew/bin/chatvault) when one points at this binary,
so upgrades do not break the setting. With --demo the entry serves a
temporary demo vault with made-up data instead of yours.`,
		Example: `  chatvault mcp config --client claude-desktop
  chatvault mcp config --client codex >> ~/.codex/config.toml
  chatvault mcp config --client cursor --demo`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opt.check(cmd); err != nil {
				return err
			}
			client = strings.ToLower(strings.TrimSpace(client))
			if !slices.Contains(mcpClients, client) {
				return fmt.Errorf("--client %q: want one of %s", client, strings.Join(mcpClients, ", "))
			}
			if strings.TrimSpace(name) == "" {
				return errors.New("--name: want a server name")
			}
			exe, err := mcpBinary.resolve()
			if err != nil {
				return err
			}
			args := []string{"mcp", "--demo"}
			if opt.lang != "en" {
				args = append(args, "--demo-lang", opt.lang)
			}
			var dir string
			if !opt.on {
				if dir, err = filepath.Abs(app.VaultDir); err != nil {
					return err
				}
				args = []string{"mcp", "--vault", dir}
			}
			out, note, err := mcpClientConfig(client, name, exe, args)
			if err != nil {
				return err
			}
			if _, err := io.WriteString(app.Out, out); err != nil {
				return err
			}
			if note != "" {
				fmt.Fprintf(app.Err, "note: %s\n", note)
			}
			if !opt.on && !vault.Exists(dir) {
				fmt.Fprintf(app.Err, "note: %s has no vault yet; run `chatvault` to set it up and sync first, or use --demo to try MCP on made-up data\n", dir)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "chatvault", "the server's name in the agent's settings")
	cmd.Flags().StringVar(&client, "client", "generic", "the agent: "+strings.Join(mcpClients, ", "))
	opt.flags(cmd, "configure a temporary demo vault with made-up data instead of yours")
	return cmd
}

// mcpClientConfig renders the settings entry for client, and a note on where
// it goes.
func mcpClientConfig(client, name, exe string, args []string) (out, note string, err error) {
	switch client {
	case "claude-code":
		words := append([]string{"claude", "mcp", "add", name, "--", exe}, args...)
		for i, w := range words {
			words[i] = shellQuote(w)
		}
		return strings.Join(words, " ") + "\n",
			"run this in a terminal; add --scope user after `mcp add` to make it available in every project", nil
	case "codex":
		var b strings.Builder
		fmt.Fprintf(&b, "[mcp_servers.%s]\n", tomlKey(name))
		fmt.Fprintf(&b, "command = %s\n", tomlString(exe))
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = tomlString(a)
		}
		fmt.Fprintf(&b, "args = [%s]\n", strings.Join(quoted, ", "))
		return b.String(), "add this to ~/.codex/config.toml", nil
	}
	cfg := map[string]any{"mcpServers": map[string]any{
		name: map[string]any{"command": exe, "args": args},
	}}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", "", err
	}
	switch client {
	case "claude-desktop":
		note = "merge this into ~/Library/Application Support/Claude/claude_desktop_config.json (Windows: %APPDATA%\\Claude\\claude_desktop_config.json), then restart Claude Desktop"
	case "cursor":
		note = "merge this into ~/.cursor/mcp.json (every project) or .cursor/mcp.json (one project)"
	case "antigravity":
		note = "merge this into Antigravity's MCP config (~/.gemini/antigravity/mcp_config.json; in Antigravity: Manage MCP Servers > View raw config)"
	}
	return string(b) + "\n", note, nil
}

// shellQuote quotes s for a POSIX shell when it needs it.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@%+,", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// tomlKey is name as a TOML key: bare when it may be, else quoted.
func tomlKey(name string) string {
	if strings.IndexFunc(name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) < 0 {
		return name
	}
	return tomlString(name)
}

// tomlString is s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == utf8.RuneError, r < 0x20, r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// mcpCheck is one step of `mcp test`.
type mcpCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// mcpTestReport is what `mcp test` found.
type mcpTestReport struct {
	OK                  bool       `json:"ok"`
	Vault               string     `json:"vault"`
	Demo                bool       `json:"demo,omitempty"`
	Binary              string     `json:"binary,omitempty"`
	Server              string     `json:"server,omitempty"`
	ServerVersion       string     `json:"server_version,omitempty"`
	SchemaVersion       int        `json:"schema_version,omitempty"`
	Accounts            int        `json:"accounts"`
	Chats               int        `json:"chats"`
	Messages            int        `json:"messages"`
	SearchIndexComplete bool       `json:"search_index_complete"`
	Checks              []mcpCheck `json:"checks"`
}

func (r *mcpTestReport) add(name string, err error, detail string) bool {
	c := mcpCheck{Name: name, OK: err == nil, Detail: detail}
	if err != nil {
		c.Detail = err.Error()
	}
	r.Checks = append(r.Checks, c)
	return c.OK
}

func (r *mcpTestReport) failed() int {
	n := 0
	for _, c := range r.Checks {
		if !c.OK {
			n++
		}
	}
	return n
}

// What `mcp test` expects the server to offer.
var (
	mcpWantTools     = []string{"list_sources", "find_contacts", "list_chats", "search_messages", "get_messages", "get_attachment"}
	mcpWantResources = []string{"chatvault://overview", "chatvault://sources", "chatvault://guide"}
	mcpWantPrompts   = []string{"summarize_chat", "find_decision", "person_brief", "find_files"}
)

func (app *App) newMCPTestCommand() *cobra.Command {
	var (
		opt    mcpDemoOptions
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "test",
		Short: "Check the MCP server end to end, the way an agent talks to it",
		Long: `test starts the read-only MCP server in this process, connects an MCP client
to it and goes through what an agent does: initialize, list the tools,
resources and prompts, read the overview and the guide, and call
list_sources. It prints a checklist (or JSON with --json) and exits non-zero
if any step fails. Nothing is written to the vault.`,
		Example: `  chatvault mcp test
  chatvault mcp test --demo --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := opt.check(cmd); err != nil {
				return err
			}
			rep, err := app.testMCP(cmd.Context(), opt)
			if asJSON {
				b, jerr := json.MarshalIndent(rep, "", "  ")
				if jerr != nil {
					return jerr
				}
				if _, jerr := fmt.Fprintln(app.Out, string(b)); jerr != nil {
					return jerr
				}
			} else {
				app.printMCPTest(rep)
			}
			if err != nil {
				return err
			}
			if n := rep.failed(); n > 0 {
				return fmt.Errorf("mcp test: %d of %d checks failed", n, len(rep.Checks))
			}
			return nil
		},
	}
	opt.flags(cmd, "test against a temporary demo vault with made-up data instead of yours")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the result as JSON")
	return cmd
}

// testMCP runs the checks. A returned error means the server could not be
// started at all; the report says so too.
func (app *App) testMCP(ctx context.Context, opt mcpDemoOptions) (*mcpTestReport, error) {
	rep := &mcpTestReport{Vault: app.VaultDir, Demo: opt.on}
	if abs, err := filepath.Abs(app.VaultDir); err == nil && !opt.on {
		rep.Vault = abs
	}
	if exe, err := mcpBinary.resolve(); err == nil {
		rep.Binary = exe
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	srv, dir, cleanup, err := app.openMCP(ctx, opt)
	if opt.on {
		rep.Vault = dir
	}
	if !rep.add("open vault read-only", err, "") {
		return rep, err
	}
	defer cleanup()

	ct, st := sdk.NewInMemoryTransports()
	ss, err := srv.MCP().Connect(ctx, st, nil)
	if !rep.add("server session", err, "") {
		return rep, nil
	}
	defer ss.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "chatvault-mcp-test", Version: app.Identity.Version}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		rep.add("initialize", err, "")
		return rep, nil
	}
	defer cs.Close()

	// initialize
	init := cs.InitializeResult()
	err = nil
	switch {
	case init == nil || init.ServerInfo == nil:
		err = errors.New("no server info")
	case init.ServerInfo.Name != "chatvault":
		err = fmt.Errorf("server name %q, want chatvault", init.ServerInfo.Name)
	case strings.TrimSpace(init.Instructions) == "":
		err = errors.New("no instructions")
	}
	if err == nil {
		rep.Server, rep.ServerVersion = init.ServerInfo.Name, init.ServerInfo.Version
	}
	rep.add("initialize", err, fmt.Sprintf("%s %s, protocol %s, instructions present", rep.Server, rep.ServerVersion, protocolOf(init)))

	// tools/list
	var tools []string
	tl, err := cs.ListTools(ctx, nil)
	if err == nil {
		for _, t := range tl.Tools {
			tools = append(tools, t.Name)
		}
		err = missing("tools", mcpWantTools, tools)
	}
	rep.add("tools/list", err, fmt.Sprintf("%d tools: %s", len(tools), strings.Join(tools, ", ")))

	// resources/list and reads
	var res []string
	rl, err := cs.ListResources(ctx, nil)
	if err == nil {
		for _, r := range rl.Resources {
			res = append(res, r.URI)
		}
		err = missing("resources", mcpWantResources, res)
	}
	rep.add("resources/list", err, fmt.Sprintf("%d resources", len(res)))
	for _, uri := range []string{"chatvault://overview", "chatvault://guide"} {
		n, err := readResource(ctx, cs, uri)
		rep.add("resources/read "+uri, err, fmt.Sprintf("%d bytes", n))
	}

	// prompts/list
	var prompts []string
	pl, err := cs.ListPrompts(ctx, nil)
	if err == nil {
		for _, p := range pl.Prompts {
			prompts = append(prompts, p.Name)
		}
		err = missing("prompts", mcpWantPrompts, prompts)
	}
	rep.add("prompts/list", err, fmt.Sprintf("%d prompts: %s", len(prompts), strings.Join(prompts, ", ")))

	// tools/call list_sources
	err = callListSources(ctx, cs, rep)
	rep.add("tools/call list_sources", err, fmt.Sprintf("schema v%d, %d accounts, %d chats, %d messages", rep.SchemaVersion, rep.Accounts, rep.Chats, rep.Messages))

	rep.OK = rep.failed() == 0
	return rep, nil
}

func protocolOf(init *sdk.InitializeResult) string {
	if init == nil {
		return "?"
	}
	return init.ProtocolVersion
}

// missing reports which of want are not in got.
func missing(what string, want, got []string) error {
	var gone []string
	for _, w := range want {
		if !slices.Contains(got, w) {
			gone = append(gone, w)
		}
	}
	if len(gone) > 0 {
		return fmt.Errorf("missing %s: %s", what, strings.Join(gone, ", "))
	}
	return nil
}

func readResource(ctx context.Context, cs *sdk.ClientSession, uri string) (int, error) {
	r, err := cs.ReadResource(ctx, &sdk.ReadResourceParams{URI: uri})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range r.Contents {
		n += len(c.Text)
	}
	if n == 0 {
		return 0, fmt.Errorf("%s is empty", uri)
	}
	return n, nil
}

// callListSources calls list_sources and checks its structured result.
func callListSources(ctx context.Context, cs *sdk.ClientSession, rep *mcpTestReport) error {
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_sources", Arguments: map[string]any{}})
	if err != nil {
		return err
	}
	if res.IsError {
		var msg []string
		for _, c := range res.Content {
			if t, ok := c.(*sdk.TextContent); ok {
				msg = append(msg, t.Text)
			}
		}
		return fmt.Errorf("tool error: %s", strings.Join(msg, " "))
	}
	if res.StructuredContent == nil {
		return errors.New("no structured result")
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return err
	}
	var out struct {
		Sources []struct {
			SourceID      int64  `json:"source_id"`
			Platform      string `json:"platform"`
			Chats         int    `json:"chats"`
			Messages      int    `json:"messages"`
			SyncScopeMode string `json:"sync_scope_mode"`
		} `json:"sources"`
		SchemaVersion       *int  `json:"schema_version"`
		SearchIndexComplete *bool `json:"search_index_complete"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return fmt.Errorf("structured result: %w", err)
	}
	if out.SchemaVersion == nil || out.SearchIndexComplete == nil || out.Sources == nil {
		return fmt.Errorf("structured result lacks sources, schema_version or search_index_complete: %s", b)
	}
	rep.SchemaVersion = *out.SchemaVersion
	rep.SearchIndexComplete = *out.SearchIndexComplete
	rep.Accounts = len(out.Sources)
	for _, s := range out.Sources {
		if s.SourceID == 0 || s.Platform == "" || s.SyncScopeMode == "" {
			return fmt.Errorf("structured result: incomplete source %s", b)
		}
		rep.Chats += s.Chats
		rep.Messages += s.Messages
	}
	if rep.SchemaVersion <= 0 {
		return fmt.Errorf("schema_version %d", rep.SchemaVersion)
	}
	return nil
}

func (app *App) printMCPTest(rep *mcpTestReport) {
	w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "chatvault MCP self-test")
	vaultLine := rep.Vault
	if rep.Demo {
		vaultLine += " (temporary demo vault, made-up data, removed after the test)"
	}
	fmt.Fprintf(w, "  vault\t%s\n", vaultLine)
	if rep.Binary != "" {
		fmt.Fprintf(w, "  binary\t%s\n", rep.Binary)
	}
	if rep.Server != "" {
		fmt.Fprintf(w, "  server\t%s %s\n", rep.Server, rep.ServerVersion)
	}
	if rep.SchemaVersion > 0 {
		idx := "complete"
		if !rep.SearchIndexComplete {
			idx = "incomplete (search works, more slowly; `chatvault search` completes it)"
		}
		fmt.Fprintf(w, "  schema\tv%d\n", rep.SchemaVersion)
		fmt.Fprintf(w, "  content\t%d accounts, %d chats, %d messages\n", rep.Accounts, rep.Chats, rep.Messages)
		fmt.Fprintf(w, "  search index\t%s\n", idx)
	}
	fmt.Fprintln(w)
	for _, c := range rep.Checks {
		mark := "ok"
		if !c.OK {
			mark = "FAIL"
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\n", mark, c.Name, c.Detail)
	}
	w.Flush()
	if n := rep.failed(); n == 0 {
		fmt.Fprintf(app.Out, "\nAll %d checks passed. Add the output of `chatvault mcp config --client <agent>` to your agent's MCP settings.\n", len(rep.Checks))
	} else {
		fmt.Fprintf(app.Out, "\n%d of %d checks failed.\n", n, len(rep.Checks))
	}
}
