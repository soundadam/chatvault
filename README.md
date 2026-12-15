# chatvault

把 Mac 版**微信 4.x** 与 **QQ（NTQQ）**（多平台、多账号）的聊天记录合并进一个只增不减、不加密的本地 SQLite 库（`vault.sqlite`），并按需提供分层 Markdown / JSON Lines / TXT / JSON 导出与只读 MCP 接入。

- **快**：APFS clonefile 快照 + 按库签名跳过未变化的数据库；首次同步数十万条消息只需十几秒，之后的增量同步约 1 秒。
- **不丢**：消息只增不删。被撤回、被修改的消息，原文保留在 `messages`，新形态记入 `revisions`。
- **可控定向同步**：可先只同步联系人和聊天列表（`sync --catalog`），再用 `scope` 或交互界面第 6 页勾选要同步的联系人与群，避开垃圾群；随时加回并自动补齐历史。
- **可整理 & 分层导出**：给聊天起别名、放进文件夹、隐藏；导出按 `<platform>/<account>/<kind>/<folder?>/<chat>/<YYYY-MM>.<fmt>` 分级组织，附件按角色分桶，旧文件自动清理。
- **开放只读契约 & MCP**：明文 SQLite 通过只读视图（`v_sources`、`v_chats`、`v_messages`、`v_attachments`、`v_chat_scope`）对外暴露；内置只读 `chatvault mcp` 服务端供 AI 助手安全检索。详见 [docs/vault-contract.md](docs/vault-contract.md) 与 [docs/data-model.md](docs/data-model.md)。

## 安装

需要 macOS 12 以上，以及 Mac 版微信 4.x 或 Mac 版 QQ（NTQQ）。

```bash
brew trust --tap soundadam/tap
brew install --cask soundadam/tap/chatvault
```

之后用 `chatvault update`（或 `brew upgrade`）更新。从源码构建：`make build`，生成 `bin/chatvault`；
`make install` 再把它装到 `~/.local/bin`（`PREFIX=` 可改），并在 `PATH` 里有另一个 chatvault（比如 Homebrew 装的）排在前面时提醒。

新版本可能升级 vault 的库结构。之后再用旧版本打开会被拒绝（vault 不会被改动），错误里会提示：
用 `which -a chatvault` 和 `chatvault version` 看实际运行的是哪一个，升级它或直接调用新版本。

## 第一次使用

支持 **Mac 版微信 4.x**（`~/Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files`）和 **Mac 版 QQ（NTQQ）**（`~/Library/Containers/com.tencent.qq/Data/Library/Application Support/QQ`）。微信 3.x 的数据 chatvault 不读，`check` 会直接说明。

**读取或导入 key 是第一次同步之前必须做的一步**：

```bash
chatvault check                      # 看缺什么：微信/QQ 账号、key、vault，每个 FAIL 下面都写了怎么办
chatvault keys extract               # 读取当前登录微信账号的数据库 key（已有 keys.json 可改用 keys import）
chatvault keys extract --platform qq # 隔离克隆一份 QQ.app，免 sudo / 免关 SIP，通过本机 lldb 读取 QQ 的 dbkey
chatvault sync                       # 复制、解密、合并、解析、归档本地媒体、（已配置的）导出与备份
```

如果想**先挑要同步哪些联系人/群，再同步消息**（避免先拉进大量广告群/水群）：

```bash
chatvault sync --catalog             # 只拉联系人和聊天列表，不写消息
chatvault scope --all                # 查看所有已知聊天与编号
chatvault scope mode selected        # 切到白名单模式（只同步选中的聊天）
chatvault scope include "家人群" 3   # 选中要同步的聊天（也可在 TUI 第 6 页 Scope 里勾选）
chatvault sync                       # 只入库选中的聊天
```

不知道下一步做什么时，`chatvault check`、`chatvault status` 和交互界面的空白页都会给出下一条命令。

## 获取与导入 key

微信与 QQ 的本地数据库均使用 SQLCipher 加密。最直接的方式是在本机终端运行：

```bash
chatvault keys extract               # 微信：首次准备本地辅助环境并引导操作，读取后直接写入 vault
chatvault keys extract --platform qq # QQ：APFS 写时复制隔离副本（不改 /Applications/QQ.app），登录后自动停止并写入 vault
chatvault check                      # 逐个数据库检查 key 能否打开
```

如果你已经准备好了 key 文件，也可以直接导入：

