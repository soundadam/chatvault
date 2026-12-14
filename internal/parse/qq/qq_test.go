package qq

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/soundadam/chatvault/internal/parse"
)

// Minimal protobuf encoder for building synthetic message bodies.

func pv(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func vf(num int, v uint64) []byte { return pv(pv(nil, uint64(num)<<3), v) }

func bf(num int, b []byte) []byte {
	out := pv(nil, uint64(num)<<3|2)
	out = pv(out, uint64(len(b)))
	return append(out, b...)
}

func sf(num int, s string) []byte { return bf(num, []byte(s)) }

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func el(typ int, parts ...[]byte) []byte {
	return bf(fElement, cat(append([][]byte{vf(fElemID, 7000000000000000001), vf(fElemType, uint64(typ))}, parts...)...))
}

func body(elems ...[]byte) []byte { return cat(elems...) }

func text(s string) []byte { return el(elemText, sf(fText, s)) }

func data(t *testing.T, r parse.Result) map[string]any {
	t.Helper()
	b, err := json.Marshal(r.Data)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func TestRegistered(t *testing.T) {
	p := parse.For("qq")
	if _, ok := p.(Parser); !ok || p.Version() != 1 || parse.PlatformVersion("qq") != 1 {
		t.Fatalf("parse.For(qq) = %T v%d", p, p.Version())
	}
}

func TestParseElements(t *testing.T) {
	md5 := []byte{0xde, 0xad, 0xbe, 0xef, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	cases := []struct {
		name     string
		typ, sub int64
		raw      []byte
		kind     string
		text     string
		check    func(t *testing.T, d map[string]any)
	}{
		{name: "text", typ: 2, raw: body(text("你好，世界")), kind: "text", text: "你好，世界"},
		{name: "mention", typ: 2, raw: body(
			el(elemText, sf(fText, "@小明"), vf(fAtType, 2), sf(fAtNTUID, "u_abcdefghijk")),
			text(" 晚上吃饭吗"),
		), kind: "text", text: "@小明 晚上吃饭吗", check: func(t *testing.T, d map[string]any) {
			ms := d["mentions"].([]any)
			m := ms[0].(map[string]any)
			if m["name"] != "小明" || m["uid"] != "u_abcdefghijk" {
				t.Fatalf("mention = %v", m)
			}
		}},
		{name: "at all", typ: 2, raw: body(el(elemText, vf(fAtType, 1)), text(" 开会")), kind: "text", text: "@全体成员 开会",
			check: func(t *testing.T, d map[string]any) {
				if m := d["mentions"].([]any)[0].(map[string]any); m["all"] != true {
					t.Fatalf("mention = %v", m)
				}
			}},
		{name: "image", typ: 2, raw: body(el(elemPic, sf(fMediaName, "a.jpg"), vf(fMediaSize, 1234), bf(fMediaMD5, md5),
			vf(fMediaWidth, 640), vf(fMediaHeight, 480))), kind: "image", text: "[图片]",
			check: func(t *testing.T, d map[string]any) {
				if d["md5"] != "deadbeef000102030405060708090a0b" || d["size"] != 1234.0 || d["width"] != 640.0 || d["name"] != "a.jpg" {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "two images", typ: 2, raw: body(el(elemPic, sf(fMediaName, "a.jpg")), el(elemPic, sf(fMediaName, "b.png"))),
			kind: "image", text: "[图片] [图片]", check: func(t *testing.T, d map[string]any) {
				if d["count"] != 2.0 || len(d["elements"].([]any)) != 2 {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "file", typ: 3, raw: body(el(elemFile, sf(fMediaName, "季度报告.PDF"), vf(fMediaSize, 99999),
			sf(fMediaMD5, "0123456789ABCDEF0123456789ABCDEF"))), kind: "file", text: "[文件] 季度报告.PDF",
			check: func(t *testing.T, d map[string]any) {
				if d["title"] != "季度报告.PDF" || d["ext"] != "pdf" || d["size"] != 99999.0 || d["md5"] != "0123456789abcdef0123456789abcdef" {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "voice", typ: 6, raw: body(el(elemPtt, sf(fMediaName, "v.amr"), vf(fPttDuration, 12))), kind: "voice", text: "[语音 12s]",
			check: func(t *testing.T, d map[string]any) {
				if d["seconds"] != 12.0 || d["ms"] != 12000.0 {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "video", typ: 7, raw: body(el(elemVideo, sf(fMediaName, "v.mp4"), vf(fMediaSize, 5<<20), bf(fVideoThumb, md5))),
			kind: "video", text: "[视频]", check: func(t *testing.T, d map[string]any) {
				if d["name"] != "v.mp4" || d["thumb_md5"] == nil {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "lone face is a sticker", typ: 2, raw: body(el(elemFace, vf(fFaceIndex, 14), sf(fFaceText, "/微笑"))),
			kind: "sticker", text: "[微笑]"},
		{name: "faces inline in text", typ: 2, raw: body(text("哈哈"), el(elemFace, vf(fFaceIndex, 14), sf(fFaceText, "/微笑")),
			el(elemFace, vf(fFaceIndex, 0))), kind: "text", text: "哈哈[微笑][表情]"},
		{name: "market face", typ: 17, raw: body(el(elemMarketFace, sf(fMarketFaceName, "[开心]"))), kind: "sticker", text: "[表情] 开心"},
		{name: "market face bracket fallback", typ: 17, raw: body(el(elemMarketFace, sf(80901, "abcdef0123456789abcdef"), sf(80902, "[比心]"))),
			kind: "sticker", text: "[表情] 比心"},
		{name: "quote", typ: 9, raw: body(
			el(elemReply, vf(fReplySeq, 321), sf(fReplySender, "u_quoted"), vf(fReplyTime, 1700000000),
				bf(fReplySource, cat(vf(fElemID, 1), vf(fElemType, elemText), sf(fText, "原来的话")))),
			text("同意"),
		), kind: "quote", text: "同意", check: func(t *testing.T, d map[string]any) {
			r := d["refer"].(map[string]any)
			if r["text"] != "原来的话" || r["seq"] != 321.0 || r["sender"] != "u_quoted" || r["time"] != 1700000000.0 {
				t.Fatalf("refer = %v", r)
			}
		}},
		{name: "quote wrapped source", typ: 9, raw: body(
			el(elemReply, vf(fReplySeq, 5), bf(fReplySource, cat(
				bf(fElement, cat(vf(fElemType, elemText), sf(fText, "a"))),
				bf(fElement, cat(vf(fElemType, elemPic))),
			))),
		), kind: "quote", text: "[引用]", check: func(t *testing.T, d map[string]any) {
			if r := d["refer"].(map[string]any); r["text"] != "a[图片]" {
				t.Fatalf("refer = %v", r)
			}
		}},
		{name: "system gray tip json", typ: 5, sub: 12, raw: body(el(elemGrayTip, bf(48214, cat(
			sf(1, `{"align":"center","items":[{"type":"qq","uid":"u_x","nm":"小红"},{"type":"nor","txt":"加入了本群"}]}`))))),
			kind: "system", text: "小红加入了本群"},
		{name: "system gray tip xml", typ: 5, sub: 8, raw: body(el(elemGrayTip, bf(48271, cat(
			sf(1, `<gtip align="center"><qq uin="u_xx" col="3" nm="老王" /><nor txt="修改了群名称"/></gtip>`), vf(2, 3))))),
			kind: "system", text: "老王修改了群名称"},
		{name: "recall gray tip", typ: 5, sub: 4, raw: body(el(elemGrayTip, bf(48214, cat(
			sf(1, "u_operatorabcdef"), sf(2, "对方撤回了一条消息"))))), kind: "recall", text: "对方撤回了一条消息"},
		{name: "recall without body", typ: 5, sub: 4, raw: nil, kind: "recall", text: "[撤回了一条消息]"},
		{name: "ark link", typ: 11, raw: body(el(elemArk, sf(fArk,
			`{"app":"com.tencent.structmsg","prompt":"[分享]Go 1.27 发布","meta":{"news":{"title":"Go 1.27 发布","desc":"新特性一览","jumpUrl":"https://go.dev/blog","tag":"Go Blog"}}}`))),
			kind: "link", text: "[链接] Go 1.27 发布", check: func(t *testing.T, d map[string]any) {
				if d["url"] != "https://go.dev/blog" || d["des"] != "新特性一览" || d["app"] != "com.tencent.structmsg" {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "ark contact card", typ: 11, raw: body(el(elemArk, sf(fArk,
			`{"app":"com.tencent.contact.lua","prompt":"推荐联系人","meta":{"contact":{"nickname":"小李","jumpUrl":"mqqapi://card"}}}`))),
			kind: "card", text: "[名片] 小李"},
		{name: "ark forward", typ: 11, raw: body(el(elemArk, sf(fArk,
			`{"app":"com.tencent.multimsg","prompt":"[聊天记录]","meta":{"detail":{"source":"群聊的聊天记录","summary":"查看3条转发消息"}}}`))),
			kind: "forward", text: "[聊天记录] 群聊的聊天记录\n查看3条转发消息"},
		{name: "multi forward xml", typ: 8, raw: body(el(elemMultiForward, sf(fForwardResID, "resid-1"), sf(fForwardXML,
			`<?xml version="1.0"?><msg brief="[聊天记录]"><item><title size="34">群聊的聊天记录</title><title size="26">张三: 你好</title><title size="26">李四: [图片]</title><summary>查看2条转发消息</summary></item></msg>`))),
			kind: "forward", text: "[聊天记录] 群聊的聊天记录\n张三: 你好\n李四: [图片]", check: func(t *testing.T, d map[string]any) {
				if d["resid"] != "resid-1" || d["summary"] != "查看2条转发消息" || d["title"] != "群聊的聊天记录" {
					t.Fatalf("data = %v", d)
				}
			}},
		{name: "mixed text and image", typ: 2, raw: body(text("看这个"), el(elemPic, sf(fMediaName, "x.jpg")), text("好看吗")),
			kind: "mixed", text: "看这个 [图片] 好看吗", check: func(t *testing.T, d map[string]any) {
				els := d["elements"].([]any)
				if len(els) != 3 || els[1].(map[string]any)["type"] != "image" || els[0].(map[string]any)["text"] != "看这个" {
					t.Fatalf("elements = %v", els)
				}
			}},
		{name: "mixed file and image", typ: 2, raw: body(el(elemPic), el(elemFile, sf(fMediaName, "a.zip"))),
			kind: "mixed", text: "[图片] [文件] a.zip"},
		{name: "element type inferred", typ: 2, raw: bf(fElement, sf(fText, "no type field")), kind: "text", text: "no type field"},
		{name: "wrapped elements", typ: 2, raw: bf(1, bf(fElement, cat(bf(fElement, cat(vf(fElemType, elemText), sf(fText, "deep")))))),
			kind: "text", text: "deep"},
		{name: "single element without 40800", typ: 2, raw: cat(vf(fElemType, elemText), sf(fText, "bare")), kind: "text", text: "bare"},
		{name: "unknown element", typ: 2, raw: body(el(99, sf(1, "something readable"))), kind: "other", text: "[元素 99]"},
		{name: "empty", typ: 2, raw: nil, kind: "other", text: "[type 2/0]"},
		{name: "garbage", typ: 2, raw: []byte{0xff, 0xff, 0xff}, kind: "other", text: "[type 2/0]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Parser{}.Parse(c.typ, c.sub, c.raw, false)
			if r.Kind != c.kind || r.Text != c.text {
				t.Fatalf("Parse = %q %q (data %v); want %q %q", r.Kind, r.Text, r.Data, c.kind, c.text)
			}
			if c.check != nil {
				c.check(t, data(t, r))
			}
		})
	}
}

func TestIsRecallRevision(t *testing.T) {
	recallTip := body(el(elemGrayTip, bf(48214, sf(2, "你撤回了一条消息"))))
	cases := []struct {
		name     string
		typ, sub int64
		raw      []byte
		want     bool
	}{
		{"gray tip recall subtype", 5, 4, nil, true},
		{"recall text in other subtype", 5, 1, recallTip, true},
		{"recall tip under another type", 2, 0, recallTip, true},
		{"other gray tip", 5, 12, body(el(elemGrayTip, sf(48214, "小红加入了本群"))), false},
		{"plain text mentioning recall", 2, 0, body(text("别撤回了")), false},
		{"edited text", 2, 0, body(text("new")), false},
		{"garbage", 5, 1, []byte{0x80}, false},
	}
	for _, c := range cases {
		if got := (Parser{}).IsRecallRevision(c.typ, c.sub, c.raw); got != c.want {
			t.Errorf("%s: IsRecallRevision = %v; want %v", c.name, got, c.want)
		}
	}
}

func TestTruncatedAndMalformed(t *testing.T) {
	full := body(
		el(elemReply, vf(fReplySeq, 1), bf(fReplySource, cat(vf(fElemType, elemText), sf(fText, "q")))),
		text("你好 world"),
		el(elemPic, bf(fMediaMD5, make([]byte, 16)), vf(fMediaSize, 1)),
		el(elemArk, sf(fArk, `{"app":"x","meta":{"a":{"title":"t"}}}`)),
		el(elemMultiForward, sf(fForwardXML, "<title>x</title>")),
		el(elemGrayTip, sf(48214, `{"items":[`)),
	)
	for i := 0; i <= len(full); i++ {
		r := Parser{}.Parse(2, 0, full[:i], true)
		if r.Kind == "" {
			t.Fatalf("prefix %d: empty kind", i)
		}
		_ = Parser{}.IsRecallRevision(5, 0, full[:i])
	}
	// Flip bytes one at a time.
	for i := range full {
		b := append([]byte(nil), full...)
		b[i] ^= 0xa5
		if r := (Parser{}).Parse(2, 0, b, false); r.Kind == "" {
			t.Fatalf("flip %d: empty kind", i)
		}
	}
	// Hostile shapes: huge lengths, deep nesting, invalid wire types, invalid UTF-8.
	deep := text("x")
	for range 200 {
		deep = bf(fElement, deep)
	}
	for _, b := range [][]byte{
		{0x82, 0xbc, 0x13, 0xff, 0xff, 0xff, 0xff, 0x0f},
		{0x0b, 0x0c},
		{0x00},
		bf(fElement, cat(vf(fElemType, elemText), bf(fText, []byte{0xff, 0xfe}))),
		deep,
		bf(fElement, vf(fElemType, 1<<40)),
	} {
		r := Parser{}.Parse(2, 0, b, false)
		if r.Kind == "" || strings.ContainsRune(r.Text, '�') {
			t.Fatalf("Parse(%x) = %+v", b, r)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(int64(2), int64(0), body(text("hi"), el(elemPic, sf(fMediaName, "a.jpg"))))
	f.Add(int64(5), int64(4), body(el(elemGrayTip, sf(1, "撤回"))))
	f.Add(int64(9), int64(0), body(el(elemReply, bf(fReplySource, sf(fText, "q"))), text("a")))
	f.Add(int64(11), int64(0), body(el(elemArk, sf(fArk, `{"app":"com.tencent.multimsg"}`))))
	f.Add(int64(8), int64(0), body(el(elemMultiForward, sf(fForwardXML, "<title>t</title>"))))
	f.Add(int64(2), int64(0), []byte{0x82, 0xbc, 0x13, 0x05})
	f.Fuzz(func(t *testing.T, typ, sub int64, raw []byte) {
		r := Parser{}.Parse(typ, sub, raw, false)
		if r.Kind == "" {
			t.Fatal("empty kind")
		}
		if _, err := json.Marshal(r.Data); err != nil {
			t.Fatal(err)
		}
		_ = Parser{}.IsRecallRevision(typ, sub, raw)
	})
}
