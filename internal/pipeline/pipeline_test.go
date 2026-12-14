package pipeline

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/soundadam/chatvault/internal/source"
)

func TestEssentialDB(t *testing.T) {
	for rel, want := range map[string]bool{
		"contact/contact.db":           true,
		"message/message_0.db":         true,
		"message/message_12.db":        true,
		"message/media_0.db":           true,
		"hardlink/hardlink.db":         true,
		"message/message_resource.db":  false,
		"message/message_fts.db":       false,
		"session/session.db":           false,
		"favorite/favorite.db":         false,
		"head_image/head_image.db":     false,
		"message/biz_message_0.db":     false,
		"contact/contact_fts.db":       false,
		"emoticon/emoticon.db":         false,
		"general/general.db":           false,
		"hardlink/hardlink_backup.db":  false,
		"message/media_0_backup.db.db": false,
	} {
		if got := EssentialDBFor("wechat", filepath.FromSlash(rel)); got != want {
			t.Errorf("EssentialDBFor(wechat, %q) = %v, want %v", rel, got, want)
		}
	}
	r := &Report{Failed: []string{
		filepath.FromSlash("message/message_resource.db"),
		filepath.FromSlash("message/message_3.db"),
		filepath.FromSlash("session/session.db"),
	}}
	if got := r.FailedEssential(); !slices.Equal(got, []string{filepath.FromSlash("message/message_3.db")}) {
		t.Errorf("FailedEssential = %v", got)
	}
	if got := r.FailedAuxiliary(); len(got) != 2 {
		t.Errorf("FailedAuxiliary = %v", got)
	}
	if len(r.Failed) != 3 {
		t.Errorf("Failed changed: %v", r.Failed)
	}
}

func TestEssentialDBFor(t *testing.T) {
	wx := filepath.FromSlash("message/message_0.db")
	aux := filepath.FromSlash("session/session.db")
	// An empty or unregistered platform is the legacy WeChat platform.
	for _, p := range []string{"wechat", "", "nope"} {
		if !EssentialDBFor(p, wx) || EssentialDBFor(p, aux) {
			t.Errorf("EssentialDBFor(%q): want WeChat rules", p)
		}
	}
	d, ok := source.Get("qq")
	if !ok {
		t.Fatal("qq driver not registered")
	}
	for _, rel := range []string{wx, aux, filepath.FromSlash("nt_db/nt_msg.db")} {
		if got, want := EssentialDBFor("qq", rel), d.EssentialDB(rel); got != want {
			t.Errorf("EssentialDBFor(qq, %q) = %v, want the driver's %v", rel, got, want)
		}
	}
}
