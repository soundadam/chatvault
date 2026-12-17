# `internal/tui` Guide

`internal/tui` holds the interactive screen: a Bubble Tea v2 program with seven tabs, onboarding, guided tour, demo, export drawer, and EN / ZH i18n.

It never imports [`internal/cli`](../cli/README.md), which starts it through `tui.Run` and `tui.RunDemo`. Layout primitives (palette, panels, nav bar, key hints, modal, wrapping) live in [`internal/tui/kit/`](./kit/), which has no dependency on `internal/vault`. Labels, filters, scope tracks, cache pruning and setup diagnosis shared with the CLI live in [`internal/view`](../view/doc.go).

## File Map

| Area | Files |
|---|---|
| Entry points & config | `tui_run.go` (`Config`, `Run`), `tui_demo.go` (`RunDemo`, `DemoOptions`, `DemoLang`) |
| Shell, routing, chrome & sync | `tui.go`, `tui_screens.go`, `tui_accounts.go`, `tui_sync.go`, `tui_hints.go`, `tui_filters.go` |
| `1 Curate` | `tui_curate.go`, `tui_curate_view.go` |
| `2 Chats` | `tui_chats.go`, `tui_reader.go`, `tui_media.go` (attachments in the reader) |
| `3 Contacts` | `tui_contacts.go`, `tui_contacts_view.go` |
| `4 Media` | `tui_media_screen.go`, `tui_media.go` (open and reveal) |
| `5 Search` | `tui_search.go` |
| `6 Sources` | `tui_sources.go`, `tui_platforms.go` (drawing shared with onboarding) |
| `7 Storage` | `tui_storage.go`, `tui_cache.go` |
| Overlays & onboarding | `tui_export_drawer.go`, `tui_onboarding.go`, `tui_tour.go` |
| Disk usage & cleanup hub | `storage.go`, `tui_hub_types.go` |
| Platform / account / tool probing hub | `platform_probe.go`, `tui_hub_types.go` |
| i18n (EN / ZH) | `tui_lang.go`, `tui_i18n.go`, `tui_i18n_zh.go` |
| Test harness for the E2E tests in `internal/cli` | `harness.go` (`NewTestModel`) |

## Message Flow

- `uiModel` (`tui.go`) is the Bubble Tea model. It holds the shell's state, the Chats list and reader, and the seven `screen`s (`tui_screens.go`) in tab order.
- **Messages**: `Update` passes every message to the self-updater (unless a text input has the keys) and then to the export drawer, whose results may arrive after it closed. The shell then handles size, theme, keys, mouse, sync progress, `SetupFinishedMsg` and onboarding itself. Any other message goes to the screens in tab order until one claims it. `TestModel.Drive` (`harness.go`) lists the messages it feeds back; add a new load's message there.
- **Keys**: `handleKey` tries `ctrl+c`, the `?` guide, onboarding, the export drawer, `alt+1`–`alt+7`, then, unless a text input has the keys, the tabs, tour and global keys (`1`–`7`, `L I T ? s M A`, `ctrl+k`). The shown screen gets the rest.
- **Loading**: a screen's `open` returns a `tea.Cmd`; never run SQLite scans or I/O in `Update`. Loads that can overtake each other carry a `seq`, and stale results are dropped.
- **Sync, rescan, export**: all runs go through `runSync` (`tui_sync.go`), which reports with `syncEventMsg` and `syncDoneMsg`. In the demo it refuses them.
- **Account setup**: `K` calls `Config.RunSetup`, which suspends the screen, runs the terminal flow and reports with `SetupFinishedMsg`. A nil `RunSetup` means there is no terminal to do it on.

## Invariants

1. **Multi-account sync safety**: Global `s` (`m.startSync()`) always syncs **all** configured accounts (`Platform: ""`, `Account: ""`). Single-account sync is explicit via `startSyncFor`: on `6 Sources` (`s sync this`, `C`), `C` on `1 Curate` (chat list only), and onboarding.
2. **Account switching isolation**: `A` on screens `2–5` mutates `m.acct.only` purely as a view filter; it never filters global `s`. `A` (and account pill clicks) on `1 Curate` mutates only `curateScreen.srcID` and never touches `m.acct.only`, and `m.acct.only` never steers `srcID`.
3. **Footer declutter**: Default quiet footers show only rank-0 action keys + `? keys` + `q quit`. Never put `↑↓`, `← →`, `1-7 screens`, `I details`, or duplicate `L English`/`L 中文` chips in footers (`L` lives in the top-right NavBar, falling back to the footer only when too narrow).
4. **Plain TUI terminology**: Use `to sync / syncing / paused / off` (`待同步 / 同步中 / 已停 / 未选`), `category` (`分类`), and `Curate / Details` (`策展 / 详情`). The script-friendly tokens (`backfill / in / out·kept / out`) belong to the CLI's `chatvault scope --all`.
5. **i18n AST gate**: Every `l.T`, `l.Tf`, `l.Tn` call here, and every `tr` call in `internal/view`, must pass a literal string key in the Chinese catalog with identical format verbs and zero unused keys (`TestZHCatalogComplete`). `Tn` is keyed by its plural.
6. **Scratch vaults only**: Tests must use `t.TempDir()`, never `~/Documents/ChatVault`. Any global sync test must replace all registered `source.Driver`s with fakes.

## Common Test Commands

```bash
go test ./internal/tui -run TestZHCatalogComplete          # i18n AST gate (<1s)
go test ./internal/tui -run "TestCurate|TestUIFooter|TestUISync"
go test -race ./internal/tui/...                           # full TUI race suite
go test ./internal/cli -run TestCurate                     # CLI + TUI E2E
```
