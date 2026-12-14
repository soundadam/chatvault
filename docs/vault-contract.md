# Plaintext Vault Contract

`vault.sqlite` is an **unencrypted standard SQLite 3 database** (WAL mode) that
acts as the single source of truth for all imported messaging accounts across
platforms (`wechat`, `qq`, ...). Encryption is applied only when copying
backups to external destinations (`chatvault backup add --recipients-file ...`).

## Core Guarantees

1. **Single writer, append-only Layer 1**: Only `chatvault` writes to
   `vault.sqlite`. Imported raw data (`sources`, `runs`, `messages`,
   `revisions`, `contacts`, `contact_history`, `attachments`) is never deleted
   or overwritten. Narrowing the sync scope (`chatvault scope`) only stops
   new messages of a chat from being stored; it never removes old ones.
2. **Physical read-only access for readers**: Internal readers such as
   `chatvault mcp` open the vault through `vault.OpenReadOnly`, which uses
   `file:<path>?mode=ro&_pragma=query_only(1)`. External scripts, DuckDB, and
   BI tools should connect with the same read-only URI parameters so they can
   never mutate or lock out `chatvault sync`.
3. **Forward-only schema versioning**: `PRAGMA user_version` advances strictly
   monotonically. A newer vault is refused by an older binary rather than
   partially mutated.
4. **Derived layers and caches are optional and rebuildable**: Exports
   (Markdown/JSONL) and preview caches (`cache/`) are opt-in derived outputs.
   Deleting them never affects `vault.sqlite` or `media/`.

## Stable Read-Only SQL Views (Contract v1)

External tools and read-only integrations should query the `v_*` views rather
than internal base tables. Columns in these views are additive-only:

- **`v_sources`**: `id, platform, account, self, chat_count, message_count, last_run_at`
- **`v_chats`**: `source_id, platform, account, chat, kind, display_name, alias, contact_name, folder, hidden, tags, note, message_count, first_time, last_time`
- **`v_messages`**: `id, source_id, platform, account, chat, chat_kind, time, sender, sender_name, kind, text, data, recalled`
- **`v_attachments`**: `id, message_id, source_id, platform, account, chat, role, variant, status, filename, ext, size, rel_path, sha256`
- **`v_chat_scope`** (schema v8): `source_id, platform, account, chat, kind, mode, mark, in_scope, message_count, seen, skipped, last_time`.
  One row per chat a source knows from its messages, its chat list
  (`sync --catalog`) or a scope mark. `mode` is the source's sync scope
  (`all` or `selected`), `mark` is `include`, `exclude` or empty, and
  `in_scope` is 1 when `sync` stores the chat's new messages. An
  out-of-scope chat can still have `message_count > 0`, because excluding
  never deletes what the vault has (see
  [Selective sync](data-model.md#selective-sync)). `skipped` is 1 while
  messages left out by the scope await a backfill.

Read-only readers inside chatvault, such as `chatvault mcp`, use the query
methods on `*vault.Vault`
(`ListChats`, `FindChats`, `MessageByID`, `MessagesAround`,
`MessagesInPeriod`, `LatestMessages`, `RecalledMessages`,
`AttachmentsForMessages`, `AttachmentDetails`, `UserVersion`) instead of
writing SQL; they read the views above, so they work on a vault opened with
`OpenReadOnly`. `chatvault mcp` holds no SQL of its own.

A contact's **former names** (earlier remarks and nicknames, newest first,
without the current ones) have no view, since adding one would take a schema
migration. `Vault.FormerNames` (one contact) and `Vault.NameHistory` (all)
derive them read-only from `contact_history`: WeChat's `remark` and
`nick_name`, QQ's `remark` and `nick`, and a QQ group's `name`. The MCP
`find_contacts` tool searches and returns them as `former_names`.

Secrets (`keys.json`, database page keys) are **never** stored in
`vault.sqlite`; they live strictly inside `sources/<platform>/<account>/` with
`0600` permissions.
