---
title: "Data model"
description: "How vault.sqlite (schema v9) is laid out in three layers, how messages, search, media, selective sync, exports and backups work, and the invariants doctor and merge keep."
---

# Data model

The vault is one SQLite file, `vault.sqlite`, at **schema version 9**
(`PRAGMA user_version`), in three layers. Each layer has one writer, so any
layer above the first can be thrown away and rebuilt.

| layer | tables | written by | may be rebuilt |
|---|---|---|---|
| 1 imported | `sources`, `runs`, `messages`, `revisions`, `contacts`, `contact_history`, `attachments` | `sync` (merge, media), `merge` | never: only added to |
| 2 derived | `chats`, `parsed`, `messages_fts`, `search_state`, `chat_catalog` | `sync` (merge, parse, media), `doctor --rebuild-derived`, `merge` | yes, from layer 1 (`chat_catalog`: see [Selective sync](#selective-sync)) |
| 3 user | `chat_prefs`, `exports`, `export_files`, `backups`, `ui_prefs`, `sync_scope`, `sync_scope_kinds`, `sync_scope_chats` | `chat set`/`hide`/`unhide`, `contacts set`, `alias import`, `export add`, `backup add`, `scope`, the TUI's saved views and Curate tab, export and backup runs | no |

The tables and their columns are commented in
[internal/vault/schema.go](https://github.com/soundadam/chatvault/blob/main/internal/vault/schema.go).
Readers outside chatvault should use the read-only `v_*` views in
[vault-contract.md](vault-contract.md) rather than these tables.

## Messages and revisions

A message's identity is `(source_id, chat, msg_key)`. `msg_key` is
`s:<server_id>` when WeChat gave the message a server ID, else
`l:<time>:<local_type>:<first 8 bytes of sha256(content)>`.

The first form a message is seen in stays in `messages`. When a later sync
sees the same key with different type or content (a recall, an edit, a
status change) the new form goes into `revisions`, keyed by its hash, so the
same change is recorded once. Each platform's parser decides which revisions
mark a message as recalled (e.g. type 10000 on WeChat), recording `recalled = 1`
in `parsed`; the original text is still there.

Shards are merged oldest first, so the oldest form of a message wins.

`content` is kept as the platform stored it (possibly zstd on WeChat, raw
Protobuf on NTQQ). Nothing in layer 1 is interpreted, so a better parser can
always go back to the source.

## Parsing

Each platform registers its own `parse.PlatformParser` with an independent
version (`parse.PlatformVersion(platform)`), written into `parsed.parser`.
When a platform's parser version goes up, `sync` reparses only rows belonging
to that platform. A new message kind or a fix to an existing one is a parser
change, not a schema change.

`parsed.kind` is one of: `text`, `image`, `file`, `voice`, `video`, `sticker`,
`quote`, `link`, `forward`, `card`, `location`, `call`, `transfer`,
`redpacket`, `miniprogram`, `channels`, `solitaire`, `app`, `pat`, `system`,
`recall`, `mixed` and `other` (not every platform produces every kind).
`mixed` is one message carrying more than one kind of media, or media plus
text (an NTQQ message can hold text, images and a file together): `text` is
the parts joined in order, `data.elements` keeps each part's type and fields,
and its attachments keep their own roles. Readers should not assume a
`mixed` message has a single attachment; exports link every attachment, with
images shown inline in Markdown. `other` is anything the parser does not
recognise or is empty.

Read-only SQL contract views (`v_sources`, `v_chats`, `v_messages`,
`v_attachments`, `v_chat_scope`) are documented in
[docs/vault-contract.md](vault-contract.md).

## Search

`messages_fts` is a contentless FTS5 table with the `trigram` tokenizer, one
row per `parsed` row (`rowid` = `messages.id`): the message's readable text
and its attachments' filenames, space-separated. `Reparse` writes a message's
row in the same transaction as its `parsed` row, and `UpsertAttachments`
rewrites it when an attachment's filename changes, so neither layer 1 nor the
exports are touched by indexing.

A vault from before the index (schema 4) has its rows indexed by
`EnsureSearchIndex`: in batches of 2000 messages, one transaction each,
remembering how far it got in `search_state.upto`, so it can stop and resume.
`sync` runs it after parsing, `chatvault search` before searching, and the
TUI in the background at start. `search_state.complete` turns 1 once every
parsed row is in; a vault created with the index starts complete.

A search's terms are split on spaces and must all occur (AND), ignoring
case, in the text or a filename. Terms of three or more characters are
looked up in the index (`MATCH`, each term a quoted string); trigrams cannot
find a shorter term (`发票`, `合同`), so those, and every term while the
index is still being filled, are matched with `LIKE` on `parsed.text` and
`attachments.filename`. Hits come newest first; hidden chats are left out
unless asked for. The index can be dropped and rebuilt: empty `messages_fts`
and set `search_state` to `upto = 0, complete = 0`.

## Media attachments

`attachments` tracks archived media assets per `(message_id, role)` (`file`,
`video`, `thumb`, `voice`, `image`). Stored files live under
`media/<sha256[:2]>/<sha256>.<ext>` inside the vault directory, deduplicated by
SHA-256 and copied with APFS `clonefile` on macOS.

Once an attachment reaches `status = 'stored'`, later syncs never downgrade it
to `missing` even if WeChat clears its local cache. Unchanged attachment rows
keep their existing `updated_at` timestamp so incremental exports only rewrite
months that gained newly stored media.

A stored row changes only to a strictly better variant: `thumb < std < hd`
(`orig`, for files, videos and voice notes, ranks above all). `chatvault media
sync --upgrade-thumbs` offers the images archived only as a thumbnail again;
the resolver decodes only candidates better than what is stored and leaves the
row alone when none is on disk. An upgrade points the row at the new blob and
bumps `updated_at`, so the next export rewrites that month alone; the
thumbnail's blob stays in `media/`, which is never rewritten.

Voice notes are archived as WeChat stored them (SILK, raw Opus, AMR), which few
players open. An export target with `voice` set (`export add --voice m4a|mp3|wav`)
links a playable copy kept in
`cache/audio/<sha256[:2]>/<sha256 of the recording>.<format>`: derived data,
made once, safe to delete. SILK v3 decoding and `#!OPUS_RAW_V1` Ogg remuxing are
built into chatvault in pure Go (overrideable with `$CHATVAULT_SILK_DECODER`);
`wav` from SILK needs no external tools, `m4a` uses `ffmpeg` or macOS's built-in
`afconvert`, and `mp3`/Opus/AMR transcoding uses `ffmpeg`. Without required
tools the export links the recording and says so;
`chatvault export run <name> --rebuild` picks the copies up once they are
installed. JSONL keeps `path` for the recording and adds `playable_path`.

## Contacts

`chat_prefs` holds the user's settings for any username of a source: a chat,
or a person who only speaks in group chats (a group-only speaker, found as a
message sender in a group with no chat of their own). An alias set on one
names them in every export, direct and group.

| column | meaning | changes exports |
|---|---|---|
| `alias`, `folder`, `hidden` | display name, export folder, left out | yes: bumps `updated_at` |
| `tags` | normalised comma-separated list (`work,audio`): split on `,` `;` and line breaks, trimmed, repeats dropped ignoring case | no |
| `note` | free-form note | no |
| `reviewed_name`, `reviewed_at` | `contacts.name` and the time (unix seconds) when the user last set an alias or marked the contact reviewed | no |

`updated_at` is UnixNano and only moves when alias, folder or hidden change,
since exports compare it with `exports.prefs_at`; a row made only for tags,
a note or a review starts at 0. (Backups hash tags, notes and reviews into
their state instead.)

A contact has **drifted** when its upstream name moved on since it was
reviewed:

- with `reviewed_at` set: `contacts.name` differs from `reviewed_name`;
- aliased before schema 4 (alias set, `reviewed_at` NULL): `contact_history`
  shows a change of name (remark, else nickname, else WeChat ID) made by a run
  whose `runs.started_at` (unix seconds) is later than `updated_at` / 1e9.

`chatvault contacts audit` lists drifted contacts beside unaliased active
chats, names shared by several usernames of a source (alias, else contact
name, else username, compared ignoring case) and unaliased group speakers;
`contacts set --reviewed` (or setting an alias) takes a new snapshot.

A contact's **former names** are the remarks and nicknames its earlier
`contact_history` rows show (WeChat `remark`/`nick_name`, QQ `remark`/`nick`,
a QQ group's `name`), newest first, without the ones it has now.
`Vault.NameHistory` and `Vault.FormerNames` derive them on read; there is no
column or view for them. The MCP `find_contacts` tool matches and returns them
(`former_names`).

## Selective sync

Schema version 8 adds a per-source sync scope: which chats `sync` stores
messages of; schema version 9 adds a mode per chat kind (a track). The chats
in scope are the account's **curated set**. It is set with `chatvault scope`
or the TUI's Curate screen (1),
and works the same for every platform, because the vault enforces it in
`Run.Messages` rather than in the drivers.

| table | what |
|---|---|
| `sync_scope` | one row per source that has a mode: `all` (the default, also when there is no row) or `selected` |
| `sync_scope_kinds` | per-kind tracks (schema 9): one row per `(source_id, kind)` that overrides the source's mode for unmarked chats of that kind (`direct`, `group`, `openim`, `official`, `system`, `other`), `all` or `selected` |
| `sync_scope_chats` | per-chat marks, `include` or `exclude`, keyed by `(source_id, chat)` |
| `chat_catalog` | every chat a source offered the vault: kind, the most messages one run offered (`seen`), first and last time, the last run, and `skipped = 1` once some of its messages were left out |

A chat's `exclude` mark keeps it out and an `include` mark keeps it in.
Otherwise the mode of its kind's track decides, and without a track the
source's mode: `all` stores it, `selected` does not. The default (`all`, no
tracks, no marks) stores everything, as before; with no `sync_scope_kinds`
rows a vault decides exactly as schema 8 did. The presets are `pick`
(mode `selected`, no tracks: only included chats), `curated` (mode
`selected`, the `direct` track `all`) and `full` (mode `all`, no tracks);
all keep the marks. Contacts and `contact_history` are
always stored, whatever the scope. Out-of-scope messages are not written to
`messages` or `revisions`, the `chats` row is not touched, and their media is
not fetched (`PendingMedia` and `UpgradableImages` follow the scope).

The scope is keyed by `source_id`, so it can be chosen before the first
message is synced: `chatvault sync --catalog` creates the source, stores its
contacts and fills `chat_catalog` for every chat, and stores no message;
media, export and backup are skipped. `scope` then names chats by number,
username or name.

**Excluding is append-only.** Like everything in layer 1, messages already in
the vault stay when their chat goes out of scope: excluding only stops new
ones. Such chats are the **cold archive**: `scope` shows them as `out·kept`
with the number of messages kept and the Curate screen as `○ paused`. The TUI's
browsing tabs and MCP's list and search tools show only the curated set by
default and reach the cold archive on request (`V`, `include_out_of_scope`);
exports include it unless a target is `--curated`.

**Backfill.** Drivers sync incrementally per source database (a database
already read is not read again until it changes), so the messages of a chat
left out while it was out of scope would not come back by themselves. When
`Run.Messages` leaves messages out it sets `chat_catalog.skipped`. Before a
source's merge, the pipeline checks for chats that are in scope again (an
`include`, a cleared `exclude`, or the source or its track `selected` →
`all`) and still `skipped`;
if there are any, it marks every database in the source's `state.json` as
unmerged, so the merge reads the source in full once. Messages are keyed by
`(source_id, chat, msg_key)`, so nothing already there is added twice. After
the merge succeeds, `skipped` is cleared, unless an essential database could not
be opened in that run; then the backfill stays pending for the next sync. A
catalog-only sync never backfills.

`chat_catalog` is derived from what sync saw, but `skipped` cannot be
rebuilt from layer 1. If the table is lost, re-including a chat would not
backfill it until its database changes.

## View preferences

`ui_prefs` holds what the TUI should show, one row per key, with
`updated_at` in unix seconds. Saved views (`view.*`) are JSON; the `ui.*`
settings are plain text.

| key | written by | value |
|---|---|---|
| `view.chats` | `d` (save as default) in the Chats filter pills that `F` opens | a saved view (below) |
| `view.contacts` | `d` in the Contacts filter pills | a saved view (below) |
| `ui.lang` | `L` (English / Chinese) | `en` or `zh` (plain text) |
| `ui.hints` | `I` (quiet view / detailed hints) | `quiet` (the default when absent) or `detailed` (plain text) |

`--lang` and `$CHATVAULT_LANG` take precedence over `ui.lang`;
`$CHATVAULT_UI_HINTS` (`quiet` or `detailed`, case-insensitive, other values
ignored) takes precedence over `ui.hints`. A saved view looks like:

```json
{"off": ["official", "openim"], "hidden": true, "min_messages": 2}
```

`off` lists the chat kinds left out (`direct`, `group`, `official`, `openim`,
`other`, and in Contacts `member`, the group-only speakers), lowercased,
sorted, without repeats. `hidden` is present only when the user chose to show
or leave out hidden rows; when absent, Chats leaves them out and Contacts shows
them. `min_messages` drops chats with fewer messages. A missing row, or JSON
the reader cannot parse, means "show everything", so a filter can always be
undone with `a` then `d`, or by deleting the row.

A view only filters what is listed: it never writes to `chat_prefs`, so it does
not move `updated_at` there and no export is rewritten. Backups hash
`ui_prefs` into the vault's state, so saving a view makes the next run take a
new copy.

## Exports

An export target is a row in `exports`: a format, a directory and a config
(whether hidden chats are included, which chat kinds, platforms and
accounts, the layout, how attachments and voice notes are linked). Every
file a target writes is recorded in `export_files`.

With the default `tiered` layout, a chat's files are at
`<platform>/<account>/<kind>/<folder>/<chat ID>/<YYYY-MM>.<format>`: the
source's platform (`wechat`, `qq`) and account directory, the chat's kind
(`direct`, `group`, `official`, `openim`, `system` or `other`), the user's
folder pref, if any, then the chat's ID (`…@chatroom`, `wxid_…`,
`c2c_…`), which never changes, so a renamed chat or contact keeps its path.
Each element is made safe as a file name (`:` and `/` become `_`). The
`flat` layout (`export add --layout flat`, config `layout`) leaves out the
first three levels, as chatvault did before: `<folder>/<chat ID>/<YYYY-MM>.<format>`,
where the same chat ID in two sources gets ` (<source id>)` added.
`chats.json` in the target's directory maps each chat to its path, with its
platform and account.

A target saved before layouts existed has no `layout` in its config, which
is the tiered default; its files are not at their new paths, so its next
run moves them there (rewriting them, without a full rebuild) and removes
the emptied folders. Choosing another layout changes the config and so
rebuilds the target.

`platforms` limits a target to those platforms (lowercase, as in
`sources.platform`); empty is every platform. `exports.parser_versions` is a
JSON map from platform to the parser version the target's files were last
written with (`parse.Versions()`); the older `exports.parser` column keeps
WeChat's. When a platform's parser version moves, the next run rewrites
that platform's chats in the target and leaves every other platform's files
alone. A target with no recorded map (written before per-platform versions)
is taken to have been written with `{"wechat": parser}`; a platform missing
from the map is rewritten.

How a target's files link attachments is its `media_mode`:

- `relative` (the default): a relative path into `<vault>/media/` (and,
  for voice notes made playable, into `<vault>/cache/audio/`). Nothing is
  copied, but from a directory outside the vault the links leave it, which
  Obsidian refuses.
- `clone`: every linked attachment is materialised under `<dir>/_assets/`
  (an APFS clone, which costs no space and is copy-on-write, else a copy;
  never a hard link, which would let an edit reach `media/`) and linked
  there, so the directory is self-contained. `_assets/` is split by role:
  - `images/<sha256[:2]>/<sha256>.<ext>`: images and thumbnails;
  - `files/<sha256[:8]>-<name>`: files with an original name, the name
    stripped of directories, of characters file systems or Markdown readers
    treat specially and of a leading dot, cut to 150 bytes on a character
    boundary and given its extension (a file without a usable name is
    `files/<sha256[:2]>/<sha256>.<ext>`);
  - `videos/<sha256[:2]>/<sha256>.<ext>`;
  - `voice/<sha256[:2]>/<sha256>.<ext>`: voice notes and their playable
    copies;
  - `other/<sha256[:2]>/<sha256>.<ext>`: any other role.

  A clone already there with the right size is kept as is. When chats leave
  the target (hidden, filtered out) or it is rebuilt, clones nothing links any
  more are removed, recursively; only names clone mode writes are touched.
  A target whose `_assets/` still has clones from before the split
  (`_assets/<sha256[:2]>/…`, `_assets/<sha256[:8]>-<name>`) is rebuilt whole
  on its next run, which relinks everything and removes the old clones.
- `none`: no links; messages keep their `[图片]` / `[文件]` text.

An export run:

1. rebuilds everything when the target is new, its directory or config
   changed, or its `_assets/` has clones from before the split by role;
2. otherwise rewrites every month of a chat whose platform's parser version
   moved, whose prefs or unlocked contact changed since `prefs_at` /
   `run_id`, any group chat where a renamed sender spoke, or whose recorded
   files are not at its path now (so a change of layout moves them), and the
   months that gained messages, revisions, or newly stored media attachments
   since `run_id` / `media_at`. Once a contact has a user `alias` in
   `chat_prefs`, it overrides the upstream contact name in both direct and
   group chats, and later upstream renames do not trigger rewrites;
3. deletes files it no longer produces and empty folders.

Files are written to a temporary name and renamed, so a reader never sees half
a file.

`<vault>/cache/` holds only derived files (playable voice copies under
`cache/audio/<sha256[:2]>/<sha256>.<format>`), made again on demand.
`chatvault cache` shows what it holds; `chatvault cache prune` deletes
unfinished transcodes, copies of voice notes the vault no longer holds and
empty folders, and leaves files it does not recognise; `--all` empties it.
It refuses a `cache` that is a symlink and never touches `vault.sqlite` or
`media/`. After `--all`, relative-mode targets that link playable copies
need `chatvault export run --rebuild` to make them again.

## Backups

A backup target is a row in `backups`: a directory and a config (age
recipients, how many copies to keep, whether media are included and, for an
encrypted target with media, its media key), JSON in `config`. A run, after
every sync or on `chatvault backup`:

1. does nothing to `vault.sqlite` if the vault has not changed since the
   target's last copy (schema version, newest run, newest stored attachment,
   newest pref change, export and backup targets, saved views) and that copy is still
   there;
