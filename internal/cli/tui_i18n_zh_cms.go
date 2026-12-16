package cli

// Chinese for the curated / cold-archive view in Contacts, Media and Search
// (W2-B2). Kept apart from tui_i18n_zh.go so parallel work does not collide;
// fold it in once the waves have merged.
func init() {
	registerZH(map[string]string{
		// Shared: the V toggle in status lines and help bars.
		"V curated": "V 策展",
		"V +cold":   "V +冷归档",

		// Contacts.
		" · %d group-only skipped":                  " · 跳过 %d 个仅在群里的成员",
		" · history kept; V shows the cold archive": " · 历史已保留；V 显示冷归档",
		"%d picked": "已选 %d 个",
		"Nobody here. [ ] view, F scope, V the cold archive.": "这里没有人。[ ] 切换视图，F 筛选范围，V 显示冷归档。",
		"active (x excludes)":                                               "活跃（x 排除）",
		"active, included by hand (c clears)":                               "活跃，手动包含（c 清除）",
		"cold archive: history kept, left out of sync and MCP (i includes)": "冷归档：历史已保留，不参与同步和 MCP（i 包含）",
		"curation":                         "策展",
		"esc drop picks":                   "esc 取消所选",
		"follows the groups they speak in": "跟随其发言的群",
		"group-only speakers have no chat of their own: curate the groups they speak in": "仅在群里发言的成员没有自己的会话：请策展其发言的群",
		"i/x curate": "i/x 策展",
		"include, exclude or clear the picked contacts' chats (or the one under the cursor); group-only speakers are skipped": "包含、排除或清除所选联系人的会话（或光标所在的联系人）；仅在群里发言的成员会被跳过",
		"pick the contact / every listed one (again: drop them); esc drops the picks":                                         "选择联系人 / 列表中的全部联系人（再按一次：取消）；esc 取消所选",
		"showing the active curated set":                                                      "显示活跃的策展集",
		"showing the cold archive too: chats out of scope, history kept":                      "同时显示冷归档：范围外的会话，历史已保留",
		"the active curated set, or also the cold archive (chats out of scope, history kept)": "活跃的策展集，或同时显示冷归档（范围外的会话，历史已保留）",

		// Media.
		"No attachments match. f and t change the filters, / searches; V adds the cold archive, M rescans.": "没有匹配的附件。f 和 t 切换筛选，/ 搜索；V 加入冷归档，M 重新扫描。",
		"the active curated set's attachments, or also the cold archive's":                                  "活跃策展集的附件，或同时包括冷归档的附件",

		// Search.
		"No messages match in the curated set, but the cold archive has some: V shows them.":         "策展集里没有匹配的消息，但冷归档里有：按 V 显示。",
		"search the active curated set, or also the cold archive (chats out of scope, history kept)": "在活跃的策展集中搜索，或同时搜索冷归档（范围外的会话，历史已保留）",
	})
}
