# chatvault

把微信（macOS 版 WeChat 4）的聊天记录合并进一个只增不减的本地 SQLite 库（vault），
再保持一组 Markdown / JSON Lines 导出目录与之同步：每个聊天每月一个文件，每次同步只重写变化的部分。

- **快**：APFS clonefile 快照 + 按库签名跳过未变化的数据库；首次 48 万条约 25 秒，之后的增量同步约 1 秒。
- **不丢**：消息只增不删。被撤回、被修改的消息，原文保留在 `messages`，新形态记入 `revisions`。
- **可整理**：给聊天起别名、放进文件夹、隐藏；导出跟着移动，旧文件自动清理。
- **数据结构可演进**：库结构按 `PRAGMA user_version` 编号迁移；解析结果是派生层，解析器升级后自动重建。详见 [docs/data-model.md](docs/data-model.md)。

## 安装

需要 macOS 12 以上和 Mac 版微信 4。

```bash
brew trust --tap soundadam/tap
brew install --cask soundadam/tap/chatvault
```

之后用 `chatvault update`（或 `brew upgrade`）更新。从源码构建：`make build`，生成 `bin/chatvault`；
`make install` 再把它装到 `~/.local/bin`（`PREFIX=` 可改），并在 `PATH` 里有另一个 chatvault（比如 Homebrew 装的）排在前面时提醒。

新版本可能升级 vault 的库结构。之后再用旧版本打开会被拒绝（vault 不会被改动），错误里会提示：
用 `which -a chatvault` 和 `chatvault version` 看实际运行的是哪一个，升级它或直接调用新版本。

## 第一次使用

只支持 **Mac 版微信 4.x**（数据在 `~/Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files`）。
微信 3.x 的数据 chatvault 不读，`check` 会直接说明。

**读取或导入 key 是第一次同步之前必须做的一步**，三步走：

```bash
chatvault check                 # 看缺什么：微信账号、key、vault，每个 FAIL 下面都写了怎么办
chatvault keys extract          # 在本机读取当前登录微信账号的数据库 key（已有 keys.json 可改用 keys import）
chatvault sync                  # 复制、解密、合并、导出
```

不知道下一步做什么时，`chatvault check`、`chatvault status` 和交互界面的空白页都会给出下一条命令。

## 获取与导入 key

微信的数据库用 SQLCipher 加密。最直接的方式是在本机终端运行：

```bash
chatvault keys extract   # 首次会准备本地辅助环境并引导操作，读取后直接写入 vault
chatvault check          # 逐个数据库检查 key 能否打开
```

如果你已经用其他工具准备好了 `keys.json`（格式为 `{"keys": ["<64 位 hex>", ...]}` 或按库分组的
`{"message/message_0.db": {"enc_key": "<64 位 hex>"}, ...}`），也可以直接导入：

```bash
chatvault keys import keys.json
chatvault check
```

不给路径时，`keys import` 依次在当前目录、`~/Downloads`、`~/Desktop`、`~/Documents`、`~` 找 `keys.json`。
导入前会校验格式，并只读地试一遍账号的数据库：一个都打不开就不导入（多半是别的账号的 key，或已过期）。
key 跟着账号数据走，不跟微信版本走：重新登录后、或 `check` 报某个新分库打不开时，重新导入一次。

## 用法

```bash
# 一次性：读取或导入数据库 key（见上一节）
chatvault keys extract

# 复制、解密、合并、解析、归档本地媒体、导出
chatvault sync

# 单独归档本地媒体与审计缺失附件（文件、视频、语音、图片）
chatvault media status
chatvault media missing --role file --top 50
# 按日期（本地时间，含首尾两天）、聊天类型（direct/group）筛选，按聊天分组排序；末尾有总数和下一步命令
chatvault media missing --kind group --since 2026-10-01 --until 2026-10-31 --sort chat
chatvault media missing --role file --top 0 --csv > missing.csv   # stdout 只有 CSV，汇总写到 stderr
chatvault media sync --rescan --export

# 交互界面：浏览、过滤、改别名/文件夹、隐藏、同步
chatvault            # 在终端里直接运行即可，等同 chatvault ui
```

整理与导出：

```bash
chatvault chats 家                       # 列出聊天（编号可直接用于下面的命令）
chatvault chat set 家人群 --folder family --alias 家人
chatvault chat set 某公众号 --hide
chatvault show 家人 --month 2026-10      # 在终端里看一个月

# 批量统一/锁定联系人与群别名（设置后单聊与群聊都会生效，不受微信上游改名影响）
chatvault alias export --top 200 --fill-current -o aliases.csv
chatvault alias import aliases.csv --dry-run
chatvault alias import aliases.csv

chatvault export list
chatvault export add groups --format md --kind group --dir ~/Documents/群聊
chatvault export add plain --format txt  # 格式：md、txt（纯文本）、jsonl、json（每月一个数组）
chatvault export                         # 只重写有变化的文件
```

