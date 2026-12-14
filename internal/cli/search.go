package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newSearchCommand() *cobra.Command {
	var q vault.SearchQuery
	var scope accountScope
	var chat, since, until, format string
	cmd := &cobra.Command{
		Use:   "search [query]",
		Short: "Search messages and attachment filenames",
		Long: `Search finds messages whose text or attachment filenames contain every
word of the query, ignoring case, newest first. Words of one or two
characters (发票, 合同) work too. Hidden chats are left out unless --all is
given or --chat names one.

The first search after upgrading an older vault indexes its messages once.`,
		Example: `  chatvault search 发票
  chatvault search budget pdf --kind group --since 2026-01-01
  chatvault search --role file --chat 老张
  chatvault search contract --format json | jq '.[].chat_name'`,
		GroupID: groupBrowse,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch format {
			case "table", "text", "json":
			default:
				return fmt.Errorf("--format must be table, text or json, not %q", format)
			}
			q.Query = strings.Join(args, " ")
			var err error
			if q.Since, err = parseDay("--since", since, 0); err != nil {
				return err
			}
			if q.Until, err = parseDay("--until", until, 1); err != nil {
				return err
			}
			for _, k := range q.ChatKinds {
				if !slices.Contains(chatKinds, k) {
					return fmt.Errorf("unknown --kind %q (want %s)", k, strings.Join(chatKinds, ", "))
				}
			}
			if q.Limit < 1 {
				return fmt.Errorf("--limit must be at least 1")
			}
			ctx := cmd.Context()
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := scope.load(ctx, v); err != nil {
				return err
			}
			q.SourceID = scope.only
			if chat != "" {
				c, err := scope.findChat(ctx, v, chat)
				if err != nil {
					return err
				}
				q.SourceID, q.Chat, q.IncludeHidden = c.SourceID, c.Chat, true
			}
			p := newProgress(app.Err, app.StderrTTY)
			if _, err := v.EnsureSearchIndex(ctx, func(done, total int) {
				p.event(pipeline.Event{Stage: "index", Item: "search index", Done: done, Total: total})
			}); err != nil {
				p.clear()
				return err
			}
			p.clear()
			hits, err := v.Search(ctx, q)
			if err != nil {
				return err
			}
			switch format {
			case "json":
				if hits == nil {
					hits = []vault.SearchHit{}
				}
				enc := json.NewEncoder(app.Out)
				enc.SetIndent("", "  ")
				return enc.Encode(hits)
			case "text":
				printHitsText(app.Out, hits, &scope)
			default:
				if err := printHitsTable(app.Out, hits, &scope); err != nil {
					return err
				}
			}
			switch {
			case len(hits) == 0:
				fmt.Fprintln(app.Err, "no messages match")
			case len(hits) == q.Limit:
				fmt.Fprintf(app.Err, "showing %d; there may be more (--limit, --offset)\n", len(hits))
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&chat, "chat", "", "only this chat: number, username or name, as in `chats`")
	scope.flag(cmd)
	f.StringSliceVar(&q.ChatKinds, "kind", nil, "only chats of this kind: direct, group, official, openim, other (repeatable)")
	f.StringSliceVar(&q.MsgKinds, "msg-kind", nil, "only messages of this kind: text, file, link, quote, image, voice, video, mixed (several media in one message), ... (repeatable)")
	f.StringVar(&q.Sender, "sender", "", "only messages from this sender: username, alias or contact name; me for your own")
	f.StringVar(&q.Role, "role", "", "only messages with an attachment of this role: image, video, file, voice")
	f.BoolVar(&q.HasMedia, "has-media", false, "only messages with an archived attachment")
	f.StringVar(&since, "since", "", "only messages on or after this day (YYYY-MM-DD, local time)")
	f.StringVar(&until, "until", "", "only messages on or before this day (YYYY-MM-DD, local time)")
	f.BoolVarP(&q.IncludeHidden, "all", "a", false, "include hidden chats")
	f.IntVar(&q.Limit, "limit", 50, "at most N messages")
	f.IntVar(&q.Offset, "offset", 0, "skip the first N messages")
	f.StringVar(&format, "format", "table", "output format: table, text or json")
	return cmd
}

// hitSender is who sent a hit, as the reader shows it.
func hitSender(h *vault.SearchHit) string {
	switch {
	case h.Self:
		return "我"
	case h.SenderName != "":
		return h.SenderName
	case h.Sender == h.Chat:
		return h.ChatName
	case h.Sender != "":
		return h.Sender
	}
	return "?"
}

// hitFiles is a hit's attachment filenames as " [file: a.pdf]", or its
// attachment roles when they have no names.
func hitFiles(h *vault.SearchHit) string {
	if len(h.AttachmentFilenames) > 0 {
		return " [" + h.AttachmentRoles[0] + ": " + strings.Join(h.AttachmentFilenames, ", ") + "]"
	}
	if len(h.AttachmentRoles) > 0 {
		return " [" + strings.Join(h.AttachmentRoles, ", ") + "]"
	}
	return ""
}

func printHitsTable(w io.Writer, hits []vault.SearchHit, scope *accountScope) error {
	if len(hits) == 0 {
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if scope.multi() {
		fmt.Fprintln(tw, "TIME\tACCOUNT\tCHAT\tSENDER\tMESSAGE")
	} else {
		fmt.Fprintln(tw, "TIME\tCHAT\tSENDER\tMESSAGE")
	}
	for i := range hits {
		h := &hits[i]
		ts := time.Unix(h.Time, 0).Format("2006-01-02 15:04")
		if scope.multi() {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", ts, scope.label(h.SourceID), h.ChatName, hitSender(h), h.Snippet+hitFiles(h))
		} else {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ts, h.ChatName, hitSender(h), h.Snippet+hitFiles(h))
		}
	}
	return tw.Flush()
}

// printHitsText prints hits under a heading for each run of one chat.
func printHitsText(w io.Writer, hits []vault.SearchHit, scope *accountScope) {
	prev := ""
	for i := range hits {
		h := &hits[i]
		if key := fmt.Sprint(h.SourceID, h.Chat); key != prev {
			if prev != "" {
				fmt.Fprintln(w)
			}
			acct := ""
			if scope.multi() {
				acct = " · " + scope.label(h.SourceID)
			}
			fmt.Fprintf(w, "%s · %s%s (%s)\n", h.ChatName, h.ChatKind, acct, h.Chat)
			prev = key
		}
		fmt.Fprintf(w, "  %s  %s: %s%s\n", time.Unix(h.Time, 0).Format("2006-01-02 15:04"),
			hitSender(h), h.Snippet, hitFiles(h))
	}
}
