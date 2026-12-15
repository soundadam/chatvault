package vault

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Full-text search. messages_fts is a contentless FTS5 table with the
// trigram tokenizer: one row per parsed message (rowid = messages.id)
// holding its readable text and its attachments' filenames. Trigrams find
// any substring of three or more characters; a shorter term (发票, 合同, a
// two-letter code) has no trigram, so it is matched with LIKE instead.

// minTrigram is the shortest term the index can find.
const minTrigram = 3

// searchBatch is how many parsed rows one backfill transaction indexes; a
// variable for tests.
var searchBatch = 2000

// ftsUpsert (re)writes the index rows of the parsed messages its WHERE
// clause, appended by the caller, picks.
const ftsUpsert = `INSERT OR REPLACE INTO messages_fts (rowid, text, files)
	SELECT p.message_id, coalesce(p.text, ''),
	       coalesce((SELECT group_concat(a.filename, ' ') FROM attachments a
	                 WHERE a.message_id = p.message_id AND coalesce(a.filename, '') != ''), '')
	FROM parsed p WHERE `

// execer is a *sql.Tx or *sql.DB.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// indexMessage brings the search index row of one message up to date with
// parsed and attachments; a message not parsed yet is left out (Reparse
// indexes it).
func indexMessage(ctx context.Context, x execer, id int64) error {
	_, err := x.ExecContext(ctx, ftsUpsert+"p.message_id = ?", id)
	return err
}

// SearchIndexComplete reports whether every parsed message is in the search
// index. Until it is, Search scans the messages instead.
func (v *Vault) SearchIndexComplete(ctx context.Context) (bool, error) {
	var complete bool
	err := v.DB.QueryRowContext(ctx, "SELECT complete FROM search_state WHERE id = 1").Scan(&complete)
	return complete, err
}

// EnsureSearchIndex indexes the parsed messages an older vault had before
// the search index existed, a batch per transaction, so it can be stopped
// (through ctx) and resumed, and other writers get their turn in between.
// It returns how many it indexed; on a vault whose index is complete it
// does nothing. Messages parsed since are indexed by Reparse.
func (v *Vault) EnsureSearchIndex(ctx context.Context, progress func(done, total int)) (int, error) {
	var upto int64
	var complete bool
	state := func() error {
		return v.DB.QueryRowContext(ctx, "SELECT upto, complete FROM search_state WHERE id = 1").Scan(&upto, &complete)
	}
	if err := state(); err != nil || complete {
		return 0, err
	}
	var total int
	if err := v.DB.QueryRowContext(ctx, "SELECT count(*) FROM parsed WHERE message_id > ?", upto).Scan(&total); err != nil {
		return 0, err
	}
	done := 0
	for {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		var next sql.NullInt64
		var n int
		if err := v.DB.QueryRowContext(ctx, `SELECT max(message_id), count(*) FROM (
			SELECT message_id FROM parsed WHERE message_id > ? ORDER BY message_id LIMIT ?)`,
			upto, searchBatch).Scan(&next, &n); err != nil {
			return done, err
		}
		tx, err := v.DB.BeginTx(ctx, nil)
		if err != nil {
			return done, err
		}
		// The state's update comes first, so the transaction takes the
		// write lock before it reads, and claims the batch: another
		// process filling the index too finds upto moved and re-reads it.
		var res sql.Result
		if n == 0 {
			res, err = tx.ExecContext(ctx, "UPDATE search_state SET complete = 1 WHERE id = 1 AND upto = ? AND complete = 0", upto)
		} else {
			res, err = tx.ExecContext(ctx, "UPDATE search_state SET upto = ? WHERE id = 1 AND upto = ? AND complete = 0", next.Int64, upto)
		}
		if err != nil {
			tx.Rollback()
			return done, err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			tx.Rollback()
			if err := state(); err != nil || complete {
				return done, err
			}
			continue
		}
		if n > 0 {
			if _, err := tx.ExecContext(ctx, ftsUpsert+"p.message_id > ? AND p.message_id <= ?", upto, next.Int64); err != nil {
				tx.Rollback()
				return done, err
			}
		}
		if err := tx.Commit(); err != nil {
			return done, err
		}
		if n == 0 {
			return done, nil
		}
		done += n
		upto = next.Int64
		if progress != nil {
			progress(done, max(total, done))
		}
	}
}

// SearchQuery picks messages. Every field is optional, but a search needs
// a Query, a Role or HasMedia.
type SearchQuery struct {
	Query         string   // space-separated terms, all of which must occur
	SourceID      int64    // one source; 0: all
	Platform      string   // one platform ("wechat", "qq"); "": all
	Account       string   // one source by its account; "": all
	Chat          string   // one chat by username
	ChatKinds     []string // direct, group, official, openim, other
	MsgKinds      []string // text, file, link, quote, image, voice, video, ...
	Sender        string   // username, alias or contact name ("me": the account's own)
	Role          string   // has an attachment of this role: image, video, file, voice
	HasMedia      bool     // has a stored attachment
	Since, Until  int64    // unix seconds: Since <= time < Until; 0: open
	IncludeHidden bool     // also search hidden chats
	InScopeOnly   bool     // only chats in scope (the active curated set)
	Limit, Offset int      // Limit 0: 50
}

