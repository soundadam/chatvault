<div align="center">

# chatvault

**把 Mac 上的微信与 QQ 聊天记录，合并进一个只增不减、属于你自己的本地 SQLite 库。**<br>
终端界面浏览与全文搜索 · 定向同步 · 只读 MCP 给 AI 助手 · 可选导出与加密备份

简体中文 | [English](README.en.md)

[![CI](https://github.com/soundadam/chatvault/actions/workflows/ci.yml/badge.svg)](https://github.com/soundadam/chatvault/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/soundadam/chatvault?include_prereleases&sort=semver)](https://github.com/soundadam/chatvault/releases)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![macOS 12+](https://img.shields.io/badge/macOS-12%2B-lightgrey?logo=apple)](#安装)
[![Pure Go](https://img.shields.io/badge/pure%20Go-CGO__ENABLED%3D0-00ADD8?logo=go&logoColor=white)](CONTRIBUTING.md)
[![MCP](https://img.shields.io/badge/MCP-read--only-6E56CF)](#只读-mcp)

</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/tui-chats-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/tui-chats-light.png">
    <img src="docs/assets/tui-chats-light.png" width="860" alt="chatvault 终端界面的「会话」页：左侧是微信和 QQ 的会话列表，右侧实时预览选中会话的消息（合成演示数据）">
  </picture>
  <br>
  <sub>截图来自 <code>chatvault demo</code> 的合成数据，不含任何真实聊天。不想安装？<a href="https://soundadam.github.io/chatvault/">在线试玩网页版 TUI</a> · <a href="https://chatvault.mintlify.site/">完整文档站</a>。</sub>
</p>

<details>
<summary><b>更多截图：策展、搜索、存储，以及 7 步导览动画</b></summary>
<br>

| 1 策展 | 5 搜索 | 7 存储 |
| :---: | :---: | :---: |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tui-curate-dark.png"><img src="docs/assets/tui-curate-light.png" alt="策展页：按 space 开关要同步的聊天，上方按类型分类，右侧详情说明每个聊天是否在同步"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tui-search-dark.png"><img src="docs/assets/tui-search-light.png" alt="搜索页：一次搜遍微信和 QQ，下方显示命中消息的上下文"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/tui-storage-dark.png"><img src="docs/assets/tui-storage-light.png" alt="存储页：vault、媒体和缓存各占多少空间，可一键清理缓存"></picture> |

<p align="center"><img src="docs/assets/demo-tour.gif" width="760" alt="chatvault demo 的 7 步导览动画：依次介绍策展、聊天、联系人、媒体、搜索、来源和存储七个页面"></p>

</details>

## 30 秒上手

```bash
brew trust --tap soundadam/tap && brew install --cask soundadam/tap/chatvault
chatvault demo      # 合成数据 + 7 步导览，不读取本机任何数据（或 chatvault mcp --demo 先试 AI 接入）
chatvault           # 打开真正的界面，首次运行有引导，按 s 同步
```

## 亮点

| | |
| --- | --- |
| **两个平台，一个库** | Mac 版微信 4.x 与 QQ（NTQQ），多账号，合并进同一个 `vault.sqlite` |
| **只增不减** | 消息被撤回、修改或在手机上删掉，vault 里的原文依然在；修改记入 `revisions` |
| **只读快照** | 从微信/QQ 数据的快照副本读取，绝不写回 App 的目录 |
| **快** | 未变化的数据库直接跳过；日常增量同步通常一两秒 |
| **定向同步** | 先拉聊天列表，再挑要存的联系人和群，避开广告群；随时加回并自动补齐历史 |
| **全文搜索** | FTS5 索引，一次搜遍所有平台和账号，直接跳到上下文 |
| **只读 MCP** | 让 Claude、Cursor 等 AI 助手检索聊天，但永远无法改动 vault |
| **媒体归档** | 图片、视频、文件、语音按内容哈希去重保存；语音纯 Go 解码，在界面里按 `enter` 即可播放 |
| **可选输出** | Markdown / JSONL / TXT / JSON 增量导出；zstd 压缩 + age 加密备份 |
| **双语** | 界面中英文随时按 `L` 切换；纯 Go 单文件，无需 CGO |

## 工作原理

```mermaid
flowchart LR
    S["WeChat / QQ<br/>(read-only snapshot)"] --> V["vault.sqlite<br/>Layer 1 导入（只增不减）<br/>Layer 2 派生（可重建）<br/>Layer 3 用户设置<br/>+ media/"]
    V --> TUI[TUI]
    V --> CLI[CLI]
    V --> MCP[Read-Only MCP]
    V --> EXP[Optional Exports]
    V --> BAK[Encrypted Backups]
```

数据模型与只读视图契约见 [docs/data-model.md](docs/data-model.md) 与 [docs/vault-contract.md](docs/vault-contract.md)。

## 安装

需要 **macOS 12+**（Apple Silicon 或 Intel），以及 **Mac 版微信 4.x** 或 **Mac 版 QQ（NTQQ）**。

```bash
brew trust --tap soundadam/tap
brew install --cask soundadam/tap/chatvault
```

之后用 `chatvault update`（或 `brew upgrade --cask chatvault`）更新。从源码构建：`make build` 生成 `bin/chatvault`，详见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 第一次同步

直接运行 `chatvault`，首次会进入引导页（Onboarding），一步步检查账号、读取 key 并同步。命令行等价操作：

```bash
chatvault check                       # 缺什么、怎么补，每个 FAIL 下面都有下一步
chatvault keys extract                # 读取微信数据库 key，只存在本机 sources/（0600）
chatvault keys extract --platform qq  # QQ 同理；已有 key 文件可用 chatvault keys import <文件>
chatvault sync                        # 复制、合并、解析、归档媒体，并运行已配置的导出与备份
```

想**先挑聊天再同步消息**（定向同步）：

```bash
chatvault sync --catalog              # 只拉联系人和聊天列表，不写消息
chatvault scope preset pick           # 仅手动选：只同步你逐个加入的聊天（curated 单聊全选，full 全部同步）
chatvault scope include "家人群" 3     # 开启同步；scope exclude / scope clear 取消或清除标记
chatvault sync                        # 只入库开启同步的聊天；之后再开启的会自动补齐历史
```

界面里同样的选择在 **1 策展**：`space` 开关一个聊天，`P` 在仅手动选 / 单聊全选 / 全部同步三种预设间切换，`s` 立即同步。

取消同步只会停止存新消息，从不删除 vault 已有内容：这样的聊天显示为「已停」，界面默认只显示同步中的聊天，按 `V`（`V 显示已停`）可连已停的一起看。

## 终端界面

| 页面 | 用途 |
| --- | --- |
| `1` 策展 Curate | 开关要同步、显示、给 MCP 读的聊天；多账号时顶部有账号标签，`A` 切换 |
| `2` 会话 Chats | 会话列表与实时预览，别名、文件夹、隐藏，`y` 复制当月 |
| `3` 联系人 Contacts | 联系人整理、曾用名、只在群里说话的人 |
| `4` 媒体 Media | 图片、文件、语音、视频，缺失项筛选 |
| `5` 搜索 Search | 跨平台全文搜索，跳到上下文 |
| `6` 来源 Sources | 检测微信/QQ 账号、读取 key，`s 同步此项` 只同步这一个账号 |
| `7` 存储 Storage | 各部分占用空间，清理缓存 |

| 全局按键 | |
| --- | --- |
| `s` | 同步所有已配置账号（单个账号在 `6` 来源按 `s`） |
| `A` | 多账号时：在 2–5 页只筛选显示哪个账号；在 1 策展切换策展的账号；都不影响 `s` 同步哪些账号 |
| `ctrl+k` | 搜索 |
| `E` | 导出抽屉：一次性导出或存为导出目标（策展、会话列表、阅读器） |
| `V` | 连已停的聊天一起看（会话、联系人、媒体、搜索） |
| `L` | 中文 ↔ English |
| `I` | 简洁 / 详细提示（默认简洁，保存在 `ui_prefs`） |
| `T` | 7 步导览 |
| `?` | 按键指南 |

## 只读 MCP

`chatvault mcp` 以只读方式打开 vault（`vault.OpenReadOnly`），只读取 `v_*` 视图与 `media/` 中归档的文件，从不写库、不同步、不碰 `sources/`。`list_chats`、`find_contacts`、`search_messages` 默认只读同步中的聊天，传 `include_out_of_scope: true` 才包含已停的聊天。

```bash
chatvault mcp --demo                              # 先用合成数据试
chatvault mcp config --client claude-code         # 也支持 generic、claude-desktop、cursor、codex、antigravity
chatvault mcp test                                # 自检 MCP 服务端
```

工具：`list_sources`、`find_contacts`、`list_chats`（`since` / `until` / `sort`）、`search_messages`、`get_messages`、`get_attachment`（`include_content` 可把图片等内容直接交给多模态模型）。另有 Agent Skill：[skills/chatvault/SKILL.md](skills/chatvault/SKILL.md)。

## 导出、备份与维护

```bash
chatvault export add notes --format md --dir ~/Documents/聊天记录   # 可选：增量导出 md / jsonl / txt / json
chatvault backup keygen ~/.config/chatvault/backup.key             # 加密密钥，留在本机，不要放进备份目录
chatvault backup add nas --dir /Volumes/backup/ChatVault --recipients-file ~/.config/chatvault/backup.key
chatvault doctor --deep                                            # 体检；--redact 输出可安全贴到 issue
chatvault merge ~/Old/ChatVault --dry-run                          # 合并另一份 vault，先预演
```

- **备份**：`VACUUM INTO` 快照，zstd 压缩，默认 age 加密（不加密需显式 `--plain`），附 `.sha256`。
- **升级保护**：库结构升级前自动在 `<vault>/.migrations/` 留快照；旧版本打开新库会被拒绝，不会改动它。
- **体检**：`chatvault doctor` 支持 `--deep`、`--verify-media`、`--redact`、`--rebuild-derived`、`--salvage <dest>`，并在 vault 位于云盘目录时警告。

## Vault 目录

默认在 `~/Documents/ChatVault`，可用 `--vault` 或 `$CHATVAULT_HOME` 指定：

```
~/Documents/ChatVault/
├── vault.sqlite        # 唯一的真相：明文 SQLite（WAL）+ v_* 只读视图
├── media/<sha256前2位>/  # 按内容哈希去重的附件，只增不改
├── cache/              # 语音可播放副本等派生缓存，可随时清理
├── sources/            # 每个平台/账号的快照、key 与状态（0600，绝不进入导出或备份）
├── .migrations/        # 库结构升级前的快照
└── export/             # 可选导出（如已配置）
```

> [!WARNING]
> **隐私与云盘。** `vault.sqlite` 是明文数据库，请用 FileVault 保护你的 Mac。**不要把 vault 目录放进 iCloud Drive、Dropbox、Google Drive、OneDrive 或 git 仓库**：同步客户端在 SQLite 写入时复制文件可能损坏 vault，也会把明文聊天上传给第三方。若开启了 iCloud「桌面与文稿」同步，`~/Documents` 本身就是云盘，请用 `--vault` 换个位置。要异地保存，请把 `chatvault backup`（默认加密）指向云盘目录。

完整威胁模型见 [SECURITY.md](SECURITY.md)。

## 链接

- 在线试玩：[soundadam.github.io/chatvault](https://soundadam.github.io/chatvault/)（纯前端静态沙盒，零上传）
- 完整文档：[chatvault.mintlify.site](https://chatvault.mintlify.site/) · 源码文档：[docs/](docs/)（[数据模型](docs/data-model.md) · [只读契约](docs/vault-contract.md) · [领域速查](docs/domain-reference.md)）
- 项目主页：[soundadam.com/zh/projects/chatvault](https://soundadam.com/zh/projects/chatvault/)（[English](https://soundadam.com/projects/chatvault/)）
- [更新日志](CHANGELOG.md) · [参与贡献](CONTRIBUTING.md) · [安全策略](SECURITY.md) · [提交 issue](https://github.com/soundadam/chatvault/issues/new/choose)
- 截图由 [scripts/capture-screenshots.py](scripts/capture-screenshots.py) 从 `chatvault demo` 生成

## 许可

Apache-2.0，见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。chatvault 是独立项目，与腾讯无关。