库默认在 `~/Documents/ChatVault`，可用 `--vault` 或 `$CHATVAULT_HOME` 指定：

```
~/Documents/ChatVault/
  vault.sqlite                  # 唯一的真相
  media/<sha256前2位>/...       # 按内容哈希去重归档的文件、视频、语音与图片
  sources/wechat/<账号>/        # 快照、解密副本、state.json、keys.json（0600）
  export/md/<文件夹>/<聊天 ID>/2026-10.md
  export/jsonl/...              # 每个导出目标还有 chats.json 索引
```

`<聊天 ID>` 是微信的用户名，如 `12345678901@chatroom`、`wxid_…`，永远不变：群改名、改别名都不会挪动文件，
只改写文件标题。名字与目录的对应在 `chats.json`（也是 `chatvault chats` 最后一列）。只有 `<文件夹>`
跟着你设的文件夹走。交互界面的聊天页第二行就是当月导出文件的路径，按 `o` 在 Finder 里显示它
（列表里按 `o` 显示该聊天最新一个月的文件）。

时间按本机时区写入导出文件。

## 备份

vault 只增不减，丢了就补不回来，建议至少放一份在别的盘或云端。备份目标可以是任何目录，
包括 Google Drive 桌面版同步的目录（`~/Library/CloudStorage/GoogleDrive-<账号>/My Drive/...`）：

```bash
# 生成加密用的密钥；这个文件要留在本机或密码管理器里，不能放进备份目录
chatvault backup keygen ~/.config/chatvault/backup.key

chatvault backup add gdrive \
  --dir "~/Library/CloudStorage/GoogleDrive-<账号>/My Drive/ChatVault" \
  --recipients-file ~/.config/chatvault/backup.key --keep 10
chatvault backup add nas --dir /Volumes/backup/ChatVault --plain   # 不加密要显式写 --plain
chatvault backup add usb --dir /Volumes/USB/ChatVault --plain --include-media   # 连同 media/ 一起备份

chatvault backup              # 立即备份所有目标；之后每次 sync 也会备份（--no-backup 跳过）
chatvault backup list
chatvault backup verify gdrive --identity ~/.config/chatvault/backup.key   # 逐个文件校验
chatvault backup restore vault-20261214T101130Z.sqlite.zst.age \
  --to ~/restore --identity ~/.config/chatvault/backup.key
```

每份是 vault 的完整快照（`VACUUM INTO`，zstd 压缩，可选 age 加密），旁边有一个 `.sha256`。vault 没变就不写新的一份，
超过 `--keep` 份时删掉最旧的。目标目录不存在（比如移动硬盘没插）时报错，不会写到本地同名路径。

加了 `--include-media` 的目标还会备份 `media/` 里归档的文件。这些文件按内容命名、不会改变，所以备份是增量的：
每个文件只写一次，之后的备份只看目录列表，不重读已有的文件；没有新文件时几乎不产生读写。
即使 vault 没变、跳过了快照，也会补上目标里缺的媒体文件。

- 不加密的目标：`media/<哈希前2位>/<sha256>.<扩展名>`，与 vault 里一样，旁边的 `media/MANIFEST.sha256`
  可以直接用 `cd media && shasum -a 256 -c MANIFEST.sha256` 校验。
- 加密的目标：每个文件单独用 age 加密为 `media-age/<xx>/<标签>.age`。标签是用该目标专属密钥（存在 vault 里）
  对文件名算的 HMAC，看不出内容的哈希，也看不出文件类型；文件名写在密文里，恢复时不需要另外的清单。
  已加密的文件不会重新加密，所以换了收件人（公钥）之后，旧的私钥也要留着。

`chatvault backup verify <目标名或目录>` 逐个校验快照的 `.sha256` 与每个媒体文件的 sha256（加密的媒体需要
`--identity`）。`restore` 会把快照旁边的媒体一并恢复到 `<--to>/media`，同样逐个校验，损坏的不恢复，
已存在的文件不覆盖（`--no-media` 只恢复 vault.sqlite）。目标上损坏或丢失的媒体文件，删掉后下一次备份会重新写入。

## 安全

密钥和解密副本只在本机，`keys.json` 与 `state.json` 权限 0600；程序不会打印密钥。不要把 vault 目录本身放进同步盘或仓库（SQLite 正在写时被同步会损坏）；要放云端，用上面的 `chatvault backup`，最好加密。

## 许可

Apache-2.0，见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。
