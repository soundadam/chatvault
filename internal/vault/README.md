# `internal/vault` Guide

`internal/vault` owns `vault.sqlite` (schema v9), media archiving, selective-sync scope, FTS5 search, and the read-only `v_*` view API.

For full schema tables and SQL view contracts, see [`docs/data-model.md`](../../docs/data-model.md) and [`docs/vault-contract.md`](../../docs/vault-contract.md).

## File Map

| Area | Files |
|---|---|
| Core store & schema | `vault.go`, `schema.go`, `doctor.go`, `merge.go`, `source_stats.go`, `clone_darwin.go`, `clone_other.go` |
| Ingest, media & derived | `ingest.go`, `media.go`, `derived.go` |
| Selective-sync scope | `scope.go`, `ro_scope.go` |
| Contacts & preferences | `contacts.go`, `contact_detail.go`, `contact_history.go`, `contacts_audit.go`, `prefs.go`, `uiprefs.go` |
| Browsing, queries & FTS5 | `query.go`, `browse.go`, `search.go`, `attachments_view.go` |
| Read-only `v_*` API (`OpenReadOnly`) | `ro_chats.go`, `ro_messages.go`, `ro_contacts.go`, `ro_attachments.go`, `ro_scope.go` |

## Invariants

1. **Append-only Layer 1**: `messages`, `revisions`, and `attachments` never delete archived records on sync or scope changes.
2. **Immutable migrations**: Never edit released entries in `migrations` in `schema.go`; append a new migration version instead.
3. **Read-only contract**: `OpenReadOnly` enforces SQLite `mode=ro` + `PRAGMA query_only = ON`. All `ro_*.go` methods read only `v_*` views so `internal/mcp` stays strictly read-only.
4. **Scope precedence**: `exclude` > `include` > `sync_scope_kinds.mode` > `sync_scope.mode` (default `all`). Presets (`pick`, `curated`, `full`) always preserve per-chat marks in `sync_scope_chats`.
5. **Pure Go (`CGO_ENABLED=0`)**: Uses `modernc.org/sqlite`; do not introduce CGO dependencies.

## Common Test Commands

```bash
go test -race ./internal/vault/...
go test ./internal/vault -run "TestScope|TestPickPreset|TestKindMode"
```
