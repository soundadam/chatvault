package export

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/vault"
)

// A "mixed" message (text, an image and a file in one NTQQ message) has no
// kind-specific layout: Markdown links every attachment, images inline.
func TestMarkdownMixedShowsImagesInline(t *testing.T) {
	vaultDir := t.TempDir()
	for _, rel := range []string{"media/ab/img.jpg", "media/cd/doc.pdf"} {
		p := filepath.Join(vaultDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outDir := filepath.Join(vaultDir, "export", "md")
	w := &writer{format: "md", outDir: outDir,
		assets: &assets{ctx: context.Background(), vaultDir: vaultDir, exportDir: outDir, mode: MediaRelative}}
	e := &vault.Entry{Kind: "mixed", Text: "看这个 [图片] [文件] doc.pdf", Attachments: []vault.Attachment{
		{Role: "image", RelPath: "media/ab/img.jpg", SHA256: strings.Repeat("ab", 32), Ext: "jpg"},
		{Role: "file", RelPath: "media/cd/doc.pdf", SHA256: strings.Repeat("cd", 32), Ext: "pdf", Filename: "doc.pdf"},
	}}
	got := w.formatTextWithAttachments(e, true)
	want := "看这个 [图片] [文件] doc.pdf ![图片](<../../media/ab/img.jpg>) [doc.pdf](<../../media/cd/doc.pdf>)"
	if got != want {
		t.Fatalf("mixed markdown:\n got %s\nwant %s", got, want)
	}
	// Plain text still lists paths only.
	if got := w.formatTextWithAttachments(e, false); strings.Contains(got, "![") {
		t.Fatalf("plain text has markdown: %s", got)
	}
}
