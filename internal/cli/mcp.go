package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	vaultmcp "github.com/soundadam/chatvault/internal/mcp"
	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newMCPCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the vault read-only to AI agents over MCP (stdio)",
		Long: `mcp runs a Model Context Protocol server on stdin/stdout, for an agent
(Claude Code, Claude Desktop, Cursor, ...) to look people up, search and read
messages and find archived files.

It opens the vault read-only: it never writes, never syncs, and reads nothing
but vault.sqlite and the archived files in media/. Hidden chats stay out of
results unless the agent asks for them by name.

Agents start it themselves: add the output of ` + "`chatvault mcp config`" + ` to the
agent's MCP settings.`,
		Example: `  # the JSON to add to an agent's MCP servers
  chatvault mcp config

  # Claude Code
  claude mcp add chatvault -- chatvault mcp --vault ~/Documents/ChatVault`,
		GroupID: groupBrowse,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.serveMCP(cmd.Context())
		},
	}
	cmd.AddCommand(app.newMCPConfigCommand())
	return cmd
}

// serveMCP serves until the client disconnects or ctx ends. stdout carries
// only JSON-RPC; diagnostics go to stderr.
func (app *App) serveMCP(ctx context.Context) error {
	srv, err := vaultmcp.Open(app.VaultDir, vaultmcp.Options{
		Version: app.Identity.Version,
		Logger:  slog.New(slog.NewTextHandler(app.Err, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	if err != nil {
		return err
	}
	defer srv.Close()
	var t sdk.Transport
	if app.In == os.Stdin && app.Out == os.Stdout {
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

func (app *App) newMCPConfigCommand() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print the MCP server entry to add to an agent's settings",
		Long: `config prints a standard "mcpServers" JSON entry that starts this chatvault
binary as a read-only MCP server on this vault. Merge it into the agent's MCP
settings (Claude Desktop: claude_desktop_config.json; Cursor: .cursor/mcp.json;
Claude Code: .mcp.json).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			dir, err := filepath.Abs(app.VaultDir)
			if err != nil {
				return err
			}
			cfg := map[string]any{"mcpServers": map[string]any{
				name: map[string]any{"command": exe, "args": []string{"mcp", "--vault", dir}},
			}}
			b, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(app.Out, string(b)); err != nil {
				return err
			}
			if !vault.Exists(dir) {
				fmt.Fprintf(app.Err, "note: %s has no vault yet; run `chatvault sync` first\n", dir)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "chatvault", "the server's name in the agent's settings")
	return cmd
}
