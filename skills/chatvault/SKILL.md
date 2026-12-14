---
name: chatvault
description: Look up people, search and read the user's archived WeChat and QQ messages, and find files shared in chats, through chatvault's read-only MCP server (or its read-only v_* SQL views). Use when the user asks what someone said, when something was decided, who a contact is, or where a file from a chat went.
---

# chatvault

chatvault keeps the user's WeChat and QQ messages in one local SQLite vault
(`~/Documents/ChatVault` unless `--vault` or `$CHATVAULT_HOME` says otherwise).
Read it through the `chatvault` MCP server; it is strictly read-only.

## Setup

If no `chatvault` MCP tools are available, the user can add the server:

```sh
chatvault mcp config            # prints the "mcpServers" JSON entry
claude mcp add chatvault -- chatvault mcp --vault ~/Documents/ChatVault
```

## Workflow

1. **Who / which chat:** `find_contacts` (people) or `list_chats` (chats,
   groups). Use the returned `source_id` and username to disambiguate.
2. **Find:** `search_messages` with 1-3 short keywords, narrowed by `chat`,
   `sender`, `since`/`until`, `role` (file, image, ...). Try synonyms and both
   Chinese and English spellings if the first query finds nothing.
3. **Read:** `get_messages` with `around_message_id` for context, `month` or
   `since`/`until` for a period, or the latest messages. Page with
   `next_offset` only while it adds something.
4. **Files:** `get_attachment`; only `status: stored` attachments have a
   `local_path`, inside the vault's `media/`.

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

## SQL, if MCP is unavailable

Open `<vault>/vault.sqlite` **read-only** (e.g. `sqlite3 -readonly`) and query
only the stable views `v_sources`, `v_chats`, `v_messages` and
`v_attachments`. Never write to the database, and never read the vault's
`sources/` directory or anything outside the vault: those hold credentials and
private source state.
