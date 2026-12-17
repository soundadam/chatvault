@README.md

## Guardrails for `internal/tui`

- Always run `go test ./internal/tui -run TestZHCatalogComplete` after editing any user-visible TUI string, `tui_i18n_zh.go`, or a `tr("...")` string in `internal/view`.
- When changing `1 Curate` controls or wording, also check `tui_tour.go` (Stop 1), `tui_contacts*.go`, `tui_chats.go`, the E2E tests `internal/cli/curate_*e2e*_test.go`, and `scripts/capture-screenshots.py`.
- Never let `m.acct.only` filter global `s` sync or steer `curateScreen.srcID`.
- Never import `internal/cli`; what the screen needs from its caller goes through `Config`.
- Never read or test against `~/Documents/ChatVault`; use `t.TempDir()` and fake drivers.
