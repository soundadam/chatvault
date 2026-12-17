# `internal/cli` Guide

`internal/cli` holds chatvault's Cobra CLI commands, shared platform/storage hub helpers, and the Bubble Tea v2 TUI.

> **Note:** Reusable Bubble Tea layout primitives (theme, panels, nav bar, hints, modal) live in [`internal/cli/tui/`](./tui/), which has no dependency on `internal/vault`.

## File Map

### 1. CLI Commands & Shared CLI Utilities
| Area | Files |
|---|---|
| Root & wiring | `root.go`, `cmd_util.go`, `account_filter.go`, `sync_report.go` |
| Setup & keys | `check.go`, `setup.go`, `cmd_keys.go`, `extract.go` |
| Sync & merge | `cmd_sync.go`, `cmd_merge.go`, `scope.go` |
| Browse & organize | `cmd_chats.go`, `chat_bulk.go`, `contacts.go`, `alias.go`, `alias_import.go`, `search.go`, `media.go`, `attachments.go` |
| Output, ops & demo | `cmd_export.go`, `backup.go`, `cache.go`, `cmd_status.go`, `cmd_doctor.go`, `mcp.go`, `cmd_demo.go` |

### 2. Shared Hub Helpers (used by both CLI & TUI)
| Area | Files |
|---|---|
| Disk usage & cleanup | `storage.go`, `tui_hub_types.go` |
| Platform / account / tool probing | `platform_probe.go`, `tui_hub_types.go` |

### 3. Interactive TUI (`tui*.go`)
| Area | Files |
|---|---|
| Shell, routing, chrome & sync | `tui.go`, `tui_screens.go`, `tui_accounts.go`, `tui_sync.go`, `tui_hints.go`, `tui_filters.go` |
| Screens 1–7 | `tui_curate.go` + `tui_curate_view.go` (`1 Curate`), `tui_chats.go` + `tui_reader.go` (`2 Chats`), `tui_contacts.go` + `tui_contacts_view.go` (`3 Contacts`), `tui_media_screen.go` + `tui_media.go` (`4 Media`), `tui_search.go` (`5 Search`), `tui_sources.go` + `tui_platforms.go` (`6 Sources`), `tui_storage.go` + `tui_cache.go` (`7 Storage`) |
| Overlays, onboarding & demo | `tui_export_drawer.go`, `tui_onboarding.go`, `tui_tour.go`, `tui_demo.go` |
| i18n (EN / ZH) | `tui_lang.go`, `tui_i18n.go`, `tui_i18n_zh.go` |

## Invariants

1. **Multi-account sync safety**: Global `s` (`m.startSync()`) always syncs **all** configured accounts (`Platform: ""`, `Account: ""`). Single-account sync is explicit via `startSyncFor` on `6 Sources` (`s sync this`, `C`).
2. **Account switching isolation**: `A` on screens `2–5` mutates `m.acct.only` purely as a view filter. `A` (and account pill clicks) on `1 Curate` mutates only `curateScreen.srcID` and never touches `m.acct.only`.
3. **Footer declutter**: Default quiet footers show only rank-0 action keys + `? keys` + `q quit`. Never put `↑↓`, `← →`, `1-7 screens`, `I details`, or duplicate `L English`/`L 中文` chips in footers (`L` lives in the top-right NavBar, falling back to the footer only when too narrow).
4. **Plain TUI terminology**: Use `to sync / syncing / paused / off` (`待同步 / 同步中 / 已停 / 未选`), `category` (`分类`), and `Curate / Details` (`策展 / 详情`). Keep script-friendly tokens (`backfill / in / out·kept / out`) in CLI `chatvault scope --all`.
5. **i18n AST gate**: Every `l.T`, `l.Tf`, `l.Tn` call must pass a literal string key matching `tui_i18n_zh.go` with identical format verbs and zero unused keys (`TestZHCatalogComplete`).
6. **Scratch vaults only**: Tests must use `t.TempDir()`, never `~/Documents/ChatVault`. Any global sync test must replace all registered `source.Driver`s with fakes.

## Common Test Commands

```bash
go test ./internal/cli -run TestZHCatalogComplete          # i18n AST gate (<1s)
go test ./internal/cli -run "TestCurate|TestUIFooter|TestUISync"
go test -race ./internal/cli/...                           # full CLI + TUI race suite
```
