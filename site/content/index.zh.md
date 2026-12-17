---
title: chatvault
excerpt: 把 Mac 版微信和 QQ 的聊天记录合进本地只增不减的 SQLite 库，自带双语终端界面与只读 MCP。
weight: 55
presentation:
  category: "微信 + QQ 聊天记录 / 本地 Vault · TUI · MCP · macOS"
  image: social-preview.png
  alt: chatvault 宣传图：展示 v0.5.1 本地只增不减 SQLite 库特性与双语终端界面预览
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
    description: "把 Mac 版微信和 QQ 的聊天记录合进本地一个只增不减的 SQLite 库，自带双语终端界面与只读 MCP。"
    line: "{title} {version} · {license} 开源 · macOS（Apple Silicon / Intel）· 本地运行，不上传，无遥测。"
    actions:
      - label: 在线试玩
        url: "https://soundadam.github.io/chatvault/"
      - label: GitHub 主页
        url: "https://github.com/{github}"
      - label: 完整文档
        url: "{docs}"

  - type: embed
    src: "https://soundadam.github.io/chatvault/?embed=1&tour=0&lang=zh"
    title: "chatvault 在线交互终端界面演示"
    height: 640
    caption: "页内直接体验全部 7 个界面（约 37 KB gzip、纯前端零后端、虚构微信与 QQ 数据）。点进窗口可用键盘操作（`space`、`P`、`1`–`7`、`L`），也可 [全屏打开](https://soundadam.github.io/chatvault/?lang=zh) 或在本地运行 `chatvault demo`。"

  - type: snapshot
    title: 核心思路
    body: "一次性导出工具下个月就得重来。{title} 维护一份只增不减的标准 SQLite 文件（schema v9），每次增量同步约 1 秒；在 `1 策展` 用 `space` 单步开关或 `pick` 纯白名单预设挑出要同步的聊天，Markdown / Obsidian 导出、加密备份和只读 AI 查询都建立在同一份本地库之上。"
    note: "本页仅为项目概览。可直接打开 [在线试玩](https://soundadam.github.io/chatvault/)，或前往 [GitHub 主页](https://github.com/{github}) 与 [文档站]({docs}) 查看安装方式、源码和数据契约。"
    metrics:
      - value: 微信 + QQ
        label: 多平台、多账号合入单库
      - value: ~1 秒
        label: 无新消息时的增量同步
      - value: 只读 MCP
        label: AI 助手安全查询，无法写库
      - value: "{version}"
        label: "当前版本 · {license}"

  - type: section
    title: 下一步
    lede: "通过 Homebrew 安装：`brew trust --tap soundadam/tap && brew install --cask soundadam/tap/chatvault`。想先看效果，前往 [在线试玩](https://soundadam.github.io/chatvault/)；查看完整介绍与源码，前往 [GitHub 主页](https://github.com/{github}) 或 [完整文档]({docs})。"
---
