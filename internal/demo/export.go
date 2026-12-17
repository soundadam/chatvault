package demo

// The web demo (web-demo/) is a static page that plays the TUI over a JSON
// copy of the demo vault. Export builds that copy: the English and the
// Chinese demo vault, each made with Build in a temporary folder and read
// back with vault.OpenReadOnly, so the page shows exactly what the TUI shows
// for `chatvault demo`.
//
// # Determinism
//
// The bundle must be byte-for-byte the same on every run and on every
// machine, since web-demo/data.json is checked in and a test regenerates and
// compares it. So:
//
//   - Times. Build stamps messages with fixed wall-clock times in time.Local
//     (2026-11-02 09:02 and so on), so their Unix seconds move with the time
//     zone. Every time in the bundle is that wall clock read back in
//     time.Local and re-encoded as if it were UTC, in minutes: the page reads
//     it with Date's getUTC* methods and shows the same 09:02 everywhere.
//   - Wall-clock values. Sync runs, review times and pref update times are
//     the moment Build ran; none of them is exported. A source's "synced"
//     time is its newest message instead.
//   - Storage. Sizes are the exact bytes of the regular files under each
//     area, measured right after Build closed the vault and before it is
//     opened again (so no -wal or -shm file is counted). Build compacts the
//     database (1 KiB pages, VACUUM, WAL truncated), which makes its size the
//     same on every run and in every time zone (checked in UTC, Shanghai, Los
//     Angeles and UTC+14); the other areas are fixed generated files. A new
//     SQLite version could move the database size by a page: the data.json
//     test then fails and the file is regenerated.
//   - Order. Every list has a fixed order (the vault's own stable orders,
//     then explicit sorts); maps are only used where encoding/json sorts
//     their keys.
//
// # Keys
//
// The JSON keys are the names the brief asks for. A message is {id, time,
// sender, sender_name, self, kind, text, recalled, quote, attachments}, a
// quote is {sender_name, self, text} and an attachment is {role, variant,
// status, filename, ext, size}; empty fields are left out. All times
// ("time", "*_time", "first", "last") are the minutes described above. A
// chat only in the chat list (sync offered it, stored nothing) has
// "catalog": true, "seen" (about how many messages it has upstream) and an
// empty message list.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/soundadam/chatvault/internal/vault"
)

// BundleVersion is the data.json format version.
const BundleVersion = 1

// ExportBundle is web-demo/data.json: the demo vault in both languages.
type ExportBundle struct {
	Version int `json:"version"`
	// Note says what the file is, for whoever opens it.
	Note string `json:"note"`
	// En and Zh are the same demo vault built in English and Chinese.
	En *ExportLocale `json:"en"`
	Zh *ExportLocale `json:"zh"`
}

// Locale returns the bundle for lang ("en" or "zh"), or nil.
func (b *ExportBundle) Locale(lang string) *ExportLocale {
	switch lang {
	case "en":
		return b.En
	case "zh":
		return b.Zh
	}
	return nil
}

// ExportLocale is one demo vault, as the page shows it.
type ExportLocale struct {
	Lang     string                     `json:"lang"`
	Sources  []ExportSource             `json:"sources"`
	Chats    []ExportChat               `json:"chats"`
	Messages map[string][]ExportMessage `json:"messages"` // by ExportChat.Key
	Contacts []ExportContact            `json:"contacts"`
	Media    []ExportMedia              `json:"media"`
	Storage  []ExportStorage            `json:"storage"`
	Tour     []ExportTourStop           `json:"tour"`
}

// ExportSource is one demo account.
type ExportSource struct {
	ID        int64  `json:"id"`
	Platform  string `json:"platform"`
	Account   string `json:"account"`
	Self      string `json:"self"`
	Label     string `json:"label"`
	Chats     int    `json:"chats"`
	Messages  int    `json:"messages"`
	LastTime  int64  `json:"last_time"`
	ScopeMode string `json:"scope_mode"`
	// KindModes is the source's per-kind scope (sync_scope_kinds): kind to
	// "all" or "selected", only the kinds that do not follow ScopeMode.
	// encoding/json writes map keys sorted, so the bytes are stable.
	KindModes map[string]string `json:"kind_modes,omitempty"`
	Backfill  int               `json:"backfill"`
}

