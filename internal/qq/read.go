package qq

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// NTQQ names its columns by number. The ones read here:
const (
	colMsgID      = "40001" // msgId: the message's server-side identity
	colMsgSeq     = "40003" // msgSeq
	colMsgType    = "40011" // msgType
	colSubMsgType = "40012" // subMsgType
	colSenderUID  = "40020" // sender uid (u_…)
	colPeerUID    = "40021" // peer uid in c2c, group code (as text) in groups
	colGroupCode  = "40027" // group code in group_msg_table
	colPeerUin    = "40030" // peer uin (QQ number)
	colSenderUin  = "40033" // sender uin
	colTime       = "40050" // msgTime, unix seconds
	colCard       = "40090" // sender's group card (群名片)
	colNick       = "40093" // sender's nickname
	colBody       = "40800" // message elements, Protobuf

	// profile_info.db
	colProfileUID    = "1000"
	colProfileUin    = "1002"
	colProfileNick   = "20002"
	colProfileRemark = "20009"

	// group_info.db
	colGroupInfoCode = "60001"
	colGroupInfoName = "60007"
)

// mergeBatch caps how many messages go to the vault in one call, so a huge
// chat is written in several transactions.
const mergeBatch = 5000

// msgTableSpec is one message table and the columns it has.
type msgTableSpec struct {
	name  string
	group bool
	cols  map[string]bool
	count int
}

