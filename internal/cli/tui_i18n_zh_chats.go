package cli

// Chinese for the Chats screen's curated set, cold archive, ticks and the
// reader's month copy (tui_chats.go, tui_reader.go). Terms: curated set 精选,
// cold archive 冷归档, tick 勾选. Tn reads only the plural key.
func init() {
	registerZH(map[string]string{
		// tui_chats.go: list states and statuses
		"showing all chats (including cold archive)": "显示全部会话（含冷归档）",
		"showing curated chats only":                 "只显示精选会话",
		"ticks cleared":                              "已清除勾选",
		"ticked %d chats":                            "已勾选 %d 个会话",
		"unticked %d chats":                          "已取消勾选 %d 个会话",
		"included %d chats in the curated set: sync and MCP keep them current":  "已将 %d 个会话纳入精选：同步和 MCP 会保持其最新",
		"moved %d chats to the cold archive: their history stays":               "已将 %d 个会话移入冷归档：历史记录仍保留",
		"moved %d chats to the cold archive: their history stays, V shows them": "已将 %d 个会话移入冷归档：历史记录仍保留，按 V 可显示",
		"cleared the marks of %d chats: they follow their kind's default":       "已清除 %d 个会话的标记：按其类型的默认规则处理",
		"%d ticked":   "已勾选 %d 个",
		"%d cold (V)": "冷归档 %d 个（V）",
		"+cold":       "+冷归档",

		// tui_chats.go: hints and guide
		"space tick":      "空格 勾选",
		"V cold archive":  "V 冷归档",
		"ctrl+a tick all": "ctrl+a 全部勾选",
		"c clear mark":    "c 清除标记",
		"y copy month":    "y 复制本月",
		"tick the chat and move on / tick every chat listed (again: untick)":     "勾选会话并移到下一个 / 勾选列出的全部会话（再按一次：取消勾选）",
		"clear the ticks, then the filter":                                       "先清除勾选，再清除筛选",
		"include in the curated set / move to the cold archive / clear the mark": "纳入精选 / 移入冷归档 / 清除标记",
		"show the cold archive too: chats out of scope, history kept":            "同时显示冷归档：范围外的会话，历史记录仍保留",
		"filter by tag": "按标签筛选",
		"in the reader: copy the month as plain text": "在阅读器中：将本月消息复制为纯文本",
		"page down (space ticks)":                     "向下翻页（空格用于勾选）",

		// tui_reader.go
		"nothing to copy: %s has no messages in %s": "没有可复制的内容：%s 在 %s 没有消息",
		"copied %d messages (%s) to clipboard":      "已复制 %d 条消息（%s）到剪贴板",
	})
}
