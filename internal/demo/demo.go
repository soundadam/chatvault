// Package demo builds a small, made-up vault for trying chatvault without
// any real messaging data: one WeChat and one QQ account, six chats, about
// fifty messages, a few tiny attachments (some missing or pending), name
// history, a curated sync scope, a hidden chat, and a little cache and
// snapshot data for the storage screen to reclaim.
//
// The WeChat account is curated (vault.ScopePresetCurated): one-to-one chats
// are in, every other kind waits to be picked. One group (ChatHikers) is
// hand-picked; the old office group and the official account were not, so
// they are kept as cold archive (out of scope, history stays). Two more
// chats were only offered by the last sync and never stored: a WeChat Work
// support account (ChatSupport) and a neighbourhood group (ChatAds). So the
// per-kind funnel reads direct all in, group partly, openim and official
// none. The QQ account syncs everything.
//
// Everything is generated in Go from fixed tables and fixed timestamps: the
// same language gives the same messages, attachments and files every time.
// Nothing is read from the host, and nothing is written outside dir.
package demo

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/soundadam/chatvault/internal/parse/qq" // the QQ parser, for Reparse
	"github.com/soundadam/chatvault/internal/vault"
)

// Marker is the file every demo vault holds at its root, so a demo folder
// can be told from a real vault before anything removes it.
const Marker = ".chatvault-demo"

// The demo's accounts and chats.
const (
	WeChatAccount = "demo_wechat"
	WeChatSelf    = "wxid_demo_me"
	QQAccount     = "demo_qq"
	QQSelf        = "u_demo_me"

	ChatLinXia   = "wxid_linxia"          // a friend: recall, quote, files, a missing one
	ChatHikers   = "30001@chatroom"       // a group with a pending image, hand-picked into scope
	ChatOldOffic = "40002@chatroom"       // a group not picked: out of scope, history kept
	ChatAds      = "50003@chatroom"       // a group only seen by sync (chat_catalog), never stored
	ChatSupport  = "brand_support@openim" // a WeChat Work account only seen by sync, never stored
	ChatDigest   = "gh_demo_digest"       // an official account, hidden
	ChatQQLinXia = "c2c:u_linxia"         // the same friend on QQ: mixed, reply, recall
	ChatBookClub = "group:20003"          // a QQ group with a text file
	qqLinXia     = "u_linxia"             // her QQ uid
	wxChen       = "wxid_chenmo"          // in both groups
	wxZhou       = "wxid_zhouzhou"        //
	wxWang       = "wxid_wanglei"         // old office
	qqChen       = "u_chenmo"             // Chen Mo on QQ
	qqAnn        = "u_annie"              //
)

// Info says what Build made.
type Info struct {
	Dir      string
	Messages int
	Bytes    int64 // everything under Dir
}

// IsDemo reports whether dir is a demo vault (holds Marker).
func IsDemo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, Marker))
	return err == nil
}

// Lang reports the content language the demo vault at dir was built in ("zh"
// or "en"), defaulting to "en" if not recorded.
func Lang(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, Marker))
	if err != nil {
		return "en"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "lang="); ok && v == "zh" {
			return "zh"
		}
	}
	return "en"
}

// Build makes the demo vault in dir, which must be empty or not exist yet.
// lang is "zh" for Chinese names and messages, else English.
func Build(ctx context.Context, dir, lang string) (Info, error) {
	if ents, err := os.ReadDir(dir); err == nil && len(ents) > 0 {
		return Info{}, fmt.Errorf("%s is not empty", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Info{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Info{}, err
	}
	markerLang := "en"
	if lang == "zh" {
		markerLang = "zh"
	}
	if err := os.WriteFile(filepath.Join(dir, Marker), []byte("chatvault demo vault: made-up data, safe to delete\nlang="+markerLang+"\n"), 0o600); err != nil {
		return Info{}, err
	}
	v, err := vault.Open(dir)
	if err != nil {
		return Info{}, err
	}
	defer v.Close()
	g := &gen{ctx: ctx, v: v, zh: lang == "zh"}
	if err := g.build(); err != nil {
		return Info{}, err
	}
	// Index for search now, then compact: 1 KiB pages and no WAL keep the
	// whole folder well under 200 KB.
	if _, err := v.EnsureSearchIndex(ctx, nil); err != nil {
		return Info{}, err
	}
	if err := compact(ctx, v); err != nil {
		return Info{}, err
	}
	info := Info{Dir: v.Dir, Messages: g.count}
	err = filepath.WalkDir(v.Dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, e := d.Info(); e == nil {
				info.Bytes += fi.Size()
			}
		}
		return err
	})
	return info, err
}

