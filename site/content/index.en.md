---
title: chatvault
excerpt: Merge WeChat and QQ history from your Mac into one local, append-only plaintext SQLite vault. Pick which chats to sync, read them in a calm bilingual terminal UI, export when you want to, or let an AI assistant query them over read-only MCP.
weight: 55
presentation:
  category: "WeChat + QQ history / Local Vault · TUI · MCP · macOS"
  label: Install with Homebrew
  command:
    - brew trust --tap soundadam/tap
    - brew install --cask soundadam/tap/chatvault
  note: Free, Apache-2.0. Everything stays on your Mac. No upload, no telemetry.
registry:
  github: soundadam/chatvault
  homebrew: soundadam/tap/chatvault
  # Swap in the Mintlify URL (for example https://<subdomain>.mintlify.app) once the docs site is live.
  docs: "https://github.com/soundadam/chatvault#readme"
release:
  version: "0.4.0"
  license: Apache-2.0
modules:
  - type: promo
    description: "Your chat history lives on one device, and a new phone, a cleanup or a recalled message each take a piece of it. {title} copies and decrypts the WeChat 4.x and QQ NTQQ for Mac databases and merges them into one plaintext SQLite vault in `~/Documents/ChatVault`, every platform and account side by side. Sync only the chats you choose, run `chatvault` for a calm bilingual terminal UI, try it all first on synthetic data with `chatvault demo`, and let AI assistants read it over read-only MCP."
    line: "{title} {version} is a free {license} command-line tool for Apple silicon and Intel Macs. No account needed. Start with `chatvault demo`."
    actions:
      - label: Docs
        url: "{docs}"
      - label: GitHub
        url: "https://github.com/{github}"

  - type: snapshot
    title: Why chatvault
    body: "WeChat's and QQ's own backups move a whole device and give you nothing you can read. Most export tools dump everything once, and next month you start over. {title} works the other way round. One vault only grows, and each sync appends what is new, usually in about a second. The vault is a standard SQLite file with stable `v_*` views, so `sqlite3`, scripts and AI assistants can read it directly; Markdown and Obsidian exports and encrypted backups are optional."
    note: "The first time you run `chatvault` it walks you through setup: checking your Mac, importing keys for each account and choosing which chats to sync. `chatvault check` says what is still missing. To look around first, `chatvault demo` opens a synthetic WeChat + QQ vault with a guided tour. WeChat 4.x and QQ NTQQ for Mac only. The decrypted vault stays on your Mac, so keep it out of cloud drives and repositories and use `chatvault backup` for copies."
    metrics:
      - value: "~1 s"
        label: A sync with nothing new
      - value: WeChat + QQ
        label: Every platform and account in one vault
      - value: Read-only MCP
        label: AI assistants can read the vault, never change it
      - value: "{version}"
        label: "Current release · {license}"

  - type: section
    title: Append-only, and checkable
    index: 1/4
    lede: "A message keeps the form it first entered the vault in. Recalls and edits are stored as revisions, renamed contacts and groups keep their history, and old databases a client cleans up stay in the vault. Every schema upgrade leaves a snapshot in `.migrations/` first. `chatvault doctor` checks integrity, views, media and backups without changing anything, and `--redact` gives a report you can paste into an issue."

  - type: section
    title: Choose what to keep
    index: 2/4
    lede: "WeChat and QQ accounts sync into the same vault, kept apart by platform and account. On the Scope screen or with `chatvault scope`, decide per account which chats to archive: everything, everything but a few, or only the ones you pick. Excluding a chat only stops new messages; what is archived stays, and including it again fills the gap on the next sync."

  - type: section
    title: A calm, bilingual terminal UI
    index: 3/4
    lede: "Run `chatvault` for seven screens: Chats, Contacts, Media, Search, Scope, Sources and Storage. The default quiet view shows your data and real warnings; press `I` for full explanations, `L` to switch English and Chinese, `T` for the guided tour and `?` for every key. `chatvault demo` opens synthetic data in a temporary folder, with no keys and no access to your vault."

  - type: section
    title: Ready for AI and other tools
    index: 4/4
    lede: "`chatvault mcp` is a read-only stdio MCP server, and `chatvault mcp config --client claude-desktop` prints the config for Claude, Cursor, Codex and other clients. It knows your sync scope and says when a chat is incomplete. Without MCP, query the `v_*` SQL views directly. When you want files, add tiered Markdown or Obsidian exports, or age-encrypted incremental backups."
---
