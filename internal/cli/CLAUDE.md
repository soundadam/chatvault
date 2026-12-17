@README.md

## Guardrails for `internal/cli`

- TUI screens, keys and copy belong in `internal/tui`; read `internal/tui/CLAUDE.md` before changing them. Code both front ends need goes in `internal/view`.
- When changing `1 Curate` controls or wording in `internal/tui`, also check the E2E tests here (`curate_*e2e*_test.go`).
- Never read or test against `~/Documents/ChatVault`; use `t.TempDir()` and fake drivers.
