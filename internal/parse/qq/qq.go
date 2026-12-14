// Package qq parses NTQQ message bodies (the Protobuf BLOB stored in column
// 40800 of nt_msg.db's message tables) into the vault's derived `parsed`
// layer. It registers itself with internal/parse as platform "qq".
//
// The wire format has no published schema. Field numbers follow the
// community's reverse-engineered NTQQ message schema: a message is a
// repeated element (40800); each element carries its id (45001) and type
// (45002) beside type-specific fields. Everything here is best effort and
// tolerant: unknown fields are ignored, and malformed or truncated bytes
// yield a partial result (or kind "other"), never a panic.
package qq

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/soundadam/chatvault/internal/parse"
)

// Version of the QQ parser's output. Bump it whenever Parse's output
// changes, so sync rebuilds `parsed` for QQ rows.
const Version = 1

func init() { parse.Register("qq", Parser{}) }

// Parser is the NTQQ platform parser.
type Parser struct{}

// Version implements parse.PlatformParser.
func (Parser) Version() int { return Version }

// NTQQ message types (column 40011) used here.
const (
	msgTypeGrayTip = 5
	// subMsgTypeRecall is the gray-tip subtype (column 40012) NTQQ writes
	// over a message row when it is recalled.
	subMsgTypeRecall = 4
)

// Element types (field 45002).
const (
	elemText         = 1
	elemPic          = 2
	elemFile         = 3
	elemPtt          = 4
	elemVideo        = 5
	elemFace         = 6
	elemReply        = 7
	elemGrayTip      = 8
	elemArk          = 10
	elemMarketFace   = 11
	elemStructLong   = 13
	elemMultiForward = 16
)

// Field numbers inside the message body.
const (
	fElement  = 40800
	fElemID   = 45001
	fElemType = 45002

	fText    = 45101
	fAtType  = 45102
	fAtUID   = 45103
	fAtNTUID = 45105

	fMediaName   = 45402
	fMediaUUID   = 45403
	fMediaSize   = 45405
	fMediaMD5    = 45406
	fMediaWidth  = 45411
	fMediaHeight = 45412
	fVideoThumb  = 45862
	fPttDuration = 45906

	fReplySeq    = 47402
	fReplySender = 47403
	fReplyTime   = 47404
	fReplySource = 47423

	fFaceIndex = 47601
	fFaceText  = 47602

	fArk = 47901

	fForwardResID = 48601
	fForwardXML   = 48602
	fForwardName  = 48603

	fMarketFaceName = 80900
)

// Parse implements parse.PlatformParser. typ and subtype are NTQQ's msgType
// (40011) and subMsgType (40012); raw is the 40800 BLOB as stored.
func (Parser) Parse(typ, subtype int64, raw []byte, _ bool) (res parse.Result) {
	defer func() {
		// The decoder is written not to panic; this is a last line of
		// defence so one odd row cannot stop a whole sync.
		if r := recover(); r != nil {
			res = parse.Result{Kind: "other", Text: fmt.Sprintf("[type %d/%d]", typ, subtype)}
		}
	}()
	return parseMessage(typ, subtype, raw)
}

// IsRecallRevision implements parse.PlatformParser: NTQQ rewrites a recalled
// message's row as a gray tip (type 5, subtype 4) whose text says it was
// recalled ("撤回").
func (Parser) IsRecallRevision(typ, subtype int64, raw []byte) (recall bool) {
	defer func() {
		if recover() != nil {
			recall = false
		}
	}()
	if typ == msgTypeGrayTip && subtype == subMsgTypeRecall {
		return true
	}
	for _, e := range elements(raw) {
		if elemTypeOf(e) == elemGrayTip && isRecallTip(grayTipText(e)) {
			return true
		}
	}
	return false
}

func isRecallTip(s string) bool { return strings.Contains(s, "撤回") }

// elements finds the message elements in raw: the repeated field 40800 at
// the top level, wrapped one or more levels deep, or raw itself being a
// single element.
func elements(raw []byte) []msg { return findElements(raw, 0) }

