# Changelog

All notable changes to chatvault are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.1] - 2026-12-16

Multi-account sync fix, one-step `pick` whitelist preset, simplified `1 Curate`
UX with plain EN/ZH wording, and decluttered footers across all seven screens
and onboarding (schema stays v9).

### Fixed

- **`s` syncs every account**: with several accounts, the TUI's global `s`
  silently synced only the account last chosen with `A`. It now syncs every
  configured account, as `chatvault sync` does. To sync one account, press
  `s` on 6 Sources (`s sync this`). `A` on 2 Chats to 5 Search is only a view
  filter, and 1 Curate keeps its own account choice.

### Added

- **`chatvault scope preset pick`**: a pure whitelist (mode `selected`, no
  per-kind overrides), so only the chats you include sync. It joins `curated`
  (one-to-one chats as well) and `full`. All three presets keep per-chat marks.
  The schema does not change (still v9).
- **Per-account sync progress**: while several accounts sync, the progress
  line names the account (for example `qq · merge 1/1`). 7 Storage labels each
  recent sync with its account.
- **Account pills on 1 Curate**: with more than one account, Curate shows one
  pill per account with its counts, for example
  `[WeChat 1/487] [QQ 1/210 · 1 to sync]`. `A` or a click switches the account.
- **In-place sync prompt**: Curate shows how many chats wait to sync, for example
  `2 to sync (press s)` or `2 to sync across 2 accounts (press s)`.

### Changed

- **1 Curate redesign**:
  - `space` turns a chat on or off in one step.
  - `u` switches between all chats and the ones that sync.
  - `m` switches a category between every chat and only the ones turned on.
  - `P` cycles the manual / direct all / all chats presets (`pick` / `curated` /
    `full`).
  - `ctrl+a` picks every listed chat for `i` / `x` / `c` / `E`, and `esc` drops
    the picks.
  - The right pane is now **Details**, saying whether the chat syncs and what
    `space` will do.
- **Plain wording in English and Chinese**: tracks are now categories. Chat
  states read to sync / syncing / paused / off (待同步 / 同步中 / 已停 / 未选).
  The tab is 策展 and the right pane is Details / 详情. `V` reads `V paused` /
  `V 显示已停`. Onboarding's `C` reads `C choose chats`. CLI tokens do not
  change: `scope --all` still prints `backfill` / `in` / `out·kept` / `out`,
  and the `--curated`, `include_out_of_scope` and `cold_archive_chats` names
  stay.
- **Decluttered footers**:
  - The quiet footers keep a few action keys plus `? keys` and `q quit`.
  - `↑↓`, `← →`, `1-7 screens` and `I details` are gone, and the `L` chip shows
    only at the top right.
  - The detailed footer ends with `I quiet`.
  - The Curate legend and slogan lines are removed.
- **Internal layering**: extracted the Bubble Tea TUI into `internal/tui` (with
  layout primitives in `internal/tui/kit`) and shared non-UI formatting,
  filtering, cache pruning, and setup diagnosis into `internal/view`, with
  zero behavior change.

## [0.5.0] - 2026-12-15

Curated lifecycle across Sync, TUI, MCP, and Export: one per-kind and per-chat
curated policy (schema v9) drives what sync stores, what the TUI displays, what
AI assistants read by default via MCP, and what ad-hoc or recurring exports
write.

### Added

- **Per-kind sync scope & presets (schema v9)**: new `sync_scope_kinds` table
  and `v_chat_scope.kind_mode` column; `chatvault scope kind <kind> all|selected|clear`
  and `chatvault scope preset curated|full` (`curated` enables `direct=all`
  while leaving groups, WeCom, and official accounts opt-in).
- **1 Curate Desk**: new primary TUI tab with a per-kind **Track Funnel**
  (`●`/`◐`/`○`), signal-coded chat list (`◆`/`●`/`◌`/`·`), intra-track slice
  filter (`u`), `#tag` search, inline metadata editing (`a f t N`), multi-select
  (`space`/`ctrl+a` + `i`/`x`/`c`), track/preset toggles (`m`/`P`), catalog
  refresh (`C`), and a right-pane **Curator Card** explaining why each chat is
  in or out alongside its recent messages.
