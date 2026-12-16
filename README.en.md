<div align="center">

# chatvault

**Merge your WeChat and QQ history on the Mac into one append-only SQLite vault that you own.**<br>
Terminal UI with full-text search · selective sync · read-only MCP for AI assistants · optional exports and encrypted backups

[简体中文](README.md) | English

[![CI](https://github.com/soundadam/chatvault/actions/workflows/ci.yml/badge.svg)](https://github.com/soundadam/chatvault/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/soundadam/chatvault?include_prereleases&sort=semver)](https://github.com/soundadam/chatvault/releases)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![macOS 12+](https://img.shields.io/badge/macOS-12%2B-lightgrey?logo=apple)](#install)
[![Pure Go](https://img.shields.io/badge/pure%20Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](CONTRIBUTING.md)
[![MCP](https://img.shields.io/badge/MCP-read--only-6E56CF)](#read-only-mcp)

</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/en/tui-chats-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/en/tui-chats-light.png">
    <img src="docs/assets/en/tui-chats-light.png" width="860" alt="The chatvault terminal UI on the Chats tab: WeChat and QQ conversations on the left, a live preview of the selected chat on the right (synthetic demo data)">
  </picture>
  <br>
  <sub>Screenshots show the synthetic data of <code>chatvault demo</code>, never real chats. No install needed to look around: <a href="https://soundadam.github.io/chatvault/">try the live web TUI</a> · <a href="https://chatvault.mintlify.site/">full docs</a>.</sub>
</p>

<details>
<summary><b>More screenshots: Curate, Search, Storage and the 7-stop tour</b></summary>
<br>

| 1 Curate | 5 Search | 7 Storage |
| :---: | :---: | :---: |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/en/tui-curate-dark.png"><img src="docs/assets/en/tui-curate-light.png" alt="Curate tab: space turns chats on or off for sync, category pills on top, and a Details pane saying whether each chat syncs"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/en/tui-search-dark.png"><img src="docs/assets/en/tui-search-light.png" alt="Search tab: one query across WeChat and QQ, with the context of the selected hit below"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/en/tui-storage-dark.png"><img src="docs/assets/en/tui-storage-light.png" alt="Storage tab: space used by the vault, media and caches, with cache cleanup"></picture> |

<p align="center"><img src="docs/assets/en/demo-tour.gif" width="760" alt="Animated 7-stop tour of chatvault demo: Curate, Chats, Contacts, Media, Search, Sources and Storage"></p>

</details>

## 30-second quickstart

```bash
brew trust --tap soundadam/tap && brew install --cask soundadam/tap/chatvault
chatvault demo --lang en   # synthetic data + 7-stop tour; reads nothing on your Mac (or: chatvault mcp --demo)
chatvault                  # the real UI; first run starts onboarding, press s to sync
```

## Highlights

| | |
| --- | --- |
| **Two platforms, one vault** | WeChat 4.x and QQ (NTQQ) for Mac, several accounts each, in a single `vault.sqlite` |
| **Append-only** | Messages recalled, edited or deleted on the phone stay in the vault; edits go to `revisions` |
| **Read-only snapshots** | Reads a snapshot copy of the app data and never writes to the apps' folders |
| **Fast** | Unchanged databases are skipped; a daily incremental sync usually takes a second or two |
| **Selective sync** | Fetch the chat list first, then pick the contacts and groups worth keeping; re-include later with automatic backfill |
| **Full-text search** | FTS5 index across every platform and account, jump straight to the context |
| **Read-only MCP** | Lets Claude, Cursor and other assistants search your chats, but never change the vault |
| **Media archive** | Images, video, files and voice deduplicated by content hash; pure-Go voice decoding, played with `enter` from the TUI |
| **Optional outputs** | Incremental Markdown / JSONL / TXT / JSON exports; zstd + age encrypted backups |
| **Bilingual** | Switch English ↔ Chinese any time with `L`; a single pure-Go binary, no CGO |

## How it works

```mermaid
flowchart LR
    S["WeChat / QQ<br/>(read-only snapshot)"] --> V["vault.sqlite<br/>Layer 1 imported (append-only)<br/>Layer 2 derived (rebuildable)<br/>Layer 3 user state<br/>+ media/"]
    V --> TUI[TUI]
    V --> CLI[CLI]
    V --> MCP[Read-Only MCP]
    V --> EXP[Optional Exports]
    V --> BAK[Encrypted Backups]
```

See [docs/data-model.md](docs/data-model.md) and [docs/vault-contract.md](docs/vault-contract.md) for the data model and the read-only view contract.

## Install

Requires **macOS 12+** (Apple Silicon or Intel) and **WeChat 4.x for Mac** or **QQ (NTQQ) for Mac**.

```bash
brew trust --tap soundadam/tap
brew install --cask soundadam/tap/chatvault
```

Update with `chatvault update` (or `brew upgrade --cask chatvault`). To build from source, `make build` produces `bin/chatvault`; see [CONTRIBUTING.md](CONTRIBUTING.md).

## First sync

Run `chatvault`. The first run opens Onboarding, which checks your accounts, reads the keys and syncs step by step. The same from the command line:

```bash
chatvault check                       # what is missing and how to fix it; every FAIL says what to do next
chatvault keys extract                # read WeChat's database keys; stored only on this Mac under sources/ (0600)
chatvault keys extract --platform qq  # the same for QQ; have a key file? chatvault keys import <file>
chatvault sync                        # copy, merge, parse, archive media, run configured exports and backups
```

To **pick chats before syncing messages** (selective sync):

```bash
chatvault sync --catalog              # contacts and the chat list only, no messages
chatvault scope preset pick           # manual: only the chats you include (curated = one-to-one chats too, full = everything)
chatvault scope include "Family" 3    # turn chats on; scope exclude / scope clear undo or drop marks
chatvault sync                        # stores the chats turned on; chats turned on later are backfilled
```

In the TUI the same choice lives on **1 Curate**: `space` turns a chat on or off, `P` cycles the manual / direct all / all chats presets, and `s` syncs now.

Turning a chat off only stops new messages from being stored; it never deletes what the vault holds. Such chats show as **paused**: the TUI shows the chats that sync by default and `V` (`V paused`) adds the paused ones.

## Terminal UI

| Tab | What it is for |
| --- | --- |
| `1` Curate | Turn on or off the chats sync stores, the TUI shows and MCP reads; with several accounts, account pills on top and `A` switches |
| `2` Chats | Chat list with live preview; aliases, folders, hiding; `y` copies the month |
| `3` Contacts | Contact triage, former names, people who only speak in groups |
| `4` Media | Images, files, voice and video; filter missing items |
| `5` Search | Full-text search across platforms, jump to context |
| `6` Sources | Detect WeChat / QQ accounts, read keys; `s sync this` syncs just that account |
| `7` Storage | Disk usage per part, cache cleanup |

| Global key | |
| --- | --- |
| `s` | Sync every configured account (one account: `s` on `6` Sources) |
| `A` | With several accounts: on 2–5 a view filter only; on 1 Curate, the account Curate shows; neither changes what `s` syncs |
| `ctrl+k` | Search |
| `E` | Export drawer: export once or save a target (Curate, Chats list, reader) |
| `V` | Show paused chats too (Chats, Contacts, Media, Search) |
| `L` | English ↔ 中文 |
| `I` | Quiet / Detailed hints (Quiet by default, saved in `ui_prefs`) |
| `T` | 7-stop tour |
| `?` | Key guide |

## Read-only MCP

`chatvault mcp` opens the vault read-only (`vault.OpenReadOnly`), reads only the `v_*` views and the files archived in `media/`, and never writes, syncs or touches `sources/`. `list_chats`, `find_contacts` and `search_messages` read the chats that sync by default; `include_out_of_scope: true` adds paused chats.

```bash
chatvault mcp --demo                              # try it on synthetic data first
chatvault mcp config --client claude-code         # also generic, claude-desktop, cursor, codex, antigravity
chatvault mcp test                                # self-test the MCP server
```

Tools: `list_sources`, `find_contacts`, `list_chats` (`since` / `until` / `sort`), `search_messages`, `get_messages` and `get_attachment` (`include_content` hands images and other content straight to multimodal models). There is also an agent skill: [skills/chatvault/SKILL.md](skills/chatvault/SKILL.md).

## Exports, backups and maintenance

```bash
chatvault export add notes --format md --dir ~/Documents/Chats      # optional: incremental md / jsonl / txt / json
chatvault backup keygen ~/.config/chatvault/backup.key              # encryption key; keep it out of the backup folder
chatvault backup add nas --dir /Volumes/backup/ChatVault --recipients-file ~/.config/chatvault/backup.key
chatvault doctor --deep                                             # health check; --redact output is safe for issues
chatvault merge ~/Old/ChatVault --dry-run                           # merge another vault, preview first
```

- **Backups**: `VACUUM INTO` snapshots, zstd compressed, age encrypted by default (`--plain` to opt out), each with a `.sha256`.
- **Upgrade safety**: a snapshot goes to `<vault>/.migrations/` before every schema migration; an older binary refuses a newer vault instead of changing it.
- **Doctor**: `chatvault doctor` takes `--deep`, `--verify-media`, `--redact`, `--rebuild-derived` and `--salvage <dest>`, and warns when the vault sits in a cloud-drive folder.

## Vault layout

`~/Documents/ChatVault` by default; change it with `--vault` or `$CHATVAULT_HOME`:

```
~/Documents/ChatVault/
├── vault.sqlite        # the single source of truth: plaintext SQLite (WAL) + v_* read-only views
├── media/<sha256[:2]>/ # attachments deduplicated by content hash, never modified
├── cache/              # derived caches such as playable voice copies; safe to clean
├── sources/            # per platform/account snapshots, keys and state (0600, never exported or backed up)
├── .migrations/        # snapshots taken before schema migrations
└── export/             # optional exports, if configured
```

> [!WARNING]
> **Privacy and cloud drives.** `vault.sqlite` is a plaintext database; protect your Mac with FileVault. **Do not put the vault folder in iCloud Drive, Dropbox, Google Drive, OneDrive or a git repository**: a sync client copying SQLite files mid-write can corrupt the vault, and it uploads your chats in plaintext to a third party. With iCloud "Desktop & Documents Folders" on, `~/Documents` itself is a cloud folder, so move the vault with `--vault`. For an off-site copy, point `chatvault backup` (encrypted by default) at the cloud folder instead.

The full threat model is in [SECURITY.md](SECURITY.md).

## Links

- Live demo: [soundadam.github.io/chatvault](https://soundadam.github.io/chatvault/) (pure client-side sandbox, nothing leaves your browser)
- Docs: [chatvault.mintlify.site](https://chatvault.mintlify.site/) · repo docs: [docs/](docs/) ([data model](docs/data-model.md) · [vault contract](docs/vault-contract.md) · [domain reference](docs/domain-reference.md))
- Homepage: [soundadam.com/projects/chatvault](https://soundadam.com/projects/chatvault/) ([中文](https://soundadam.com/zh/projects/chatvault/))
- [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) · [Security policy](SECURITY.md) · [Open an issue](https://github.com/soundadam/chatvault/issues/new/choose)
- Screenshots are generated from `chatvault demo` by [scripts/capture-screenshots.py](scripts/capture-screenshots.py)

## License

Apache-2.0; see [LICENSE](LICENSE) and [NOTICE](NOTICE). chatvault is an independent project, not affiliated with Tencent.
