package cli

// The Curate Desk's Chinese, kept apart from tui_i18n_zh.go so the screen
// could be built alongside other screens; Wave 3 may fold it in.
func init() {
	registerZH(map[string]string{
		// screen, funnel and summary
		"Curate":                     "策展台",
		"Curator card":               "策展卡",
		"All":                        "全部",
		"Curated %d / %d":            "已策展 %d / %d",
		" active → Sync · TUI · MCP": " 活跃 → 同步 · TUI · MCP",
		"preset %s":                  "预设 %s",
		"curated":                    "精选",
		"full":                       "完整",
		"custom":                     "自定义",
		"%d cold archives":           "%d 个冷归档",
		"curate: %s":                 "策展：%s",
		"active":                     "活跃",
		"marked":                     "已标记",
		"u %s · %d listed":           "u %s · 列出 %d 个",
		"words, #tag":                "关键词，#标签",
		"%d msgs":                    "%d 条",
		"seen %d":                    "上游 %d",
		"(recalled)":                 "（已撤回）",
		"id":                         "ID",
		"enter opens the chat":       "enter 打开会话",
		"a alias · f folder · t tags · N note":                                         "a 备注名 · f 文件夹 · t 标签 · N 备注",
		"◆ curated by hand · ● in with its track · ◌ cold archive · · chat list only":  "◆ 人工精选 · ● 随轨道纳入 · ◌ 冷归档 · · 仅目录",
		"No chat here: ← → switch tracks, u the slice, esc clears the filter.":         "这里没有会话：← → 切换轨道，u 切换切片，esc 清除筛选。",
		"Select a chat to see why it is in or out.":                                    "选中一个会话，查看它为何纳入或排除。",
		"The vault has no message of it: i puts it in and the next sync fetches them.": "库中还没有它的消息：i 纳入后，下次同步会拉取。",

		// the card's verdict
		"◆ Curated by hand":                                                                "◆ 人工精选",
		" · overrides the %s track's default (off)":                                        " · 覆盖「%s」默认关闭",
		"i put it in; c clears the mark":                                                   "由 i 纳入；c 清除标记",
		"● In with the %s track":                                                           "● 随「%s」轨道纳入",
		"the %s track takes every chat; x leaves this one out":                             "「%s」轨道纳入全部会话；x 可单独排除",
		"the account takes every chat; x leaves this one out":                              "该账号纳入全部会话；x 可单独排除",
		"◌ Cold archive · the vault keeps %d messages, out of sync and MCP's default view": "◌ 冷归档 · 本地保留 %d 条历史，不进入同步与 MCP 默认视野",
		"· Chat list only · about %d messages upstream, not synced":                        "· 仅目录 · 上游约 %d 条，未同步",
		"· Chat list only · not synced":                                                    "· 仅目录 · 未同步",
		"the %s track takes only picked chats; i puts this one in":                         "「%s」轨道只纳入精选会话；i 纳入此会话",
		"x left it out; c clears the mark":                                                 "由 x 排除；c 清除标记",
		"the next sync reads the account again to backfill it":                             "下次同步会重读该账号以补全它",
		"a sync left messages of it out; putting it in backfills them":                     "曾有同步跳过它的消息；纳入后会补全",

		// changes
		"m sets one track's mode: ← → pick a track first, or P switches the whole account": "m 设置单条轨道的模式：先用 ← → 选轨道，或用 P 切换整个账号",
		"track %s now takes %s": "轨道「%s」现为%s",
		"preset curated: direct chats in, other tracks take only picked chats": "精选预设：单聊全部纳入，其他轨道只纳入精选会话",
		"preset full: every chat syncs but the excluded ones":                  "完整预设：除已排除的会话外全部同步",

		// hints and guide
		"← → track":                  "← → 轨道",
		"m track mode":               "m 轨道模式",
		"P preset":                   "P 预设",
		"u slice":                    "u 切片",
		"tab card":                   "tab 策展卡",
		"E export":                   "E 导出",
		"#tag":                       "#标签",
		"Curate (the curated scope)": "策展台（策展范围）",
		"switch the track: all, direct, group, official, … (or click a pill)":     "切换轨道：全部、单聊、群聊、公众号……（也可点击胶囊）",
		"cycle the slice: all, active (curated), out, marked":                     "循环切片：全部、活跃（已策展）、范围外、已标记",
		"move through the chats, newest first":                                    "浏览会话，最新的在前",
		"pick a chat (or click it twice); ctrl+a picks every listed chat":         "选中会话（或点击两次）；ctrl+a 选中列出的全部会话",
		"switch the track between all chats and only picked ones":                 "在「全部会话」和「仅精选会话」之间切换当前轨道",
		"switch the account between the curated and the full preset":              "在精选预设与完整预设之间切换账号",
		"filter: every word must match a name, id or folder; #word matches a tag": "筛选：每个词都须匹配名称、ID 或文件夹；#词 匹配标签",
		"edit the chat's alias, folder, tags or note":                             "编辑会话的备注名、文件夹、标签或备注",
		"show the curator card; enter opens a chat with messages":                 "显示策展卡；有消息的会话按 enter 打开",
		"drop the picks, then the filter, then the card":                          "依次清除选中、筛选和策展卡",
		"sync the chat list only, no messages (sync --catalog) / reload":          "只同步会话列表，不含消息（sync --catalog）/ 重新加载",
		"Curated chats are what sync stores, the TUI shows and MCP reads by default. Leaving one out keeps what the vault has (a cold archive); putting it back in backfills on the next sync.": "已策展的会话会被同步保存、在 TUI 中显示，并默认供 MCP 读取。排除某个会话时，库中已有的消息会保留（冷归档）；重新纳入后，下次同步会补全。",
	})
}
