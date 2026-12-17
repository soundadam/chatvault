// Package vault is chatvault's own store: one SQLite file, vault.sqlite,
// holding every message ever imported, plus per-source working directories
// for each platform's raw and decrypted copies.
//
// Layout of the vault directory:
//
//	vault.sqlite                      messages, contacts, derived and user tables
//	media/<sha256[:2]>/<sha256>.<ext> content-addressed archived media assets
//	cache/                            derived files (playable voice copies); deletable
//	sources/<platform>/<account>/     keys.json, state.json, snapshot/, plain/
//	export/<target>/                  default home of export targets
//
// Invariants (see internal/vault/README.md, docs/data-model.md, docs/vault-contract.md):
//
//   - Layer 1 tables (messages, revisions, attachments) are append-only:
//     excluding a chat stops new messages without deleting archived history.
//   - Schema migrations (schema.go, currently v9) are immutable once released;
//     always append a new migration rather than editing an earlier entry.
//   - Read-only external consumers (such as internal/mcp) must open via
//     OpenReadOnly (SQLite mode=ro + query_only) and query the v_* SQL views.
//   - Selective-sync scope precedence: chat exclude > chat include >
//     sync_scope_kinds[kind] > sync_scope.mode (default "all").
package vault
