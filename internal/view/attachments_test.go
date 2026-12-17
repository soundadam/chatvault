package view

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/soundadam/chatvault/internal/vault"
)

// Labels, states and names, in English (nil tr) and through tr. Formats,
// file names and sizes are data, so they never go through it.
func TestAttachmentWords(t *testing.T) {
	stored, missing := vault.MediaStored, vault.MediaMissing
	for _, tc := range []struct {
		att          vault.Attachment
		text         string
		badge, name  string // nil tr
		badgeT, nmTr string // guillemets
	}{
		{vault.Attachment{Role: "image", Variant: "hd", Ext: "jpg", Status: stored, Size: 1258291}, "",
			"[HD · 1.2 MB]", "image (HD)", "[«HD» · 1.2 MB]", "««image» («HD»)»"},
		{vault.Attachment{Role: "image", Variant: "std", Status: missing}, "",
			"[std · missing]", "image (std)", "[«std» · «missing»]", "««image» («std»)»"},
		{vault.Attachment{Role: "image", Variant: "thumb", Status: vault.MediaPending}, "",
			"[thumb · pending]", "image (thumb)", "[«thumb» · «pending»]", "««image» («thumb»)»"},
		{vault.Attachment{Role: "image", Ext: "jpg"}, "",
			"[image · unknown]", "image", "[«image» · «unknown»]", "«image»"},
		{vault.Attachment{Role: "thumb", Ext: "jpg", Status: stored}, "", // stored, size unknown
			"[thumb · stored]", "thumb", "[«thumb» · «stored»]", "«thumb»"},
		{vault.Attachment{Role: "video", Ext: "mp4", Status: stored, Size: 2048}, "",
			"[mp4 · 2.0 KB]", "video (mp4)", "[mp4 · 2.0 KB]", "««video» (mp4)»"},
		{vault.Attachment{Role: "voice", Status: missing, Size: 2048}, "", // the size it would have
			"[voice · missing]", "voice", "[«voice» · «missing»]", "«voice»"},
		{vault.Attachment{Role: "file", Filename: "a.pdf", Ext: "pdf", Status: missing}, "see this",
			"[a.pdf · missing]", "a.pdf", "[a.pdf · «missing»]", "a.pdf"},
		{vault.Attachment{Role: "file", Filename: "a.pdf", Ext: "pdf", Status: missing}, "[文件] a.pdf", // already said
			"[pdf · missing]", "a.pdf", "[pdf · «missing»]", "a.pdf"},
		{vault.Attachment{Role: "file", Ext: "pdf", Status: missing}, "",
			"[pdf · missing]", "file", "[pdf · «missing»]", "«file»"},
		{vault.Attachment{Role: "sticker", Status: "odd"}, "", // newer than this code
			"[sticker · odd]", "sticker", "[sticker · odd]", "sticker"},
	} {
		atts := []vault.Attachment{tc.att}
		for _, c := range []struct{ what, got, want string }{
			{"badge", AttachmentBadges(nil, atts, tc.text, nil), tc.badge},
			{"badge tr", AttachmentBadges(guillemets, atts, tc.text, nil), tc.badgeT},
			{"name", AttachmentName(nil, tc.att), tc.name},
			{"name tr", AttachmentName(guillemets, tc.att), tc.nmTr},
		} {
			if c.got != c.want {
				t.Errorf("%+v: %s = %q, want %q", tc.att, c.what, c.got, c.want)
			}
		}
	}
}

func TestLongFileNames(t *testing.T) {
	for _, tc := range []struct{ name, suffix string }{
		{strings.Repeat("季度报告", 10) + ".pdf", "….pdf"}, // two cells a character
		{"a." + strings.Repeat("x", 60), "x…"},         // too long an extension to keep
		{strings.Repeat("long name without extension ", 3), "…"},
	} {
		a := vault.Attachment{Role: "file", Filename: tc.name}
		for w, got := range map[int]string{32: AttachmentLabel(nil, a, ""), 40: AttachmentName(nil, a)} {
			if !strings.HasSuffix(got, tc.suffix) || ansi.StringWidth(got) > w || ansi.StringWidth(got) < w-1 {
				t.Errorf("%q cut to %d cells = %q (%d)", tc.name, w, got, ansi.StringWidth(got))
			}
		}
	}
}

func TestBadgeStyle(t *testing.T) {
	atts := []vault.Attachment{
		{Role: "image", Variant: "hd", Status: vault.MediaStored, Size: 10},
		{Role: "voice", Status: vault.MediaPending},
	}
	style := func(b string, stored bool) string { return fmt.Sprintf("<%v%s>", stored, b) }
	if got, want := AttachmentBadges(nil, atts, "", style), "<true[HD · 10 B]> <false[voice · pending]>"; got != want {
		t.Errorf("badges = %q, want %q", got, want)
	}
	if got := AttachmentBadges(nil, nil, "", style); got != "" {
		t.Errorf("no attachments = %q", got)
	}
}

