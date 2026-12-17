---
title: "Domain reference"
description: "Cheatsheet of ChatVault's domain metadata, enum values, storage layers and engineering invariants (schema v9, WeChat and QQ)."
---

# Domain Reference & Iteration Cheatsheet

Quick reference of ChatVault's recurring domain metadata, enum values, storage layers, and engineering invariants, designed to make authoring issues, specs, and PRs fast and consistent.

> For deep storage and migration details, see [data-model.md](data-model.md). For the stable read contract, see [vault-contract.md](vault-contract.md).

---

## 1. Product Positioning

ChatVault is a **local chat archive & fast retrieval tool** (*Vault & Index*) for WeChat 4.x and QQ (NTQQ) on macOS, not a manual CRM:
- **Archive first**: keep messages, revisions, and media assets append-only and intact, across every platform and account in one vault.
- **Retrieve fast**: prioritize full-text search, filename search, and user-selectable filtering over forcing manual upfront organization.
- **Light, optional metadata**: `alias`, `folder`, `hidden`, `tags`, and `note` exist to keep exports stable and let users organize only what they care about.
- **Never hardcode noise suppression**: expose reversible, user-selectable filters (and selective sync scope) so each user decides which kinds or chats to mute, hide, or stop archiving.
- **Optional outputs**: exports, encrypted backups, and the read-only MCP server are opt-in; the vault itself is the product.

---

## 2. Three-Layer Storage Architecture (`vault.sqlite`)

