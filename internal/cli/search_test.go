package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// seedSearchVault: Alice (direct, aliased 老张) with an invoice and a file,
// and WorkGroup where Bob speaks, on 2026-03-10 and 2026-05-02.
func seedSearchVault(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "AliceR", Raw: map[string]any{"username": "wxid_alice"}},
		{Username: "wxid_bob", Nickname: "BobNick", Raw: map[string]any{"username": "wxid_bob"}},
		{Username: "room1@chatroom", Nickname: "WorkGroup", Raw: map[string]any{"username": "room1@chatroom"}},
	}); err != nil {
		t.Fatal(err)
	}
	mar := time.Date(2026, 3, 10, 9, 0, 0, 0, time.Local).Unix()
	may := time.Date(2026, 5, 2, 18, 30, 0, 0, time.Local).Unix()
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{
		{ServerID: 1, LocalType: 1, Time: mar, Sender: "wxid_alice", Content: []byte("请开发票 please")},
		{ServerID: 2, LocalType: 49 | (6 << 32), Time: mar + 60, Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>合同</title><type>6</type></appmsg></msg>`)},
		{ServerID: 3, LocalType: 1, Time: may, Sender: "me", Content: []byte("budget approved")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "room1@chatroom", []vault.Message{
		{ServerID: 4, LocalType: 1, Time: mar + 120, Sender: "wxid_bob", Content: []byte("wxid_bob:\nbudget 发票 for Q2")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	alias := "老张"
	if err := v.SetPref(ctx, src.ID, "wxid_alice", vault.Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	var fileID int64
	if err := v.DB.QueryRow("SELECT id FROM messages WHERE server_id = 2").Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	if _, err := v.UpsertAttachments(ctx, []vault.Attachment{{MessageID: fileID, SourceID: src.ID, Role: "file",
		Status: vault.MediaMissing, Filename: "contract-v2.pdf"}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSearchCommandFormats(t *testing.T) {
	dir := seedSearchVault(t)

	out := mustRun(t, dir, "", "search", "发票")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "TIME") ||
		!strings.Contains(lines[1], "2026-03-10 09:02") || !strings.Contains(lines[1], "WorkGroup") ||
		!strings.Contains(lines[1], "BobNick") || !strings.Contains(lines[1], "budget 发票 for Q2") ||
		!strings.Contains(lines[2], "老张") || !strings.Contains(lines[2], "请开发票 please") {
		t.Fatalf("table:\n%s", out)
	}

	out = mustRun(t, dir, "", "search", "contract", "--format", "text")
	if !strings.Contains(out, "老张 · direct (wxid_alice)\n") || !strings.Contains(out, "老张: [文件] 合同 [file: contract-v2.pdf]") {
		t.Fatalf("text:\n%s", out)
	}

	out = mustRun(t, dir, "", "search", "budget", "--format", "json")
	var hits []vault.SearchHit
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(hits) != 2 || hits[0].Chat != "wxid_alice" || !hits[0].Self || hits[1].ChatKind != "group" ||
		hits[1].SenderName != "BobNick" || !strings.Contains(out, `"snippet": "budget approved"`) {
		t.Fatalf("json hits %+v", hits)
	}

	for _, c := range []struct {
		args []string
		want []string // server text in the output, in order
	}{
		{[]string{"budget", "--kind", "group"}, []string{"for Q2"}},
		{[]string{"budget", "--chat", "老张"}, []string{"budget approved"}},
		{[]string{"budget", "--sender", "me"}, []string{"budget approved"}},
		{[]string{"发票", "--sender", "bobnick"}, []string{"for Q2"}},
		{[]string{"--role", "file"}, []string{"contract-v2.pdf"}},
		{[]string{"--msg-kind", "file", "--role", "file"}, []string{"contract-v2.pdf"}},
		{[]string{"budget", "--since", "2026-05-02"}, []string{"budget approved"}},
		{[]string{"budget", "--until", "2026-03-10"}, []string{"for Q2"}},
		{[]string{"budget", "发票", "please"}, nil},
		{[]string{"budget", "--limit", "1"}, []string{"budget approved"}},
		{[]string{"budget", "--limit", "1", "--offset", "1"}, []string{"for Q2"}},
	} {
		code, out, errOut := runCLI(dir, "", append([]string{"search"}, c.args...)...)
		if code != 0 {
			t.Fatalf("%v: %d %s", c.args, code, errOut)
		}
		rows := strings.Split(strings.TrimSpace(out), "\n")
		if len(c.want) == 0 {
			if out != "" || !strings.Contains(errOut, "no messages match") {
				t.Fatalf("%v: want nothing, got %q %q", c.args, out, errOut)
			}
			continue
		}
		if len(rows) != len(c.want)+1 {
			t.Fatalf("%v:\n%s", c.args, out)
		}
		for i, w := range c.want {
			if !strings.Contains(rows[i+1], w) {
				t.Fatalf("%v: row %d lacks %q:\n%s", c.args, i, w, out)
			}
		}
	}

	// Hidden chats are left out unless asked for.
	mustRun(t, dir, "", "chat", "set", "WorkGroup", "--hide")
	if out := mustRun(t, dir, "", "search", "budget", "--format", "json"); strings.Contains(out, "room1@chatroom") {
		t.Fatalf("hidden chat searched:\n%s", out)
	}
	if out := mustRun(t, dir, "", "search", "budget", "--all", "--format", "json"); !strings.Contains(out, "room1@chatroom") {
		t.Fatalf("--all:\n%s", out)
	}
	if out := mustRun(t, dir, "", "search", "--format", "json", "--role", "voice"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("no hits as JSON: %q", out)
	}

	for _, bad := range [][]string{
		{"search"},
		{"search", "x", "--format", "csv"},
		{"search", "x", "--since", "March"},
		{"search", "x", "--kind", "people"},
		{"search", "x", "--limit", "0"},
		{"search", "x", "--chat", "nobody"},
	} {
		if code, _, _ := runCLI(dir, "", bad...); code == 0 {
			t.Fatalf("%v succeeded", bad)
		}
	}
}
