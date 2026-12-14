package cli

import (
	"context"
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// seedMissingVault makes a vault with missing files in a direct chat (Alice)
// and a group, on days around October 2026, and one stored file.
func seedMissingVault(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	v, err := vault.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	src, err := v.EnsureSource(ctx, "wechat", "wxid_me_0001", "wxid_me")
	if err != nil {
		t.Fatal(err)
	}
	run, err := v.BeginRun(ctx, src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{
		{Username: "wxid_alice", Remark: "Alice", Raw: map[string]any{"remark": "Alice"}},
		{Username: "123@chatroom", Remark: "Family", Raw: map[string]any{"remark": "Family"}},
	}); err != nil {
		t.Fatal(err)
	}
	day := func(m time.Month, d, h int) int64 { return time.Date(2026, m, d, h, 0, 0, 0, time.Local).Unix() }
	file := func(id, at int64, name string) vault.Message {
		return vault.Message{ServerID: id, LocalType: 49 | (6 << 32), Time: at, Sender: "wxid_alice",
			Content: []byte(`<msg><appmsg><title>` + name + `</title><type>6</type><appattach><fileext>pdf</fileext></appattach></appmsg></msg>`)}
	}
	if err := run.Messages(ctx, "wxid_alice", []vault.Message{
		file(1, day(9, 30, 23), "a-sep30.pdf"),
		file(2, day(10, 1, 0), "a-oct01.pdf"),
		file(3, day(10, 5, 12), "a-stored.pdf"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Messages(ctx, "123@chatroom", []vault.Message{
		file(4, day(10, 31, 23), "g-oct31.pdf"),
		file(5, day(11, 1, 0), "g-nov01.pdf"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
	cands, err := v.PendingMedia(ctx, src.ID, false, false)
	if err != nil || len(cands) != 5 {
		t.Fatalf("candidates: %d %v", len(cands), err)
	}
	var atts []vault.Attachment
	for _, c := range cands {
		a := vault.Attachment{MessageID: c.MessageID, SourceID: src.ID, Role: "file", Status: vault.MediaMissing,
			Filename: fmt.Sprintf("m%d", c.ServerID)}
		if c.ServerID == 3 {
			sha, rel, size, err := v.StoreMediaBytes([]byte("pdf"), "pdf")
			if err != nil {
				t.Fatal(err)
			}
			a.Status, a.SHA256, a.Ext, a.Size, a.RelPath = vault.MediaStored, sha, "pdf", size, rel
		}
		atts = append(atts, a)
	}
	if _, err := v.UpsertAttachments(ctx, atts); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMediaMissingFilters(t *testing.T) {
	dir := seedMissingVault(t)
	cli := func(args ...string) (string, string) {
		t.Helper()
		code, out, errOut := runCLI(dir, "", append([]string{"media", "missing"}, args...)...)
		if code != 0 {
			t.Fatalf("media missing %v failed (%d): %s", args, code, errOut)
		}
		return out, errOut
	}
	// order returns the filenames in the output, in order.
	order := func(out string) string {
		var got []string
		for _, l := range strings.Split(out, "\n") {
			for _, f := range []string{"m1", "m2", "m3", "m4", "m5"} {
				if strings.HasSuffix(strings.TrimSpace(l), " "+f) {
					got = append(got, f)
				}
			}
		}
		return strings.Join(got, ",")
	}

	out, _ := cli()
	if got := order(out); got != "m5,m4,m2,m1" {
		t.Fatalf("default order %q:\n%s", got, out)
	}
	if !strings.Contains(out, "4 missing in 2 chats\n") || !strings.Contains(out, "chatvault media sync --rescan --export") {
		t.Fatalf("footer:\n%s", out)
	}

	// --since and --until are whole local days.
	out, _ = cli("--since", "2026-10-01", "--until", "2026-10-31")
	if got := order(out); got != "m4,m2" || !strings.Contains(out, "2 missing in 2 chats") {
		t.Fatalf("since/until %q:\n%s", got, out)
	}
	out, _ = cli("--kind", "group")
	if got := order(out); got != "m5,m4" || !strings.Contains(out, "2 missing in 1 chats") {
		t.Fatalf("kind group %q:\n%s", got, out)
	}
	out, _ = cli("--kind", "direct", "--since", "2026-10-01")
	if got := order(out); got != "m2" {
		t.Fatalf("kind direct since %q:\n%s", got, out)
	}
	// Alice before Family, newest first within each.
	out, _ = cli("--sort", "chat")
	if got := order(out); got != "m2,m1,m5,m4" {
		t.Fatalf("sort chat %q:\n%s", got, out)
	}
	// The footer counts every match, not just the rows shown.
	out, _ = cli("--top", "1")
	if got := order(out); got != "m5" || !strings.Contains(out, "4 missing in 2 chats; showing 1") {
		t.Fatalf("top 1 %q:\n%s", got, out)
	}
	out, _ = cli("--since", "2027-01-01")
	if !strings.Contains(out, "No matching") {
		t.Fatalf("nothing matches:\n%s", out)
	}

	// CSV keeps stdout pure; the summary goes to stderr.
	out, errOut := cli("--csv", "--kind", "group", "--sort", "chat")
	recs, err := csv.NewReader(strings.NewReader(out)).ReadAll()
	if err != nil || len(recs) != 3 || recs[1][5] != "m5" || recs[2][5] != "m4" {
		t.Fatalf("csv %v:\n%s", err, out)
	}
	if !strings.Contains(errOut, "2 missing in 1 chats") || strings.Contains(out, "missing in") {
		t.Fatalf("csv summary: stdout %q stderr %q", out, errOut)
	}

	for _, bad := range [][]string{
		{"--kind", "nope"}, {"--sort", "size"}, {"--since", "10/01/2026"},
		{"--since", "2026-11-01", "--until", "2026-10-01"},
	} {
		if code, _, _ := runCLI(dir, "", append([]string{"media", "missing"}, bad...)...); code == 0 {
			t.Fatalf("media missing %v succeeded", bad)
		}
	}
}
