@README.md

## Guardrails for `internal/vault`

- Never modify a released migration in `schema.go`; append a new migration only when a schema change is genuinely required.
- Preserve Layer 1 append-only semantics and keep `chat_prefs.hidden` independent of selective-sync scope.
- Keep `ro_*.go` strictly read-only over `v_*` views (`OpenReadOnly`).
- Always test against `t.TempDir()`, never `~/Documents/ChatVault`.
