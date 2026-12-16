package cli

// Chinese for the onboarding curated start path (tui_onboarding.go).
func init() {
	registerZH(map[string]string{
		"Start in curated mode (recommended)": "从策展模式开始（推荐）",
		"curated mode: one-to-one chats are in; groups, WeCom and official accounts wait for you to pick":                                           "策展模式：私聊纳入；群聊、企微和公众号待你挑选",
		"curated mode: one-to-one chats are in; groups wait for you to pick":                                                                        "策展模式：私聊纳入；群聊待你挑选",
		"curated mode: one-to-one chats are in; groups and the rest wait for you to pick":                                                           "策展模式：私聊纳入；群聊及其他会话待你挑选",
		"only the chat list is read now, in seconds; messages sync once chats are picked. Back to everything any time: chatvault scope preset full": "现在只读取会话列表，几秒即可；挑好会话后再同步消息。随时可改回全量：chatvault scope preset full",
		"curated mode for %s: %s": "%s 的策展模式：%s",
		"curated mode for %s: one-to-one chats in, the rest waits for you to pick · syncing the chat list": "%s 已启用策展模式：私聊纳入，其余待你挑选 · 正在同步会话列表",
		"%s keeps its own sync scope · syncing the chat list":                                              "%s 保留已有的同步范围 · 正在同步会话列表",
		"recommended: curated mode, one-to-one chats in and groups and the rest picked by you":             "推荐：策展模式，私聊纳入，群聊及其他会话由你挑选",
	})
}