Current schema version: **`9`** (`PRAGMA user_version`, `migrations[0..8]` in [internal/vault/schema.go](https://github.com/soundadam/chatvault/blob/main/internal/vault/schema.go)).

| Layer | Tables | Mutability | When to touch |
|---|---|---|---|
| **Layer 1 (Imported)** | `sources`, `runs`, `messages`, `revisions`, `contacts`, `contact_history`, `attachments` | Append-only (monotonically upgraded for `attachments`) | Never drop or rewrite raw source data |
| **Layer 2 (Derived)** | `chats`, `parsed`, `messages_fts`, `search_state`, `chat_catalog` | Rebuildable from Layer 1 (and the platform catalog) | Bump the platform's parser version (`parse.PlatformVersion`), run incremental backfill (`EnsureSearchIndex` for search), or `chatvault doctor --rebuild-derived` |
| **Layer 3 (User)** | `chat_prefs`, `exports`, `export_files`, `backups`, `ui_prefs`, `sync_scope`, `sync_scope_kinds`, `sync_scope_chats` | User-owned configuration | Never overwritten by `sync` |

Read-only SQL views over these tables: `v_sources`, `v_chats`, `v_messages`, `v_attachments`, `v_chat_scope`.

**Schema rules**:
- Never edit a released migration (`migrations[0..7]`); always append a new migration at the end.
- Before an existing vault is migrated, a snapshot is written to `<vault>/.migrations/` (the 3 newest are kept); if it cannot be written, the migration does not run. A binary that is older than the vault refuses to open it (`SchemaTooNewError`).
- Editing `chat_prefs.alias`, `folder`, or `hidden` bumps `chat_prefs.updated_at` (UnixNano) so exports update. Editing `tags`, `note`, or `reviewed_*` leaves `updated_at` untouched (but is hashed into backup state).

---

## 3. Common Domain Metadata & Enums

### Platforms (`sources.platform`)
| Value | Client | Account directory example |
|---|---|---|
| `wechat` | WeChat 4.x for macOS | `wxid_abc123_1a2b` (`<wxid>_<4-hex>`; the username strips the `_<4-hex>` suffix) |
| `qq` | QQ NTQQ for macOS | `nt_qq_1a2b3c4d` |

### Chat Kinds (`chats.kind`, `vault.ChatKindFor(platform, chat)`)
| Value | WeChat rule (`username` pattern) | QQ rule (chat ID prefix) | Typical examples |
|---|---|---|---|
| `direct` | `wxid_*` or no `@` | `c2c:` | 1-on-1 personal chats, `filehelper` |
| `group` | `*@chatroom` | `group:` | Group chats |
| `openim` | `*@openim` | not used | WeCom / enterprise / brand store accounts |
| `official` | `gh_*` | not used | Official / subscription / service accounts |
| `system` | not used | `system:` | QQ system and notification chats |
| `other` | Any other pattern | Any other prefix | Unrecognized entities |

### Message Kinds (`parsed.kind`, per-platform parsers in `internal/parse`)
| Category | Values |
|---|---|
| Text & conversation | `text`, `quote`, `forward`, `call`, `system`, `recall`, `pat`, `solitaire` |
| Media & files | `image`, `voice`, `video`, `file`, `sticker` |
| Mixed content | `mixed` *(QQ: text and media, or several media kinds, in one message; parts in `data.elements`)* |
| Rich cards & links | `link`, `miniprogram`, `channels`, `card`, `location`, `transfer`, `redpacket`, `app` |
| Fallback / state | `other`, `pending` *(not yet parsed)* |

Each platform has its own parser and version (`parse.PlatformVersion("wechat")`, `parse.PlatformVersion("qq")`). Bumping one platform's version rebuilds `parsed` (and the search index) for that platform only.

### Media Attachments (`attachments` table)
- **Roles (`attachments.role`)**: `image`, `video`, `file`, `voice`, `thumb`
- **Variants (`attachments.variant`, monotonic upgrade order, lowest first)**: `thumb`, `std`, `hd`, `orig`
- **Statuses (`attachments.status`)**: `stored`, `pending`, `missing`
- **On-disk vault paths**:
  - Archived blobs (Layer 1, content-addressed, read-only): `media/<sha256[:2]>/<sha256>.<ext>`
  - Derived playable audio cache (safe to delete): `cache/audio/<sha256[:2]>/<sha256>.<m4a|mp3|wav>`

### Sync Scope / Curated Set (`sync_scope`, `sync_scope_kinds`, `sync_scope_chats`, `chat_catalog`, `v_chat_scope`)
- **Modes (`sync_scope.mode`, per source)**: `all` (default: everything except excluded chats) or `selected` (only included chats).
- **Kind tracks (`sync_scope_kinds.mode`, per source and kind, schema v9)**: `all` or `selected` for one of `direct`, `group`, `openim`, `official`, `system`, `other`; no row means the kind follows the source's mode. Exposed as `v_chat_scope.kind_mode`.
- **Marks (`sync_scope_chats.mark`, per chat)**: `include` or `exclude`; no row means the track (or else the mode) decides.
- **Precedence**: `exclude` → out, `include` → in, else `coalesce(kind mode, source mode, 'all') = 'all'`.
- **Presets (`scope preset`)**: `pick` = mode `selected`, no tracks (pure whitelist; TUI "manual"); `curated` = mode `selected` + `direct` track `all` (TUI "direct all"); `full` = mode `all`, no tracks (TUI "all chats"). All keep marks. The TUI calls tracks "categories".
- **Catalog (`chat_catalog`, Layer 2)**: every chat the source knows about, with message counts, `seen`, `skipped`, and `last_time`, so the Curate screen can list chats before their messages are archived.
- **Curated set vs cold archive**: chats with `in_scope = 1` are the curated set (what sync stores, the TUI shows and MCP reads by default). Out-of-scope chats with messages are the cold archive, shown as paused in the TUI (`○ paused` on Curate, `out·kept` in `scope --all`), reached with `V` in the TUI and `include_out_of_scope` in MCP.
- **Append-only**: excluding a chat stops new messages; already-archived ones stay. Including it again backfills the skipped history on the next sync.

### Contacts & User Preferences (`contacts`, `contact_history`, `chat_prefs`)
- **Identity key**: `(source_id, username)` — covers both chats and group-only speakers (`kind = member` in CSV exports).
- **Display name precedence**: `chat_prefs.alias` → `contacts.name` (`remark` → `nickname` → platform `alias`) → `username`.
- **User columns (`chat_prefs`)**: `alias`, `folder`, `hidden`, `tags` (normalized comma-separated), `note`, `reviewed_name`, `reviewed_at`, `updated_at`.
- **Contact signals**:
  - *Drifted*: upstream `contacts.name` changed after `reviewed_at` / `updated_at`.
  - *Collision*: two usernames in the same `source_id` share an effective display name (case-insensitive).
  - *Group-only*: sender in group messages with no direct chat row in `chats`.

### UI Preferences (`ui_prefs`)
| Key | Value |
|---|---|
| `ui.lang` | `en` or `zh` (plain text); overridden by `--lang` and `$CHATVAULT_LANG` |
| `ui.hints` | `quiet` (default) or `detailed` (plain text); overridden by `$CHATVAULT_UI_HINTS` |
| `view.chats`, `view.contacts` | JSON saved view filters |

### Export & Backup Options
- **Export formats (`export.Formats`)**: `md`, `txt`, `jsonl`, `json`
- **Export chat kinds (`export add --kind`)**: `direct`, `group`, `official`, `openim`, `system`, `other`
- **Export media modes (`export.MediaModes`)**: `relative` (default), `clone` (self-contained `_assets/` via APFS clonefile, Obsidian-friendly), `none`
- **Export voice modes (`export.VoiceFormats`)**: `orig` (default), `m4a`, `mp3`, `wav`
- **Backup modes**: `age`-encrypted (default) or `--plain`, optional `--include-media` (incremental, manifest/HMAC-tagged)

### Multi-Account Identity (`sources` table)
- Every imported/derived/user record is scoped by `source_id` (`UNIQUE(platform, account)`); WeChat and QQ accounts live side by side in one vault.
- Account directory ID formats: WeChat `<wxid>_<4-hex>`, QQ `nt_qq_<hex>` (see the Platforms table above).
- Single-account vaults should show zero extra UI chrome; multi-account disambiguation activates only when `len(sources) > 1` or `--account` is passed.

---

## 4. TUI & CLI Conventions

- **Stack**: Bubble Tea v2 + Lipgloss v2 (`internal/tui/kit/` stateless theme/panel/nav/help primitives).
- **Layout**:
  - Wide (`width >= 96` cols): rounded-border split pane (`left` list + `right` preview/inspector).
  - Narrow (`width < 96` cols): single-pane drill-down (`enter` into detail, `esc` back).
  - Full mouse support (tab click, row click, pane focus, scroll wheel) + `NO_COLOR` graceful degradation.
  - `?` / `F1` opens the centered modal keyboard guide.
- **Tabs**: seven, `1 Curate` (curate; the TUI opens there), `2 Chats`, `3 Contacts`, `4 Media`, `5 Search` (browse) and `6 Sources`, `7 Storage` (control). The old `5 Scope` tab is retired into `1 Curate`.
- **Curated view**: browsing tabs show the curated set; `V` (Chats, Contacts, Media, Search; `V paused`) adds the cold archive. `E` opens the export drawer on Curate, the Chats list and the reader.
- **Global toggles**: `I` quiet/detailed hints (quiet by default; quiet never hides data, warnings, or errors), `L` English/Chinese, `T` guided tour. All three are reachable from the `?` guide.
- **Bilingual**: TUI strings are English and Simplified Chinese; `--help`, `--json`, MCP, and the SQL views stay English.
- **Demo**: `chatvault demo` opens the TUI on a synthetic WeChat + QQ vault in a temporary folder (`--lang`, `--no-tour`, `--keep`, `--dir`; `demo create <folder>` keeps one).
- **Async discipline**: never run SQLite scans or I/O synchronously inside `Update()`; use `tea.Cmd` with monotonic sequence counters (`seq`) to drop stale results.
- **CLI help groups** (`internal/cli/root.go`):

| ID | Title | Commands |
|---|---|---|
| `groupStart` | start here | `ui`, `demo`, `check`, `status` |
| `groupSync` | sync into the vault | `sync`, `media`, `scope` |
| `groupBrowse` | browse and organise | `chats`, `show`, `search`, `chat`, `contacts`, `alias` |
| `groupOutput` | optional outputs | `export`, `backup`, `mcp` |
| `groupSetup` | setup and upkeep | `keys`, `cache`, `update`, `version`, `help`, `completion` |

  A new top-level command gets an entry in the `rootGroups` map in `root.go`.

---

## 5. MCP, Doctor & Merge

- **MCP** (`chatvault mcp`, `internal/mcp`): read-only stdio server over `OpenReadOnly`. Tools `list_sources`, `find_contacts`, `list_chats`, `search_messages`, `get_messages`, `get_attachment`; defaults to the curated set: `list_chats`, `find_contacts` and `search_messages` leave the cold archive out unless `include_out_of_scope: true` (`list_chats` also takes `out_of_scope_only`), `get_messages` reads any chat; scope-aware (`in_scope`, `sync_scope_mode`, `kind_policies`, `active_chats`, `cold_archive_chats`, `excluded_chats`, `pending_backfill`); `get_attachment` `include_content` embeds small images and text. `chatvault mcp config --client ...` prints client config, `chatvault mcp test` checks the setup, `chatvault mcp --demo` serves the synthetic demo vault.
- **Doctor** (`chatvault doctor`): read-only health check by default (`--deep`, `--verify-media`, `--json`, `--redact`); repairs are explicit (`--rebuild-derived` rewrites Layer 2 after a snapshot, `--salvage <dest>` copies what is readable into a new vault).
- **Merge** (`chatvault merge <from>`): snapshots first, reads `<from>` read-only, and only adds rows and media the vault lacks.
- **Safety snapshots**: `<vault>/.migrations/` holds `pre-v<cur>-to-v<to>-*`, `pre-rebuild-*`, and `pre-merge-*` copies (only the 3 newest `.sqlite` files are kept), listed under Storage as "Migration snapshots".

---

## 6. Hard Engineering Guardrails (Checklist for Every Issue / PR)

- [ ] **Pure Go (`CGO_ENABLED=0`)**: must cross-compile cleanly for `darwin/arm64` and `darwin/amd64` on Linux CI (`scripts/package.sh`).
- [ ] **Third-party licenses**: any new Go module dependency must include a license file so `THIRD_PARTY_LICENSES` generation in release builds succeeds.
- [ ] **Package isolation**: core feature PRs must not touch platform integration packages excluded by `.claudeignore`.
- [ ] **Test safety**: tests always run against scratch vaults (`t.TempDir()` / `--vault <dir>`), never `~/Documents/ChatVault`.
- [ ] **Privacy**: never print or commit secrets, personal names, usernames/IDs, or private chat content.
- [ ] **Verification**: `make ci` (`go mod verify`, `go vet`, `go test`, `go test -race ./...`, `go build`) passes cleanly.

---

## 7. Quick Copy-Paste Spec Skeleton

```markdown
## Motivation
<What user friction or goal does this solve? 2–4 sentences.>

## Affected Layers & Metadata
- Storage layer: [ ] Layer 1  [ ] Layer 2 (migration vN / derived)  [ ] Layer 3 (user prefs)
- Platforms: [ ] wechat  [ ] qq
- Chat kinds: direct / group / openim / official / system / other
- Message kinds: text / file / link / quote / image / voice / video / mixed / ...
- Attachment roles/statuses: image / video / file / voice · stored / pending / missing
- Surface: [ ] vault  [ ] pipeline  [ ] scope  [ ] export  [ ] backup  [ ] MCP  [ ] doctor  [ ] CLI  [ ] TUI

## Goals
### 1. Data / Query Layer
...
### 2. CLI Surface
...
### 3. TUI Experience (wide >= 96 & narrow < 96, mouse, help modal, quiet/detailed, EN/ZH)
...

## Acceptance Criteria
- [ ] ...
- [ ] `make ci` passes cleanly (including `-race` tests).
- [ ] Does not touch any `.claudeignore`-d packages.
```