func TestFormatEntry(t *testing.T) {
	const self, alice, room = "wxid_me", "wxid_alice", "1@chatroom"
	at := time.Date(2026, 10, 5, 12, 30, 0, 0, time.Local).Unix()
	direct := &vault.Chat{Chat: alice, ContactName: "Alice", Alias: "Boss"}
	group := &vault.Chat{Chat: room, ContactName: "Team"}
	names := map[string]string{alice: "Al", self: "Myself"}
	voice := []vault.Attachment{{Role: "voice", Status: vault.MediaMissing}}
	for _, tc := range []struct {
		name         string
		e            vault.Entry
		c            *vault.Chat
		want, wantTr string // after the time; nil tr, guillemets
	}{
		{"self before names", vault.Entry{Sender: self, Text: "hi"}, direct, " 我: hi", " «me»: hi"},
		{"the chat's own name before names", vault.Entry{Sender: alice, Text: "hi"}, direct, " Boss: hi", " Boss: hi"},
		{"member by name", vault.Entry{Sender: alice, Text: "hi"}, group, " Al: hi", " Al: hi"},
		{"member without a name", vault.Entry{Sender: "wxid_x", Text: "hi"}, group, " wxid_x: hi", " wxid_x: hi"},
		{"no sender", vault.Entry{Text: "hi"}, group, " ?: hi", " ?: hi"},
		{"newlines", vault.Entry{Sender: alice, Text: "a\nb\n\nc"}, direct, " Boss: a ⏎ b ⏎  ⏎ c", " Boss: a ⏎ b ⏎  ⏎ c"},
		{"badge, then recalled", vault.Entry{Sender: alice, Text: "[语音]", Recalled: true, Attachments: voice}, direct,
			" Boss: [语音] [voice · missing] [已撤回]", " Boss: [语音] [«voice» · «missing»]« [recalled]»"},
		{"system", vault.Entry{Kind: "system", Sender: alice, Text: "Al joined\nthe group"}, group,
			" · Al joined ⏎ the group", " · Al joined ⏎ the group"},
		// A recall notice says so itself: no sender, badge or mark.
		{"recall", vault.Entry{Kind: "recall", Sender: self, Text: "recalled", Recalled: true, Attachments: voice}, direct,
			" · recalled", " · recalled"},
	} {
		tc.e.Time = at
		if got, want := FormatEntry(nil, &tc.e, tc.c, names, self, nil), "10-05 12:30 "+tc.want; got != want {
			t.Errorf("%s: %q, want %q", tc.name, got, want)
		}
		if got, want := FormatEntry(guillemets, &tc.e, tc.c, names, self, nil), "10-05 12:30 "+tc.wantTr; got != want {
			t.Errorf("%s through tr: %q, want %q", tc.name, got, want)
		}
	}

	e := vault.Entry{Time: at, Sender: alice, Attachments: voice}
	upper := func(b string, _ bool) string { return strings.ToUpper(b) }
	if got := FormatEntry(nil, &e, direct, nil, self, upper); !strings.HasSuffix(got, "[VOICE · MISSING]") {
		t.Errorf("styled badge: %q", got)
	}
}

func TestAttachmentLabels(t *testing.T) {
	for _, c := range []struct {
		a    vault.Attachment
		text string
		want string
	}{
		{vault.Attachment{Role: "file", Filename: "a.pdf", Ext: "pdf", Size: 2048, Status: vault.MediaStored}, "[文件] b", "[a.pdf · 2.0 KB]"},
		{vault.Attachment{Role: "video", Ext: "mp4", Size: 3 << 20, Status: vault.MediaStored}, "[视频]", "[mp4 · 3.0 MB]"},
		{vault.Attachment{Role: "voice", Ext: "silk", Status: vault.MediaMissing}, "[语音 3s]", "[silk · missing]"},
		{vault.Attachment{Role: "thumb", Ext: "jpg", Size: 10, Status: vault.MediaStored}, "[视频]", "[thumb · 10 B]"},
		{vault.Attachment{Role: "image", Variant: "thumb", Status: vault.MediaPending}, "[图片]", "[thumb · pending]"},
		{vault.Attachment{Role: "file", Filename: strings.Repeat("长", 30) + ".pdf", Status: vault.MediaMissing}, "", "[" + strings.Repeat("长", 13) + "….pdf · missing]"},
	} {
		if got := AttachmentBadges(nil, []vault.Attachment{c.a}, c.text, nil); got != c.want {
			t.Errorf("badge for %+v = %q, want %q", c.a, got, c.want)
		}
	}
}
