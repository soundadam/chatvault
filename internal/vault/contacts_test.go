package vault

import (
	"context"
	"strings"
	"testing"
	"time"
)

type contactSeed struct {
	v   *Vault
	src Source
}

func (s *contactSeed) run(t *testing.T, contacts []UpstreamContact, msgs map[string][]Message) {
	t.Helper()
	ctx := context.Background()
	r, err := s.v.BeginRun(ctx, s.src, "test")
	if err != nil {
		t.Fatal(err)
	}
	if contacts != nil {
		if err := r.Contacts(ctx, contacts); err != nil {
			t.Fatal(err)
		}
	}
	for chat, ms := range msgs {
		if err := r.Messages(ctx, chat, ms); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.Reparse(ctx, nil); err != nil {
		t.Fatal(err)
	}
}

func person(u, remark, nick string) UpstreamContact {
	raw := map[string]any{"username": u}
	if remark != "" {
		raw["remark"] = remark
	}
	if nick != "" {
		raw["nick_name"] = nick
	}
	return UpstreamContact{Username: u, Remark: remark, Nickname: nick, Raw: raw}
}

func txt(id, t int64, sender, body string) Message {
	return Message{ServerID: id, LocalType: 1, Time: t, Sender: sender, Content: []byte(body)}
}

// seedContacts: alice (DM 3, group 1), bob and dave (both named "Bob"),
// a group "Family", a group-only lurker in contacts and a ghost who is not.
func seedContacts(t *testing.T) *contactSeed {
	t.Helper()
	v, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	src, err := v.EnsureSource(context.Background(), "wechat", "acct", "me")
	if err != nil {
		t.Fatal(err)
	}
	s := &contactSeed{v: v, src: src}
	s.run(t, []UpstreamContact{
		person("wxid_alice", "AliceR", "AliceNick"),
		person("wxid_bob", "", "Bob"),
		person("wxid_dave", "", "bob "),
		person("room1@chatroom", "", "Family"),
		person("wxid_lurker", "", "Lurky"),
	}, map[string][]Message{
		"wxid_alice": {
			txt(1, 1000, "wxid_alice", "hello\nthere"),
			txt(2, 1001, "me", "hi alice"),
			txt(3, 1002, "wxid_alice", strings.Repeat("长", 100)),
		},
		"wxid_bob":  {txt(4, 1003, "wxid_bob", "b")},
		"wxid_dave": {txt(5, 1004, "wxid_dave", "d")},
		"room1@chatroom": {
			txt(6, 1005, "wxid_alice", "wxid_alice:\nalice in group"),
			{ServerID: 7, LocalType: 1, Time: 1006, Content: []byte("wxid_lurker:\nlurk one")},
			{ServerID: 8, LocalType: 1, Time: 1007, Content: []byte("wxid_lurker:\nlurk two")},
			txt(9, 1008, "wxid_lurker", "wxid_lurker:\nlurk three"),
			txt(10, 1009, "wxid_ghost", "wxid_ghost:\nboo"),
			txt(11, 1010, "me", "me:\nmine"),
		},
	})
	return s
}

func byUser(cs []Contact) map[string]Contact {
	out := map[string]Contact{}
	for _, c := range cs {
		out[c.Username] = c
	}
	return out
}

func TestContactListAndGroupOnlySpeakers(t *testing.T) {
	s := seedContacts(t)
	ctx := context.Background()
	alias := "Quiet One"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_quiet", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}

	cs, err := s.v.ContactList(ctx, ContactQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 4 || cs[0].Username != "room1@chatroom" || cs[1].Username != "wxid_alice" {
		t.Fatalf("chats only: %+v", cs)
	}
	m := byUser(cs)
	a := m["wxid_alice"]
	if a.Name != "AliceR" || a.DirectMessages != 3 || a.GroupMessages != 1 || a.First != 1000 || a.Last != 1005 || a.Kind != "direct" {
		t.Fatalf("alice = %+v", a)
	}
	if !m["wxid_bob"].Collides || !m["wxid_dave"].Collides || a.Collides {
		t.Fatalf("collisions: %+v", m)
	}

	cs, err = s.v.ContactList(ctx, ContactQuery{IncludeGroupMembers: true})
	if err != nil {
		t.Fatal(err)
	}
	m = byUser(cs)
	if len(cs) != 7 {
		t.Fatalf("with members: %d %+v", len(cs), cs)
	}
	if _, ok := m["me"]; ok {
		t.Fatal("the account itself is listed")
	}
	l := m["wxid_lurker"]
	if !l.GroupOnly || l.Kind != "member" || l.GroupMessages != 3 || l.Name != "Lurky" || l.First != 1006 || l.Last != 1008 {
		t.Fatalf("lurker = %+v", l)
	}
	if g := m["wxid_ghost"]; !g.GroupOnly || g.Name != "wxid_ghost" || g.GroupMessages != 1 {
		t.Fatalf("ghost = %+v", g)
	}
	if q := m["wxid_quiet"]; !q.GroupOnly || q.Name != "Quiet One" || q.Messages() != 0 {
		t.Fatalf("quiet = %+v", q)
	}
	if cs[len(cs)-1].Username != "wxid_quiet" {
		t.Fatalf("order: %v", cs)
	}

	folders, err := s.v.Folders(ctx)
	if err != nil || len(folders) != 0 {
		t.Fatalf("folders %v %v", folders, err)
	}
	for _, f := range []string{"work/", "family", "work"} {
		f := f
		if err := s.v.SetPref(ctx, s.src.ID, "wxid_"+f, Pref{Folder: &f}); err != nil {
			t.Fatal(err)
		}
	}
	if folders, _ = s.v.Folders(ctx); strings.Join(folders, ",") != "family,work" {
		t.Fatalf("folders = %v", folders)
	}
}

func TestPrefTagsNoteReviewedLeaveUpdatedAt(t *testing.T) {
	s := seedContacts(t)
	ctx := context.Background()
	if got := NormalizeTags(" Work; audio, work ,,\nclose  friends，Audio"); got != "Work,audio,close friends" {
		t.Fatalf("NormalizeTags = %q", got)
	}
	tags, note := "b, a ,b", "  met at uni "
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_bob", Pref{Tags: &tags, Note: &note, Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	p, _ := s.v.Prefs(ctx)
	bob := p[PrefID{s.src.ID, "wxid_bob"}]
	if bob.UpdatedAt != 0 || bob.Tags != "b,a" || bob.Note != "met at uni" || bob.ReviewedName != "Bob" || bob.ReviewedAt == 0 {
		t.Fatalf("new tags-only row = %+v", bob)
	}

	folder := "friends"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_bob", Pref{Folder: &folder}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.v.Prefs(ctx)
	at := p[PrefID{s.src.ID, "wxid_bob"}].UpdatedAt
	if at == 0 {
		t.Fatal("folder did not bump updated_at")
	}
	tags = ""
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_bob", Pref{Tags: &tags, Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	p, _ = s.v.Prefs(ctx)
	if bob = p[PrefID{s.src.ID, "wxid_bob"}]; bob.UpdatedAt != at || bob.Tags != "" || bob.Folder != "friends" || bob.Note != "met at uni" {
		t.Fatalf("after clearing tags = %+v (updated_at was %d)", bob, at)
	}
	d, err := s.v.ContactDetail(ctx, s.src.ID, "wxid_bob")
	if err != nil || d.Tags != nil || d.Note != "met at uni" || d.Folder != "friends" {
		t.Fatalf("detail = %+v %v", d, err)
	}
}

func TestContactDrift(t *testing.T) {
	s := seedContacts(t)
	ctx := context.Background()
	drifted := func(u string) bool {
		t.Helper()
		cs, err := s.v.ContactList(ctx, ContactQuery{IncludeGroupMembers: true})
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.v.ContactDetail(ctx, s.src.ID, u)
		if err != nil {
			t.Fatal(err)
		}
		if d.Drifted != byUser(cs)[u].Drifted {
			t.Fatalf("list and detail disagree on %s drift", u)
		}
		return d.Drifted
	}

	alias := "Alice"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	if drifted("wxid_alice") {
		t.Fatal("drift right after aliasing")
	}
	s.run(t, []UpstreamContact{person("wxid_alice", "AliceR2", "AliceNick"), person("wxid_lurker", "", "Lurky2")}, nil)
	if !drifted("wxid_alice") {
		t.Fatal("rename after alias not seen as drift")
	}
	if drifted("wxid_lurker") || drifted("wxid_bob") {
		t.Fatal("contacts never reviewed must not drift")
	}
	p, _ := s.v.Prefs(ctx)
	before := p[PrefID{s.src.ID, "wxid_alice"}].UpdatedAt
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Reviewed: true}); err != nil {
		t.Fatal(err)
	}
	if drifted("wxid_alice") {
		t.Fatal("still drifted after review")
	}
	p, _ = s.v.Prefs(ctx)
	if p[PrefID{s.src.ID, "wxid_alice"}].UpdatedAt != before {
		t.Fatal("review bumped updated_at")
	}

	// A vault aliased before v4: no review recorded, updated_at in UnixNano.
	alias = "Bobby"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_bob", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	legacy := func(at time.Time) {
		t.Helper()
		if _, err := s.v.DB.Exec(`UPDATE chat_prefs SET reviewed_name = NULL, reviewed_at = NULL, updated_at = ?
			WHERE chat = 'wxid_bob'`, at.UnixNano()); err != nil {
			t.Fatal(err)
		}
	}
	legacy(time.Now().Add(-time.Hour))
	if drifted("wxid_bob") {
		t.Fatal("legacy alias without rename drifted")
	}
	s.run(t, []UpstreamContact{person("wxid_bob", "", "Bob2")}, nil)
	if !drifted("wxid_bob") {
		t.Fatal("legacy alias with a later rename not drifted")
	}
	legacy(time.Now().Add(time.Hour))
	if drifted("wxid_bob") {
		t.Fatal("rename before the alias was set counted as drift")
	}
	// A change that is not a rename (an avatar, say) is not drift.
	legacy(time.Now().Add(-time.Hour))
	s.run(t, []UpstreamContact{{Username: "wxid_dave", Nickname: "bob ", Raw: map[string]any{"nick_name": "bob ", "avatar": "x"}}}, nil)
	dave := "Dave"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_dave", Pref{Alias: &dave}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.v.DB.Exec(`UPDATE chat_prefs SET reviewed_at = NULL, updated_at = ? WHERE chat = 'wxid_dave'`,
		time.Now().Add(-time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	if drifted("wxid_dave") {
		t.Fatal("non-name change counted as drift")
	}
}