- **微信**：`{"keys": ["<64 位 hex>", ...]}` 或按库分组的 `{"message/message_0.db": {"enc_key": "<64 位 hex>"}, ...}`
- **QQ**：原始 16 字节字符串、32/64 位 hex、`dbkey=...` 文本行，或 `{"keys": [...]}` JSON

```bash
chatvault keys import keys.json
chatvault keys import --platform qq qq_key.txt
chatvault check
```

微信不给路径时，`keys import` 依次在当前目录、`~/Downloads`、`~/Desktop`、`~/Documents`、`~` 找 `keys.json`。
导入前会校验格式，并只读地试一遍账号的数据库：一个都打不开就不导入。
多账号可用 `--account <id>` 或 `<platform>:<account>` 指定。

## 定向同步（Selective sync）

每个账号可独立配置同步范围，默认模式为 `all`（同步除 `exclude` 之外的全部聊天）；切换为 `selected` 后只同步显式 `include` 的聊天（且 `exclude` 始终优先）。联系人和聊天目录不受范围限制。

```bash
chatvault sync --catalog                  # 轻量同步：只拉联系人与聊天目录，不写消息
chatvault scope                           # 查看当前账号的范围与已标记聊天
chatvault scope --all                     # 列出所有已知聊天及编号、消息数、范围状态
chatvault scope mode selected             # 切为白名单模式（或 mode all 切回全量）
chatvault scope include "家人" 5          # 加入同步范围
chatvault scope exclude "广告群"          # 排除出同步范围（已入库的历史消息保留，不再收新消息）
chatvault scope clear "家人"              # 清除该聊天的单独标记，回到账号模式默认行为
```

- **只增不减**：排除一个聊天不会删掉 vault 里已有的消息，仅停止写入新消息；界面上会标出 `out·kept` 及保留条数。
- **自动补回历史**：把先前跳过的聊天重新加回范围（或从 `selected` 切回 `all`）后，下一次 `chatvault sync` 会自动将该账号的源库重读一遍补回遗漏的历史，已有消息按 `(source_id, chat, msg_key)` 自动去重。

## 交互界面（TUI）

直接运行 `chatvault`（等同 `chatvault ui`）打开交互界面；想先看看效果可以运行 `chatvault demo`（见下文）。全新 vault 首次打开、且本机找到微信或 QQ 但尚无已配置账号时，会先进入**首次引导**：左侧列出检测到的平台与版本，右侧展示环境检查、配置步骤和本机账号；`enter` 在终端里运行配置，完成后可按 `C` 只同步聊天列表并跳到 Scope 选择要归档的聊天，按 `s` 立即同步，`d` 打开演示，`esc` 跳过进入工作区。

顶栏分七页（浏览 1–4，管理 5–7），可鼠标点击切换，也可按数字键 `1`–`7`（输入框里用 `alt+1`–`alt+7`）；终端较窄时顶栏会依次省略版本号、页码、品牌名，保证七页始终可见可点：

1. **Chats**：聊天列表与阅读器。宽终端左右分栏，左边列表、右边实时预览所选聊天的最新一个月；`tab`/`enter` 切换焦点，`esc` 返回。列表支持按平台、聊天类型（单聊、群、公众号、企业微信、其他）、已隐藏、最少消息数筛选（`F` 打开筛选栏，`H` 切换隐藏，`/` 按多词搜索含曾用名）。
2. **Contacts**：联系人整理。标出别名状态、上游改名（drift）、重名（same name）、文件夹和标签；`[` `]` 切换待办视图，右边身份卡展示备注、昵称、曾用名、共同群和最近发言；`a` 别名、`f` 文件夹、`t` 标签、`N` 备注、`h` 隐藏、`v` 确认漂移。
3. **Media**：所有附件，最新在前。`f` 按状态、`t` 按类型筛选，`enter` 用默认应用打开，`O` 在 Finder 中显示，`/` 搜索。
4. **Search**：全文搜索（输入框外任何页面按 `ctrl+k` 跳转）。边打字边搜，支持按聊天类型与附件类型筛选，宽终端右侧预览上下文，`enter` 直接跳到 Chats 对应月份并高亮定位。
5. **Scope**：按账号管理定向同步范围。`space` / `a` 勾选，`i` 加入、`x` 排除、`c` 清除标记，`m` 切换 `all` / `selected` 模式，`C` 触发轻量目录同步（`sync --catalog`），并提示已保留条数与待补回历史。
6. **Sources**：按平台列出应用版本、环境检查，以及每个账号的就绪状态（数据库覆盖、vault 中的聊天与消息数、上次同步）。`K` 首次配置或重新配置所选账号（宽屏下对未配置账号也可直接按 `enter`），`s` 同步该账号，`C` 只同步其聊天列表以便在 Scope 中挑选，`i` 显示配置步骤，`r` 重新检测；已有微信 vault 也可在这里加入 QQ。
7. **Storage**：存储与 vault 总览。汇总 vault 数据库、媒体（受保护，永不删除）、预览缓存、同步快照与工作副本、辅助工具与临时文件、导出与备份目录的占用，并说明每项的用途与清理影响；`d` 清理所选项，`X` 一键清理所有安全冗余文件（保留导出链接的语音缓存与同步工作副本），`e` 运行导出。下方保留消息、媒体、导出、备份与最近同步的总览。

