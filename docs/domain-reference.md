# Domain Reference & Iteration Cheatsheet

Quick reference of ChatVault's recurring domain metadata, enum values, storage layers, and engineering invariants—designed to make authoring issues, specs, and PRs fast and consistent.

> For deep storage and migration details, see [data-model.md](data-model.md).

---

## 1. Product Positioning

ChatVault is a **local chat archive & fast retrieval tool** (*Vault & Index*), not a manual CRM:
- **Archive first**: keep messages, revisions, and media assets append-only and intact.
- **Retrieve fast**: prioritize full-text search, filename search, and user-selectable filtering over forcing manual upfront organization.
- **Light, optional metadata**: `alias`, `folder`, `hidden`, `tags`, and `note` exist to keep exports stable and let users organize only what they care about.
- **Never hardcode noise suppression**: expose reversible, user-selectable filters so each user decides which kinds or chats to mute/hide.

---

## 2. Three-Layer Storage Architecture (`vault.sqlite`)

Current schema version: **`6`** (`PRAGMA user_version` in [internal/vault/schema.go](../internal/vault/schema.go)).

| Layer | Tables | Mutability | When to touch |
|---|---|---|---|
| **Layer 1 (Imported)** | `sources`, `runs`, `messages`, `revisions`, `contacts`, `contact_history`, `attachments` | Append-only (monotonically upgraded for `attachments`) | Never drop or rewrite raw source data |
| **Layer 2 (Derived)** | `chats`, `parsed`, `messages_fts`, `search_state` | Rebuildable from Layer 1 | Bump `parse.Version` or run incremental backfill (`EnsureSearchIndex` for search) |
| **Layer 3 (User)** | `chat_prefs`, `exports`, `export_files`, `backups`, `ui_prefs` (saved TUI views) | User-owned configuration | Never overwritten by `sync` |

**Schema rules**:
- Never edit a released migration (`migrations[0..5]`); always append a new migration at the end.
- Editing `chat_prefs.alias`, `folder`, or `hidden` bumps `chat_prefs.updated_at` (UnixNano) so exports update. Editing `tags`, `note`, or `reviewed_*` leaves `updated_at` untouched (but is hashed into backup state).

---

## 3. Common Domain Metadata & Enums

### Chat Kinds (`chats.kind` — `vault.ChatKind`)
| Value | Rule (`username` pattern) | Typical examples |
|---|---|---|
| `direct` | `wxid_*` or no `@` | 1-on-1 personal chats, `filehelper` |
| `group` | `*@chatroom` | Group chats |
| `openim` | `*@openim` | WeCom / enterprise / brand store accounts |
| `official` | `gh_*` | Official / subscription / service accounts |
| `other` | Any other pattern | System or unrecognized entities |

### Message Kinds (`parsed.kind` — `internal/parse/parse.go`)
| Category | Values |
|---|---|
| Text & conversation | `text`, `quote`, `forward`, `call`, `system`, `recall`, `pat`, `solitaire` |
| Media & files | `image`, `voice`, `video`, `file`, `sticker` |
| Rich cards & links | `link`, `miniprogram`, `channels`, `card`, `location`, `transfer`, `redpacket`, `app` |
| Fallback / state | `other`, `pending` *(not yet parsed)* |

### Media Attachments (`attachments` table)
- **Roles (`attachments.role`)**: `image`, `video`, `file`, `voice`, `thumb`
- **Variants (`attachments.variant`, monotonic upgrade order)**: `thumb` < `std` < `hd` < `orig`
- **Statuses (`attachments.status`)**: `stored`, `pending`, `missing`
- **On-disk vault paths**:
  - Archived blobs (Layer 1, content-addressed, read-only): `media/<sha256[:2]>/<sha256>.<ext>`
  - Derived playable audio cache (safe to delete): `cache/audio/<sha256[:2]>/<sha256>.<m4a|mp3|wav>`

