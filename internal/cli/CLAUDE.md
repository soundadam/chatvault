@README.md

## Guardrails for `internal/cli`

- Always run `go test ./internal/cli -run TestZHCatalogComplete` after editing any user-visible TUI string or `tui_i18n_zh.go`.
- When changing `1 Curate` controls or wording, also check `tui_tour.go` (Stop 1), `tui_contacts*.go`, `tui_chats.go`, and `scripts/capture-screenshots.py`.
- Never let `m.acct.only` filter global `s` sync or steer `curateScreen.srcID`.
- Never read or test against `~/Documents/ChatVault`; use `t.TempDir()` and fake drivers.