鼠标支持点标签页、点行选中、滚轮滚动。任何时候按 `?` 或 `F1` 看快捷键说明，`s` 后台同步，`M` 重扫缺失与待解码的媒体。设置 `NO_COLOR` 关闭颜色。

**界面语言**：交互界面支持英文和简体中文，按 `L`（或点击顶栏右侧的 `L 中文` / `L English`）就地切换，当前页面、光标、筛选和打开的聊天都保持不变，选择会记在 vault 里（`ui_prefs` 的 `ui.lang`）。优先级：`--lang en|zh` > `$CHATVAULT_LANG` > 已保存的选择 > 系统语言（`LC_ALL` / `LC_MESSAGES` / `LANG`）> 英文。命令行的 `--help`、`--json` 输出、MCP 与 SQL 视图始终是英文，不受影响。

**演示与导览**：不想先接入真实数据，可以运行 `chatvault demo`（或在首次引导里按 `d`）。它在临时目录里生成一个不到 200 KB 的虚构 vault：一个微信、一个 QQ 账号，六个聊天，约 50 条消息，包含被撤回但仍保留的消息、引用回复、图文混排、改过名的联系人、跨平台的同一个人、被排除同步但历史仍在的群、已隐藏的公众号，以及可以用 `X` 清理的缓存。演示不会读取本机的微信/QQ，也不会打开你自己的 vault；同步、配置和导出在演示中都会被拒绝，退出时临时目录自动删除（`--keep` 保留，`--dir <目录>` 指定位置并保留，`--no-tour` 不自动打开导览，`chatvault demo create <目录>` 只生成不打开）。从首次引导进入的演示按 `q` 回到引导，不会把真实 vault 标记为已配置。演示会自动打开**导览**：顶部一条提示栏依次介绍七个页面，`.` / `>` 下一步，`,` / `<` 上一步，`T` 结束；在真实 vault 里随时按 `T`（或在 `?` 指南里按 `T`）重新开始。

## 常用命令行用法

```bash
# 同步（可按平台或账号过滤）
chatvault sync
chatvault sync --platform qq
chatvault sync --account wechat:wxid_abc_1a2b

# 媒体归档与审计（微信本地文件、视频、语音、图片）
chatvault media status
chatvault media missing --role file --top 50
chatvault media missing --kind group --since 2026-10-01 --until 2026-10-31 --sort chat
chatvault media missing --role file --top 0 --csv > missing.csv
chatvault media sync --rescan --export
chatvault media sync --upgrade-thumbs --export

# 全文搜索消息与附件文件名
chatvault search 发票
chatvault search budget pdf --kind group --since 2026-01-01 --until 2026-03-31
chatvault search --role file --chat 老张
chatvault search 合同 --format json | jq '.[].chat_name'

# 聊天与联系人整理
chatvault chats 家
chatvault chat set 家人群 --folder family --alias 家人
chatvault chat hide --kind official,openim --dry-run
chatvault show 家人 --month 2026-10
chatvault contacts audit
chatvault contacts show wxid_abc123
chatvault contacts set wxid_abc123 --alias 李雷 --tags 工作,大学 --note "2019 年团建认识"
chatvault alias export --include-group-members --with-context --unaliased -o people.csv
chatvault alias import aliases.csv --dry-run
```

## 导出与预览缓存

导出是**可选的**（默认不自动创建导出目标），需要可读文件或对接 Obsidian 时用 `export add` 添加目标。默认使用**分层布局**（`--layout tiered`）：

```
<导出目录>/<platform>/<account>/<kind>/<folder?>/<chat>/<YYYY-MM>.<fmt>
<导出目录>/_assets/<role>/<sha前8位>-<原文件名>   # --media-mode clone 时按角色分桶
```

如偏好旧版扁平目录可显式指定 `--layout flat`。支持 `md`、`txt`、`jsonl`、`json` 四种格式，也可按 `--platform` / `--kind` 过滤：

