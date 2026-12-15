---
title: chatvault
excerpt: 把 Mac 版微信和 QQ 的聊天记录合进本地一个只增不减的明文 SQLite 库，可以选择同步哪些聊天，用安静的中英双语终端界面翻看，按需导出，或交给只读 MCP 的 AI 助手查询。
weight: 55
presentation:
  category: "微信 + QQ 聊天记录 / 本地 Vault · TUI · MCP · macOS"
  label: 用 Homebrew 安装
  command:
    - brew trust --tap soundadam/tap
    - brew install --cask soundadam/tap/chatvault
  note: 免费，Apache-2.0 开源。全部在本机，不上传，没有遥测。
registry:
  github: soundadam/chatvault
  homebrew: soundadam/tap/chatvault
  docs: "https://chatvault.mintlify.site/"
release:
  version: "0.4.0"
  license: Apache-2.0
modules:
  - type: promo
    description: "聊天记录只存在一台设备上，换机、清理、对方撤回都会让它少一块。{title} 把 Mac 版微信 4.x 和 QQ NTQQ 的数据库复制、解密，合并进 `~/Documents/ChatVault` 里的一个明文 SQLite 库，多个平台、多个账号放在一起。可以只同步你挑的聊天；直接运行 `chatvault` 打开安静的中英双语终端界面；`chatvault demo` 用一份合成数据先试一遍，不碰你的任何记录；AI 助手可以通过只读 MCP 查询。"
    line: "{title} {version} 是 {license} 开源的免费命令行工具，支持 Apple 芯片和 Intel 的 Mac，不需要注册。先跑一下 `chatvault demo` 看看。"
    actions:
      - label: 在线试玩
        url: "https://soundadam.github.io/chatvault/"
      - label: 文档
        url: "{docs}"
      - label: GitHub
        url: "https://github.com/{github}"

  - type: snapshot
    title: 为什么做 chatvault
    body: "微信和 QQ 自己的备份是整机迁移，导不出能读的文件；常见的导出工具一次导完一大份，下个月再导就得从头来。{title} 反过来：一个库只增不减，每次同步只追加新消息，通常 1 秒左右。库就是一个标准 SQLite 文件，自带稳定的 `v_*` 视图，用 `sqlite3`、脚本或 AI 助手都能直接读；Markdown、Obsidian 导出和加密备份都是可选的。"
    note: "第一次运行 `chatvault` 会带你一步步完成设置：检查环境、为每个账号导入 key、选择要同步的聊天，`chatvault check` 随时告诉你还缺什么。想先看看效果，`chatvault demo` 打开一份合成的微信 + QQ 示例库，带导览。只支持 Mac 版微信 4.x 和 QQ NTQQ。解密后的库留在本机，别把它放进网盘或仓库，要同步就用 `chatvault backup`。"
    metrics:
      - value: "~1 秒"
        label: 没有新消息时的一次同步
      - value: 微信 + QQ
        label: 多平台、多账号合进同一个库
      - value: 只读 MCP
        label: AI 助手只能读，不能改库
      - value: "{version}"
        label: "当前版本 · {license}"

  - type: section
    title: 只增不减，出了问题也能查
    index: 1/4
    lede: "一条消息第一次进库的样子永远保留。之后被撤回、被改动，新样子另存为一个版本；联系人和群改名留下历史；平台清理掉的旧分库，库里照样有。升级库结构前先在 `.migrations/` 留一份快照。`chatvault doctor` 只读地检查完整性、视图、媒体和备份，`--redact` 生成可以直接贴进 issue 的报告。"

  - type: section
    title: 想存哪些聊天，自己选
    index: 2/4
    lede: "微信和 QQ 的多个账号同步进同一个库，按平台和账号区分。在 Scope 页或用 `chatvault scope` 决定每个账号存哪些聊天：默认全存、排除几个，或只存挑出来的。排除只是停止追加，已经存下的消息不会删；重新纳入后，下次同步补回中间漏掉的部分。"

  - type: section
    title: 安静的双语终端界面
    index: 3/4
    lede: "直接运行 `chatvault`：聊天、联系人、媒体、搜索、同步范围、来源、存储，七个页面。默认是安静视图，只显示数据和真正的警告；按 `I` 展开完整说明，`L` 切换中英文，`T` 开始导览，`?` 查看全部按键。`chatvault demo` 在临时目录里打开一份合成数据，不需要 key，也不碰你的库。"

  - type: section
    title: 给 AI 和别的工具用
    index: 4/4
    lede: "`chatvault mcp` 是只读的 stdio MCP 服务，`chatvault mcp config --client claude-desktop` 一行生成 Claude、Cursor、Codex 等客户端的配置；它看得到同步范围，会提醒哪些聊天不完整。不想用 MCP，也可以直接用 SQL 读 `v_*` 视图。需要文件时，再开分层的 Markdown / Obsidian 导出，或用 age 加密的增量备份。"
---