const maxDepth = 4

func findElements(b []byte, depth int) []msg {
	if len(b) == 0 || depth > maxDepth {
		return nil
	}
	fs, _ := fields(b)
	var out []msg
	for _, f := range fs {
		if f.num != fElement || f.wire != 2 {
			continue
		}
		sub, _ := fields(f.b)
		if len(sub) == 0 {
			continue
		}
		if isElement(sub) {
			out = append(out, sub)
			continue
		}
		// A wrapper around further elements.
		if nested := findElements(f.b, depth+1); len(nested) > 0 {
			out = append(out, nested...)
			continue
		}
		out = append(out, sub)
	}
	if len(out) > 0 {
		return out
	}
	if isElement(msg(fs)) {
		return []msg{fs}
	}
	for _, f := range fs {
		if f.wire == 2 && len(f.b) > 0 && !readable(f.b) {
			if nested := findElements(f.b, depth+1); len(nested) > 0 {
				out = append(out, nested...)
			}
		}
	}
	return out
}

// isElement reports whether m looks like a message element: it has an
// element type, or a field only elements carry.
func isElement(m msg) bool { return elemTypeOf(m) != 0 }

// elemTypeOf returns the element type, inferring it from the fields present
// when 45002 is missing.
func elemTypeOf(m msg) int {
	if f, ok := m.first(fElemType); ok && f.wire == 0 && f.v > 0 && f.v < 1<<16 {
		return int(f.v)
	}
	switch {
	case m.has(fText) || m.has(fAtType):
		return elemText
	case m.has(fReplySeq) || m.has(fReplySource):
		return elemReply
	case m.has(fFaceIndex) || m.has(fFaceText):
		return elemFace
	case m.has(fArk):
		return elemArk
	case m.has(fForwardResID) || m.has(fForwardXML):
		return elemMultiForward
	case m.has(fPttDuration):
		return elemPtt
	case m.has(fMarketFaceName):
		return elemMarketFace
	}
	return 0
}

// part is one element rendered: its text, the message kind it implies
// (empty for inline text, mentions and small faces) and its metadata.
type part struct {
	text   string
	kind   string
	inline bool
	data   map[string]any
}

func parseMessage(typ, subtype int64, raw []byte) parse.Result {
	els := elements(raw)
	if len(els) == 0 {
		if typ == msgTypeGrayTip {
			if subtype == subMsgTypeRecall {
				return parse.Result{Kind: "recall", Text: "[撤回了一条消息]"}
			}
			if t := looseText(raw); t != "" {
				return parse.Result{Kind: "system", Text: t}
			}
			return parse.Result{Kind: "system", Text: "[系统消息]"}
		}
		return other(typ, subtype, raw)
	}

	var (
		parts    []part
		mentions []map[string]any
		refer    map[string]any
		tips     []string
		recall   bool
	)
	for _, e := range els {
		et := elemTypeOf(e)
		switch et {
		case elemReply:
			refer = replyOf(e)
			continue
		case elemGrayTip:
			t := grayTipText(e)
			tips = append(tips, t)
			recall = recall || isRecallTip(t)
			continue
		case elemText:
			p := textOf(e)
			if m := mentionOf(e, p.text); m != nil {
				mentions = append(mentions, m)
			}
			parts = append(parts, p)
			continue
		}
		parts = append(parts, elementPart(et, e))
	}

	if len(tips) > 0 || (typ == msgTypeGrayTip && len(parts) == 0 && refer == nil) {
		text := strings.TrimSpace(strings.Join(nonEmpty(tips), "\n"))
		if typ == msgTypeGrayTip && subtype == subMsgTypeRecall {
			recall = true
		}
		if recall {
			if text == "" {
				text = "[撤回了一条消息]"
			}
			return parse.Result{Kind: "recall", Text: text}
		}
		if text == "" {
			text = "[系统消息]"
		}
		return parse.Result{Kind: "system", Text: text}
	}

	text := joinParts(parts)
	data := map[string]any{}
	if len(mentions) > 0 {
		data["mentions"] = mentions
	}

	if refer != nil {
		data["refer"] = refer
		if els := elementData(parts); len(els) > 0 {
			data["elements"] = els
		}
		if text == "" {
			text = "[引用]"
		}
		return parse.Result{Kind: "quote", Text: text, Data: data}
	}

	kind := kindOf(parts)
	switch kind {
	case "":
		return other(typ, subtype, raw)
	case "text":
		if faces := elementData(parts); len(faces) > 0 && hasKind(parts, "face") {
			data["elements"] = faces
		}
	case "mixed":
		data["elements"] = elementData(parts)
	default:
		// One kind of media and nothing else: its fields at the top level,
		// as WeChat's parser does, plus every element when there are more.
		var media []part
		for _, p := range parts {
			if p.kind != "" {
				media = append(media, p)
			}
		}
		for k, v := range media[0].data {
			if k != "type" {
				data[k] = v
			}
		}
		if len(media) > 1 {
			data["elements"] = elementData(parts)
			data["count"] = len(media)
		}
	}
	if len(data) == 0 {
		data = nil
	}
	return parse.Result{Kind: kind, Text: text, Data: data}
}

