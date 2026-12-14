package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// renameBob records two later runs in which wxid_bob was first "Alibaba",
// then "BobNick" again, so contact_history holds his former nickname.
func renameBob(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	v, err := vault.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	for _, nick := range []string{"Alibaba", "BobNick"} {
		run, err := v.BeginRun(ctx, f.src, "test")
		if err != nil {
			t.Fatal(err)
		}
		if err := run.Contacts(ctx, []vault.UpstreamContact{
			{Username: "wxid_bob", Nickname: nick, Raw: map[string]any{"username": "wxid_bob", "nick_name": nick}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := run.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFindContactsFormerNames(t *testing.T) {
	f := seed(t)
	_, cs := connect(t, f.dir)
	before := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "ali"})
	for _, c := range before.Contacts {
		if c.Username == "wxid_bob" || len(c.FormerNames) != 0 {
			t.Fatalf("before the rename: %+v", c)
		}
	}

	renameBob(t, f)
	_, cs = connect(t, f.dir)

	// Found by the former name alone, after every match on a current name,
	// and the earlier matches keep their order.
	out := call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "ali"})
	if out.Total != before.Total+1 || len(out.Contacts) != out.Total {
		t.Fatalf("ali: %+v", out)
	}
	for i, c := range before.Contacts {
		if out.Contacts[i].Username != c.Username || !slices.Equal(out.Contacts[i].MatchedFields, c.MatchedFields) {
			t.Fatalf("ali #%d = %+v, want %s as before", i, out.Contacts[i], c.Username)
		}
	}
	bob := out.Contacts[len(out.Contacts)-1]
	if bob.Username != "wxid_bob" || bob.Name != "BobNick" || !slices.Equal(bob.FormerNames, []string{"Alibaba"}) ||
		!slices.Equal(bob.MatchedFields, []string{"former_names"}) {
		t.Fatalf("bob by former name: %+v", bob)
	}
	// An exact former name finds him too.
	if out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "ALIBABA"}); out.Total != 1 || out.Contacts[0].Username != "wxid_bob" {
		t.Fatalf("alibaba: %+v", out)
	}
	// Found by a current field, he still lists his former names.
	out = call[findContactsOut](t, cs, "find_contacts", map[string]any{"query": "bobnick"})
	if out.Total != 1 || !slices.Equal(out.Contacts[0].FormerNames, []string{"Alibaba"}) || slices.Contains(out.Contacts[0].MatchedFields, "former_names") {
		t.Fatalf("bobnick: %+v", out)
	}
}
