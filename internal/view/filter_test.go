package view

import (
	"slices"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

func TestTermsMatch(t *testing.T) {
	if got := QueryTerms("  Foo\tBAR 张三 "); !slices.Equal(got, []string{"foo", "bar", "张三"}) {
		t.Errorf("QueryTerms = %q", got)
	}
	hay := Haystack("Alice Liu", "Work")
	for q, want := range map[string]bool{
		"":           true,
		"ALICE":      true,
		"work ali":   true, // any order, any field
		"alice bob":  false,
		"liuwork":    false, // not across two fields
		"alice work": true,
	} {
		if got := TermsMatch(hay, QueryTerms(q)); got != want {
			t.Errorf("%q matches = %v, want %v", q, got, want)
		}
	}
}

func TestChatHaystack(t *testing.T) {
	c := &vault.Chat{Chat: "wxid_alice", ContactName: "Alice", Alias: "Boss", Folder: "Office"}
	hay := ChatHaystack(c, []string{"Old Name"}, "work", "VIP")
	for q, want := range map[string]bool{
		"wxid_alice": true,
		"alice":      true, // the upstream name, though the alias is shown
		"boss":       true,
		"office":     true,
		"old name":   true,
		"#work":      true,
		"work":       true,
		"#vip":       true,
		"#boss":      false, // only tags take #
		"carol":      false,
	} {
		if got := TermsMatch(hay, QueryTerms(q)); got != want {
			t.Errorf("%q matches = %v, want %v", q, got, want)
		}
	}
}

func TestHitSender(t *testing.T) {
	for _, tc := range []struct {
		hit  vault.SearchHit
		want string
	}{
		{vault.SearchHit{Self: true, Sender: "wxid_me", SenderName: "Me"}, "我"},
		{vault.SearchHit{Sender: "wxid_a", SenderName: "Alice", Chat: "wxid_a", ChatName: "Boss"}, "Alice"},
		{vault.SearchHit{Sender: "wxid_a", Chat: "wxid_a", ChatName: "Boss"}, "Boss"},
		{vault.SearchHit{Sender: "wxid_a", Chat: "1@chatroom", ChatName: "Team"}, "wxid_a"},
		{vault.SearchHit{Chat: "1@chatroom", ChatName: "Team"}, "?"},
	} {
		if got := HitSender(&tc.hit); got != tc.want {
			t.Errorf("HitSender(%+v) = %q, want %q", tc.hit, got, tc.want)
		}
	}
}
