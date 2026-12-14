package vault

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestViewFilterRoundTrip(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, ok, err := v.ViewFilter(ctx, ViewChats); ok || err != nil {
		t.Fatalf("fresh vault has a filter: %v %v", ok, err)
	}
	yes := true
	if err := v.SaveViewFilter(ctx, ViewChats, ViewFilter{Off: []string{" Official", "openim", "official", ""}, Hidden: &yes, MinMessages: 2}); err != nil {
		t.Fatal(err)
	}
	f, ok, err := v.ViewFilter(ctx, ViewChats)
	if err != nil || !ok {
		t.Fatalf("saved filter missing: %v", err)
	}
	if len(f.Off) != 2 || f.Off[0] != "official" || f.Off[1] != "openim" || f.Hidden == nil || !*f.Hidden || f.MinMessages != 2 {
		t.Fatalf("round trip = %+v", f)
	}
	if _, ok, _ := v.ViewFilter(ctx, ViewContacts); ok {
		t.Fatal("keys are not separate")
	}
	// Overwrite, then reset.
	if err := v.SaveViewFilter(ctx, ViewChats, ViewFilter{MinMessages: -3}); err != nil {
		t.Fatal(err)
	}
	if f, _, _ := v.ViewFilter(ctx, ViewChats); len(f.Off) != 0 || f.Hidden != nil || f.MinMessages != 0 {
		t.Fatalf("overwrite = %+v", f)
	}
	if err := v.DeleteUIPref(ctx, ViewChats); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := v.ViewFilter(ctx, ViewChats); ok {
		t.Fatal("delete kept the filter")
	}
	// A value that does not parse reads as none.
	if err := v.SetUIPref(ctx, ViewChats, "{not json"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := v.ViewFilter(ctx, ViewChats); ok || err != nil {
		t.Fatalf("bad JSON = %v %v", ok, err)
	}
}

// View filters are not chat preferences: saving one must not create or
// bump chat_prefs rows, which would make the next export rewrite chats.
func TestViewFilterLeavesChatPrefsAlone(t *testing.T) {
	ctx := context.Background()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := v.DB.Exec(`INSERT INTO chat_prefs (source_id, chat, alias, updated_at) VALUES (1, 'wxid_a', 'A', 42)`); err != nil {
		t.Fatal(err)
	}
	if err := v.SaveViewFilter(ctx, ViewChats, ViewFilter{Off: []string{"group"}}); err != nil {
		t.Fatal(err)
	}
	var n int
	var max int64
	v.DB.QueryRow(`SELECT count(*), max(updated_at) FROM chat_prefs`).Scan(&n, &max)
	if n != 1 || max != 42 {
		t.Fatalf("chat_prefs touched: %d rows, max updated_at %d", n, max)
	}
}

func TestMigrateAddsUIPrefs(t *testing.T) {
	at := slices.IndexFunc(migrations, func(m string) bool { return strings.Contains(m, "CREATE TABLE ui_prefs") })
	if at < 0 {
		t.Fatal("no ui_prefs migration")
	}
	dir := t.TempDir()
	v, err := openAt(dir, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec(`SELECT 1 FROM ui_prefs`); err == nil {
		t.Fatal("ui_prefs exists before its migration")
	}
	v.Close()
	v, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if err := v.SaveViewFilter(context.Background(), ViewContacts, ViewFilter{Off: []string{"member"}}); err != nil {
		t.Fatal(err)
	}
}
