# `internal/cli` Guide

`internal/cli` holds chatvault's Cobra commands, their flags, and their terminal and JSON output.

- The interactive screen is [`internal/tui`](../tui/README.md). `cmd_ui.go` and `cmd_demo.go` start it; change screens, keys and TUI copy there.
- What the CLI and the TUI both show (sizes, account and attachment labels, message lines, filters, scope tracks, cache pruning, setup diagnosis) is [`internal/view`](../view/doc.go). Its functions that yield words take a `tr`; the CLI passes nil for English.

## File Map

| Area | Files |
|---|---|
| Root & wiring | `root.go`, `cmd_util.go`, `account_filter.go`, `sync_report.go` |
| Starting the TUI | `cmd_ui.go` (`ui`, `tuiConfig`), `cmd_demo.go`, `setup_runner.go` (`tui.Config.RunSetup`: the `keys extract` flow, run while the screen is suspended) |
| Setup & keys | `check.go`, `setup.go`, `cmd_keys.go`, `extract.go` |
| Sync & merge | `cmd_sync.go`, `cmd_merge.go`, `scope.go` |
| Browse & organize | `cmd_chats.go`, `chat_bulk.go`, `contacts.go`, `alias.go`, `alias_import.go`, `search.go`, `media.go` |
| Output & ops | `cmd_export.go`, `backup.go`, `cache.go`, `cmd_status.go`, `cmd_doctor.go`, `mcp.go` |
| CLI + TUI E2E tests | `curate_e2e_test.go`, `curate_multi_e2e_test.go`, `curate_e2e_helpers_test.go` (drive both the commands and the TUI model) |

## Invariants

1. **One-way imports**: `internal/cli` imports `internal/tui` and `internal/view`; neither imports it back. What the screen needs from the `App` goes through `tui.Config`.
2. **Script-friendly tokens**: `chatvault scope --all` prints `backfill / in / out·kept / out`. The plain wording (`to sync / syncing / paused / off`) is for the TUI only.
3. **Scratch vaults only**: Tests must use `t.TempDir()`, never `~/Documents/ChatVault`. Any global sync test must replace all registered `source.Driver`s with fakes.

Sync and account-switching rules for the screen (global `s`, `A`, `m.acct.only`), footers, terminology and the i18n gate are in [`internal/tui/README.md`](../tui/README.md#invariants).

## Common Test Commands

```bash
go test ./internal/cli -run TestScope
go test ./internal/cli -run TestCurate                     # CLI + TUI E2E
go test -race ./internal/cli
```