func TestContactDetailAndResolve(t *testing.T) {
	s := seedContacts(t)
	ctx := context.Background()
	s.run(t, []UpstreamContact{person("wxid_alice", "AliceR", "AliceNewNick")}, nil)

	d, err := s.v.ContactDetail(ctx, s.src.ID, "wxid_alice")
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "direct" || d.GroupOnly || d.Remark != "AliceR" || d.Nickname != "AliceNewNick" {
		t.Fatalf("alice = %+v", d.Contact)
	}
	if strings.Join(d.History, "|") != "AliceNick" {
		t.Fatalf("history = %v", d.History)
	}
	if len(d.Groups) != 1 || d.Groups[0].Name != "Family" || d.Groups[0].Messages != 1 {
		t.Fatalf("groups = %+v", d.Groups)
	}
	if len(d.Recent) != 3 || d.Recent[0].Text != "alice in group" || d.Recent[0].ChatName != "Family" ||
		d.Recent[2].Text != "hello there" || d.Recent[2].ChatName != "AliceR" {
		t.Fatalf("recent = %+v", d.Recent)
	}
	if long := d.Recent[1].Text; len([]rune(long)) != 80 || !strings.HasSuffix(long, "…") {
		t.Fatalf("long snippet = %q", long)
	}

	d, err = s.v.ContactDetail(ctx, s.src.ID, "wxid_lurker")
	if err != nil {
		t.Fatal(err)
	}
	if !d.GroupOnly || d.Kind != "member" || d.GroupMessages != 3 || len(d.Recent) != 3 || d.Recent[0].Text != "lurk three" {
		t.Fatalf("lurker = %+v", d)
	}
	if d, err = s.v.ContactDetail(ctx, s.src.ID, "wxid_ghost"); err != nil || d.Name != "wxid_ghost" || len(d.Recent) != 1 {
		t.Fatalf("ghost = %+v %v", d, err)
	}
	if _, err := s.v.ContactDetail(ctx, s.src.ID, "wxid_nobody"); err == nil {
		t.Fatal("unknown contact found")
	}
	if d, _ = s.v.ContactDetail(ctx, s.src.ID, "wxid_bob"); !d.Collides {
		t.Fatal("bob should collide with dave")
	}

	alias := "Ally"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	for arg, want := range map[string]string{
		"wxid_alice": "wxid_alice", "Ally": "wxid_alice", "ally": "wxid_alice", "AliceR": "wxid_alice",
		"Lurky": "wxid_lurker", "wxid_ghost": "wxid_ghost", "1:wxid_dave": "wxid_dave", "Family": "room1@chatroom",
		"lic": "wxid_alice", "dave": "wxid_dave", // a unique part, as a last resort
	} {
		_, u, err := s.v.ResolveContact(ctx, arg)
		if err != nil || u != want {
			t.Fatalf("ResolveContact(%q) = %q, %v; want %q", arg, u, err, want)
		}
	}
	if _, _, err := s.v.ResolveContact(ctx, "BOB"); err == nil || !strings.Contains(err.Error(), "wxid_dave") {
		t.Fatalf("ambiguous bob: %v", err)
	}
	if _, _, err := s.v.ResolveContact(ctx, "wxid_"); err == nil || !strings.Contains(err.Error(), "contacts match") {
		t.Fatalf("ambiguous part: %v", err)
	}
	if _, _, err := s.v.ResolveContact(ctx, "zzz"); err == nil || !strings.Contains(err.Error(), "no chat or contact") {
		t.Fatalf("no match: %v", err)
	}
}