// kindOf decides the message kind from its parts: plain text (with
// mentions and small faces), a single kind of media alone, a lone face as a
// sticker, or "mixed".
func kindOf(parts []part) string {
	if len(parts) == 0 {
		return ""
	}
	var hasText bool
	kinds := map[string]bool{}
	faces := 0
	for _, p := range parts {
		switch {
		case p.kind == "":
			if strings.TrimSpace(p.text) != "" {
				hasText = true
			}
		case p.kind == "face":
			faces++
		default:
			kinds[p.kind] = true
		}
	}
	switch {
	case len(kinds) == 0 && faces == 1 && !hasText && len(parts) == 1:
		return "sticker"
	case len(kinds) == 0 && (hasText || faces > 0):
		return "text"
	case len(kinds) == 0:
		return ""
	case len(kinds) == 1 && !hasText && faces == 0:
		for k := range kinds {
			return k
		}
	}
	return "mixed"
}

func hasKind(parts []part, kind string) bool {
	for _, p := range parts {
		if p.kind == kind {
			return true
		}
	}
	return false
}

// joinParts makes the readable line: inline parts (text, mentions, faces)
// run together; a media placeholder is set off by a space.
func joinParts(parts []part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.text == "" {
			continue
		}
		if !p.inline && b.Len() > 0 {
			if s := b.String(); !strings.HasSuffix(s, " ") && !strings.HasSuffix(s, "\n") {
				b.WriteByte(' ')
			}
		}
		b.WriteString(p.text)
		if !p.inline {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

// elementData lists every part's metadata in order, for messages whose
// elements do not fit one kind.
func elementData(parts []part) []map[string]any {
	var out []map[string]any
	for _, p := range parts {
		d := map[string]any{}
		for k, v := range p.data {
			d[k] = v
		}
		if _, ok := d["type"]; !ok {
			if p.kind == "" {
				d["type"] = "text"
			} else {
				d["type"] = p.kind
			}
		}
		if p.kind == "" && p.text != "" {
			d["text"] = truncate(p.text, 2000)
		}
		out = append(out, d)
	}
	return out
}

func textOf(e msg) part {
	t := e.str(fText)
	at := e.uint(fAtType)
	if t == "" && at == 1 {
		t = "@全体成员"
	}
	d := map[string]any{"type": "text"}
	if at != 0 {
		d["type"] = "at"
	}
	return part{text: t, inline: true, data: d}
}

// mentionOf describes an @ element: atType 1 is everyone, 2 one member
// named by uid.
func mentionOf(e msg, text string) map[string]any {
	at := e.uint(fAtType)
	if at == 0 {
		return nil
	}
	m := compact(map[string]any{
		"name": strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "@")),
		"uid":  firstOf(e.str(fAtNTUID), e.str(fAtUID)),
	})
	if at == 1 {
		m["all"] = true
	}
	return m
}