// SearchHit is one message a search found.
type SearchHit struct {
	MessageID           int64    `json:"id"`
	SourceID            int64    `json:"source_id"`
	Platform            string   `json:"platform"`
	Account             string   `json:"account"`
	Chat                string   `json:"chat"`
	ChatName            string   `json:"chat_name"`
	ChatKind            string   `json:"chat_kind"`
	Time                int64    `json:"ts"`
	Sender              string   `json:"sender,omitempty"`
	SenderName          string   `json:"sender_name,omitempty"`
	Self                bool     `json:"self,omitempty"` // sent by the account itself
	MsgKind             string   `json:"kind"`
	Text                string   `json:"text"`
	Snippet             string   `json:"snippet"`
	AttachmentFilenames []string `json:"attachment_filenames,omitempty"`
	AttachmentRoles     []string `json:"attachment_roles,omitempty"`
	Hidden              bool     `json:"hidden,omitempty"` // the chat is hidden
}

// ErrEmptySearch is a search with neither terms nor a filter that narrows
// it down enough to list.
var ErrEmptySearch = errors.New("search: give some text to look for, or a media filter")

// SearchTerms splits a query into its terms.
func SearchTerms(q string) []string { return strings.Fields(q) }

// Search finds messages matching q, newest first. Each term must occur in
// the message's text or one of its attachments' filenames, ignoring case.
func (v *Vault) Search(ctx context.Context, q SearchQuery) ([]SearchHit, error) {
	terms := SearchTerms(q.Query)
	if len(terms) == 0 && q.Role == "" && !q.HasMedia {
		return nil, ErrEmptySearch
	}
	indexed, err := v.SearchIndexComplete(ctx)
	if err != nil {
		return nil, err
	}
	from := "messages m"
	var where []string
	var args []any
	var long []string
	for _, t := range terms {
		if indexed && utf8.RuneCountInString(t) >= minTrigram {
			long = append(long, t)
			continue
		}
		pat := "%" + likeEscape(t) + "%"
		where = append(where, `(pa.text LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM attachments af
			WHERE af.message_id = m.id AND af.filename LIKE ? ESCAPE '\'))`)
		args = append(args, pat, pat)
	}
	if len(long) > 0 {
		// Drive the query from the index: CROSS JOIN keeps messages_fts
		// the outer loop.
		from = "messages_fts CROSS JOIN messages m ON m.id = messages_fts.rowid"
		where = append([]string{"messages_fts MATCH ?"}, where...)
		args = append([]any{ftsQuery(long)}, args...)
	}
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if q.SourceID != 0 {
		add("m.source_id = ?", q.SourceID)
	}
	if q.Platform != "" {
		add("s.platform = ?", q.Platform)
	}
	if q.Account != "" {
		add("s.account = ?", q.Account)
	}
	if q.Chat != "" {
		add("m.chat = ?", q.Chat)
	}
	if len(q.ChatKinds) > 0 {
		add("coalesce(c.kind, '') IN ("+marks(len(q.ChatKinds))+")", anys(q.ChatKinds)...)
	}
	if len(q.MsgKinds) > 0 {
		add("coalesce(pa.kind, 'pending') IN ("+marks(len(q.MsgKinds))+")", anys(q.MsgKinds)...)
	}
	if q.Sender != "" {
		add(`(coalesce(m.sender, pa.sender, '') = ?
			OR lower(coalesce(nullif(sp.alias, ''), nullif(sct.name, ''), '')) = lower(?)
			OR (lower(?) IN ('me', '我') AND s.self != '' AND coalesce(m.sender, pa.sender, '') = s.self))`,
			q.Sender, q.Sender, q.Sender)
	}
	if q.Role != "" {
		add("EXISTS (SELECT 1 FROM attachments ar WHERE ar.message_id = m.id AND ar.role = ?)", q.Role)
	}
	if q.HasMedia {
		add("EXISTS (SELECT 1 FROM attachments ah WHERE ah.message_id = m.id AND ah.status = ?)", MediaStored)
	}
	if q.Since != 0 {
		add("m.time >= ?", q.Since)
	}
	if q.Until != 0 {
		add("m.time < ?", q.Until)
	}
	if !q.IncludeHidden {
		add("coalesce(p.hidden, 0) = 0")
	}
	if q.InScopeOnly {
		add(notOutOfScopeSQL("m.source_id", "m.chat"))
	}
	if q.Limit <= 0 {
		q.Limit = 50
	}
	args = append(args, q.Limit, max(0, q.Offset))
	rows, err := v.DB.QueryContext(ctx, `
		SELECT m.id, m.source_id, s.platform, s.account, coalesce(s.self, ''), m.chat,
		       coalesce(nullif(p.alias, ''), nullif(ct.name, ''), m.chat), coalesce(c.kind, ''),
		       m.time, coalesce(m.sender, pa.sender, ''),
		       coalesce(nullif(sp.alias, ''), nullif(sct.name, ''), ''),
		       coalesce(pa.kind, 'pending'), coalesce(pa.text, ''), coalesce(p.hidden, 0)
		FROM `+from+`
		JOIN sources s ON s.id = m.source_id
		LEFT JOIN parsed pa ON pa.message_id = m.id
		LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
		LEFT JOIN contacts ct ON ct.source_id = m.source_id AND ct.username = m.chat
		LEFT JOIN chat_prefs p ON p.source_id = m.source_id AND p.chat = m.chat
		LEFT JOIN contacts sct ON sct.source_id = m.source_id AND sct.username = coalesce(m.sender, pa.sender)
		LEFT JOIN chat_prefs sp ON sp.source_id = m.source_id AND sp.chat = coalesce(m.sender, pa.sender)
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY m.time DESC, m.id DESC
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []SearchHit
	at := map[int64]int{}
	for rows.Next() {
		var h SearchHit
		var self string
		if err := rows.Scan(&h.MessageID, &h.SourceID, &h.Platform, &h.Account, &self, &h.Chat, &h.ChatName, &h.ChatKind,
			&h.Time, &h.Sender, &h.SenderName, &h.MsgKind, &h.Text, &h.Hidden); err != nil {
			return nil, err
		}
		if h.ChatKind == "" {
			h.ChatKind = ChatKindFor(h.Platform, h.Chat)
		}
		h.Self = self != "" && h.Sender == self
		at[h.MessageID] = len(hits)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(hits) > 0 {
		ids := make([]any, len(hits))
		for i, h := range hits {
			ids[i] = h.MessageID
		}
		arows, err := v.DB.QueryContext(ctx, `SELECT message_id, role, coalesce(filename, '')
			FROM attachments WHERE message_id IN (`+marks(len(ids))+`) ORDER BY id`, ids...)
		if err != nil {
			return nil, err
		}
		defer arows.Close()
		for arows.Next() {
			var id int64
			var role, name string
			if err := arows.Scan(&id, &role, &name); err != nil {
				return nil, err
			}
			h := &hits[at[id]]
			h.AttachmentRoles = append(h.AttachmentRoles, role)
			if name != "" {
				h.AttachmentFilenames = append(h.AttachmentFilenames, name)
			}
		}
		if err := arows.Err(); err != nil {
			return nil, err
		}
	}
	for i := range hits {
		// The text around the first match; a match in a filename is in
		// AttachmentFilenames.
		hits[i].Snippet = SearchSnippet(hits[i].Text, terms, 80)
	}
	return hits, nil
}

// ftsQuery is an FTS5 query asking for every term as a literal string.
func ftsQuery(terms []string) string {
	q := make([]string, len(terms))
	for i, t := range terms {
		q[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(q, " AND ")
}

// likeEscape escapes LIKE's wildcards for ESCAPE '\'.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// MatchSpans are the byte ranges [start, end) of s where any of terms
// occurs, ignoring case, in order and not overlapping.
func MatchSpans(s string, terms []string) [][2]int {
	if s == "" || len(terms) == 0 {
		return nil
	}
	rs := []rune(s)
	low := make([]rune, len(rs))
	off := make([]int, len(rs)+1) // byte offset of each rune
	b := 0
	for i, r := range rs {
		low[i], off[i] = unicode.ToLower(r), b
		b += utf8.RuneLen(r)
	}
	off[len(rs)] = len(s)
	var pats [][]rune
	for _, t := range terms {
		if t == "" {
			continue
		}
		p := []rune(strings.ToLower(t))
		pats = append(pats, p)
	}
	var out [][2]int
	for i := 0; i < len(low); {
		best := 0
		for _, p := range pats {
			if len(p) > best && i+len(p) <= len(low) && runesEqual(low[i:i+len(p)], p) {
				best = len(p)
			}
		}
		if best == 0 {
			i++
			continue
		}
		out = append(out, [2]int{off[i], off[i+best]})
		i += best
	}
	return out
}

func runesEqual(a, b []rune) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SearchSnippet is one line of text of about width characters around the first
// place a term occurs; with no match, its beginning.
func SearchSnippet(text string, terms []string, width int) string {
	s := strings.Join(strings.Fields(text), " ")
	rs := []rune(s)
	if len(rs) <= width {
		return s
	}
	start := 0
	if sp := MatchSpans(s, terms); len(sp) > 0 {
		at := utf8.RuneCountInString(s[:sp[0][0]])
		start = max(0, at-width/4)
	}
	end := min(len(rs), start+width)
	start = max(0, end-width)
	out := string(rs[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(rs) {
		out += "…"
	}
	return out
}
