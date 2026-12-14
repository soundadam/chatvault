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
chatvault media sync --upgrade-thumbs --export   # 在微信里点开过原图后，把只存了缩略图的图片升级为原图/高清图（只升不降）

# 全文搜索消息与附件文件名（不区分大小写，各词都要出现；一两个字的词也能搜）
chatvault search 发票
chatvault search budget pdf --kind group --since 2026-01-01 --until 2026-03-31
chatvault search --role file --chat 老张           # 只看某个聊天里的文件
chatvault search 合同 --format json | jq '.[].chat_name'   # 格式：table（默认）、text、json

# 交互界面：浏览、过滤、改别名/文件夹、隐藏、同步、打开附件
chatvault            # 在终端里直接运行即可，等同 chatvault ui
```

交互界面分五页，顶栏可点击切换，也可按数字键（输入框里用 `alt+1`–`alt+5`）：

1. **Chats**：聊天列表与阅读器。终端宽度 ≥ 96 列时左右分栏，左边列表、右边实时预览所选聊天的最新一个月；
   更窄时单栏，`enter` 进入、`esc` 返回。列表里按 `tab`/`enter` 把焦点交给右边的阅读器，`esc` 交回列表。
   列表的媒体概况下面是一排可点的筛选开关（单聊、群、公众号、企业微信、其他、已隐藏、最少消息数），按 `F` 用键盘操作：
   `space` 开关、`o` 只看这一类、`a` 全部显示、`d` 存为默认、`u` 回到已存的默认；`H` 直接切换是否显示已隐藏的聊天。
   有筛选时标题写明筛掉了什么和显示数/总数。`/` 搜索按空格分词、不分大小写、须全部匹配，也匹配曾用名。
2. **Contacts**：联系人整理。左边是所有聊天和只在群里发过言的人，标出有没有别名（● / ○）、上游改名
   （drift）、重名（same name）、文件夹和标签；`[` `]` 在 all / unaliased / drifted / collisions / group-only
   之间切换，`F` 打开与 Chats 相同的筛选开关（多一个“只在群里发言的人”），`/` 按名字、曾用名、别名、用户名、文件夹、标签或备注搜索（多个词须全部出现）。右边的身份卡列出备注、昵称、微信号、曾用名、
   共同群和最近几条发言，不用翻聊天记录就能认出是谁。`a` 设别名（空着时预填上游备注/昵称，回车即锁定），
   `f` 文件夹（`tab` 在已有文件夹间切换），`t` 标签，`N` 备注，`h` 隐藏，`v` 标为已确认（接受上游新名字），
   `n` / `p` 跳到下一个/上一个没有别名或有漂移的联系人。
3. **Media**：所有附件，最新的在前。`f` 按状态筛选（全部、已归档、缺失、待解码），`t` 按类型筛选
   （图片、视频、文件、语音）；右边是所选附件的聊天、日期、清晰度、大小、状态和库内路径。
   `enter` 用默认应用打开，`O` 在 Finder 里显示。`/` 按文件名、消息内容或聊天名搜索，`esc` 清除。
4. **Overview**：库的概况，包括消息、聊天、联系人与媒体总数及占比条，导出目标、备份目标和最近几次同步。
5. **Search**：全文搜索（输入框外任何页面按 `ctrl+k` 直接跳来）。边打字边搜，结果最新在前、命中词高亮；
   `c` 按聊天类型、`t` 按附件类型筛选，`H` 连隐藏的聊天一起搜。宽终端右边显示命中消息当天的上下文。
   `enter`（或再点一次）跳到 Chats 里那条消息所在的月份，滚动到它并高亮。旧库第一次打开时在后台建索引，
   状态行显示进度；建好之前搜到的结果可能不全。

鼠标可以点标签页、点行选中（再点一次打开）、点窗格切换焦点，滚轮滚动光标下的窗格。
任何时候（输入框外）按 `?` 或 `F1` 打开快捷键说明，`esc` 关闭。`s` 同步，`M` 重扫缺失与待解码的媒体
（相当于 `chatvault media sync --rescan --export`，在微信里下载了旧文件、图片后用它补归档）。
颜色会按终端能力自动降级，设置 `NO_COLOR` 则不用颜色。

Chats 列表第二行是媒体概况（已归档多少、多大，几个待解码、几个缺失）；同步时底栏显示
`media 1200/5000 (24%)` 这样的进度，完成后状态行附上本次归档、待解码与缺失的数目。
阅读器和 `chatvault show` 在带附件的消息后面加一个标记：已归档的写格式或文件名与大小（图片写 HD / std / thumb），
如 `[pdf · 1.2 MB]`；还没归档的写 `pending`（在磁盘上但还没解码）或 `missing`（微信本地没有），界面里显示为灰色。
阅读器里按 `tab` / `shift+tab` 在本月带附件的消息间移动并高亮，`enter` 打开附件，`O` 在 Finder 里显示，
`esc` 取消选择；缺失或待解码的附件会提示怎么补。窄终端下帮助栏只留最要紧的几个键。

整理与导出：

```bash
chatvault chats 家                       # 列出聊天（编号可直接用于下面的命令）
chatvault chat set 家人群 --folder family --alias 家人
chatvault chat set 某公众号 --hide       # --unhide 取消
# 批量隐藏噪音：按类型、名字（含曾用名，多个词须全部出现）或消息数挑，先 --dry-run 看看会动哪些
chatvault chat hide --kind official,openim --dry-run
chatvault chat hide --kind group --max-messages 3
chatvault chat unhide --kind official    # 同样的条件反过来就撤销
chatvault show 家人 --month 2026-10      # 在终端里看一个月