- **Flexible Export Drawer (`E`) & Reader Clipboard Copy (`y`)**: right-pane
  export form accessible from `1 Curate`, `2 Chats`, and the message reader for
  one-off ad-hoc exports (`enter`, with `o` to reveal in Finder) or saving
  recurring targets (`S`); `y` in the reader copies the shown month as plain
  text.
- **Curated & filtered exports**: `export.Config` and `chatvault export add`
  now support `--curated`, `--tag`, `--folder`, `--chat`, `--since-month`, and
  `--until-month`, with incremental target diffing when scope or tags change.
- **Curated-first onboarding**: first-run setup promotes curated mode (`C`) with
  a fast `--catalog` chat-list sync before syncing messages.
- **Web demo upgrade**: `web-demo/` now opens on `1 Curate` with per-kind
  tracks, catalog-only chats, and the 7-tab tour.

### Changed

- **Curated-by-default MCP retrieval**: `list_chats`, `find_contacts`, and
  `search_messages` return the curated active set by default; pass
  `include_out_of_scope: true` to drill into the append-only cold archive.
  `list_sources` and `chatvault://overview` report `kind_policies`,
  `active_chats`, and `cold_archive_chats`, and empty searches note when matches
  exist in the cold archive.
- **TUI tab order & cold-archive toggle (`V`)**: tabs are now
  `1 Curate · 2 Chats · 3 Contacts · 4 Media · 5 Search · 6 Sources · 7 Storage`
  (retiring `5 Scope` into `1 Curate`). `2 Chats`, `3 Contacts`, `4 Media`, and
  `5 Search` default to the curated active set, with `V` toggling the cold
  archive; `2 Chats` and `3 Contacts` also support multi-select curation
  (`space`/`ctrl+a` + `i`/`x`/`c`).
- Updated Mintlify docs, READMEs, screenshots, and guided tour for schema v9
  and the curated lifecycle.

### Fixed

- Multi-account curated exports from `1 Curate` and single-account `2 Chats`
  now scope `CuratedOnly` targets to the active account so displayed counts and
  exported files match.
- Clearing a chat's scope mark (`c`) in `2 Chats` no longer flips the cold
  archive view on when the chat falls out of scope.
- `scripts/capture-screenshots.py` VT emulator now handles CSI `I` (CHT) and
  `Z` (CBT) sequences emitted by Bubble Tea v2.

## [0.4.0] - 2026-12-14

QQ support, selective sync, a read-only MCP server, a calm bilingual TUI with
synthetic demo and guided tour, vault resilience (`doctor` / `merge` /
pre-migration snapshots), a zero-backend web TUI sandbox, and full Mintlify
documentation. A release candidate, `v0.4.0-rc.1`, was tagged earlier on
2026-12-14; entries marked *(after rc.1)* landed after it.

### Added

- **QQ (NTQQ) for Mac** as a second platform next to WeChat 4.x, through a
  multi-platform source driver registry; one vault holds every account of both
  apps. Message parsing is versioned per platform.
- **Selective sync** (schema v8): `chatvault scope mode selected|all`,
  `scope include|exclude|clear`, `sync --catalog` to list chats without
  storing messages, a Scope screen in the TUI, the `v_chat_scope` view, and an
  automatic backfill when a chat is included again. Excluding a chat never
  deletes what the vault already holds.
- **Read-only MCP server** (`chatvault mcp`) with tools `list_sources`,
  `find_contacts` (including former names), `list_chats` (`since`, `until`,
  `sort`), `search_messages`, `get_messages` and `get_attachment`
  (`include_content` for multimodal clients), the `chatvault://guide` and
  `chatvault://overview` resources, four prompts and an agent skill in
  `skills/chatvault/`.
- `chatvault mcp config --client <generic|claude-desktop|claude-code|cursor|codex|antigravity>`,
  `chatvault mcp test` and `chatvault mcp --demo`.
- **Full-text search** over all accounts (FTS5 trigram index):
  `chatvault search` and a Search screen with jump-to-message.
- **Synthetic demo** *(after rc.1)*: `chatvault demo` (`--lang zh|en`,
  `--no-tour`, `--keep`, `--dir`, `demo create <folder>`) opens the TUI on
  made-up WeChat and QQ chats, with a 7-stop guided tour (`T`).
