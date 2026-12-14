package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// hiddenChats is the vault's hidden chats and every chat's
// chat_prefs.updated_at (0 when it has no row).
func hiddenChats(t *testing.T, dir string) (hidden []string, updated map[string]int64) {
	t.Helper()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	chats, err := v.Chats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := v.Prefs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	updated = map[string]int64{}
	for _, c := range chats {
		if c.Hidden {
			hidden = append(hidden, c.Chat)
		}
		updated[c.Chat] = prefs[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}].UpdatedAt
	}
	return hidden, updated
}

func TestChatBulkHideDryRunChangesNothing(t *testing.T) {
	dir, _ := seedAliasVault(t)
	out := mustRun(t, dir, "", "chat", "hide", "--kind", "direct", "--dry-run")
	if !strings.Contains(out, "wxid_alice") || !strings.Contains(out, "wxid_bob") || strings.Contains(out, "room1@chatroom") {
		t.Fatalf("dry run lists the wrong chats:\n%s", out)
	}
	if !strings.Contains(out, "dry run: would hide 2 chats") || !strings.Contains(out, "nothing changed") {
		t.Fatalf("dry run summary:\n%s", out)
	}
	if hidden, updated := hiddenChats(t, dir); len(hidden) != 0 || updated["wxid_alice"] != 0 {
		t.Fatalf("dry run changed the vault: hidden %v, updated %v", hidden, updated)
	}
}

func TestChatBulkHideAndUnhide(t *testing.T) {
	dir, _ := seedAliasVault(t)

	out := mustRun(t, dir, "", "chat", "hide", "--kind", "group")
	if !strings.Contains(out, "Hidden 1 chat") || !strings.Contains(out, "chat unhide") {
		t.Fatalf("hide output:\n%s", out)
	}
	hidden, before := hiddenChats(t, dir)
	if strings.Join(hidden, ",") != "room1@chatroom" || before["room1@chatroom"] == 0 {
		t.Fatalf("hidden = %v, updated %v", hidden, before)
	}

	// Selectors combine: direct chats with at most 1 message is only Bob.
	mustRun(t, dir, "", "chat", "hide", "--kind", "direct,group", "--max-messages", "1")
	hidden, after := hiddenChats(t, dir)
	if strings.Join(hidden, ",") != "wxid_bob,room1@chatroom" && strings.Join(hidden, ",") != "room1@chatroom,wxid_bob" {
		t.Fatalf("after --max-messages: %v", hidden)
	}
	// The group was hidden already: its updated_at, which drives export
	// rewrites, stays as it was.
	if after["room1@chatroom"] != before["room1@chatroom"] || after["wxid_alice"] != 0 {
		t.Fatalf("unchanged chats were touched: %v -> %v", before, after)
	}

	out = mustRun(t, dir, "", "chat", "unhide", "--kind", "group", "--dry-run")
	if !strings.Contains(out, "would unhide 1 chat") {
		t.Fatalf("unhide dry run:\n%s", out)
	}
	mustRun(t, dir, "", "chat", "unhide", "--kind", "direct", "--kind", "group")
	if hidden, _ := hiddenChats(t, dir); len(hidden) != 0 {
		t.Fatalf("unhide left %v hidden", hidden)
	}
	// Running it again finds nothing to change.
	if out := mustRun(t, dir, "", "chat", "unhide", "--kind", "group"); !strings.Contains(out, "Shown 0 chats (1 already shown)") {
		t.Fatalf("second unhide:\n%s", out)
	}
}

// --match takes every word, case-insensitively, and finds contacts by the
// names they went by before.
func TestChatBulkMatchesEarlierNames(t *testing.T) {
	dir, _ := seedAliasVault(t)
	out := mustRun(t, dir, "", "chat", "hide", "--match", "aliceoldnick", "--dry-run")
	if !strings.Contains(out, "wxid_alice") || strings.Contains(out, "wxid_bob") || !strings.Contains(out, "would hide 1 chat") {
		t.Fatalf("history match:\n%s", out)
	}
	out = mustRun(t, dir, "", "chat", "hide", "--match", "work GROUP", "--dry-run")
	if !strings.Contains(out, "room1@chatroom") || !strings.Contains(out, "would hide 1 chat") {
		t.Fatalf("multi-word match:\n%s", out)
	}
	out = mustRun(t, dir, "", "chat", "hide", "--match", "work alice", "--dry-run")
	if !strings.Contains(out, "would hide 0 chats") {
		t.Fatalf("words must all match:\n%s", out)
	}
}

func TestChatBulkValidation(t *testing.T) {
	dir, _ := seedAliasVault(t)
	for _, args := range [][]string{
		{"chat", "hide"},
		{"chat", "hide", "--kind", "bots"},
		{"chat", "unhide", "--max-messages", "-1"},
		{"chat", "set", "bob", "--hide", "--unhide"},
	} {
		if code, out, _ := runCLI(dir, "", args...); code == 0 {
			t.Fatalf("%v succeeded:\n%s", args, out)
		}
	}
	if hidden, _ := hiddenChats(t, dir); len(hidden) != 0 {
		t.Fatalf("a rejected command changed the vault: %v", hidden)
	}
	// --unhide is --show by another name.
	mustRun(t, dir, "", "chat", "set", "wxid_bob", "--hide")
	mustRun(t, dir, "", "chat", "set", "wxid_bob", "--unhide")
	if hidden, _ := hiddenChats(t, dir); len(hidden) != 0 {
		t.Fatalf("--unhide left %v hidden", hidden)
	}
}