// readPlainDBs reads standard SQLite files under plainDir (nt_msg.db,
// profile_info.db, group_info.db, ...) and ingests contacts and messages into
// run.
func readPlainDBs(ctx context.Context, run *vault.Run, plainDir string, progress func(source.Event)) error {
	emit := func(e source.Event) {
		if progress != nil {
			progress(e)
		}
	}
	msgPath := filepath.Join(plainDir, "nt_msg.db")
	if _, err := os.Stat(msgPath); err != nil {
		return fmt.Errorf("qq: message database: %w", err)
	}
	book := newContactBook()
	// Names are best effort: a missing or unreadable profile or group
	// database leaves chats named by number.
	book.loadProfiles(ctx, filepath.Join(plainDir, "profile_info.db"))
	book.loadGroups(ctx, filepath.Join(plainDir, "group_info.db"))
	if err := ctx.Err(); err != nil {
		return err
	}

	db, err := openPlainRO(msgPath)
	if err != nil {
		return fmt.Errorf("qq: open nt_msg.db: %w", err)
	}
	defer db.Close()
	tbls, err := plainTables(ctx, db)
	if err != nil {
		return fmt.Errorf("qq: nt_msg.db: %w", err)
	}
	var specs []*msgTableSpec
	total := 0
	for _, t := range []struct {
		name  string
		group bool
	}{{"c2c_msg_table", false}, {"group_msg_table", true}} {
		if !tbls[t.name] {
			continue
		}
		cols, err := plainColumns(ctx, db, t.name)
		if err != nil {
			return fmt.Errorf("qq: nt_msg.db %s: %w", t.name, err)
		}
		s := &msgTableSpec{name: t.name, group: t.group, cols: cols}
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM %q`, t.name)).Scan(&s.count); err != nil {
			return fmt.Errorf("qq: nt_msg.db %s: %w", t.name, err)
		}
		total += s.count
		specs = append(specs, s)
	}

	done := 0
	emit(source.Event{Stage: "merge", Item: "nt_msg.db", Done: 0, Total: total})
	for _, s := range specs {
		if err := readMsgTable(ctx, db, s, run, book, func(chat string, n int) {
			done += n
			emit(source.Event{Stage: "merge", Item: chat, Done: done, Total: total})
		}); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cs := book.contacts(); len(cs) > 0 {
		if err := run.Contacts(ctx, cs); err != nil {
			return fmt.Errorf("qq: contacts: %w", err)
		}
	}
	emit(source.Event{Stage: "merge", Item: "nt_msg.db", Done: total, Total: total})
	return nil
}

// readMsgTable reads one message table ordered by chat and hands each
// chat's messages to run in batches.
func readMsgTable(ctx context.Context, db *sql.DB, s *msgTableSpec, run *vault.Run, book *contactBook, step func(chat string, n int)) error {
	pick := func(c string) string {
		if s.cols[c] {
			return strconv.Quote(c)
		}
		return "NULL"
	}
	chatCols := []string{colPeerUin, colPeerUID}
	if s.group {
		chatCols = []string{colGroupCode, colPeerUin, colPeerUID}
	}
	var order []string
	for _, c := range chatCols {
		if s.cols[c] {
			order = append(order, strconv.Quote(c))
		}
	}
	for _, c := range []string{colTime, colMsgSeq, colMsgID} {
		if s.cols[c] {
			order = append(order, strconv.Quote(c))
		}
	}
	q := fmt.Sprintf(`SELECT %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s FROM %q`,
		pick(colMsgID), pick(colMsgSeq), pick(colMsgType), pick(colSubMsgType), pick(colSenderUin), pick(colSenderUID),
		pick(colTime), pick(colBody), pick(colCard), pick(colNick),
		pick(chatColAt(chatCols, 0)), pick(chatColAt(chatCols, 1)), pick(chatColAt(chatCols, 2)), s.name)
	if len(order) > 0 {
		q += " ORDER BY " + strings.Join(order, ", ")
	}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return fmt.Errorf("qq: nt_msg.db %s: %w", s.name, err)
	}
	defer rows.Close()

	var (
		chat    string
		batch   []vault.Message
		skipped int
	)
	flush := func() error {
		if len(batch) == 0 && skipped == 0 {
			return nil
		}
		if len(batch) > 0 && chat != "" {
			if err := run.Messages(ctx, chat, batch); err != nil {
				return fmt.Errorf("qq: %s: %w", chat, err)
			}
		}
		step(chat, len(batch)+skipped)
		batch, skipped = batch[:0], 0
		return nil
	}
	vals := make([]any, 13)
	ptrs := make([]any, len(vals))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		clear(vals)
		if err := rows.Scan(ptrs...); err != nil {
			return fmt.Errorf("qq: nt_msg.db %s: %w", s.name, err)
		}
		var c string
		if s.group {
			c = groupChatID(vals[10], vals[11], vals[12])
		} else {
			c = book.c2cChatID(vals[10], vals[11])
		}
		if c != chat || len(batch) >= mergeBatch {
			if err := flush(); err != nil {
				return err
			}
			chat = c
		}
		if c == "" {
			skipped++ // no peer: nothing to file it under
			continue
		}
		typ, sub := asInt(vals[2]), asInt(vals[3])
		m := vault.Message{
			ServerID:  asInt(vals[0]),
			SortSeq:   asInt(vals[1]),
			LocalType: typ&0xffffffff | sub<<32,
			Sender:    book.senderID(vals[4], vals[5]),
			Time:      asInt(vals[6]),
			Content:   asBytes(vals[7]),
			Origin:    "nt_msg.db",
		}
		batch = append(batch, m)
		book.seen(c, s.group, m.Sender, m.Time, asString(vals[8]), asString(vals[9]))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("qq: nt_msg.db %s: %w", s.name, err)
	}
	return flush()
}

func chatColAt(cols []string, i int) string {
	if i < len(cols) {
		return cols[i]
	}
	return ""
}

// groupChatID is "group:<group code>", from the first of the candidate
// columns that holds one.
func groupChatID(cands ...any) string {
	for _, v := range cands {
		if id := asID(v); id != "" {
			return "group:" + id
		}
	}
	return ""
}

// contactBook gathers what the plain databases say about people and groups.
type contactBook struct {
	people   map[string]*qqPerson // by uin, else uid
	uidToUin map[string]string
	groups   map[string]*qqGroup // by group code
	c2c      map[string]string   // c2c chat -> person key
}

type qqPerson struct {
	uin, uid         string
	nick, remark     string
	card             string
	nickAt, cardAt   int64
	profile, hasChat bool
}

type qqGroup struct {
	code, name string
	seen       bool
}

func newContactBook() *contactBook {
	return &contactBook{
		people:   map[string]*qqPerson{},
		uidToUin: map[string]string{},
		groups:   map[string]*qqGroup{},
		c2c:      map[string]string{},
	}
}

func (b *contactBook) person(key string) *qqPerson {
	p := b.people[key]
	if p == nil {
		p = &qqPerson{}
		if strings.HasPrefix(key, "u_") {
			p.uid = key
		} else {
			p.uin = key
		}
		b.people[key] = p
	}
	return p
}

// loadProfiles reads profile_info.db: every table with a uin and a
// nickname column (NTQQ keeps known profiles there, friends with a remark).
func (b *contactBook) loadProfiles(ctx context.Context, path string) {
	eachTableWith(ctx, path, []string{colProfileUin, colProfileNick}, func(db *sql.DB, table string, cols map[string]bool) {
		pick := func(c string) string {
			if cols[c] {
				return strconv.Quote(c)
			}
			return "NULL"
		}
		rows, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT %s, %s, %s, %s FROM %q`,
			pick(colProfileUin), pick(colProfileUID), pick(colProfileNick), pick(colProfileRemark), table))
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var uin, uid, nick, remark any
			if rows.Scan(&uin, &uid, &nick, &remark) != nil {
				return
			}
			u, id := asID(uin), asString(uid)
			if u == "" {
				continue
			}
			p := b.person(u)
			p.profile = true
			if id != "" {
				p.uid = id
				b.uidToUin[id] = u
			}
			if n := strings.TrimSpace(asString(nick)); n != "" {
				p.nick = n
			}
			if r := strings.TrimSpace(asString(remark)); r != "" {
				p.remark = r
			}
		}
	})
}