- **English / Chinese TUI** *(after rc.1)*: `--lang`, `CHATVAULT_LANG` and `L`
  to switch at any time; the choice is saved. `--help`, `--json`, MCP and the
  SQL views stay in English.
- **First-run onboarding and seven tabs** *(after rc.1)*: 1 Chats, 2 Contacts,
  3 Media, 4 Search, 5 Scope, 6 Sources, 7 Storage; a platform probe and setup
  bridge on Sources; a Storage hub with disk usage and automatic cleanup.
- Quiet / Detailed hint level in the TUI (`I`, Quiet by default, saved in
  `ui_prefs`).
- **Resilience**: pre-migration snapshots in `<vault>/.migrations/`;
  `chatvault doctor` (`--deep`, `--verify-media`, `--redact`,
  `--rebuild-derived`, `--salvage <dest>`, warning for vaults inside
  cloud-drive folders); `chatvault merge <from-vault>` (`--dry-run`).
- **Backups**: `chatvault backup` writes `VACUUM INTO` snapshots, zstd
  compressed, age encrypted unless `--plain`, with a `.sha256`; targets with
  `--include-media` back up `media/` incrementally. `backup keygen`, `list`,
  `verify` and `restore`.
- **Media archive**: images, video, files and voice are copied into
  content-addressed `media/`; images only ever upgrade to a better variant;
  concurrent media sync; missing-media filters.
- **Voice**: built-in pure-Go SILK v3 and Opus decoding, playback from the TUI,
  playable voice files in exports (Homebrew installs `ffmpeg`).
- **Contacts**: stable aliases, CSV round-trip (`chatvault alias export|import`),
  a Contacts triage tab, contact history and former names.
- **TUI workspace**: multiple screens with panels, split panes and mouse
  support; filter pills; account selector; attachment badges; open or reveal
  attachments; bulk hide/unhide of chats (`chatvault chat hide|unhide`).
- **Exports**: tiered layout
  `<platform>/<account>/<kind>/<folder?>/<chat>/<YYYY-MM>.<fmt>`, `--layout flat`,
  `--platform` / `--kind` filters, `--media-mode relative|clone|none`, and
  `chatvault cache` to inspect and prune derived caches.
- Multi-account sync, the `--account` filter on browse commands and exports,
  and UI preferences stored in the vault (`ui_prefs`).
- Stable read-only SQL views `v_sources`, `v_chats`, `v_messages`,
  `v_attachments` and `v_chat_scope` (contract v1, additive-only).
- GitHub issue forms, contributing guide, security policy, this changelog,
  an English README and a screenshot capture script.

### Changed

- Root help leads with the TUI and groups commands by purpose.
- `chatvault check` fails only when essential keys are missing and skips
  accounts that are not set up.

### Fixed

- Many TUI fixes: `k` navigation on Sources (setup moved to `K`), cache
  pruning when exports link into it, tour search after switching language,
  column widths in Chinese.
- A pending backfill is kept when a source database fails to open.
- A change to the sync scope alone now counts as a vault change, so the next
  `chatvault backup` writes a new copy.

## [0.3.0] - 2026-10-26

### Changed

- Export folders are named by chat ID.
- The TUI chat view fills the window and wraps long messages.

## [0.2.0] - 2026-10-26

### Added

- Export to `txt` and `json` in addition to `md` and `jsonl`.
- Database keys are read locally on the Mac; no external tool is needed.
- First-use guidance: `check`, `status` and the TUI suggest the next step;
  friendlier `keys import`.

## [0.1.0] - 2026-10-26

### Added

- First release: WeChat 4.x messages copied into an append-only SQLite vault
  under `~/Documents/ChatVault`, with incremental Markdown and JSONL exports.
- Release pipeline, Homebrew cask and project page on soundadam.com.

[Unreleased]: https://github.com/soundadam/chatvault/compare/v0.5.1...HEAD
[0.5.1]: https://github.com/soundadam/chatvault/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/soundadam/chatvault/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/soundadam/chatvault/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/soundadam/chatvault/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/soundadam/chatvault/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/soundadam/chatvault/releases/tag/v0.1.0
