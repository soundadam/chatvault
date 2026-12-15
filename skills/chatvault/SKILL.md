---
name: chatvault
description: Look up people, search and read the user's archived WeChat and QQ messages, and find files shared in chats, through chatvault's read-only MCP server (or its read-only v_* SQL views). Use when the user asks what someone said, when something was decided, who a contact is, or where a file from a chat went.
---

# chatvault

chatvault keeps the user's WeChat and QQ messages in one local SQLite vault
(`~/Documents/ChatVault` unless `--vault` or `$CHATVAULT_HOME` says otherwise).
Read it through the `chatvault` MCP server; it is strictly read-only.

## Setup

If no `chatvault` MCP tools are available, the user can add the server.
`chatvault mcp config --client <agent>` prints the entry in the form each
agent expects (`generic`, `claude-desktop`, `claude-code`, `cursor`, `codex`,
`antigravity`) and says on stderr where it goes; it uses a stable binary path
such as `/opt/homebrew/bin/chatvault` when one exists, so upgrades don't break
it.

```sh
chatvault mcp config --client claude-code   # prints the `claude mcp add ...` command
chatvault mcp test                          # checks the server end to end (--json for JSON)
chatvault mcp --demo                        # serves a temporary made-up demo vault
chatvault mcp config --client cursor --demo # an entry for the demo vault
```

`--demo` (with `--demo-lang en|zh`) needs no real data: try the tools on it
before the user sets up their own vault.

## Workflow

1. **Who / which chat:** `find_contacts` (people) or `list_chats` (chats,
   groups). Use the returned `source_id` and username to disambiguate. For
   "who did I talk to most" use `list_chats` with `since`/`until` (adds
   `period_messages`) and `sort: "messages"`.
2. **Find:** `search_messages` with 1-3 short keywords, narrowed by `chat`,
   `sender`, `since`/`until`, `role` (file, image, ...). Try synonyms and both
   Chinese and English spellings if the first query finds nothing. Message
   kinds include `text`, `image`, `voice`, `video`, `file`, `link`, `quote`,
   `sticker`, `forward`, `system` and `mixed` (one message with several media,
   e.g. QQ text + images + a file).
3. **Read:** `get_messages` with `around_message_id` for context, `month` or
   `since`/`until` for a period, or the latest messages. Page with
   `next_offset` only while it adds something.
4. **Files:** `get_attachment`; only `status: stored` attachments have a
   `local_path`, inside the vault's `media/`. `include_content: true` also
   returns up to 3 files per call: png/jpeg/gif/webp images up to 2 MiB as
   image content, small UTF-8 text files (up to 64 KiB) as `text_preview`;
   `content_note` says why a file was not returned.

The `chatvault://guide` resource has the full guide; `chatvault://overview`
summarizes what is in the vault. The prompts `summarize_chat`,
`find_decision`, `person_brief` and `find_files` package common tasks.

## Rules

- Keep output small: small `limit`s, narrow time ranges; don't dump whole chats.
- Cite every message you rely on as platform · chat · local time · sender.
- Mark recalled messages **[recalled]**: the vault keeps them although the
  sender took them back.
- Hidden chats stay out of results unless the user asks for them by name
  (`include_hidden`).
- Sync scope: the user can exclude chats from later syncs (`list_sources`:
  `sync_scope_mode`, `excluded_chats`). If a chat has `in_scope: false`, or a
  tool's `note` says it is excluded from sync scope, tell the user its archive
  may be incomplete instead of concluding nobody discussed something.

## SQL, if MCP is unavailable

Open `<vault>/vault.sqlite` **read-only** (e.g. `sqlite3 -readonly`) and query
only the stable views `v_sources`, `v_chats`, `v_messages`, `v_attachments`
and `v_chat_scope` (each chat's sync scope: `in_scope` 0 means later syncs
leave it out). Never write to the database, and never read the vault's
`sources/` directory or anything outside the vault: those hold credentials and
private source state.