func elementPart(et int, e msg) part {
	switch et {
	case elemPic:
		return part{text: "[图片]", kind: "image", data: compact(map[string]any{
			"type": "image", "name": e.str(fMediaName), "md5": e.hexOf(fMediaMD5), "size": int64(e.uint(fMediaSize)),
			"width": int64(e.uint(fMediaWidth)), "height": int64(e.uint(fMediaHeight)),
		})}
	case elemFile:
		name := strings.TrimSpace(e.str(fMediaName))
		return part{text: strings.TrimSpace("[文件] " + name), kind: "file", data: compact(map[string]any{
			"type": "file", "title": name, "ext": strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), "."),
			"size": int64(e.uint(fMediaSize)), "md5": e.hexOf(fMediaMD5),
		})}
	case elemPtt:
		sec := int64(e.uint(fPttDuration))
		return part{text: fmt.Sprintf("[语音 %ds]", sec), kind: "voice", data: compact(map[string]any{
			"type": "voice", "seconds": sec, "ms": sec * 1000, "name": e.str(fMediaName),
			"size": int64(e.uint(fMediaSize)), "md5": e.hexOf(fMediaMD5),
		})}
	case elemVideo:
		return part{text: "[视频]", kind: "video", data: compact(map[string]any{
			"type": "video", "name": e.str(fMediaName), "md5": e.hexOf(fMediaMD5), "size": int64(e.uint(fMediaSize)),
			"width": int64(e.uint(fMediaWidth)), "height": int64(e.uint(fMediaHeight)), "thumb_md5": e.hexOf(fVideoThumb),
		})}
	case elemFace:
		name := faceName(e.str(fFaceText))
		text := "[表情]"
		if name != "" {
			text = "[" + name + "]"
		}
		return part{text: text, kind: "face", inline: true, data: compact(map[string]any{
			"type": "face", "id": int64(e.uint(fFaceIndex)), "name": name,
		})}
	case elemMarketFace:
		name := marketFaceName(e)
		return part{text: strings.TrimSpace("[表情] " + name), kind: "sticker", data: compact(map[string]any{
			"type": "sticker", "name": name,
		})}
	case elemArk:
		return arkPart(e.str(fArk))
	case elemMultiForward, elemStructLong:
		return forwardPart(e)
	}
	d := map[string]any{"type": "other", "element_type": et}
	if t := looseText(e); t != "" {
		d["text"] = truncate(t, 500)
	}
	return part{text: fmt.Sprintf("[元素 %d]", et), kind: "other", data: d}
}

// faceName turns a face's text ("/微笑", "[微笑]") into its bare name.
func faceName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	return strings.TrimSpace(s)
}

func marketFaceName(e msg) string {
	if n := faceName(e.str(fMarketFaceName)); n != "" {
		return n
	}
	// Elsewhere in the element, a bracketed name such as "[开心]".
	for _, f := range e {
		if f.wire == 2 && readable(f.b) {
			s := strings.TrimSpace(string(f.b))
			if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") && len([]rune(s)) <= 32 {
				return faceName(s)
			}
		}
	}
	return ""
}

// replyOf describes the message a reply element quotes. NTQQ keeps the
// quoted message's seq, its sender's uid and time, and a copy of its text
// elements.
func replyOf(e msg) map[string]any {
	var texts []string
	for _, f := range e.all(fReplySource) {
		if f.wire != 2 {
			continue
		}
		src, _ := fields(f.b)
		for _, se := range expand(src) {
			t := se.str(fText)
			if t == "" {
				switch elemTypeOf(se) {
				case elemPic:
					t = "[图片]"
				case elemFace:
					t = "[表情]"
				}
			}
			texts = append(texts, t)
		}
	}
	sender := e.str(fReplySender)
	ts := int64(e.uint(fReplyTime))
	return compact(map[string]any{
		"seq":    int64(e.uint(fReplySeq)),
		"sender": sender,
		"name":   sender,
		"time":   ts,
		"text":   truncate(strings.TrimSpace(strings.Join(texts, "")), 500),
	})
}