# 批量统一/锁定联系人与群别名（设置后单聊与群聊都会生效，不受微信上游改名影响）
chatvault alias export --top 200 --fill-current -o aliases.csv
# 加上只在群里说话的人（kind 为 member），并附上只读的 shared_groups、last_active 两列帮助辨认
chatvault alias export --include-group-members --with-context --unaliased -o people.csv
chatvault alias import aliases.csv --dry-run
chatvault alias import aliases.csv       # 也读 tags、note 两列；没有这两列的旧 CSV 照常导入

# 联系人整理：待办清单、身份卡、逐个设置
chatvault contacts audit                 # 未设别名的活跃聊天、上游改名（漂移）、重名、未设别名的群发言人
chatvault contacts audit --format json --top 0 --include-group-members
chatvault contacts show wxid_abc123      # 备注/昵称/微信号、别名/文件夹/标签/备注、曾用名、共同群、最近发言
chatvault contacts set wxid_abc123 --alias 李雷 --tags 工作,大学 --note "2019 年团建认识"
chatvault contacts set 李雷 --reviewed   # 确认上游新名字，清除漂移提示

chatvault export list
chatvault export add groups --format md --kind group --dir ~/Documents/群聊
chatvault export add plain --format txt  # 格式：md、txt（纯文本）、jsonl、json（每月一个数组）
chatvault export add md --format md --voice m4a  # 语音链接到可播放的 m4a/mp3/wav 副本（内置纯 Go SILK 解码，mp3/opus/amr 需 ffmpeg）
chatvault export run md --rebuild        # 全部重写一个目标（比如装好转码工具之后）
```

导出到 Obsidian 等 vault 之外的目录时，附件默认用相对路径链回 `ChatVault/media/`，
这种跳出目录的链接 Obsidian 不认。用 `--media-mode clone`，把用到的附件复制（APFS 上是不占空间的克隆）
到导出目录的 `_assets/` 下，文件用原名（如 `_assets/1a2b3c4d-季度报告.pdf`），预览、Finder 里看到的都是原名；
聊天被隐藏或移出这个目标时，不再用到的附件会被清理。`--media-mode none` 则不写附件链接。

```bash
chatvault export add obsidian --format md --dir ~/Obsidian/微信 --media-mode clone --voice m4a
chatvault export list                    # MEDIA、VOICE 两列是每个目标的附件方式
chatvault export                         # 只重写有变化的文件
```

库默认在 `~/Documents/ChatVault`，可用 `--vault` 或 `$CHATVAULT_HOME` 指定：

```
~/Documents/ChatVault/
  vault.sqlite                  # 唯一的真相
  media/<sha256前2位>/...       # 按内容哈希去重归档的文件、视频、语音与图片（只增不改）
  cache/audio/...               # 语音的可播放副本（派生数据，可删，会重新生成）
  sources/wechat/<账号>/        # 快照、解密副本、state.json、keys.json（0600）
  export/md/<文件夹>/<聊天 ID>/2026-10.md
  export/jsonl/...              # 每个导出目标还有 chats.json 索引（clone 模式另有 _assets/）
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
