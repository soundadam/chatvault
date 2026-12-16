# chatvault guide

chatvault keeps the user's WeChat and QQ messages in one append-only SQLite
vault. This server only reads it: nothing you call can change, delete or
re-sync anything. It is the user's private correspondence: quote only what the
question needs.

## Workflow

1. **Who** — when a person is named, call `find_contacts` with the name (or
   part of it). Check `name`, `alias`, `remark`, `nickname`, `platform_id`,
   `tags`, `note` and `shared_groups` to be sure it is the right person; one
   person may appear under several usernames or accounts (`also_as`), or only
   as a speaker in groups (`kind: member`). If several people fit, say so and
   ask, or check each. People rename themselves: the query also matches
   remarks and nicknames a contact had before, listed (newest first) in
   `former_names`. A contact found only that way has `matched_fields:
   ["former_names"]` and comes after the matches on current names, so a name
   the user remembers from before still finds the person (`sender_name` in
   messages is always the current name).
2. **Where** — `search_messages` finds anchor messages: every term must occur
   (substring, case-insensitive; Chinese works with short terms too). Narrow
   with `sender` (a username from step 1, or `me`), `chat`, `source_id`,
   `since`/`until`, `msg_kinds`, `role` (image, video, file, voice) or
   `has_media`. Results are newest first. A message of kind `mixed` holds
   several media (e.g. QQ text + images + a file); `data.elements` lists its
   parts and it can have several attachments.
3. **Context** — `get_messages` with `around_message_id` (and `before`/`after`)
   reads the conversation around an anchor. For a period use `month`
   (YYYY-MM) or `since`/`until`; with none, it returns the latest messages.
   Follow `has_earlier`/`has_later`/`next_offset` only as far as needed.
4. **Files** — a message's `attachments` list ids; `get_attachment` describes
   one and, if it is archived in the vault, gives `local_path`. With
   `include_content: true` it also returns the content of up to 3 files per
   call: png/jpeg/gif/webp images up to 2 MiB as image content, and small
   UTF-8 text files (`.txt`, `.md`, `.csv`, `.json`, `.log`, `.yml`, `.yaml`;
   up to 64 KiB) as `text_preview`. Other or larger files are not read;
   `content_note` says why, and `local_path` still points at the file.

`list_chats` browses conversations (filter by kind, folder, name);
`list_sources` lists the imported accounts. To find the busiest chats of a
period, call `list_chats` with `since`/`until` (only chats with messages in
it are listed, each with `period_messages`) and `sort: "messages"` (most
messages first; the default `sort` is `last_active`).

## Sync scope: curated view and cold archive

The user curates which chats belong to the active context (`chatvault`
Sources → scope). `list_sources` reports each account's `sync_scope_mode`
(`all`: every chat but excluded ones; `selected`: only chats the user
included), `kind_policies` (a per-kind override such as `direct: all`,
`group: selected`; absent when every kind follows the account's mode),
`active_chats` (in the curated active context), `cold_archive_chats`
(archived chats now out of scope), `excluded_chats` and `pending_backfill`
(in-scope chats whose older messages the next full sync still has to store).
A chat is in scope when the user included it; else not when the user
excluded it; else when its kind's policy (or the account's mode) is `all`.

**Default retrieval covers only the curated active context.** `list_chats`,
`find_contacts` and `search_messages` leave the cold archive out unless you
pass `include_out_of_scope: true`; do that only when the user asks about the
past or about a chat outside the active context. `list_chats` with
`out_of_scope_only: true` lists only the cold archive. `find_contacts`
reports `in_scope` per person or chat (with `include_out_of_scope: true`,
false means they appear only in the cold archive). `search_messages` on an
explicit cold-archive `chat` returns nothing and says so in `note`.
`get_messages` reads any chat, cold ones too.

Every chat from `list_chats` has `in_scope`. The vault is append-only, so a
chat out of scope keeps what was archived before, but nothing newer. **If a
chat has `in_scope: false` (or a tool's `note` says it is excluded from sync
scope or in the cold archive), tell the user its archive may be
incomplete.**

## Keeping output small

- Every list is paged: `limit` (max 100) and `offset`; `has_more` and
  `next_offset` say whether there is more.
- Message text is cut to `max_chars` (default 500, max 4000) and then marked
  `truncated: true`; ask again with a larger `max_chars` only for messages you
  need in full.
- Prefer several narrow searches to one broad one; never page through a whole
  chat to answer a question.

## Citing

Cite each message you rely on as platform, chat name, local time and sender,
for example: `WeChat · 项目群 · 2026-03-10 09:12 · 张三: …`. A message with
`recalled: true` was recalled (unsent) by its sender; the vault kept it. Mark
it `[recalled]` whenever you quote or rely on it. `self: true` means the user
sent it.

## Conventions

- Times in results are local ISO 8601 (`time`) and unix seconds (`ts`).
  Arguments take ISO 8601 (`2026-03-10`, `2026-03-10T09:00`,
  `2026-03-10T09:00:00+08:00`, `2026-03`) or unix seconds. `since` is
  inclusive, `until` exclusive; a date-only `until` includes that whole day.
- Chat kinds: `direct`, `group`, `official` (official accounts), `openim`,
  `other`. Message kinds include `text`, `image`, `voice`, `video`, `file`,
  `link`, `quote`, `sticker`, `forward`, `system` and `mixed` (one message
  with several media, e.g. QQ text + images + a file; see `data.elements`).
- `chat` arguments accept the chat's username or its exact display name or
  alias; an ambiguous name returns the candidates — pass `source_id` and the
  username.
- Hidden chats (hidden by the user) are left out unless `include_hidden` is
  true. Set it only when the user asks about such a chat.

## Read-only SQL views

For questions the tools cannot answer, the vault has stable read-only views
(open `vault.sqlite` read-only, e.g. `sqlite3 'file:vault.sqlite?mode=ro'`):

- `v_sources(id, platform, account, self, chat_count, message_count, last_run_at)`
- `v_chats(source_id, platform, account, chat, kind, display_name, alias,
  contact_name, folder, hidden, tags, note, message_count, first_time, last_time)`
- `v_messages(id, source_id, platform, account, chat, chat_kind, time, sender,
  sender_name, kind, text, data, recalled)`
- `v_attachments(id, message_id, source_id, platform, account, chat, role,
  variant, status, filename, ext, size, rel_path, sha256)`
- `v_chat_scope(source_id, platform, account, chat, kind, mode, mark,
  in_scope, message_count, seen, skipped, last_time, kind_mode)` — each
  chat's sync scope: `mode` is the account's (`all` or `selected`),
  `kind_mode` its kind's override (`all`, `selected` or empty), `mark` the
  chat's (`include`, `exclude` or empty), `in_scope` 0 means it is in the
  cold archive and later syncs leave it out, `skipped` 1 means an earlier
  sync left messages of it out.

Former names have no view; `find_contacts` returns them as `former_names`.

## Setup (for the user)

If the user asks how to connect another agent or check the setup:
`chatvault mcp config --client <agent>` prints the settings entry
(`generic`, `claude-desktop`, `claude-code`, `cursor`, `codex`,
`antigravity`; add `--demo` for the demo vault), `chatvault mcp test`
checks the server end to end (`--json` for JSON), and
`chatvault mcp --demo` serves a temporary demo vault with made-up data.

Times are unix seconds. Never write to the vault, and never read the
`sources/` directory (it holds account keys and raw platform data).