// expand returns the elements inside m: its 40800 children when it has
// them, else m itself.
func expand(m msg) []msg {
	var out []msg
	for _, f := range m.all(fElement) {
		if f.wire == 2 {
			if sub, _ := fields(f.b); len(sub) > 0 {
				out = append(out, sub)
			}
		}
	}
	if len(out) == 0 {
		out = []msg{m}
	}
	return out
}

// grayTipText collects the readable text of a gray tip ("撤回了一条消息",
// "xx 加入了本群"). Its templates may be JSON or XML; their text and name
// attributes are read in order.
func grayTipText(e msg) string {
	var out []string
	collectText(e, 0, &out)
	return strings.Join(nonEmpty(out), " ")
}

var (
	tipAttr = regexp.MustCompile(`\b(?:nm|txt|name|text)="([^"]*)"`)
	idLike  = regexp.MustCompile(`^(?:u_[A-Za-z0-9_\-]{6,}|[A-Za-z0-9_\-+/=]{16,}|\d+)$`)
)

func collectText(m msg, depth int, out *[]string) {
	if depth > maxDepth {
		return
	}
	for _, f := range m {
		if f.wire != 2 || len(f.b) == 0 {
			continue
		}
		if readable(f.b) {
			// Bytes can be both readable text and a valid nested message
			// ("\n" is the tag of field 1): prefer the message when its
			// strings cover most of the bytes.
			if nested, ok := nestedText(f.b, depth); ok {
				*out = append(*out, nested...)
				continue
			}
			if s := tipString(string(f.b)); s != "" {
				*out = append(*out, s)
			}
			continue
		}
		if sub, _ := fields(f.b); len(sub) > 0 {
			collectText(sub, depth+1, out)
		}
	}
}

func nestedText(b []byte, depth int) ([]string, bool) {
	if depth >= maxDepth {
		return nil, false
	}
	sub, ok := fields(b)
	if !ok || len(sub) == 0 {
		return nil, false
	}
	covered := 0
	for _, f := range sub {
		if f.wire == 2 {
			covered += len(f.b)
		}
	}
	if covered*4 < len(b)*3 {
		return nil, false
	}
	var out []string
	collectText(sub, depth+1, &out)
	return out, len(nonEmpty(out)) > 0
}

// tipString extracts the readable text from one gray-tip string, dropping
// identifiers (uids, hashes, numbers).
func tipString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || idLike.MatchString(s) {
		return ""
	}
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		var v any
		if json.Unmarshal([]byte(s), &v) == nil {
			var parts []string
			jsonText(v, &parts, 0)
			return strings.Join(parts, "")
		}
	}
	if strings.HasPrefix(s, "<") {
		var parts []string
		for _, m := range tipAttr.FindAllStringSubmatch(s, -1) {
			parts = append(parts, m[1])
		}
		return strings.Join(parts, "")
	}
	return s
}

func jsonText(v any, out *[]string, depth int) {
	if depth > 16 {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range []string{"nm", "txt", "text"} {
			if s, ok := x[k].(string); ok && s != "" {
				*out = append(*out, s)
			}
		}
		for _, k := range []string{"items", "content", "data"} {
			if c, ok := x[k]; ok {
				if _, isStr := c.(string); !isStr {
					jsonText(c, out, depth+1)
				}
			}
		}
	case []any:
		for _, c := range x {
			jsonText(c, out, depth+1)
		}
	}
}