// compact rewrites the database with small pages. VACUUM can change the
// page size only outside WAL mode, so it leaves WAL and comes back.
func compact(ctx context.Context, v *vault.Vault) error {
	c, err := v.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	for _, q := range []string{"PRAGMA journal_mode=DELETE", "PRAGMA page_size=1024", "VACUUM", "PRAGMA journal_mode=WAL", "PRAGMA wal_checkpoint(TRUNCATE)"} {
		if _, err := c.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

type gen struct {
	ctx   context.Context
	v     *vault.Vault
	zh    bool
	count int
	wx    vault.Source
	qq    vault.Source
}

// t picks the English or Chinese form.
func (g *gen) t(en, zh string) string {
	if g.zh {
		return zh
	}
	return en
}

// at is a fixed wall-clock moment in November 2026, in the local time zone,
// so "Morning!" is sent in the morning wherever the demo runs. Within one
// time zone every build is identical.
func at(day, hour, min int) int64 {
	return time.Date(2026, time.November, day, hour, min, 0, 0, time.Local).Unix()
}

func (g *gen) build() error {
	var err error
	if g.wx, err = g.v.EnsureSource(g.ctx, "wechat", WeChatAccount, WeChatSelf); err != nil {
		return err
	}
	if g.qq, err = g.v.EnsureSource(g.ctx, "qq", QQAccount, QQSelf); err != nil {
		return err
	}
	steps := []func() error{g.wechat, g.qqChats, g.media, g.prefs, g.files}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	_, err = g.v.Reparse(g.ctx, nil)
	return err
}

// --- WeChat ---------------------------------------------------------------

func text(id int64, ts int64, sender, s string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 1, Time: ts, Sender: sender, Content: []byte(s)}
}

func appMsg(id, ts int64, sender string, sub int64, body string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 49 | sub<<32, Time: ts, Sender: sender,
		Content: []byte("<msg><appmsg>" + body + "</appmsg></msg>")}
}

func xmlEsc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (g *gen) wxFile(id, ts int64, sender, name string) vault.Message {
	return appMsg(id, ts, sender, 6, "<title>"+xmlEsc(name)+"</title><type>6</type>")
}

func (g *gen) wxImage(id, ts int64, sender, md5 string) vault.Message {
	return vault.Message{ServerID: id, LocalType: 3, Time: ts, Sender: sender,
		Content: []byte(`<msg><img md5="` + md5 + `" length="900"/></msg>`)}
}