2. otherwise snapshots the vault with `VACUUM INTO`, compresses it with zstd
   and, if the target has recipients, encrypts it with age, to
   `vault-<UTC time>.sqlite.zst[.age]` beside a `.sha256` in `sha256sum`
   format, written to a temporary name and renamed;
3. removes the oldest copies past `keep`; only names it could have written
   are touched;
4. with `include_media`, writes the `media/` files the target does not have
   yet (below). This step runs even when the copy is skipped: media files are
   not part of the vault's state, and a target can lose them on its own.

A missing directory is an error, not created, so a backup never lands on the
local disk under an unmounted drive's path. `chatvault backup restore` checks
the sha256 and SQLite's `quick_check`, and any derived data can be rebuilt
from the copy.

### Media

Media files are named by their content and never change, so a target only
gains files, and each is written once: a run lists the target's directories
and reads no file it already has. Each file's sha256 is checked against its
name as it is read; a vault file that does not match is reported and not
copied. Files are written to a temporary name and renamed.

- **Plain** targets mirror the vault: `media/<xx>/<sha256>.<ext>`, with
  `media/MANIFEST.sha256` (`sha256sum` format; `cd media && shasum -a 256 -c
  MANIFEST.sha256` checks it) listing what the target is known to hold. A
  file in the manifest and on disk is trusted; one on disk but not in the
  manifest is taken if its size matches the vault's, else written again; one
  in the manifest but gone is written again.
