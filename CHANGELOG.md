# Changelog

All notable changes to chatvault are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- The TUI tabs are now `1 Curate · 2 Chats · 3 Contacts · 4 Media · 5 Search · 6 Sources · 7 Storage` and the TUI opens on Curate; the old `5 Scope` tab is retired into `1 Curate` (track funnel, curator card, `i`/`x`/`c`, `m`, `P`, `u`, `C`, `a f t N`).
- Browsing tabs and MCP's `list_chats`, `find_contacts` and `search_messages` show the curated set by default; `V` in the TUI and `include_out_of_scope` in MCP add the cold archive.
- Docs updated for schema v9 (`sync_scope_kinds`, `v_chat_scope.kind_mode`), `scope kind` / `scope preset`, the export drawer (`E`), reader `y`, onboarding curated mode and the new `export add` filters (`--curated`, `--tag`, `--folder`, `--chat`, `--since-month`, `--until-month`).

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

[Unreleased]: https://github.com/soundadam/chatvault/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/soundadam/chatvault/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/soundadam/chatvault/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/soundadam/chatvault/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/soundadam/chatvault/releases/tag/v0.1.0