func (g *gen) wechat() error {
	me, lx := WeChatSelf, ChatLinXia
	route := g.t("Route.pdf", "路线.pdf")
	sent := g.t("Great, sending you the route", "太好了，我把路线发你")
	ctx := g.ctx

	// Three syncs of the account: Lin Xia's name changes between them, a
	// message is recalled in the second, and before the third the account
	// is curated (groups and the rest wait to be picked, one group is).
	contacts := func(linxia vault.UpstreamContact, book string) []vault.UpstreamContact {
		return []vault.UpstreamContact{
			linxia,
			{Username: wxChen, Nickname: g.t("Chen Mo", "陈默"), Raw: map[string]any{"nick_name": g.t("Chen Mo", "陈默")}},
			{Username: wxZhou, Nickname: g.t("Zhou Zhou", "周舟"), Raw: map[string]any{"nick_name": g.t("Zhou Zhou", "周舟")}},
			{Username: wxWang, Nickname: g.t("Wang Lei", "王磊"), Raw: map[string]any{"nick_name": g.t("Wang Lei", "王磊")}},
			{Username: ChatHikers, Nickname: book, Raw: map[string]any{"nick_name": book}},
			{Username: ChatOldOffic, Nickname: g.t("Old office banter", "旧公司闲聊"), Raw: map[string]any{"nick_name": g.t("Old office banter", "旧公司闲聊")}},
			{Username: ChatDigest, Nickname: g.t("Daily Digest", "每日资讯"), Raw: map[string]any{"nick_name": g.t("Daily Digest", "每日资讯")}},
			{Username: ChatAds, Nickname: g.t("Maple Court deals", "枫林苑团购群"), Raw: map[string]any{"nick_name": g.t("Maple Court deals", "枫林苑团购群")}},
			{Username: ChatSupport, Nickname: g.t("Trailhead Outfitters support", "山径户外客服"), Raw: map[string]any{"nick_name": g.t("Trailhead Outfitters support", "山径户外客服")}},
		}
	}
	person := func(nick, remark string) vault.UpstreamContact {
		return vault.UpstreamContact{Username: lx, Nickname: nick, Remark: remark,
			Raw: map[string]any{"nick_name": nick, "remark": remark}}
	}

	run, err := g.v.BeginRun(ctx, g.wx, "demo")
	if err != nil {
		return err
	}
	if err := run.Contacts(ctx, contacts(person(g.t("Xia", "小夏"), ""), g.t("Hiking crew", "徒步小分队"))); err != nil {
		return err
	}
	chats := []struct {
		chat string
		msgs []vault.Message
	}{
		{lx, []vault.Message{
			text(1001, at(2, 9, 2), lx, g.t("Morning! Still on for Saturday's hike?", "早！周六徒步还去吗？")),
			text(1002, at(2, 9, 3), me, g.t("Yes! I booked the 7 a.m. train.", "去！我订了早上七点的车票。")),
			text(1003, at(2, 9, 5), lx, sent),
			g.wxFile(1004, at(2, 9, 6), lx, route),
			text(1005, at(2, 9, 7), lx, g.t("Honestly, I'm a little scared of heights 😅", "说实话，我有点怕高 😅")),
			appMsg(1006, at(2, 9, 10), me, 57, "<title>"+xmlEsc(g.t("Got it, the route looks great. The ridge part is wide, don't worry.", "收到，路线看起来不错。山脊那段很宽，别担心。"))+
				"</title><type>57</type><refermsg><type>1</type><svrid>1003</svrid><chatusr>"+lx+"</chatusr><displayname>"+
				xmlEsc(g.t("Lin Xia", "林夏"))+"</displayname><content>"+xmlEsc(sent)+"</content></refermsg>"),
			g.wxImage(1007, at(2, 9, 12), lx, "d0d0000000000000000000000000a001"),
			text(1008, at(2, 9, 13), me, g.t("Beautiful view!", "风景真好！")),
			g.wxFile(1009, at(3, 20, 30), lx, g.t("Gear checklist.xlsx", "装备清单.xlsx")),
			text(1010, at(3, 20, 31), lx, g.t("I sent the checklist on QQ too, in case this one doesn't open.", "清单我在 QQ 上也发你了，这边打不开的话看那边。")),
			text(1011, at(3, 20, 40), me, g.t("Got it 👍", "收到 👍")),
			text(1012, at(5, 18, 0), lx, g.t("See you Saturday!", "周六见！")),
		}},
		{ChatHikers, []vault.Message{
			text(2001, at(4, 19, 0), wxChen, g.t("Saturday forecast: sunny, 12–20 °C.", "周六天气预报：晴，12–20°C。")),
			text(2002, at(4, 19, 1), wxZhou, g.t("I'm bringing two head torches, anyone need one?", "我带了两个头灯，谁需要？")),
			text(2003, at(4, 19, 2), lx, g.t("Me please!", "我要一个！")),
			text(2004, at(4, 19, 5), me, g.t("We meet at the east exit of South Station.", "集合点在南站东口。")),
			g.wxImage(2005, at(4, 19, 6), wxChen, "d0d0000000000000000000000000a002"),
			text(2006, at(4, 19, 10), wxZhou, g.t("@Lin Xia remember your rain jacket", "@林夏 记得带雨衣")),
			text(2007, at(8, 7, 5), wxChen, g.t("I'm here.", "到了。")),
			g.wxImage(2008, at(8, 7, 6), lx, "d0d0000000000000000000000000a003"),
			text(2009, at(8, 7, 30), me, g.t("Let's go!", "出发！")),
			text(2010, at(8, 16, 0), wxZhou, g.t("18 km today 🎉", "今天走了 18 公里 🎉")),
		}},
		{ChatOldOffic, []vault.Message{
			text(3001, at(1, 12, 0), wxWang, g.t("Lunch? Where to?", "今天午饭吃什么？")),
			text(3002, at(1, 12, 1), me, g.t("The new noodle place downstairs.", "楼下新开的面馆。")),
			text(3003, at(1, 12, 2), wxWang, g.t("Deal.", "走起。")),
			text(3004, at(1, 18, 0), wxWang, g.t("I'm leaving next month. Keep in touch!", "我下个月离职了，常联系！")),
			text(3005, at(1, 18, 5), me, g.t("Take care!", "保重！")),
		}},
		{ChatDigest, []vault.Message{
			appMsg(4001, at(2, 8, 0), ChatDigest, 5, "<title>"+xmlEsc(g.t("Ten tips for a better morning", "让早晨更高效的十个习惯"))+"</title><type>5</type><url>https://example.com/1</url>"),
			appMsg(4002, at(3, 8, 0), ChatDigest, 5, "<title>"+xmlEsc(g.t("This week's weather at a glance", "一图看懂本周天气"))+"</title><type>5</type><url>https://example.com/2</url>"),
			appMsg(4003, at(4, 8, 0), ChatDigest, 5, "<title>"+xmlEsc(g.t("Five easy weekend trails", "五条适合周末的轻松步道"))+"</title><type>5</type><url>https://example.com/3</url>"),
			appMsg(4004, at(5, 8, 0), ChatDigest, 5, "<title>"+xmlEsc(g.t("Why we procrastinate", "我们为什么总是拖延"))+"</title><type>5</type><url>https://example.com/4</url>"),
		}},
	}
	for _, c := range chats {
		if err := run.Messages(ctx, c.chat, c.msgs); err != nil {
			return err
		}
		g.count += len(c.msgs)
	}
	if err := run.Finish(ctx); err != nil {
		return err
	}

	// Second sync: a new nickname, and message 1005 recalled. The vault
	// keeps what she wrote and marks it recalled.
	run, err = g.v.BeginRun(ctx, g.wx, "demo")
	if err != nil {
		return err
	}
	if err := run.Contacts(ctx, contacts(person(g.t("Summer", "夏天"), ""), g.t("Weekend hikers", "周末徒步群"))); err != nil {
		return err
	}
	recall := `<sysmsg type="revokemsg"><revokemsg><content>` + xmlEsc(g.t(`"Summer" recalled a message`, `"夏天" 撤回了一条消息`)) + `</content></revokemsg></sysmsg>`
	if err := run.Messages(ctx, lx, []vault.Message{{ServerID: 1005, LocalType: 10000, Time: at(2, 9, 7), Sender: lx, Content: []byte(recall)}}); err != nil {
		return err
	}
	if err := run.Finish(ctx); err != nil {
		return err
	}

	// Curate the account: one-to-one chats stay in, groups, WeChat Work and
	// official accounts wait to be picked, and the hikers group is picked.
	// The old office group and the digest fall out of scope; what the vault
	// has of them stays (append-only), only new messages are not stored.
	if err := g.v.ApplyScopePreset(ctx, g.wx.ID, vault.ScopePresetCurated); err != nil {
		return err
	}
	if err := g.v.MarkChats(ctx, g.wx.ID, vault.MarkInclude, []string{ChatHikers}); err != nil {
		return err
	}

	// Third sync: you gave her a remark. The old office group's new message,
	// a support account and a neighbourhood group are offered but not
	// stored: they are only listed (chat_catalog), to be picked later.
	run, err = g.v.BeginRun(ctx, g.wx, "demo")
	if err != nil {
		return err
	}
	if err := run.Contacts(ctx, contacts(person(g.t("Summer", "夏天"), g.t("Lin Xia", "林夏")), g.t("Weekend hikers", "周末徒步群"))); err != nil {
		return err
	}
	if err := run.Messages(ctx, ChatOldOffic, []vault.Message{
		text(3006, at(9, 12, 0), wxWang, g.t("Anyone up for lunch?", "有人一起吃午饭吗？")),
	}); err != nil {
		return err
	}
	if err := run.Messages(ctx, ChatSupport, []vault.Message{
		text(7001, at(6, 10, 0), ChatSupport, g.t("Your order has shipped: 1 × head torch.", "您的订单已发货：头灯 × 1。")),
		text(7002, at(7, 15, 30), ChatSupport, g.t("Rate your purchase and get 10% off next time!", "评价本次购物，下次立享九折！")),
	}); err != nil {
		return err
	}
	if err := run.Messages(ctx, ChatAds, []vault.Message{
		text(8001, at(7, 8, 0), "wxid_neighbour1", g.t("Fresh strawberries, group buy closes at noon 🍓", "新鲜草莓团购，中午截单 🍓")),
		text(8002, at(7, 8, 3), "wxid_neighbour2", g.t("+1, two boxes", "+1，两盒")),
		text(8003, at(9, 9, 0), "wxid_neighbour1", g.t("Water will be off 10–12 tomorrow.", "明天 10–12 点停水。")),
		text(8004, at(10, 18, 0), "wxid_neighbour3", g.t("Anyone selling a used bike?", "有人出二手自行车吗？")),
	}); err != nil {
		return err
	}
	return run.Finish(ctx)
}

