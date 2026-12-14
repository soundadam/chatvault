---
name: Bug Report
about: Report a bug or edge case in ChatVault
title: "fix(<scope>): "
labels: bug
---

<!-- Privacy reminder: NEVER paste personal chat contents, real contact names, usernames/wxids, or keys/config secrets. -->

## Summary

<!-- Clear, concise description of what went wrong and what you expected instead. -->

## Environment

- `chatvault version`:
- macOS version & arch (`arm64` / `amd64`):
- Vault schema version (from `chatvault check`):
- Number of local accounts (`1` or `2+`):
- Terminal emulator & width (if TUI bug):

## Affected Area & Metadata

- **Component**: `sync` / `media` / `search` / `export` / `backup` / `contacts` / `tui` / `check` / `cli`
- **Chat kind** *(if relevant)*: `direct` / `group` / `openim` / `official` / `other`
- **Message / attachment kind** *(if relevant)*: `text` / `image` / `voice` / `video` / `file` / `quote` / `link` / `other`

## Steps to Reproduce

1.
2.
3.

## Expected vs. Actual Behavior

- **Expected**:
- **Actual**:

## Acceptance Criteria

- [ ] Root cause fixed with a regression test using a scratch vault (`t.TempDir()`).
- [ ] `make ci` passes cleanly (including `-race`).
- [ ] Does not touch any `.claudeignore`-d packages (unless explicitly scoped there).
