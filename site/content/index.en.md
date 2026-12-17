---
title: chatvault
excerpt: Merge WeChat and QQ for Mac history into one local, append-only SQLite vault, with a bilingual TUI and read-only MCP.
weight: 55
presentation:
  category: "WeChat + QQ history / Local Vault · TUI · MCP · macOS"
  image: social-preview.png
  alt: chatvault overview banner showing v0.5.1 local append-only SQLite vault highlights and a preview of the bilingual terminal UI
  width: 1280
  height: 640
registry:
  github: soundadam/chatvault
  homebrew: soundadam/tap/chatvault
  docs: "https://chatvault.mintlify.site/"
release:
  version: "0.5.1"
  license: Apache-2.0
modules:
  - type: promo
    description: "Merge WeChat and QQ for Mac history into one local, append-only SQLite vault—with a bilingual TUI and read-only MCP."
    line: "{title} {version} · {license} open source · macOS (Apple silicon & Intel) · 100% local, no upload, no telemetry."
    actions:
      - label: Live Demo
        url: "https://soundadam.github.io/chatvault/"
      - label: GitHub
        url: "https://github.com/{github}"
      - label: Docs
        url: "{docs}"

  - type: embed
    src: "https://soundadam.github.io/chatvault/?embed=1&tour=0&lang=en"
    title: "chatvault interactive terminal UI demo"
    height: 640
    caption: "Interactive 7-screen sandbox running 100% client-side (~37 KB gzipped, synthetic WeChat & QQ data). Click inside to use keys (`space`, `P`, `1`–`7`, `L`), [open full screen](https://soundadam.github.io/chatvault/), or run `chatvault demo` locally."

  - type: snapshot
    title: The idea
    body: "One-off export tools go stale by next month. {title} keeps one append-only SQLite file (schema v9) that catches up in about a second. Pick exactly which chats sync with one-step `space` toggles or the pure-whitelist `pick` preset, then build Markdown / Obsidian exports, encrypted backups, and read-only AI queries on that single local vault."
    note: "This page is a brief overview. Launch the [Live Demo](https://soundadam.github.io/chatvault/), browse [GitHub](https://github.com/{github}) for releases and source, or read the [docs site]({docs}) for full guides and the data contract."
    metrics:
      - value: WeChat + QQ
        label: Multiple platforms & accounts in one vault
      - value: ~1 s
        label: Incremental sync with nothing new
      - value: Read-only MCP
        label: AI assistants read safely, never write
      - value: "{version}"
        label: "Current release · {license}"

  - type: section
    title: Where to go next
    lede: "Install via Homebrew: `brew trust --tap soundadam/tap && brew install --cask soundadam/tap/chatvault`. Try it first in the [Live Demo](https://soundadam.github.io/chatvault/), or head to [GitHub](https://github.com/{github}) and the [Docs]({docs}) for the full walkthrough."
---
