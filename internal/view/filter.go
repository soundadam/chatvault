package view

import (
	"strings"

	"github.com/soundadam/chatvault/internal/vault"
)

// QueryTerms splits a search into lowercase words; every one must match.
func QueryTerms(q string) []string { return strings.Fields(strings.ToLower(q)) }

// Haystack is fields lowercased and joined so no term matches across two.
func Haystack(fields ...string) string { return strings.ToLower(strings.Join(fields, "\x00")) }

// TermsMatch reports whether every term is in hay.
func TermsMatch(hay string, terms []string) bool {
	for _, t := range terms {
		if !strings.Contains(hay, t) {
			return false
		}
	}
	return true
}

// ChatHaystack is what / in Chats searches: the shown name, the upstream
// name, alias, folder, username, the names the contact went by before and
// its tags, each as "#tag" so "/ #work" and "/ work" both find it.
func ChatHaystack(c *vault.Chat, earlier []string, tags ...string) string {
	fields := append([]string{c.Name(), c.ContactName, c.Alias, c.Folder, c.Chat}, earlier...)
	for _, t := range tags {
		fields = append(fields, "#"+t)
	}
	return Haystack(fields...)
}

// HitSender is who sent a hit, as the reader shows it.
func HitSender(h *vault.SearchHit) string {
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
