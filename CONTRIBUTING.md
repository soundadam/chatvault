# Contributing to chatvault

Thanks for helping. chatvault handles people's private message history, so the
rules below put safety and privacy first. Please read them before your first PR.

## Ground rules

- **Never use real data in issues, PRs, tests or screenshots.** Use the
  synthetic demo (`chatvault demo`, `chatvault mcp --demo`) or made-up fixtures.
- **Never touch the real vault while developing.** Always pass
  `--vault <tmp dir>` (or set `CHATVAULT_HOME`), never run a dev build against
  `~/Documents/ChatVault`.
- **Never log or print credential files or local source state** (keys,
  `keys.json`, `state.json`, anything under `sources/`), not even in debug
  output or test failures.
- Security issues go through [SECURITY.md](SECURITY.md), not public issues.

## Development setup

Requirements: macOS 12+ (Apple Silicon or Intel), **Go 1.26+** (the module says
`go 1.26.0`; the toolchain pinned in `go.mod` is Go 1.27.x and is fetched
automatically). The build is pure Go (`CGO_ENABLED=0`); no C toolchain needed.
`ffmpeg` is optional and only used for voice playback and exports.

```bash
git clone https://github.com/soundadam/chatvault.git
cd chatvault
make build                       # -> bin/chatvault
bin/chatvault demo --lang en     # synthetic vault in a temp dir, deleted on exit
bin/chatvault --vault "$(mktemp -d)" check
```

| Command        | What it runs                                                        |
| -------------- | ------------------------------------------------------------------- |
| `make check`   | gofmt check, `go vet`, `go test ./...`; run before every commit     |
| `make ci`      | `go mod verify` + `make check` + `go test -race ./...` + build (CI) |
| `make install` | build and install into `~/.local/bin`                               |

CI runs `make ci` on macOS for every push and PR.

## Architecture in one screen

```
cmd/chatvault        entry point
internal/source      multi-platform Driver interface and registry
internal/wechat      WeChat 4.x local archive reader
internal/qq          QQ (NTQQ) local archive reader
internal/pipeline    sync stages, scope backfill
internal/parse       per-platform message parsers (versioned)
internal/vault       schema, ingest, queries, FTS5 search, v_* views, OpenReadOnly
internal/export      Markdown / JSONL / TXT / JSON exports
internal/mcp         read-only stdio MCP server
internal/view        labels, filters and setup checks shared by the CLI and TUI
internal/tui         the Bubble Tea v2 TUI (layout primitives in internal/tui/kit)
internal/cli         cobra commands and terminal/JSON output
```

Everything lands in one plaintext SQLite file, `vault.sqlite`, organised in
three layers:

1. **Layer 1, imported (append-only).** Sources, runs, messages, revisions,
   contacts, contact history, attachments. Never deleted or overwritten; a
   changed message becomes a new revision.
2. **Layer 2, derived (rebuildable).** Chats, parsed messages, the full-text
   index, the chat catalog. Safe to drop and rebuild from Layer 1.
3. **Layer 3, user state.** Chat preferences, export and backup targets, UI
   preferences, sync scope.

Readers (`chatvault mcp`, external tools) go through `vault.OpenReadOnly` and
the stable `v_*` views. See [docs/data-model.md](docs/data-model.md),
[docs/vault-contract.md](docs/vault-contract.md) and
[docs/domain-reference.md](docs/domain-reference.md).

## Schema and parser changes

- The schema version is a forward-only counter. **Never edit a released
  migration** in `internal/vault/schema.go`; append a new one at the end.
- A migration must never delete or rewrite Layer 1 rows.
- `v_*` view columns are additive-only (contract v1).
- Changing how messages are parsed means bumping that platform's parser
  version in `internal/parse`; chatvault then rebuilds `parsed` for that
  platform only.

## Tests

- Every behavior change comes with a test. Tests build a scratch vault in
  `t.TempDir()`; they must never read `~/Documents/ChatVault`, real WeChat/QQ
  data or anything in `$HOME`.
- Fixtures are synthetic. No real names, IDs or messages.
- Run `make check` before committing and `make ci` (includes `-race`) before
  opening the PR.

## Sensitive areas

The parts of the code that deal with local keys and decryption are listed in
`.claudeignore` so that AI coding assistants do not read them. Treat them the
same way: open an issue and agree on the change with a maintainer before
sending a PR that touches them, and do not paste their internals into issues.

## Commit style

Short, imperative subjects prefixed with the area, as in the existing history:

```
feat(cli): first-run onboarding and Storage hub
fix(tui): restore k navigation on Sources
vault: add v_chat_scope view
docs: bilingual README
```

Keep unrelated changes in separate commits. Mention user-visible changes in
the `Unreleased` section of [CHANGELOG.md](CHANGELOG.md).

## Pull requests

Fill in the PR template. Keep PRs focused, include before/after demo
screenshots for TUI changes (`scripts/capture-screenshots.py` renders the demo
to SVG/PNG), and say what you tested. By contributing you agree that your work
is licensed under the [Apache License 2.0](LICENSE).
