# chatvault

Go CLI + Bubble Tea v2 TUI that merges local messaging archives (WeChat and QQ)
into one append-only plaintext SQLite vault and provides opt-in tiered exports
and read-only MCP access.

- `make check` (gofmt, vet, test) before committing; `make ci` is what CI runs.
- Layout: `internal/source` (multi-platform Driver interface & registry),
  `internal/source/all` (registers built-in platform drivers),
  `internal/wechat` (WeChat local archive reader),
  `internal/qq` (QQ local archive reader),
  `internal/vault` (schema v9 incl. selective-sync scope with per-kind tracks, `OpenReadOnly`, `v_*` SQL views, ingest, queries, FTS5 search),
  `internal/parse` (platform-dispatched message parser registry, incl. `internal/parse/qq`),
  `internal/export` (Markdown / JSONL / TXT / JSON exports and asset handling),
  `internal/mcp` (read-only stdio MCP server, embedded guide/prompts/resources),
  `internal/pipeline` (multi-source sync stages, scope backfill),
  `internal/view` (non-UI layer shared by CLI and TUI: labels, filters, scope tracks, cache pruning, setup diagnosis),
  `internal/tui` (the Bubble Tea v2 TUI: seven screens, onboarding, tour, demo, EN/ZH i18n; never imports `internal/cli`),
  `internal/tui/kit` (TUI palette, panels, nav, help, wrapping; no vault dependency),
  `internal/cli` (cobra commands, flags, terminal/JSON output, CLI+TUI E2E tests).
- Subdirectory guides: see `internal/cli/README.md` (CLI map and invariants),
  `internal/tui/README.md` (TUI map, message flow and invariants)
  and `internal/vault/README.md` (storage/scope/RO map). Other packages document
  their contracts in package comments (`go doc ./internal/<pkg>`).
- Schema: never edit a released entry in `internal/vault/schema.go`; add a
  migration at the end. Changing how messages are parsed is a per-platform
  parser version bump (`internal/parse`), which rebuilds `parsed` for that
  platform. See `docs/data-model.md` and `docs/vault-contract.md`.
- Never log or print user credential files or local source state files.
- Test against a scratch vault (`--vault <dir>`), not `~/Documents/ChatVault`.
