# chatvault

Go CLI + Bubble Tea v2 TUI that merges WeChat (macOS, WeChat 4) and QQ (macOS,
NTQQ) messages into one append-only plaintext SQLite vault and supports opt-in
tiered exports and read-only MCP access.

- `make check` (gofmt, vet, test) before committing; `make ci` is what CI runs.
- Layout: `internal/source` (multi-platform Driver contract & registry),
  `internal/source/all` (registers WeChat + QQ drivers),
  `internal/wechat` (macOS WeChat 4 driver: find account, keys, snapshot, decrypt, read),
  `internal/qq` (macOS NTQQ driver: find account, keys, snapshot, decrypt, plain-SQLite read),
  `internal/sqlcipher` (pure Go SQLCipher profiles: WeChat4 & NTQQ),
  `internal/vault` (schema v7, `OpenReadOnly`, `v_*` contract views, ingest, queries, FTS5 search),
  `internal/parse` (platform-dispatched parser registry),
  `internal/export`, `internal/pipeline` (multi-source sync stages),
  `internal/cli` (cobra commands and the TUI).
- Schema: never edit a released entry in `internal/vault/schema.go`; add a
  migration at the end. Changing how messages are read is a per-platform parser
  version bump (`internal/parse`), which rebuilds `parsed` for that platform.
  See `docs/data-model.md` and `docs/vault-contract.md`.
- Never print database keys or the contents of `keys.json` / `state.json`.
- Test against a scratch vault (`--vault <dir>`), not `~/Documents/ChatVault`.
