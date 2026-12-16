---
title: "Vault contract"
description: "The stable, read-only contract of vault.sqlite (schema v9): guarantees, the v_* SQL views including v_chat_scope, the doctor contract, and what MCP exposes."
---

# Plaintext Vault Contract

`vault.sqlite` is an **unencrypted standard SQLite 3 database** (WAL mode,
schema version 9 at the time of writing) that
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
   partially mutated. Before an existing vault is upgraded, a consistent
   snapshot is written to `<vault>/.migrations/` (the 3 newest are kept); if
   that fails, the upgrade does not happen.
4. **Derived layers and caches are optional and rebuildable**: Exports
   (Markdown/JSONL) and preview caches (`cache/`) are opt-in derived outputs.
   Deleting them never affects `vault.sqlite` or `media/`.
5. **Keep the live vault local**: the vault directory must not live in a
   cloud-sync folder (iCloud Drive, `Library/CloudStorage`, Dropbox,
   OneDrive, Google Drive, Nutstore, Syncthing). Syncing a live SQLite
   database and its WAL can corrupt it; `chatvault backup` writes finished,
   checksummed copies that are safe to sync.

## Stable Read-Only SQL Views (Contract v1)

External tools and read-only integrations should query the `v_*` views rather
than internal base tables. Columns in these views are additive-only:

- **`v_sources`**: `id, platform, account, self, chat_count, message_count, last_run_at`
- **`v_chats`**: `source_id, platform, account, chat, kind, display_name, alias, contact_name, folder, hidden, tags, note, message_count, first_time, last_time`
- **`v_messages`**: `id, source_id, platform, account, chat, chat_kind, time, sender, sender_name, kind, text, data, recalled`
- **`v_attachments`**: `id, message_id, source_id, platform, account, chat, role, variant, status, filename, ext, size, rel_path, sha256`
- **`v_chat_scope`** (schema v8; `kind_mode` added in v9): `source_id, platform, account, chat, kind, mode, mark, in_scope, message_count, seen, skipped, last_time, kind_mode`.
  One row per chat a source knows from its messages, its chat list
  (`sync --catalog`) or a scope mark. `mode` is the source's sync scope
  (`all` or `selected`), `kind_mode` is the mode of the chat kind's track
  (`all`, `selected`, or empty when the kind follows `mode`), `mark` is
  `include`, `exclude` or empty, and `in_scope` is 1 when `sync` stores the
  chat's new messages: an `exclude` mark gives 0, an `include` mark 1,
  otherwise `kind_mode`, else `mode`, decides. The chats with `in_scope = 1`
  are the curated set. An
  out-of-scope chat can still have `message_count > 0`, because excluding
  never deletes what the vault has (see
  [Selective sync](data-model.md#selective-sync)). `skipped` is 1 while
  messages left out by the scope await a backfill.

Read-only readers inside chatvault, such as `chatvault mcp`, use the query
methods on `*vault.Vault`
(`ListChats`, `FindChats`, `MessageByID`, `MessagesAround`,
`MessagesInPeriod`, `LatestMessages`, `RecalledMessages`,
`AttachmentsForMessages`, `AttachmentDetails`, `UserVersion`, and the
read-only scope queries over `v_chat_scope`) instead of writing SQL; they
read the views above, so they work on a vault opened with `OpenReadOnly`.
`chatvault mcp` holds no SQL of its own.

A typical read-only connection from another tool:

```bash
sqlite3 'file:/Users/me/Documents/ChatVault/vault.sqlite?mode=ro' \
  "SELECT platform, account, chat_count, message_count FROM v_sources;"
```

## Sync scope (`v_chat_scope`)

Selective sync never deletes, so a reader cannot tell from `v_messages`
alone whether a chat's history is complete. Join on `v_chat_scope`:

- `in_scope = 0 AND message_count > 0`: the chat is excluded (or not
  included where its track or source is `selected`); its older messages are
  kept (the cold archive, `out·kept`), but new ones are not being archived.
- `skipped = 1`: messages were left out while the chat was out of scope and
  wait for a backfill on the next sync.

Any reader that answers questions about "everything said in a chat" must
treat such chats as possibly incomplete and say so.

## MCP surface

`chatvault mcp` exposes the contract to AI clients over stdio:

- tools `list_sources`, `find_contacts`, `list_chats`, `search_messages`,
  `get_messages`, `get_attachment`; resources `chatvault://overview`,
  `chatvault://sources`, `chatvault://guide`; prompts `summarize_chat`,
  `find_decision`, `person_brief`, `find_files`.
- **Scope awareness**: `list_sources` reports `sync_scope_mode`,
  `kind_policies`, `active_chats`, `cold_archive_chats`, `excluded_chats`
  and `pending_backfill` per source. `list_chats`, `find_contacts` and
  `search_messages` cover only the curated set (`in_scope = 1`) unless
  called with `include_out_of_scope: true` (`list_chats` also takes
  `out_of_scope_only`), and report `in_scope` per chat or person;
  `list_chats` accepts `since` / `until` / `sort`. `search_messages` adds a
  note when a named chat is in the cold archive or when an empty result may
  be hiding one; `get_messages` reads any chat. The overview resource warns
  when any source has out-of-scope chats.
- **`include_content`**: `get_attachment` returns only paths and metadata by
  default. With `include_content: true` it embeds images (PNG, JPEG, GIF,
  WebP, detected by content, at most 2 MiB) as MCP image content and small
  UTF-8 text files (at most 64 KiB, no NUL bytes) as text, capped at 4 MiB
  per call. Other files are not read and get a `content_note`. Only files
  inside `<vault>/media/` that pass the symlink and containment checks are
  ever opened.
- The server opens the vault with `OpenReadOnly`, never reads `sources/`,
  and has no network listener.

## Doctor contract

`chatvault doctor` is the supported way to check a vault against this
contract:

- Without a repair flag it is **read-only**: it never writes the database
  and never deletes a file (orphan media are reported, not removed).
- It checks the location (cloud-sync folders), `quick_check` (or
  `integrity_check` with `--deep`), `foreign_key_check`, that `user_version`
  matches the binary and that all five `v_*` views query cleanly, layer 2
  consistency with layer 1, stored media (with SHA-256 under
  `--verify-media`), WAL size, snapshots and backup targets. Results are
  `ok`, `warn` or `FAIL`; `--json` emits them as structured data.
- `--redact` output never contains paths with user names, account IDs,
  chat or contact names, message content or key material.
- `--rebuild-derived` snapshots first and rewrites only layer 2.
  `--salvage <dest>` writes only into a new, empty destination.
- `chatvault merge <from>` likewise snapshots first, opens `<from>`
  read-only, and only adds rows and files the vault lacks.

See [data-model.md](data-model.md#doctor-and-merge-invariants) for the
exact rules.

A contact's **former names** (earlier remarks and nicknames, newest first,
without the current ones) have no view, since adding one would take a schema
migration. `Vault.FormerNames` (one contact) and `Vault.NameHistory` (all)
derive them read-only from `contact_history`: WeChat's `remark` and
`nick_name`, QQ's `remark` and `nick`, and a QQ group's `name`. The MCP
`find_contacts` tool searches and returns them as `former_names`.

Secrets (`keys.json`, database page keys) are **never** stored in
`vault.sqlite`; they live strictly inside `sources/<platform>/<account>/` with
`0600` permissions.
