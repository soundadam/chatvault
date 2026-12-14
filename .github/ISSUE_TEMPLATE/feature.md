---
name: Feature / Iteration Spec
about: Propose a new feature or UX/engineering iteration with domain metadata and acceptance criteria
title: "feat(<scope>): "
labels: enhancement
---

<!-- Reference all domain enums, storage layers, and invariants in docs/domain-reference.md -->

## Motivation

<!-- What real friction or goal does this solve? Keep aligned with ChatVault's "local archive + fast retrieval" positioning. -->

## Affected Layers & Domain Metadata

- **Storage layer**:
  - [ ] Layer 1 (imported: `sources`, `runs`, `messages`, `revisions`, `contacts`, `contact_history`, `attachments`)
  - [ ] Layer 2 (derived / rebuildable: `chats`, `parsed`, search index)
  - [ ] Layer 3 (user prefs / targets: `chat_prefs`, `exports`, `backups`, UI settings)
  - [ ] Schema migration needed? (append-only in `internal/vault/schema.go`; never edit released migrations)
- **Chat kinds involved**: `direct` / `group` / `openim` / `official` / `other`
- **Message kinds involved**: `text` / `image` / `voice` / `video` / `file` / `link` / `quote` / `forward` / `sticker` / `system` / `recall` / `other`
- **Attachment metadata** *(if applicable)*:
  - Roles: `image` / `video` / `file` / `voice` / `thumb`
  - Variants: `thumb` < `std` < `hd` < `orig`
  - Statuses: `stored` / `pending` / `missing`
- **Multi-account impact**: single-account clutter-free, `source_id`-scoped when `len(sources) > 1`
- **Surface**:
  - [ ] `internal/vault`
  - [ ] `internal/parse`
  - [ ] `internal/pipeline`
  - [ ] `internal/export` (`md` / `txt` / `jsonl` / `json`; `relative` / `clone` / `none`; `voice`)
  - [ ] `internal/backup`
  - [ ] `internal/cli` (CLI commands)
  - [ ] `internal/cli/tui*` (TUI screens: wide `>= 96` split / narrow `< 96`, mouse, `?` help modal, `NO_COLOR`)

## Goals

### 1. Data & Query Layer
-

### 2. CLI Surface
-

### 3. TUI Experience
-

## Acceptance Criteria

- [ ] Behavior matches the goals above and preserves existing workflows/backward compatibility.
- [ ] All user-facing filters or hiding rules are user-selectable and reversible (not hardcoded).
- [ ] Pure Go (`CGO_ENABLED=0`) builds cleanly across `darwin/arm64` and `darwin/amd64`.
- [ ] Unit tests cover the new behavior using scratch vaults (`t.TempDir()`).
- [ ] `make ci` passes cleanly (`go mod verify`, `go vet`, `go test`, `go test -race ./...`, `go build`).
- [ ] Does not touch any `.claudeignore`-d packages.
