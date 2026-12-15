// Package mcp is chatvault's read-only Model Context Protocol server: it lets
// an agent look people up, search and read messages and find archived files
// in the vault, and nothing else.
//
// It opens the vault only through vault.OpenReadOnly (SQLite mode=ro and
// query_only), reads vault.sqlite and, for get_attachment, stats files under
// <vault>/media/ (and, with include_content, reads small images and text
// files there). It never writes, and never looks at sources/ or anything
// outside the vault directory.
package mcp

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/soundadam/chatvault/internal/vault"
)

// Instructions are sent to every client on initialize: the short version of
// chatvault://guide.
const Instructions = `chatvault: read-only access to the user's personal WeChat/QQ message archive (an append-only SQLite vault). Nothing here can change the vault.

How to look things up:
1. A person is named → call find_contacts first. Confirm who it is (source_id + username), their aliases/remark/nickname (and former_names: it also finds people by a name they used before), tags and the groups they speak in; one person can have a different username per account or platform, or appear only as a group member.
2. Call search_messages to find anchor messages (terms are AND-ed substrings; narrow with source_id, chat, sender, since/until, msg_kinds, role).
3. Call get_messages with around_message_id (+before/after) for the context of an anchor, or month / since+until for a period. Never page through whole chats.

Keep output small: use small limits (defaults are low, the maximum is 100), page with offset, raise max_chars only when a message was cut (truncated: true).
When you answer, cite each message you rely on with platform, chat name, local time and sender, and mark recalled messages [recalled] (the vault keeps messages their sender later recalled).
Times are ISO 8601 (2026-03-10, 2026-03-10T09:00:00+08:00) or unix seconds; a date-only until includes that day.
Hidden chats are left out unless include_hidden is true. get_attachment gives a local file path only for files stored inside the vault's media directory; include_content: true also returns small images and text files themselves.
Curated scope: the user curates which chats are in the active context (list_sources: sync_scope_mode, kind_policies, active_chats, cold_archive_chats); chats out of scope stay in the vault as a cold archive. list_chats, find_contacts and search_messages cover only the curated active context by default; pass include_out_of_scope: true only when the user asks about the past or a chat outside it. get_messages reads any chat. If a chat has in_scope: false (or a tool's note says it is excluded from sync scope or in the cold archive), tell the user its archive may be incomplete: only messages archived while it was in scope are there.
To find the busiest chats of a period, call list_chats with since/until and sort: "messages" (period_messages counts them).
Read chatvault://guide for details and the read-only SQL views.`

// Options configure a Server.
type Options struct {
	Version string       // reported to clients; "" is "dev"
	Logger  *slog.Logger // diagnostics; nil discards them. Never stdout: that is the protocol stream.
}

// Server is an MCP server over one vault, opened read-only.
type Server struct {
	v        *vault.Vault
	mediaDir string // <vault>/media, lexically
	srv      *sdk.Server
}

// Open opens the vault in dir read-only and builds the server.
func Open(dir string, opts Options) (*Server, error) {
	v, err := vault.OpenReadOnly(dir)
	if err != nil {
		return nil, err
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	s := &Server{v: v, mediaDir: filepath.Join(v.Dir, "media")}
	s.srv = sdk.NewServer(&sdk.Implementation{
		Name:    "chatvault",
		Title:   "chatvault (read-only message vault)",
		Version: opts.Version,
	}, &sdk.ServerOptions{
		Instructions: Instructions,
		Logger:       opts.Logger,
		// No logging capability: diagnostics go to the logger (stderr).
		Capabilities: &sdk.ServerCapabilities{},
	})
	s.addTools()
	s.addResources()
	s.addPrompts()
	return s, nil
}

// MCP is the underlying SDK server, for connecting transports.
func (s *Server) MCP() *sdk.Server { return s.srv }

// Run serves one session over t until the client goes away or ctx ends.
func (s *Server) Run(ctx context.Context, t sdk.Transport) error { return s.srv.Run(ctx, t) }

// Close closes the vault.
func (s *Server) Close() error { return s.v.Close() }

// readOnly marks a tool as one that only reads, from a closed world.
var readOnly = &sdk.ToolAnnotations{
	ReadOnlyHint:    true,
	IdempotentHint:  true,
	DestructiveHint: ptr(false),
	OpenWorldHint:   ptr(false),
}

func (s *Server) addTools() {
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "list_sources",
		Title: "List accounts",
		Description: "Lists the imported accounts (sources): platform, account, the account's own username, chat and message counts, the last sync and the sync scope " +
			"(sync_scope_mode all/selected, kind_policies per chat kind, excluded_chats, pending_backfill) with the curation summary: active_chats in the curated active context, cold_archive_chats kept but out of scope. " +
			"source_id from here narrows the other tools.",
		Annotations: readOnly,
	}, s.listSources)
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "find_contacts",
		Title: "Find people and chats",
		Description: "Finds people, groups and group-only speakers by alias, remark, nickname, contact name, WeChat/QQ ID, username, tag, note, " +
			"or a remark/nickname they had before (matched_fields: former_names; such matches come last). " +
			"Returns their identity (source_id + username, every name field, former_names), activity and the group chats they speak in (shared groups). " +
			"Call it first whenever a person is named, to confirm who is meant before searching. " +
			"Covers the curated active context by default; include_out_of_scope: true also finds people only in the cold archive (in_scope says which). Default limit 20, max 100.",
		Annotations: readOnly,
	}, s.findContacts)
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "list_chats",
		Title: "List chats",
		Description: "Lists chats (conversations), most recently active first, with names, kind, folder, tags, note, message counts, time span and sync scope (in_scope: false means the archive may be incomplete). " +
			"Only chats in the curated active context by default: include_out_of_scope: true adds the cold archive, out_of_scope_only: true lists only it. " +
			"Filter by platform, account, kind, folder or a name query. since/until keep chats with messages in that period and add period_messages; " +
			"sort: \"messages\" lists the most active first (within the period when given). Default limit 30, max 100.",
		Annotations: readOnly,
	}, s.listChats)
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "search_messages",
		Title: "Search messages",
		Description: "Full-text search over message text and attachment filenames, newest first. Every term must occur (substring, case-insensitive). " +
			"Filter by source, chat, sender (username, alias, contact name or \"me\"), chat/message kinds, attachment role and time. " +
			"Searches the curated active context by default; include_out_of_scope: true also searches the cold archive. " +
			"Returns anchor messages: use get_messages with around_message_id to read their context. Default limit 20, max 100; text cut to max_chars.",
		Annotations: readOnly,
	}, s.searchMessages)
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "get_messages",
		Title: "Read messages",
		Description: "Reads a window of one chat in time order: around_message_id with before/after messages, a month (YYYY-MM), or since/until; with none of them, the latest messages. " +
			"Names senders, marks recalled messages and summarises attachments. Reads cold-archive chats too (in_scope: false, with a note). At most 100 messages per call; text cut to max_chars.",
		Annotations: readOnly,
	}, s.getMessages)
	sdk.AddTool(s.srv, &sdk.Tool{
		Name:  "get_attachment",
		Title: "Attachment details",
		Description: "Describes a message's attachments (by attachment_id, or message_id and optionally role): role, status, filename, size, sha256. " +
			"For a stored file inside the vault's media directory it also gives local_path, the absolute path of the file; otherwise path_note says why not. " +
			"include_content: true also returns up to 3 files' content: png/jpeg/gif/webp images up to 2 MiB as image content, small UTF-8 text files (txt, md, csv, json, log, yml) as text_preview; content_note says why not.",
		Annotations: readOnly,
	}, s.getAttachment)
}