// ExportChat is one chat with its prefs and scope.
type ExportChat struct {
	Key          string   `json:"key"` // "<source_id>:<chat>"
	SourceID     int64    `json:"source_id"`
	Platform     string   `json:"platform"`
	Chat         string   `json:"chat"`
	Name         string   `json:"name"`
	ContactName  string   `json:"contact_name"`
	Kind         string   `json:"kind"`
	Folder       string   `json:"folder"`
	Hidden       bool     `json:"hidden"`
	Alias        string   `json:"alias"`
	Tags         []string `json:"tags"`
	Note         string   `json:"note"`
	MessageCount int      `json:"message_count"`
	// Catalog is a chat only in the chat list (chat_catalog): sync offered
	// it but stored none of its messages. Seen is about how many messages
	// it has upstream. Its Messages entry is empty.
	Catalog   bool   `json:"catalog,omitempty"`
	Seen      int    `json:"seen,omitempty"`
	InScope   bool   `json:"in_scope"`
	ScopeMark string `json:"scope_mark"`
	Skipped   bool   `json:"skipped"`
	FirstTime int64  `json:"first_time"`
	LastTime  int64  `json:"last_time"`
}

// ExportMessage is one message (keys: see the package comment).
type ExportMessage struct {
	ID         int64        `json:"id"`
	Time       int64        `json:"time"`
	Sender     string       `json:"sender,omitempty"`
	SenderName string       `json:"sender_name,omitempty"`
	Self       bool         `json:"self,omitempty"`
	Kind       string       `json:"kind"`
	Text       string       `json:"text"`
	Recalled   bool         `json:"recalled,omitempty"`
	Quote      *ExportQuote `json:"quote,omitempty"`
	Att        []ExportAtt  `json:"attachments,omitempty"`
}

// ExportQuote is the message a quote or reply refers to.
type ExportQuote struct {
	Who  string `json:"sender_name,omitempty"`
	Self bool   `json:"self,omitempty"`
	Text string `json:"text"`
}

