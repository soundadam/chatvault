<!--
Privacy: this PR is public. Never include real chat contents, contact names,
WeChat/QQ IDs, keys, keys.json/state.json or anything from a real vault's sources/.
Screenshots must come from the synthetic demo (`chatvault demo`).
-->

## Summary

<!-- What does this change and why? Link the issue it closes, e.g. "Closes #123". -->

## Type of change

- [ ] Bug fix
- [ ] New feature / UX change
- [ ] Platform compatibility (new WeChat / QQ / macOS version)
- [ ] Docs, packaging or CI only
- [ ] Refactor with no behavior change

## Testing

- [ ] New or changed behavior is covered by tests that use a scratch vault (`t.TempDir()`), never `~/Documents/ChatVault`.
- [ ] `make ci` passes locally (`go mod verify`, gofmt, `go vet`, `go test`, `go test -race ./...`, build).
- [ ] TUI changes were checked in the demo (`chatvault demo --lang en` and `--lang zh`) at a narrow and a wide terminal width.
- [ ] Manual testing, if any, used `--vault <tmp dir>`.

<!-- Paste the relevant `make ci` / `go test -race` summary lines here. -->

## Schema & data safety

- [ ] No schema change, **or** a new migration was appended at the end of `internal/vault/schema.go` (released migrations are never edited, schema v8 entries stay as they are).
- [ ] Layer 1 (imported data) stays append-only: nothing deletes or rewrites imported messages, contacts or attachments.
- [ ] Parser changes bump that platform's parser version in `internal/parse`.
- [ ] The `v_*` views only gained columns (contract v1 is additive-only).

## Privacy & `.claudeignore` check

- [ ] No logs, errors, tests, fixtures or docs print credential files, keys, `state.json` or other local source state.
- [ ] Test fixtures are synthetic: no real names, IDs or messages.
- [ ] Paths listed in `.claudeignore` were not touched, or the PR says why and a maintainer agreed beforehand.
- [ ] Read-only surfaces (`chatvault mcp`, views) still open the vault with `vault.OpenReadOnly`.

## Notes for reviewers

<!-- Trade-offs, follow-ups, anything that needs a careful look. -->
