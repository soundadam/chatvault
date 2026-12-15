package mcp

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed guide.md
var guide string

// Resource URIs.
const (
	uriOverview = "chatvault://overview"
	uriSources  = "chatvault://sources"
	uriGuide    = "chatvault://guide"
)

func (s *Server) addResources() {
	s.srv.AddResource(&sdk.Resource{
		URI:         uriOverview,
		Name:        "overview",
		Title:       "Vault overview",
		Description: "What the vault holds: accounts, the curated active context versus the cold archive, chat kinds, message and media counts, and whether the search index is complete.",
		MIMEType:    "text/markdown",
	}, s.readOverview)
	s.srv.AddResource(&sdk.Resource{
		URI:         uriSources,
		Name:        "sources",
		Title:       "Accounts",
		Description: "The imported accounts as JSON (the same as the list_sources tool).",
		MIMEType:    "application/json",
	}, s.readSources)
	s.srv.AddResource(&sdk.Resource{
		URI:         uriGuide,
		Name:        "guide",
		Title:       "How to query chatvault",
		Description: "The retrieval workflow, output limits, citation format, conventions and the read-only SQL views.",
		MIMEType:    "text/markdown",
	}, func(_ context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return text(uriGuide, "text/markdown", guide), nil
	})
}

func text(uri, mime, body string) *sdk.ReadResourceResult {
	return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: mime, Text: body}}}
}

func (s *Server) readOverview(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	st, err := s.v.Stats(ctx)
	if err != nil {
		return nil, err
	}
	srcs, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	kinds, err := s.v.ChatKinds(ctx)
	if err != nil {
		return nil, err
	}
	indexed, err := s.v.SearchIndexComplete(ctx)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# chatvault overview\n\n")
	fmt.Fprintf(&b, "%d accounts, %d chats, %d messages. Last sync: %s.\n\n", st.Sources, st.Chats, st.Messages, orNever(iso(st.LastRun)))
	if len(srcs) > 0 {
		b.WriteString("## Accounts\n\n| source_id | platform | account | chats | messages | last sync | sync scope | out of scope | pending backfill |\n|---|---|---|---|---|---|---|---|---|\n")
		for _, src := range srcs {
			fmt.Fprintf(&b, "| %d | %s | %s | %d | %d | %s | %s | %d | %d |\n", src.SourceID, src.Platform, src.Account, src.Chats, src.Messages,
				orNever(src.LastSync), src.SyncScopeMode, src.ExcludedChats, src.PendingBackfill)
		}
		b.WriteString("\n## Curation\n\nWhat the user curated into the active context (the default view of list_chats, find_contacts and search_messages) " +
			"and what sits in the cold archive (archived chats out of scope: kept, but not synced further).\n\n" +
			"| source_id | account | active chats | cold archive chats | kind policies |\n|---|---|---|---|---|\n")
		var narrowed []string
		for i := range srcs {
			src := &srcs[i]
			policies := src.kindPolicies()
			if policies == "" {
				policies = "(none: every kind follows " + src.SyncScopeMode + ")"
			}
			fmt.Fprintf(&b, "| %d | %s:%s | %d | %d | %s |\n", src.SourceID, src.Platform, src.Account, src.ActiveChats, src.ColdArchiveChats, policies)
			if src.narrowed() {
				narrowed = append(narrowed, fmt.Sprintf("%s:%s (%s, %d chats out of scope, %d in the cold archive)",
					src.Platform, src.Account, src.SyncScopeMode, src.ExcludedChats, src.ColdArchiveChats))
			}
		}
		b.WriteString("\n")
		if len(narrowed) > 0 {
			fmt.Fprintf(&b, "Note: sync scope is narrowed for %s. Default retrieval covers only the user's curated active context; "+
				"to look into the cold archive (history of chats out of scope) pass include_out_of_scope: true explicitly, "+
				"and only when the user asks about it. List those chats with list_chats out_of_scope_only: true. "+
				"Later syncs leave out-of-scope chats out, so when a chat has in_scope: false tell the user its archive may be incomplete.\n\n",
				strings.Join(narrowed, ", "))
		}
	}
	if len(kinds) > 0 {
		b.WriteString("## Chats by kind\n\n| kind | chats | messages |\n|---|---|---|\n")
		for _, k := range kinds {
			fmt.Fprintf(&b, "| %s | %d | %d |\n", k.Kind, k.Chats, k.Messages)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## Media\n\n%d files archived (%d MB), %d not archived yet, %d missing from the source.\n\n",
		st.MediaStored, st.MediaBytes>>20, st.MediaPending, st.MediaMissing)
	if indexed {
		b.WriteString("The search index is complete.\n")
	} else {
		b.WriteString("The search index is incomplete: search still works, more slowly (`chatvault search` completes it).\n")
	}
	b.WriteString("\nSee chatvault://guide for how to query.\n")
	return text(uriOverview, "text/markdown", b.String()), nil
}

func orNever(s string) string {
	if s == "" {
		return "never"
	}
	return s
}

func (s *Server) readSources(ctx context.Context, _ *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
	srcs, err := s.sources(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.MarshalIndent(map[string]any{"sources": srcs}, "", "  ")
	if err != nil {
		return nil, err
	}
	return text(uriSources, "application/json", string(body)), nil
}