// ExportAtt is a message's attachment, in brief.
type ExportAtt struct {
	Role     string `json:"role"`
	Variant  string `json:"variant,omitempty"`
	Status   string `json:"status"`
	Filename string `json:"filename,omitempty"`
	Ext      string `json:"ext,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// ExportContact is one contact, as the Contacts screen lists it.
type ExportContact struct {
	SourceID       int64          `json:"source_id"`
	Username       string         `json:"username"`
	Kind           string         `json:"kind"`
	GroupOnly      bool           `json:"group_only"`
	Name           string         `json:"name"`
	UpstreamName   string         `json:"upstream_name"`
	Remark         string         `json:"remark"`
	Nickname       string         `json:"nickname"`
	PlatformID     string         `json:"platform_id"`
	Alias          string         `json:"alias"`
	Folder         string         `json:"folder"`
	Tags           []string       `json:"tags"`
	Note           string         `json:"note"`
	Hidden         bool           `json:"hidden"`
	Reviewed       bool           `json:"reviewed"`
	Drifted        bool           `json:"drifted"`
	Collides       bool           `json:"collides"`
	DirectMessages int            `json:"direct_messages"`
	GroupMessages  int            `json:"group_messages"`
	First          int64          `json:"first"`
	Last           int64          `json:"last"`
	FormerNames    []string       `json:"former_names"`
	SharedGroups   []ExportGroup  `json:"shared_groups"`
	Recent         []ExportRecent `json:"recent"`
}

// ExportGroup is a group chat a contact spoke in.
type ExportGroup struct {
	Chat     string `json:"chat"`
	Name     string `json:"name"`
	Messages int    `json:"messages"`
}

// ExportRecent is one of a contact's last messages.
type ExportRecent struct {
	Time     int64  `json:"time"`
	Chat     string `json:"chat"`
	ChatName string `json:"chat_name"`
	Text     string `json:"text"`
}

// ExportMedia is one attachment, as the Media screen lists it.
type ExportMedia struct {
	ID          int64  `json:"id"`
	MessageID   int64  `json:"message_id"`
	SourceID    int64  `json:"source_id"`
	Chat        string `json:"chat"`
	ChatName    string `json:"chat_name"`
	ChatKind    string `json:"chat_kind"`
	Time        int64  `json:"time"`
	Role        string `json:"role"`
	Variant     string `json:"variant"`
	Status      string `json:"status"`
	Filename    string `json:"filename"`
	Ext         string `json:"ext"`
	Size        int64  `json:"size"`
	RelPath     string `json:"rel_path"`
	MessageText string `json:"message_text"`
}

// ExportStorage is one area of the Storage screen.
type ExportStorage struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Path        string `json:"path"` // relative to the vault folder
	Bytes       int64  `json:"bytes"`
	Files       int    `json:"files"`
	Protected   bool   `json:"protected"`
	Cleanable   bool   `json:"cleanable"`
	Safe        bool   `json:"safe"` // X cleans it
	AutoCleaned bool   `json:"auto_cleaned"`
	Summary     string `json:"summary"`
	Impact      string `json:"impact"`
	Note        string `json:"note,omitempty"` // said after cleaning it
}

// ExportTourStop is one stop of the guided tour.
type ExportTourStop struct {
	Screen int    `json:"screen"` // 1-7
	Title  string `json:"title"`
	Body   string `json:"body"`
	Source int64  `json:"source,omitempty"` // stop 1: the account Curate shows
	Chat   string `json:"chat,omitempty"`   // stop 2: the chat it opens (an ExportChat.Key)
	Query  string `json:"query,omitempty"`  // stop 5: the search it fills in
}

// Export builds both demo vaults under a temporary folder and returns the
// bundle, removing the folder.
func Export(ctx context.Context) (*ExportBundle, error) {
	tmp, err := os.MkdirTemp("", "chatvault-demo-export-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	b := &ExportBundle{
		Version: BundleVersion,
		Note:    "chatvault web demo data: made-up messages, generated by `go run ./cmd/demo-export -o web-demo/data.json`; do not edit by hand",
	}
	for _, lang := range []string{"en", "zh"} {
		loc, err := exportLang(ctx, filepath.Join(tmp, lang), lang)
		if err != nil {
			return nil, fmt.Errorf("demo export %s: %w", lang, err)
		}
		if lang == "en" {
			b.En = loc
		} else {
			b.Zh = loc
		}
	}
	return b, nil
}

// ExportJSON is Export encoded as data.json: compact, with a final newline.
func ExportJSON(ctx context.Context) ([]byte, error) {
	b, err := Export(ctx)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(b); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// wall is a vault time as the page takes it: the wall clock in time.Local,
// read as UTC, in minutes since the Unix epoch.
func wall(ts int64) int64 {
	if ts <= 0 {
		return 0
	}
	t := time.Unix(ts, 0).In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC).Unix() / 60
}

func splitTags(s string) []string {
	out := []string{}
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func exportLang(ctx context.Context, dir, lang string) (*ExportLocale, error) {
	if _, err := Build(ctx, dir, lang); err != nil {
		return nil, err
	}
	zh := lang == "zh"
	storage, err := measureStorage(dir, zh)
	if err != nil {
		return nil, err
	}
	v, err := vault.OpenReadOnly(dir)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	out := &ExportLocale{Lang: lang, Messages: map[string][]ExportMessage{}, Storage: storage}

	srcs, err := v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(srcs, func(i, j int) bool { return srcs[i].ID < srcs[j].ID })
	stats, err := v.SourceStats(ctx)
	if err != nil {
		return nil, err
	}
	chats, err := v.Chats(ctx)
	if err != nil {
		return nil, err
	}
	prefs, err := v.Prefs(ctx)
	if err != nil {
		return nil, err
	}
	selfOf := map[int64]string{}
	for _, s := range srcs {
		selfOf[s.ID] = s.Self
		es := ExportSource{ID: s.ID, Platform: s.Platform, Account: s.Account, Self: s.Self}
		for _, st := range stats {
			if st.ID == s.ID {
				es.Chats, es.Messages = st.Chats, st.Messages
			}
		}
		es.Label = platformLabel(s.Platform, zh) + " · " + s.Account
		for i := range chats {
			if chats[i].SourceID == s.ID && wall(chats[i].Last) > es.LastTime {
				es.LastTime = wall(chats[i].Last)
			}
		}
		scope, err := v.ScopeChats(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		es.ScopeMode = vault.ScopeAll
		if len(scope) > 0 && scope[0].Mode != "" {
			es.ScopeMode = scope[0].Mode
		}
		if es.KindModes, err = v.ScopeKindModes(ctx, s.ID); err != nil {
			return nil, err
		}
		if len(es.KindModes) == 0 {
			es.KindModes = nil
		}
		if es.Backfill, err = v.PendingBackfill(ctx, s.ID); err != nil {
			return nil, err
		}
		out.Sources = append(out.Sources, es)

		names, err := v.Names(ctx, s.ID)
		if err != nil {
			return nil, err
		}
		byChat := map[string]*vault.ScopeChat{}
		for i := range scope {
			byChat[scope[i].Chat.Chat] = &scope[i]
		}
		for i := range chats {
			c := &chats[i]
			if c.SourceID != s.ID {
				continue
			}
			p := prefs[vault.PrefID{SourceID: c.SourceID, Chat: c.Chat}]
			ec := ExportChat{
				Key: fmt.Sprintf("%d:%s", c.SourceID, c.Chat), SourceID: c.SourceID, Platform: c.Platform,
				Chat: c.Chat, Name: c.Name(), ContactName: c.ContactName, Kind: c.Kind, Folder: c.Folder,
				Hidden: c.Hidden, Alias: c.Alias, Tags: splitTags(p.Tags), Note: p.Note,
				MessageCount: c.Count, InScope: true, FirstTime: wall(c.First), LastTime: wall(c.Last),
			}
			if sc := byChat[c.Chat]; sc != nil {
				ec.InScope, ec.ScopeMark, ec.Skipped = sc.InScope, sc.Mark, sc.Skipped
			}
			out.Chats = append(out.Chats, ec)
			msgs := []ExportMessage{}
			err := v.EntriesWithMedia(ctx, c.SourceID, c.Chat, 0, math.MaxInt64, func(e *vault.Entry) error {
				m := ExportMessage{ID: e.ID, Time: wall(e.Time), Sender: e.Sender, Kind: e.Kind,
					Text: e.Text, Recalled: e.Recalled}
				switch {
				case e.Sender != "" && e.Sender == s.Self:
					m.Self = true
				case e.Sender != "" && e.Sender == c.Chat:
					m.SenderName = c.Name()
				default:
					m.SenderName = names[e.Sender]
				}
				m.Quote = quoteOf(e.Data, s.Self, names)
				for _, a := range e.Attachments {
					m.Att = append(m.Att, ExportAtt{Role: a.Role, Variant: a.Variant, Status: a.Status,
						Filename: a.Filename, Ext: a.Ext, Size: a.Size})
				}
				msgs = append(msgs, m)
				return nil
			})
			if err != nil {
				return nil, err
			}
			out.Messages[ec.Key] = msgs
		}
		// Chats only in the chat list: offered by a sync, no message stored.
		// The Curate desk lists them (·); the other screens do not.
		have := map[string]bool{}
		for i := range chats {
			if chats[i].SourceID == s.ID {
				have[chats[i].Chat] = true
			}
		}
		for i := range scope {
			sc := &scope[i]
			if have[sc.Chat.Chat] || sc.Count > 0 {
				continue
			}
			p := prefs[vault.PrefID{SourceID: s.ID, Chat: sc.Chat.Chat}]
			ec := ExportChat{
				Key: fmt.Sprintf("%d:%s", s.ID, sc.Chat.Chat), SourceID: s.ID, Platform: s.Platform,
				Chat: sc.Chat.Chat, Name: sc.Name(), ContactName: sc.ContactName, Kind: sc.Kind, Folder: sc.Folder,
				Hidden: sc.Hidden, Alias: sc.Alias, Tags: splitTags(p.Tags), Note: p.Note,
				Catalog: true, Seen: sc.Seen, InScope: sc.InScope, ScopeMark: sc.Mark, Skipped: sc.Skipped,
				FirstTime: wall(sc.First), LastTime: wall(sc.Last),
			}
			out.Chats = append(out.Chats, ec)
			out.Messages[ec.Key] = []ExportMessage{}
		}
	}
	// Chats in the order the Chats screen lists them: newest first, then
	// source and chat (vault.Chats' own order, kept).

	contacts, err := v.ContactList(ctx, vault.ContactQuery{IncludeGroupMembers: true})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(contacts, func(i, j int) bool {
		a, b := contacts[i], contacts[j]
		if a.SourceID != b.SourceID {
			return a.SourceID < b.SourceID
		}
		return a.Username < b.Username
	})
	for _, c := range contacts {
		d, err := v.ContactDetail(ctx, c.SourceID, c.Username)
		if err != nil {
			return nil, err
		}
		former, err := v.FormerNames(ctx, c.SourceID, c.Username)
		if err != nil {
			return nil, err
		}
		ec := ExportContact{
			SourceID: c.SourceID, Username: c.Username, Kind: c.Kind, GroupOnly: c.GroupOnly, Name: c.Name,
			UpstreamName: c.UpstreamName, Remark: c.Remark, Nickname: c.Nickname, PlatformID: c.PlatformID,
			Alias: c.Alias, Folder: c.Folder, Tags: c.Tags, Note: c.Note, Hidden: c.Hidden,
			Reviewed: c.ReviewedAt > 0, Drifted: c.Drifted, Collides: c.Collides,
			DirectMessages: c.DirectMessages, GroupMessages: c.GroupMessages,
			First: wall(c.First), Last: wall(c.Last),
			FormerNames: former, SharedGroups: []ExportGroup{}, Recent: []ExportRecent{},
		}
		if ec.Tags == nil {
			ec.Tags = []string{}
		}
		if ec.FormerNames == nil {
			ec.FormerNames = []string{}
		}
		if d != nil {
			for _, g := range d.Groups {
				ec.SharedGroups = append(ec.SharedGroups, ExportGroup{Chat: g.Chat, Name: g.Name, Messages: g.Messages})
			}
			for _, r := range d.Recent {
				ec.Recent = append(ec.Recent, ExportRecent{Time: wall(r.Time), Chat: r.Chat, ChatName: r.ChatName, Text: r.Text})
			}
		}
		out.Contacts = append(out.Contacts, ec)
	}

	media, err := v.MediaItems(ctx, vault.MediaQuery{})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(media, func(i, j int) bool {
		if media[i].Time != media[j].Time {
			return media[i].Time > media[j].Time
		}
		return media[i].ID > media[j].ID
	})
	for _, m := range media {
		out.Media = append(out.Media, ExportMedia{
			ID: m.ID, MessageID: m.MessageID, SourceID: m.SourceID, Chat: m.Chat, ChatName: m.ChatName,
			ChatKind: m.Kind, Time: wall(m.Time), Role: m.Role, Variant: m.Variant, Status: m.Status,
			Filename: m.Filename, Ext: m.Ext, Size: m.Size, RelPath: m.RelPath, MessageText: m.Text,
		})
	}

	out.Tour = tourStops(out, zh)
	return out, nil
}

// quoteOf is the quoted message in a parsed message's data ("refer"), as
// both platform parsers record it; nil if there is none.
func quoteOf(data json.RawMessage, self string, names map[string]string) *ExportQuote {
	if len(data) == 0 {
		return nil
	}
	var d struct {
		Refer *struct {
			Name   string `json:"name"`
			Sender string `json:"sender"`
			Text   string `json:"text"`
		} `json:"refer"`
	}
	if json.Unmarshal(data, &d) != nil || d.Refer == nil {
		return nil
	}
	q := &ExportQuote{Text: d.Refer.Text}
	switch r := d.Refer; {
	case r.Sender != "" && r.Sender == self:
		q.Self = true
	case names[r.Sender] != "":
		q.Who = names[r.Sender]
	default:
		q.Who = r.Name
	}
	return q
}

func platformLabel(platform string, zh bool) string {
	switch platform {
	case "wechat":
		if zh {
			return "微信"
		}
		return "WeChat"
	case "qq":
		return "QQ"
	}
	return platform
}

// tourStops are the TUI's tour (internal/tui/tui_tour.go) in demo mode, in
// the bundle's language.
func tourStops(l *ExportLocale, zh bool) []ExportTourStop {
	t := func(en, cn string) string {
		if zh {
			return cn
		}
		return en
	}
	var wx int64
	for _, s := range l.Sources {
		if s.Platform == "wechat" {
			wx = s.ID
		}
	}
	return []ExportTourStop{
		{Screen: 1, Source: wx,
			Title: t("Curate: what sync stores, the TUI shows and MCP reads", "策展台：同步保存、TUI 显示、MCP 读取什么"),
			Body: t("The old office group is in the cold archive: sync no longer stores it, the TUI and MCP leave it out, and its history stays. x archives, i includes, space picks several, E exports.",
				"“旧公司闲聊”群在冷归档里：同步不再保存它，TUI 和 MCP 也不显示它，历史记录仍保留。x 归档，i 纳入，空格 多选，E 导出。")},
		{Screen: 2, Chat: fmt.Sprintf("%d:%s", wx, ChatLinXia),
			Title: t("Chats: every account in one list", "会话：所有账号，一个列表"),
			Body: t("Lin Xia's chat is open: she recalled a message, and the vault kept it (marked recalled). There is a quote, a file and a missing one too. / filters, enter reads, A switches account.",
				"已打开林夏的会话：她撤回了一条消息，存档库仍保留着（标记为已撤回）。还有一条引用、一个文件和一个缺失的文件。/ 筛选，enter 阅读，A 切换账号。")},
		{Screen: 3,
			Title: t("Contacts: people and groups, with their earlier names", "联系人：人和群，以及他们曾用的名字"),
			Body: t("Lin Xia shows her earlier names (Xia, then Summer). She is also on QQ: the note says it is the same person. Add aliases, tags and notes here; space picks, i and x curate their chats, V shows the cold archive.",
				"林夏显示了她曾用的名字（先是小夏，后来是夏天）。她也在 QQ 上：备注里写明是同一个人。可以在这里添加备注名、标签和备注；空格 选择，i 和 x 策展所选联系人的会话，V 显示冷归档。")},
		{Screen: 4,
			Title: t("Media: every file, image and voice note", "媒体：所有文件、图片和语音"),
			Body: t("One file is missing and one HD image is pending: their rows say so. enter opens a stored file; in your own vault M looks for missing ones again.",
				"有一个文件缺失、一张高清图片待解码：对应的行会标明。enter 打开已保存的文件；在你自己的存档库里，M 会重新查找缺失的文件。")},
		{Screen: 5, Query: t("checklist", "清单"),
			Title: t("Search: words across every chat", "搜索：在所有会话里找文字"),
			Body: t("The search below found the checklist on both WeChat and QQ. / types a new search; enter jumps to the message.",
				"下面的搜索在微信和 QQ 上都找到了装备清单。/ 输入新的搜索；enter 跳到该消息。")},
		{Screen: 6,
			Title: t("Sources: apps and accounts", "来源：应用和账号"),
			Body: t("In the demo these accounts are made up. In your own vault this screen checks WeChat and QQ, sets accounts up (K) and syncs them (s).",
				"演示中的账号都是虚构的。在你自己的存档库里，这里会检查微信和 QQ、设置账号（K）并同步（s）。")},
		{Screen: 7,
			Title: t("Storage: disk use and cleanup", "存储：磁盘占用与清理"),
			Body: t("The demo left a cache and sync leftovers: X cleans the safe ones, try it. Messages and media are never cleaned.",
				"演示里留有缓存和同步残留：按 X 清理可安全删除的部分，试试看。消息和媒体永远不会被清理。")},
	}
}

// measureStorage is the Storage screen's five vault areas
// (internal/tui/storage.go), measured in the freshly built, closed vault.
func measureStorage(dir string, zh bool) ([]ExportStorage, error) {
	t := func(en, cn string) string {
		if zh {
			return cn
		}
		return en
	}
	var dbBytes int64
	dbFiles := 0
	for _, f := range []string{"vault.sqlite", "vault.sqlite-wal", "vault.sqlite-shm"} {
		st, err := os.Lstat(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		if st.Mode().IsRegular() {
			dbBytes += st.Size()
			dbFiles++
		}
	}
	mediaB, mediaN, err := walkSize(filepath.Join(dir, "media"))
	if err != nil {
		return nil, err
	}
	cacheB, cacheN, err := walkSize(filepath.Join(dir, "cache"))
	if err != nil {
		return nil, err
	}
	snapB, snapN, err := globSize(filepath.Join(dir, "sources", "*", "*", "snapshot"))
	if err != nil {
		return nil, err
	}
	plainB, plainN, err := globSize(filepath.Join(dir, "sources", "*", "*", "plain"))
	if err != nil {
		return nil, err
	}
	return []ExportStorage{
		{ID: "core:db", Label: t("Vault database", "存档数据库"), Path: "vault.sqlite",
			Bytes: dbBytes, Files: dbFiles, Protected: true,
			Summary: t("Append-only plaintext SQLite vault holding all messages, contacts, search index, and settings.", "只增不删的明文 SQLite 存档库，保存所有消息、联系人、搜索索引和设置。"),
			Impact:  t("Protected core data. Never deleted by storage cleanup.", "受保护的核心数据。存储清理永远不会删除它。")},
		{ID: "core:media", Label: t("Archived media", "已存档的媒体"), Path: "media/",
			Bytes: mediaB, Files: mediaN, Protected: true,
			Summary: t("Content-addressed original images, videos, files, and voice notes archived from chats.", "按内容寻址保存的原始图片、视频、文件和语音，来自各个会话。"),
			Impact:  t("Protected archive data. Never deleted by storage cleanup.", "受保护的存档数据。存储清理永远不会删除它。")},
		{ID: "cache:preview", Label: t("Preview & voice cache", "预览与语音缓存"), Path: "cache/",
			Bytes: cacheB, Files: cacheN, Cleanable: true, Safe: true,
			Summary: t("Derived playable voice copies and preview files generated on demand.", "按需生成的可播放语音副本和预览文件。"),
			Impact:  t("Safe to clean: removes unused files while preserving voice copies linked by relative-mode export targets; regenerated automatically when needed.", "可安全清理：删除未使用的文件，同时保留相对路径模式导出目标所引用的语音副本；需要时会自动重新生成。")},
		{ID: "working:snapshots", Label: t("Sync snapshots", "同步快照"), Path: "sources/*/*/snapshot",
			Bytes: snapB, Files: snapN, Cleanable: true, Safe: true, AutoCleaned: true,
			Summary: t("Temporary file snapshots taken during sync so messaging apps can stay open.", "同步时拍下的临时文件快照，让聊天应用可以保持打开。"),
			Impact:  t("Auto-cleaned after each sync. Deleting any leftover files from older runs is completely safe with zero impact on future syncs.", "每次同步后自动清理。删除早先运行遗留的文件完全安全，不影响以后的同步。")},
		{ID: "working:plain", Label: t("Sync working copies", "同步工作副本"), Path: "sources/*/*/plain",
			Bytes: plainB, Files: plainN, Cleanable: true,
			Summary: t("Per-account working copies kept to speed up incremental sync and media rescan.", "按账号保留的工作副本，用于加快增量同步和媒体重扫。"),
			Impact:  t("Safe to delete (never touches vault.sqlite, media/, or saved account access). The next sync rebuilds them on demand.", "可以删除（不会动 vault.sqlite、media/ 或已保存的账号访问权限）。下次同步会按需重建。"),
			Note:    t("rebuilt automatically on the next sync", "下次同步时自动重建")},
	}, nil
}

// walkSize is the bytes and count of the regular files under dir; a missing
// dir is empty, and links are not followed.
func walkSize(dir string) (bytes int64, files int, err error) {
	if _, err := os.Lstat(dir); err != nil {
		return 0, 0, nil
	}
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			bytes += info.Size()
			files++
		}
		return nil
	})
	return bytes, files, err
}

// globSize is walkSize summed over the directories pattern matches.
func globSize(pattern string) (bytes int64, files int, err error) {
	dirs, err := filepath.Glob(pattern)
	if err != nil {
		return 0, 0, err
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		b, n, err := walkSize(d)
		if err != nil {
			return 0, 0, err
		}
		bytes += b
		files += n
	}
	return bytes, files, nil
}