### Contacts & User Preferences (`contacts`, `contact_history`, `chat_prefs`)
- **Identity key**: `(source_id, username)` — covers both chats and group-only speakers (`kind = member` in CSV exports).
- **Display name precedence**: `chat_prefs.alias` → `contacts.name` (`remark` → `nickname` → platform `alias`) → `username`.
- **User columns (`chat_prefs`)**: `alias`, `folder`, `hidden`, `tags` (normalized comma-separated), `note`, `reviewed_name`, `reviewed_at`, `updated_at`.
- **Contact signals**:
  - *Drifted*: upstream `contacts.name` changed after `reviewed_at` / `updated_at`.
  - *Collision*: two usernames in the same `source_id` share an effective display name (case-insensitive).
  - *Group-only*: sender in group messages with no direct chat row in `chats`.

### Export & Backup Options
- **Export formats (`export.Formats`)**: `md`, `txt`, `jsonl`, `json`
- **Export media modes (`export.MediaModes`)**: `relative` (default), `clone` (self-contained `_assets/` via APFS clonefile, Obsidian-friendly), `none`
- **Export voice modes (`export.VoiceFormats`)**: `orig` (default), `m4a`, `mp3`, `wav`
- **Backup modes**: `age`-encrypted (default) or `--plain`, optional `--include-media` (incremental, manifest/HMAC-tagged)

### Multi-Account Identity (`sources` table)
- Every imported/derived/user record is scoped by `source_id` (`UNIQUE(platform, account)`).
- Account directory ID format: `<wxid>_<4-hex>` (username strips the `_<4-hex>` suffix).
- Single-account vaults should show zero extra UI chrome; multi-account disambiguation activates only when `len(sources) > 1` or `--account` is passed.

---

## 4. TUI & CLI Conventions

- **Stack**: Bubble Tea v2 + Lipgloss v2 (`internal/cli/tui/` stateless theme/panel/nav/help primitives).
- **Layout**:
  - Wide (`width >= 96` cols): rounded-border split pane (`left` list + `right` preview/inspector).
  - Narrow (`width < 96` cols): single-pane drill-down (`enter` into detail, `esc` back).
  - Full mouse support (tab click, row click, pane focus, scroll wheel) + `NO_COLOR` graceful degradation.
  - `?` / `F1` opens the centered modal keyboard guide.
- **Async discipline**: never run SQLite scans or I/O synchronously inside `Update()`; use `tea.Cmd` with monotonic sequence counters (`seq`) to drop stale results.
- **CLI help groups**: `groupSync` (`sync`), `groupBrowse` (`browse and organise`), `groupSetup` (`setup`).

---

## 5. Hard Engineering Guardrails (Checklist for Every Issue / PR)

- [ ] **Pure Go (`CGO_ENABLED=0`)**: must cross-compile cleanly for `darwin/arm64` and `darwin/amd64` on Linux CI (`scripts/package.sh`).
- [ ] **Third-party licenses**: any new Go module dependency must include a license file so `THIRD_PARTY_LICENSES` generation in release builds succeeds.
- [ ] **Package isolation**: core feature PRs must not touch platform integration packages excluded by `.claudeignore`.
- [ ] **Test safety**: tests always run against scratch vaults (`t.TempDir()` / `--vault <dir>`), never `~/Documents/ChatVault`.
- [ ] **Privacy**: never print or commit secrets, personal names, usernames/IDs, or private chat content.
- [ ] **Verification**: `make ci` (`go mod verify`, `go vet`, `go test`, `go test -race ./...`, `go build`) passes cleanly.

---

## 6. Quick Copy-Paste Spec Skeleton

```markdown
## Motivation
<What user friction or goal does this solve? 2–4 sentences.>

## Affected Layers & Metadata
- Storage layer: [ ] Layer 1  [ ] Layer 2 (migration vN / derived)  [ ] Layer 3 (user prefs)
- Chat kinds: direct / group / openim / official / other
- Message kinds: text / file / link / quote / image / voice / video / ...
- Attachment roles/statuses: image / video / file / voice · stored / pending / missing
- Surface: [ ] vault  [ ] pipeline  [ ] export  [ ] backup  [ ] CLI  [ ] TUI

## Goals
### 1. Data / Query Layer
...
### 2. CLI Surface
...
### 3. TUI Experience (wide >= 96 & narrow < 96, mouse, help modal)
...

## Acceptance Criteria
- [ ] ...
- [ ] `make ci` passes cleanly (including `-race` tests).
- [ ] Does not touch any `.claudeignore`-d packages.
```