func TestContactAudit(t *testing.T) {
	s := seedContacts(t)
	ctx := context.Background()
	alias := "Alice"
	if err := s.v.SetPref(ctx, s.src.ID, "wxid_alice", Pref{Alias: &alias}); err != nil {
		t.Fatal(err)
	}
	s.run(t, []UpstreamContact{person("wxid_alice", "AliceX", "")}, nil)
	a, err := s.v.ContactAudit(ctx, AuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	names := func(cs []Contact) string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Username)
		}
		return strings.Join(out, ",")
	}
	if got := names(a.Unaliased); got != "room1@chatroom,wxid_bob,wxid_dave" {
		t.Fatalf("unaliased = %s", got)
	}
	if got := names(a.Drifted); got != "wxid_alice" || a.Drifted[0].ReviewedName != "AliceR" || a.Drifted[0].UpstreamName != "AliceX" {
		t.Fatalf("drifted = %+v", a.Drifted)
	}
	if got := names(a.Speakers); got != "wxid_lurker,wxid_ghost" {
		t.Fatalf("speakers = %s", got)
	}
	if len(a.Collisions) != 1 || names(a.Collisions[0].Members) != "wxid_bob,wxid_dave" {
		t.Fatalf("collisions = %+v", a.Collisions)
	}
	a, err = s.v.ContactAudit(ctx, AuditOptions{Top: 1})
	if err != nil || len(a.Unaliased) != 1 || a.UnaliasedTotal != 3 || len(a.Speakers) != 1 {
		t.Fatalf("top 1 = %+v %v", a, err)
	}
}

func TestMigrateV3KeepsPrefs(t *testing.T) {
	dir := t.TempDir()
	v, err := openAt(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.DB.Exec(`INSERT INTO chat_prefs (source_id, chat, alias, folder, hidden, updated_at)
		VALUES (1, 'wxid_a', 'A', 'f', 1, 42)`); err != nil {
		t.Fatal(err)
	}
	v.Close()
	v, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var ver int
	v.DB.QueryRow("PRAGMA user_version").Scan(&ver)
	if ver != SchemaVersion() || ver != 4 {
		t.Fatalf("version %d", ver)
	}
	p, err := v.Prefs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := PrefRow{SourceID: 1, Chat: "wxid_a", Alias: "A", Folder: "f", Hidden: true, UpdatedAt: 42}
	if got := p[PrefID{1, "wxid_a"}]; got != want {
		t.Fatalf("after migration %+v", got)
	}
}
