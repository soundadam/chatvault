# Security policy

chatvault keeps a copy of your private message history. We treat every bug that
could leak or damage that history as a security issue.

## Reporting a vulnerability

**Please do not open a public issue.** Report privately through
[GitHub Security Advisories](https://github.com/soundadam/chatvault/security/advisories/new)
("Report a vulnerability" on the repository's Security tab).

Include the chatvault version, macOS version and architecture, and the steps
to reproduce. Reproduce with the synthetic demo (`chatvault demo`,
`chatvault mcp --demo`) or a scratch vault where possible. **Never attach real
chat data, keys, `keys.json`, `state.json` or files from `sources/`.** If
diagnostics help, use `chatvault doctor --redact`.

We aim to acknowledge reports within 7 days and to agree on a disclosure date
with you once a fix is ready. Fixes ship in the latest release only; please
keep chatvault up to date (`brew upgrade --cask chatvault` or
`chatvault update`).

## Supported versions

| Version            | Supported |
| ------------------ | --------- |
| 0.4.x (latest)     | yes       |
| older than 0.4     | no        |

## Threat model

chatvault is **local-first**: it runs on your Mac, reads the WeChat / QQ data
that already exists there, and writes to a folder you own. It has no server,
no account and no telemetry. The only network access is checking for and
installing updates (`chatvault update`; automatic checks are switched with
`chatvault update --auto`).

**What chatvault protects against**

- **Accidental modification of the source apps.** WeChat and QQ data is only
  ever read, from a snapshot copy; chatvault never writes to the apps' folders.
- **Losing history.** Imported messages are append-only: later syncs, scope
  changes or app clean-ups never delete what the vault already holds. Schema
  upgrades take a pre-migration snapshot in `<vault>/.migrations/` first.
- **AI agents changing or wandering outside your data.** `chatvault mcp` opens
  the vault through `vault.OpenReadOnly` (SQLite `mode=ro` plus
  `query_only`), exposes only the stable `v_*` views and the archived files in
  `media/`, never reads `sources/`, and never syncs or writes. Chats you hid
  stay out of results unless the client explicitly asks (`include_hidden`).
- **Secrets leaking into the vault, exports or backups.** Keys are never
  stored in `vault.sqlite`. They and per-source state live under
  `<vault>/sources/<platform>/<account>/` with `0600` permissions, are never
  printed, and are left out of exports and of `chatvault backup` archives.
- **Exposure in off-site copies.** `chatvault backup` writes zstd-compressed
  snapshots with a `.sha256` checksum, encrypted with
  [age](https://age-encryption.org) unless you explicitly pass `--plain`.

**What chatvault does not protect against**

- **Anyone who can read your user account's files.** `vault.sqlite` is a
  plaintext SQLite database by design, so any tool can query it. Protect it
  the way you protect the rest of your home folder: FileVault, a screen lock,
  and care with which apps you grant Full Disk Access.
- **Malware running as you**, or an attacker with administrator access.
- **What an AI agent does with the text it reads.** MCP is read-only, but the
  messages it returns go to whichever model your MCP client uses. Only connect
  clients and models you trust with that data.
- **Copies you make yourself:** plaintext exports, `--plain` backups,
  screenshots.

## Keep the vault out of cloud-sync folders

Do **not** put the vault folder (`~/Documents/ChatVault` by default) in iCloud
Drive, Dropbox, Google Drive, OneDrive or a git repository:

- SQLite in WAL mode keeps state in `vault.sqlite-wal` / `-shm` next to the
  database. A sync client that copies these files while chatvault writes, or
  restores an older copy, can **corrupt the vault**.
- The vault, its `media/` and `sources/` are plaintext; syncing uploads them
  to a third party.

If macOS "Desktop & Documents Folders" iCloud sync is on, `~/Documents` is a
cloud folder: move the vault with `--vault` / `CHATVAULT_HOME`.
`chatvault doctor` warns when the vault sits in a known cloud-drive folder.
For an off-site copy, point `chatvault backup` at the cloud folder instead; it
writes finished, checksummed (and by default encrypted) snapshots.

## Scope

In scope: chatvault itself (CLI, TUI, MCP server, exports, backups), the
release artifacts and the Homebrew cask. Out of scope: WeChat, QQ, macOS, MCP
clients and AI models, and reports that require an attacker who already runs
code as your user.