// arkPart reads an Ark (JSON) card: links, mini programs, contact cards and
// forwarded chat histories share this element.
func arkPart(s string) part {
	var a struct {
		App    string                    `json:"app"`
		Prompt string                    `json:"prompt"`
		Desc   string                    `json:"desc"`
		Meta   map[string]map[string]any `json:"meta"`
	}
	_ = json.Unmarshal([]byte(s), &a)
	var title, desc, url, tag string
	for _, m := range a.Meta {
		str := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
			return ""
		}
		title = firstOf(title, str("title", "nickname", "name"))
		desc = firstOf(desc, str("desc", "summary"))
		url = firstOf(url, str("qqdocurl", "jumpUrl", "jumpurl", "url"))
		tag = firstOf(tag, str("tag", "source"))
	}
	prompt := strings.TrimSpace(a.Prompt)
	data := compact(map[string]any{
		"type": "link", "app": a.App, "prompt": prompt, "title": title, "des": desc, "url": url, "source": tag,
	})
	label := firstOf(title, prompt, desc, a.Desc)
	switch {
	case a.App == "com.tencent.multimsg":
		data["type"] = "forward"
		return part{text: strings.TrimSpace("[聊天记录] " + firstOf(tag, title, prompt) + "\n" + desc), kind: "forward", data: data}
	case strings.Contains(a.App, "contact"):
		data["type"] = "card"
		return part{text: strings.TrimSpace("[名片] " + label), kind: "card", data: data}
	case a.App == "" && label == "":
		data["type"] = "other"
		if t := truncate(strings.TrimSpace(s), 500); t != "" {
			data["raw"] = t
		}
		return part{text: "[卡片]", kind: "link", data: data}
	}
	return part{text: strings.TrimSpace("[链接] " + label), kind: "link", data: data}
}

var (
	xmlTitle   = regexp.MustCompile(`(?s)<title[^>]*>(.*?)</title>`)
	xmlSummary = regexp.MustCompile(`(?s)<summary[^>]*>(.*?)</summary>`)
	xmlBrief   = regexp.MustCompile(`brief="([^"]*)"`)
)

// forwardPart reads a merged forward ("聊天记录"): its XML preview has a
// title line followed by the first few messages.
func forwardPart(e msg) part {
	x := e.str(fForwardXML)
	var lines []string
	for _, m := range xmlTitle.FindAllStringSubmatch(x, 8) {
		if t := strings.TrimSpace(unescape(m[1])); t != "" {
			lines = append(lines, t)
		}
	}
	var summary, brief string
	if m := xmlSummary.FindStringSubmatch(x); m != nil {
		summary = strings.TrimSpace(unescape(m[1]))
	}
	if m := xmlBrief.FindStringSubmatch(x); m != nil {
		brief = strings.TrimSpace(unescape(m[1]))
	}
	title := ""
	if len(lines) > 0 {
		title, lines = lines[0], lines[1:]
	}
	title = firstOf(title, brief, "聊天记录")
	text := "[聊天记录] " + title
	if len(lines) > 0 {
		text += "\n" + strings.Join(lines, "\n")
	}
	return part{text: text, kind: "forward", data: compact(map[string]any{
		"type": "forward", "title": title, "des": strings.Join(lines, "\n"), "summary": summary,
		"resid": e.str(fForwardResID), "filename": e.str(fForwardName),
	})}
}

var xmlEntities = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&#10;", "\n", "&amp;", "&")

func unescape(s string) string { return xmlEntities.Replace(s) }

// looseText gathers readable strings from anything protobuf-shaped.
func looseText(v any) string {
	var m msg
	switch x := v.(type) {
	case []byte:
		m, _ = fields(x)
	case msg:
		m = x
	}
	var out []string
	collectText(m, 0, &out)
	return strings.TrimSpace(strings.Join(nonEmpty(out), " "))
}

func other(typ, subtype int64, raw []byte) parse.Result {
	r := parse.Result{Kind: "other", Text: fmt.Sprintf("[type %d/%d]", typ, subtype)}
	if t := looseText(raw); t != "" {
		r.Data = map[string]any{"text": truncate(t, 500)}
	}
	return r
}

func nonEmpty(ss []string) []string {
	out := ss[:0:0]
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func firstOf(ss ...string) string {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// compact drops empty strings and zero numbers.
func compact(m map[string]any) map[string]any {
	for k, v := range m {
		switch x := v.(type) {
		case string:
			if x == "" {
				delete(m, k)
			}
		case int:
			if x == 0 {
				delete(m, k)
			}
		case int64:
			if x == 0 {
				delete(m, k)
			}
		}
	}
	return m
}
