package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const citeRule = "Cite every message you rely on as platform · chat · local time · sender, mark recalled messages [recalled], and keep tool output small (small limits, narrow time ranges)."

type promptDef struct {
	name, title, desc string
	args              []*sdk.PromptArgument
	build             func(a map[string]string) string
}

func arg(name, desc string, required bool) *sdk.PromptArgument {
	return &sdk.PromptArgument{Name: name, Description: desc, Required: required}
}

// opt renders " label value" when v is set.
func opt(label, v string) string {
	if v = strings.TrimSpace(v); v == "" {
		return ""
	}
	return fmt.Sprintf(" %s %s", label, v)
}

var prompts = []promptDef{{
	name:  "summarize_chat",
	title: "Summarize a chat",
	desc:  "Summarize one chat over a period: topics, decisions, open questions and who said what.",
	args: []*sdk.PromptArgument{
		arg("chat", "the chat's name, alias or username", true),
		arg("source_id", "the account, if the name is ambiguous", false),
		arg("period", "a month (YYYY-MM) or a range like 2026-03-01..2026-03-15; default: the latest messages", false),
		arg("focus", "what to pay attention to", false),
	},
	build: func(a map[string]string) string {
		return fmt.Sprintf(`Summarize the chat %q%s%s from my chatvault archive.

1. Resolve the chat with list_chats (query: the name) unless it is a username; if several match, tell me and pick none. If the chat has in_scope: false, tell me its archive may be incomplete.
2. Read it with get_messages: month for a YYYY-MM period, since/until for a range, otherwise the latest messages. Page with next_offset only while it adds something; stop at about 300 messages and say how far you got.
3. Summarize: main topics, decisions and who made them, open questions and action items, with dates.%s
%s`, a["chat"], opt("in source", a["source_id"]), opt("for the period", a["period"]),
			opt(" Focus on:", a["focus"]), citeRule)
	},
}, {
	name:  "find_decision",
	title: "Find a decision",
	desc:  "Find when and how something was decided, by whom, and what was said around it.",
	args: []*sdk.PromptArgument{
		arg("topic", "what was decided, in a few keywords", true),
		arg("chat", "the chat to look in, if known", false),
		arg("since", "from this date (ISO 8601)", false),
		arg("until", "up to this date (ISO 8601)", false),
	},
	build: func(a map[string]string) string {
		return fmt.Sprintf(`Find in my chatvault archive when and how this was decided: %q.%s%s%s

1. search_messages with 1-3 short keywords from the topic (try synonyms, Chinese and English spellings, and words like 定/决定/确认/同意/OK if the first try finds nothing). Use chat/since/until filters when given.
2. For the most promising hits, get_messages with around_message_id (before 15, after 15) to read the discussion.
3. Report: the decision, who proposed and who agreed, when, and any later change of mind. Say clearly if you found no decision.
%s`, a["topic"], opt(" Chat:", a["chat"]), opt(" Since:", a["since"]), opt(" Until:", a["until"]), citeRule)
	},
}, {
	name:  "person_brief",
	title: "Brief on a person",
	desc:  "A short brief on one person: who they are, where you talk, and what you recently discussed.",
	args: []*sdk.PromptArgument{
		arg("person", "the person's name, alias, remark or ID", true),
		arg("source_id", "the account, if known", false),
	},
	build: func(a map[string]string) string {
		return fmt.Sprintf(`Give me a brief on %q from my chatvault archive%s.

1. find_contacts with the name. If several people match, list them (name, platform, account, activity) and ask which one I mean before going on. Check also_as for the same person under other accounts.
2. Note their names (alias, remark, nickname), tags and note, direct and group message counts, first and last contact, and the groups they speak in (shared_groups).
3. Read our latest direct messages with get_messages (limit 30), and search_messages with sender set to their username for anything notable in groups (limit 10).
4. Write a short brief: who they are to me, where and how often we talk, recent topics and open threads.
%s`, a["person"], opt("in source", a["source_id"]), citeRule)
	},
}, {
	name:  "find_files",
	title: "Find files",
	desc:  "Find files, images or videos that were shared in chats, and where they are archived.",
	args: []*sdk.PromptArgument{
		arg("query", "words in the filename or the message", false),
		arg("type", "file, image, video or voice", false),
		arg("chat", "the chat to look in", false),
		arg("since", "from this date (ISO 8601)", false),
		arg("until", "up to this date (ISO 8601)", false),
	},
	build: func(a map[string]string) string {
		role := strings.TrimSpace(a["type"])
		if role == "" {
			role = "file"
		}
		return fmt.Sprintf(`Find %s attachments in my chatvault archive%s%s%s%s.

1. search_messages with role %q%s, newest first, limit 20; add chat/since/until when given.
2. For each candidate, get_attachment with its attachment id to see the status and, if archived, local_path. Only files with status stored have a local copy. Pass include_content: true only if I need to see an image or read a small text file.
3. List what you found: filename, size, chat, time, sender, and local_path (or why there is none). Use get_messages around a message only if I need the context.
%s`, role, opt("matching", a["query"]), opt("in chat", a["chat"]), opt("since", a["since"]), opt("until", a["until"]),
			role, opt(" and query", a["query"]), citeRule)
	},
}}

func (s *Server) addPrompts() {
	for _, p := range prompts {
		s.srv.AddPrompt(&sdk.Prompt{Name: p.name, Title: p.title, Description: p.desc, Arguments: p.args},
			func(_ context.Context, req *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
				a := req.Params.Arguments
				for _, pa := range p.args {
					if pa.Required && strings.TrimSpace(a[pa.Name]) == "" {
						return nil, fmt.Errorf("prompt %s: argument %s is required", p.name, pa.Name)
					}
				}
				return &sdk.GetPromptResult{
					Description: p.desc,
					Messages:    []*sdk.PromptMessage{{Role: "user", Content: &sdk.TextContent{Text: p.build(a)}}},
				}, nil
			})
	}
}