// --- QQ -------------------------------------------------------------------

// Field and element numbers of NTQQ's message body (see internal/parse/qq).
const (
	fElement     = 40800
	fElemID      = 45001
	fElemType    = 45002
	fText        = 45101
	fMediaName   = 45402
	fMediaSize   = 45405
	fMediaMD5    = 45406
	fReplySeq    = 47402
	fReplySender = 47403
	fReplyTime   = 47404
	fReplySource = 47423
	elemText     = 1
	elemPic      = 2
	elemFile     = 3
	elemReply    = 7
	elemGrayTip  = 8
	fGrayTipXML  = 48214
)

func pbVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func pbUint(num int, v uint64) []byte { return pbVarint(pbVarint(nil, uint64(num)<<3), v) }

func pbBytes(num int, b []byte) []byte {
	out := pbVarint(nil, uint64(num)<<3|2)
	out = pbVarint(out, uint64(len(b)))
	return append(out, b...)
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func elem(typ int, parts ...[]byte) []byte {
	return pbBytes(fElement, join(append([][]byte{pbUint(fElemID, 7000000000000000001), pbUint(fElemType, uint64(typ))}, parts...)...))
}

func qqText(s string) []byte { return elem(elemText, pbBytes(fText, []byte(s))) }

func qqMsg(id, ts int64, sender string, typ int64, elems ...[]byte) vault.Message {
	return vault.Message{ServerID: id, LocalType: typ, Time: ts, Sender: sender, Content: join(elems...)}
}

func (g *gen) qqChats() error {
	ctx := g.ctx
	me := QQSelf
	pack := g.t("My backpack, all packed:", "我的背包，已经装好了：")
	run, err := g.v.BeginRun(ctx, g.qq, "demo")
	if err != nil {
		return err
	}
	if err := run.Contacts(ctx, []vault.UpstreamContact{
		{Username: ChatQQLinXia, Nickname: g.t("Lin Xia", "林夏"), Raw: map[string]any{"uin": "20001", "nick": g.t("Lin Xia", "林夏")}},
		{Username: qqLinXia, Nickname: g.t("Lin Xia", "林夏"), Raw: map[string]any{"uid": qqLinXia, "nick": g.t("Lin Xia", "林夏")}},
		{Username: qqChen, Nickname: g.t("Chen Mo", "陈默"), Raw: map[string]any{"uid": qqChen, "nick": g.t("Chen Mo", "陈默")}},
		{Username: qqAnn, Nickname: g.t("Annie", "安妮"), Raw: map[string]any{"uid": qqAnn, "nick": g.t("Annie", "安妮")}},
		{Username: ChatBookClub, Nickname: g.t("Book club", "读书会"), Raw: map[string]any{"group_code": "20003", "name": g.t("Book club", "读书会")}},
	}); err != nil {
		return err
	}
	chats := []struct {
		chat string
		msgs []vault.Message
	}{
		{ChatQQLinXia, []vault.Message{
			qqMsg(5001, at(3, 20, 25), qqLinXia, 2, qqText(g.t("Here's the gear checklist.", "装备清单发你了。"))),
			qqMsg(5002, at(3, 20, 26), qqLinXia, 3, elem(elemFile, pbBytes(fMediaName, []byte(g.t("Gear checklist.xlsx", "装备清单.xlsx"))), pbUint(fMediaSize, 2048))),
			qqMsg(5003, at(3, 20, 28), me, 2, qqText(pack), elem(elemPic, pbBytes(fMediaName, []byte("backpack.png")), pbUint(fMediaSize, 900),
				pbBytes(fMediaMD5, []byte{0xd0, 0xd0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xb0, 0x01}))),
			qqMsg(5004, at(3, 20, 29), qqLinXia, 2,
				elem(elemReply, pbUint(fReplySeq, 5003), pbBytes(fReplySender, []byte(me)), pbUint(fReplyTime, uint64(at(3, 20, 28))),
					pbBytes(fReplySource, qqText(pack))),
				qqText(g.t("That bag is bigger than you 😂", "这包比你还大 😂"))),
			qqMsg(5005, at(3, 20, 30), qqLinXia, 2, qqText(g.t("Confession: I haven't bought hiking boots yet…", "坦白一下：我还没买登山鞋……"))),
			qqMsg(5006, at(3, 20, 35), me, 2, qqText(g.t("Ha, there's still time. Saturday!", "哈哈还来得及，周六见！"))),
		}},
		{ChatBookClub, []vault.Message{
			qqMsg(6001, at(6, 21, 0), qqChen, 2, qqText(g.t("This month's book: Walden.", "本月共读：《瓦尔登湖》。"))),
			qqMsg(6002, at(6, 21, 1), qqAnn, 2, qqText(g.t("I'm on chapter three.", "我读到第三章了。"))),
			qqMsg(6003, at(6, 21, 3), me, 2, qqText(g.t("Online discussion on Sunday?", "周日线上讨论？"))),
			qqMsg(6004, at(6, 21, 4), qqChen, 2, qqText(g.t("Sure, 8 p.m.", "可以，晚上八点。"))),
			qqMsg(6005, at(6, 21, 5), qqAnn, 3, elem(elemFile, pbBytes(fMediaName, []byte(g.t("Discussion notes.txt", "讨论提纲.txt"))), pbUint(fMediaSize, 300))),
			qqMsg(6006, at(6, 21, 10), qqAnn, 2, qqText("📚 🙌")),
			qqMsg(6007, at(9, 20, 0), qqChen, 2, qqText(g.t("We're starting, link in the group notice.", "开始了，链接在群公告。"))),
			qqMsg(6008, at(9, 20, 1), me, 2, qqText(g.t("Joining now.", "来了。"))),
		}},
	}
	for _, c := range chats {
		if err := run.Messages(ctx, c.chat, c.msgs); err != nil {
			return err
		}
		g.count += len(c.msgs)
	}
	if err := run.Finish(ctx); err != nil {
		return err
	}
	// She recalls the boots confession; NTQQ rewrites the row as a gray tip.
	run, err = g.v.BeginRun(ctx, g.qq, "demo")
	if err != nil {
		return err
	}
	if err := run.Messages(ctx, ChatQQLinXia, []vault.Message{{ServerID: 5005, LocalType: 5 | 4<<32, Time: at(3, 20, 30), Sender: qqLinXia,
		Content: elem(elemGrayTip, pbBytes(fGrayTipXML, []byte(g.t("Lin Xia recalled a message", "林夏撤回了一条消息"))))}}); err != nil {
		return err
	}
	return run.Finish(ctx)
}

// --- media ----------------------------------------------------------------

// swatch is a tiny PNG: a two-colour diagonal, the same bytes every time.
func swatch(a, b color.RGBA) []byte {
	const n = 24
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			c := a
			if x+y >= n {
				c = b
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func (g *gen) msgID(src vault.Source, serverID int64) (int64, error) {
	var id int64
	err := g.v.DB.QueryRowContext(g.ctx, "SELECT id FROM messages WHERE source_id = ? AND server_id = ?", src.ID, serverID).Scan(&id)
	return id, err
}

func (g *gen) media() error {
	if _, err := g.v.Reparse(g.ctx, nil); err != nil {
		return err
	}
	type file struct {
		src      vault.Source
		serverID int64
		role     string
		variant  string
		status   string
		name     string
		ext      string
		data     []byte
	}
	route := []byte("%PDF-1.4\n% chatvault demo: a made-up route\n" +
		g.t("Day 1: South Station -> ridge trail -> summit (8 km)\n", "第一天：南站 → 山脊步道 → 山顶（8 公里）\n") + "%%EOF\n")
	notes := []byte(g.t("Walden: discussion notes\n\n1. Why did he go to the woods?\n2. What does 'simplify' mean today?\n3. Favourite passage?\n",
		"《瓦尔登湖》讨论提纲\n\n1. 他为什么去林中生活？\n2. 今天的“简单生活”意味着什么？\n3. 你最喜欢的段落？\n"))
	checklist := []byte(g.t("item,packed\nhead torch,yes\nrain jacket,yes\nboots,no\n", "物品,已装\n头灯,是\n雨衣,是\n登山鞋,否\n"))
	sky := color.RGBA{0x6a, 0xa8, 0xe8, 0xff}
	grass := color.RGBA{0x5c, 0xb8, 0x6a, 0xff}
	rock := color.RGBA{0xa0, 0x90, 0x80, 0xff}
	sun := color.RGBA{0xf2, 0xc1, 0x4e, 0xff}
	files := []file{
		{g.wx, 1004, "file", "orig", vault.MediaStored, g.t("Route.pdf", "路线.pdf"), "pdf", route},
		{g.wx, 1007, "image", "std", vault.MediaStored, "", "png", swatch(sky, grass)},
		{g.wx, 1009, "file", "", vault.MediaMissing, g.t("Gear checklist.xlsx", "装备清单.xlsx"), "", nil},
		{g.wx, 2005, "image", "hd", vault.MediaPending, "", "", nil},
		{g.wx, 2008, "image", "std", vault.MediaStored, "", "png", swatch(sun, rock)},
		{g.qq, 5002, "file", "orig", vault.MediaStored, g.t("Gear checklist.xlsx", "装备清单.xlsx"), "xlsx", checklist},
		{g.qq, 6005, "file", "orig", vault.MediaStored, g.t("Discussion notes.txt", "讨论提纲.txt"), "txt", notes},
	}
	var atts []vault.Attachment
	for _, f := range files {
		id, err := g.msgID(f.src, f.serverID)
		if err != nil {
			return fmt.Errorf("demo message %d: %w", f.serverID, err)
		}
		a := vault.Attachment{MessageID: id, SourceID: f.src.ID, Role: f.role, Variant: f.variant, Status: f.status, Filename: f.name}
		if f.data != nil {
			sha, rel, size, err := g.v.StoreMediaBytes(f.data, f.ext)
			if err != nil {
				return err
			}
			a.SHA256, a.Ext, a.Size, a.RelPath = sha, f.ext, size, rel
		}
		atts = append(atts, a)
	}
	_, err := g.v.UpsertAttachments(g.ctx, atts)
	return err
}

// --- preferences and files ------------------------------------------------

func (g *gen) prefs() error {
	yes := true
	folder := g.t("Outdoors", "户外")
	tags := g.t("friend, hiking", "朋友, 徒步")
	note := g.t("Same person as Lin Xia on QQ.", "和 QQ 上的林夏是同一个人。")
	qqNote := g.t("Same person as Lin Xia on WeChat.", "和微信上的林夏是同一个人。")
	return g.v.SetPrefs(g.ctx, []vault.PrefUpdate{
		{SourceID: g.wx.ID, Chat: ChatLinXia, Pref: vault.Pref{Folder: &folder, Tags: &tags, Note: &note, Reviewed: true}},
		{SourceID: g.wx.ID, Chat: ChatHikers, Pref: vault.Pref{Folder: &folder}},
		{SourceID: g.wx.ID, Chat: ChatDigest, Pref: vault.Pref{Hidden: &yes}},
		{SourceID: g.qq.ID, Chat: ChatQQLinXia, Pref: vault.Pref{Tags: &tags, Note: &qqNote}},
	})
}

// files writes a preview cache and the leftovers of a sync (a snapshot and a
// working copy) for the storage screen to measure and clean. They are
// filler, not real databases.
func (g *gen) files() error {
	fill := func(n int, seed byte) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = seed + byte(i%23)
		}
		return b
	}
	for _, f := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(g.v.Dir, "cache", "voice", "demo-0001.wav"), fill(12<<10, 'a')},
		{filepath.Join(g.v.Dir, "cache", "preview", "demo-route.txt"), fill(3<<10, 'k')},
		{filepath.Join(g.v.SourceDir("wechat", WeChatAccount), "snapshot", "message_0.db"), fill(16<<10, 'A')},
		{filepath.Join(g.v.SourceDir("qq", QQAccount), "snapshot", "nt_msg.db"), fill(8<<10, 'N')},
		{filepath.Join(g.v.SourceDir("wechat", WeChatAccount), "plain", "contact.db"), fill(6<<10, '0')},
	} {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(f.path, f.data, 0o600); err != nil {
			return err
		}
	}
	return nil
}