// loadGroups reads group names from group_info.db.
func (b *contactBook) loadGroups(ctx context.Context, path string) {
	eachTableWith(ctx, path, []string{colGroupInfoCode, colGroupInfoName}, func(db *sql.DB, table string, _ map[string]bool) {
		rows, err := db.QueryContext(ctx, fmt.Sprintf(`SELECT %q, %q FROM %q`, colGroupInfoCode, colGroupInfoName, table))
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var code, name any
			if rows.Scan(&code, &name) != nil {
				return
			}
			c, n := asID(code), strings.TrimSpace(asString(name))
			if c == "" || n == "" {
				continue
			}
			if g := b.groups[c]; g != nil {
				g.name = n
			} else {
				b.groups[c] = &qqGroup{code: c, name: n}
			}
		}
	})
}

// eachTableWith calls fn for every table of the database at path that has
// all of want's columns. A missing or unreadable database is skipped.
func eachTableWith(ctx context.Context, path string, want []string, fn func(db *sql.DB, table string, cols map[string]bool)) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	db, err := openPlainRO(path)
	if err != nil {
		return
	}
	defer db.Close()
	tbls, err := plainTables(ctx, db)
	if err != nil {
		return
	}
	names := make([]string, 0, len(tbls))
	for t := range tbls {
		names = append(names, t)
	}
	sort.Strings(names)
next:
	for _, t := range names {
		cols, err := plainColumns(ctx, db, t)
		if err != nil {
			continue
		}
		for _, c := range want {
			if !cols[c] {
				continue next
			}
		}
		fn(db, t, cols)
	}
}

// c2cChatID is "c2c:<peer uin>", else the uin the profiles give the peer's
// uid, else "c2c:<peer uid>".
func (b *contactBook) c2cChatID(uin, uid any) string {
	if u := asID(uin); u != "" {
		return "c2c:" + u
	}
	id := asString(uid)
	if id == "" {
		return ""
	}
	if u := b.uidToUin[id]; u != "" {
		return "c2c:" + u
	}
	return "c2c:" + id
}

// senderID is the sender's uin, else the uin its uid maps to, else the uid.
func (b *contactBook) senderID(uin, uid any) string {
	if u := asID(uin); u != "" {
		return u
	}
	id := asString(uid)
	if u := b.uidToUin[id]; u != "" {
		return u
	}
	return id
}

// seen records a message's chat and its sender's names as of that message.
func (b *contactBook) seen(chat string, group bool, sender string, t int64, card, nick string) {
	if group {
		code := strings.TrimPrefix(chat, "group:")
		if g := b.groups[code]; g != nil {
			g.seen = true
		} else {
			b.groups[code] = &qqGroup{code: code, seen: true}
		}
	} else if _, ok := b.c2c[chat]; !ok {
		peer := strings.TrimPrefix(chat, "c2c:")
		b.c2c[chat] = peer
		b.person(peer).hasChat = true
	}
	if sender == "" {
		return
	}
	card, nick = strings.TrimSpace(card), strings.TrimSpace(nick)
	if card == "" && nick == "" {
		return
	}
	p := b.person(sender)
	// A profile's nickname is the current one; messages only fill a gap.
	if nick != "" && t >= p.nickAt && (!p.profile || p.nick == "") {
		p.nick, p.nickAt = nick, t
	}
	if card != "" && group && t >= p.cardAt {
		p.card, p.cardAt = card, t
	}
}

// contacts lists everyone with a name: each person under their uin (how
// group senders are named) and, for a friend or a direct chat, under
// "c2c:<uin>" too (how the chat is named); each group under "group:<code>".
func (b *contactBook) contacts() []vault.UpstreamContact {
	var out []vault.UpstreamContact
	keys := make([]string, 0, len(b.people))
	for k := range b.people {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := b.people[k]
		raw := map[string]any{}
		for f, v := range map[string]string{"uin": p.uin, "uid": p.uid, "nick": p.nick, "remark": p.remark, "card": p.card} {
			if v != "" {
				raw[f] = v
			}
		}
		c := vault.UpstreamContact{Username: k, Remark: p.remark, Nickname: p.nick, Alias: p.card, Raw: raw}
		if c.Name() == "" {
			continue
		}
		out = append(out, c)
		if p.hasChat || p.remark != "" {
			cc := c
			cc.Username = "c2c:" + k
			cc.Alias = "" // a group card is no name for a direct chat
			if cc.Name() != "" {
				out = append(out, cc)
			}
		}
	}
	codes := make([]string, 0, len(b.groups))
	for c := range b.groups {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	for _, c := range codes {
		g := b.groups[c]
		if g.name == "" {
			continue
		}
		out = append(out, vault.UpstreamContact{
			Username: "group:" + c, Nickname: g.name,
			Raw: map[string]any{"group_code": c, "name": g.name},
		})
	}
	return out
}

func openPlainRO(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func plainTables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

func plainColumns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out[n] = true
	}
	return out, rows.Err()
}

// asInt reads an integer column that may hold an integer, a real, or a
// decimal string.
func asInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

// asString reads a text column; integers come back in decimal.
func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// asID is a uin or group code in decimal, or "" when absent or zero.
func asID(v any) string {
	s := strings.TrimSpace(asString(v))
	if s == "" || s == "0" {
		return ""
	}
	return s
}

func asBytes(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	}
	return nil
}