```bash
chatvault export list
chatvault export add obsidian --format md --dir ~/Obsidian/聊天记录 --media-mode clone --voice m4a
chatvault export add qq-groups --format md --platform qq --kind group --dir ~/Documents/QQ群聊
chatvault export add plain --format txt
chatvault export run obsidian --rebuild
chatvault export                         # 只重写有变化的月份文件
```

语音转码等派生文件放在 `<vault>/cache/` 下，可随时查看与清理（绝不触碰 `vault.sqlite` 和 `media/`）：

```bash
chatvault cache                          # 查看缓存占用
chatvault cache prune --dry-run          # 预览可安全清理的过期/未完成缓存
chatvault cache prune                    # 安全清理
chatvault cache prune --all              # 清空全部缓存（若相对路径导出链接了 --voice，需 export run --rebuild）
```

## 只读 MCP 与 Agent Skill

chatvault 内置只读 stdio MCP 服务端（`chatvault mcp`），打开 `vault.sqlite` 时强制只读（不写库、不访问 `sources/` 密钥目录、不读取 vault 外部路径），内嵌使用指南（`chatvault://guide`）、总览资源（`chatvault://overview`）、6 个查询工具（`list_sources`、`find_contacts`、`list_chats`、`search_messages`、`get_messages`、`get_attachment`）与 4 个提示词模板（`summarize_chat`、`find_decision`、`person_brief`、`find_files`）。

```bash
chatvault mcp config                     # 输出可直接粘贴到客户端的 mcpServers JSON 配置
claude mcp add chatvault -- chatvault mcp --vault ~/Documents/ChatVault
```

仓库同时提供极简入口 Skill：[skills/chatvault/SKILL.md](skills/chatvault/SKILL.md)。若客户端暂未接入 MCP，也可以只读方式直接查询 `vault.sqlite` 的稳定只读视图，详见 [docs/vault-contract.md](docs/vault-contract.md)。

## Vault 目录结构

库默认在 `~/Documents/ChatVault`，可用 `--vault` 或 `$CHATVAULT_HOME` 指定：

```
~/Documents/ChatVault/
  vault.sqlite                  # 唯一的真相（明文 SQLite + v_* 只读视图）
  media/<sha256前2位>/...       # 按内容哈希去重归档的附件（只增不改）
  cache/audio/...               # 语音可播放副本等派生缓存（可安全清理）
  sources/wechat/<账号>/        # 微信快照、解密副本、state.json、keys.json（0600）
  sources/qq/<账号>/            # QQ 快照、解密副本、state.json、keys.json（0600）
  export/<目标>/<platform>/<account>/<kind>/<folder?>/<chat>/<YYYY-MM>.<fmt>
```

时间按本机时区写入导出文件。

## 备份

vault 只增不减，丢了就补不回来，建议至少放一份在别的盘或云端。备份目标可以是任何目录，包括 Google Drive 桌面版同步目录：

```bash
# 生成加密用的密钥；这个文件要留在本机或密码管理器里，不能放进备份目录
chatvault backup keygen ~/.config/chatvault/backup.key

chatvault backup add gdrive \
  --dir "~/Library/CloudStorage/GoogleDrive-<账号>/My Drive/ChatVault" \
  --recipients-file ~/.config/chatvault/backup.key --keep 10
chatvault backup add nas --dir /Volumes/backup/ChatVault --plain   # 不加密要显式写 --plain
chatvault backup add usb --dir /Volumes/USB/ChatVault --plain --include-media

chatvault backup              # 立即备份所有目标；之后每次 sync 也会备份（--no-backup 跳过）
chatvault backup list
chatvault backup verify gdrive --identity ~/.config/chatvault/backup.key
chatvault backup restore vault-20261214T101130Z.sqlite.zst.age \
  --to ~/restore --identity ~/.config/chatvault/backup.key
```

每份是 vault 的完整快照（`VACUUM INTO`，zstd 压缩，可选 age 加密）及 `.sha256`。vault（含同步范围与偏好设置）没变就不写新的一份，超过 `--keep` 份时删掉最旧的。加了 `--include-media` 的目标会按内容哈希增量备份 `media/`（加密目标单文件 age 加密）。

## 安全

密钥和解密副本只在本机，`keys.json` 与 `state.json` 权限 0600；程序不会打印密钥。不要把 vault 目录本身放进同步盘或仓库（SQLite 正在写时被同步会损坏）；要放云端，请用 `chatvault backup`（建议加密）。

## 许可

Apache-2.0，见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。