- **Encrypted** targets keep each file as `media-age/<xx>/<tag>.age`, where
  `tag` is HMAC-SHA256 of the file's name (`<sha256>.<ext>`) under the
  target's `media_key`, made by `backup add` and kept when the target is
  changed. The names give away neither the content's hash nor its type, only
  how many files there are and roughly how big; the key is in the vault (and
  so in its copies), never on the target by itself. A run knows which files
  the target has from the listing alone, so it needs no identity. Each object
  decrypts to a line `chatvault-media/1 <sha256>.<ext>` followed by the file,
  so the objects are their own manifest: restore needs nothing else. Objects
  are never encrypted again, so after changing a target's recipients keep the
  old identity for the older objects.

`chatvault backup verify <target or dir>` reads everything: each copy
against its `.sha256`, each media file against its name, and the plain
manifest for files that have gone; encrypted media only with `--identity`.
`chatvault backup restore` puts the media beside a copy into `<to>/media`,
checking each and leaving out damaged ones; like the copy, it never
overwrites. A damaged or missing media file on a target is fixed by deleting
it: the next run writes it again.

## Safety snapshots (`.migrations/`)

Before `Open` upgrades an **existing** vault (`0 < user_version < 9`), it
writes a consistent copy of the database with `VACUUM INTO` into
`<vault>/.migrations/` (mode `0700`): first to a temporary name, then renamed
to `pre-v<from>-to-v<to>-<YYYYMMDDTHHMMSSZ>.sqlite` (with a suffix if that
name exists). Only the 3 newest `.sqlite` snapshots are kept. If the snapshot
cannot be written, the upgrade is aborted with an error and the database is
not changed. A new vault (`user_version` 0) gets no snapshot.

`doctor --rebuild-derived` and `merge` write `pre-rebuild-<time>.sqlite` and
`pre-merge-<time>.sqlite` the same way before they write. The TUI's Storage
screen (7) lists the folder as *Migration snapshots*: never cleaned
automatically, and `d` deletes only the `.sqlite` files inside it, without
following symlinks.

## Doctor and merge invariants

`chatvault doctor` without a repair flag is read-only: it opens the vault,
runs `quick_check` (`integrity_check` with `--deep`), `foreign_key_check`,
checks `user_version` and that the five `v_*` views can be queried, compares
layer 2 with layer 1 (`chats.message_count` against `messages`, `parsed`
coverage and per-platform parser versions, `search_state` and
`messages_fts`), checks that every `stored` attachment has its file under
`media/` (and its SHA-256 with `--verify-media`), and reports orphan media
files, WAL size, snapshot count and backup targets. It never deletes a file.

| operation | may write | never writes |
|---|---|---|
| `doctor --rebuild-derived` | layer 2: `chats` recomputed from `messages`, `parsed` re-run for every platform, `messages_fts` and `search_state` rebuilt; then `wal_checkpoint(TRUNCATE)` | layer 1, layer 3 |
| `doctor --salvage <dest>` | a **new** vault in an empty or missing `<dest>`: readable layer 1 and layer 3 rows, `media/`, then layer 2 rebuilt | the damaged vault (opened `mode=ro`) |
| `merge <from>` | layer 1 rows the target lacks; `chat_prefs` rows for chats with none; missing `media/` files; then layer 2 for the merged chats | existing layer 1 rows, existing `chat_prefs`, existing media files, the source vault (opened with `OpenReadOnly`) |

`merge` maps sources by `(platform, account)` to the target's `source_id`,
inserts messages with `INSERT OR IGNORE` on `(source_id, chat, msg_key)`,
revisions on `(message_id, hash)`, adds contacts and `contact_history` the
target lacks, and merges attachments per `(message_id, role)`, upgrading
`missing` / `pending` to `stored` when the source vault has the file, the
same monotonic rule sync follows. Running the same merge twice adds nothing.

## Changing the schema

- `migrations[i]` takes the vault from `user_version` i to i+1. A released
  migration is never edited; a change is a new entry at the end. Schema 9 is
  `migrations[0..8]`.
- Prefer adding columns and tables over changing them. Layer 2 can instead be
  rebuilt: bump a platform's parser version (`parse.PlatformVersion`) and the
  next sync reparses that platform, or run `chatvault doctor --rebuild-derived`.
- Every upgrade of an existing vault is preceded by a snapshot in
  `.migrations/` (above).
- A vault newer than the binary is refused (`SchemaTooNewError`), rather than
  written to.
