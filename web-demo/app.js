// chatvault web demo: the terminal UI's seven screens drawn in HTML from
// data.json (made-up messages written by `go run ./cmd/demo-export`).
// Plain ES module: no dependencies, no build step, no request but data.json.
// Every edit (aliases, scope marks, cleanup) lives in this page only.

const $ = (s) => document.querySelector(s);
const app = $('#app');
const Q = new URLSearchParams(location.search);

// ZH is the Chinese screen text, keyed by the English. Most entries are the
// terminal UI's own (internal/cli/tui_i18n_zh.go); a few are web-only.
const ZH = {
  Curate: '策展台', Chats: '会话', Contacts: '联系人', Media: '媒体', Search: '搜索', Sources: '来源', Storage: '存储',
  DEMO: '演示', all: '全部', All: '全部', direct: '单聊', group: '群聊', official: '公众号', openim: '企业微信', system: '系统', other: '其他', hidden: '已隐藏',
  'group-only': '仅在群里', unaliased: '未设备注', drifted: '改过名', collisions: '重名', drift: '改名', 'same name': '重名',
  stored: '已保存', missing: '缺失', pending: '待解码', 'all kinds': '全部类型', image: '图片', video: '视频', voice: '语音', file: '文件',
  HD: '高清', std: '标清', thumb: '缩略图', in: '在内', 'out·kept': '范围外·保留', out: '范围外', backfill: '待补全',
  selected: '仅已包含', protected: '受保护', 'auto-cleaned': '自动清理', safe: '可安全清理', optional: '可选',
  'Keyboard guide': '按键指南', Everywhere: '全局', Attachment: '附件', chat: '会话', date: '日期', kind: '类型', size: '大小',
  status: '状态', vault: '存档库', message: '消息', username: '用户名', remark: '备注', nickname: '昵称', alias: '备注名',
  folder: '文件夹', tags: '标签', note: '备注', me: '我', yes: '是', no: '否',
  '%d shown': '显示 %d 个', '%d messages · %d chats': '%d 条消息 · %d 个会话', ' (hidden)': '（已隐藏）', ' [recalled]': ' [已撤回]',
  '%s (%d) · month %d/%d': '%s（%d 条）· 第 %d/%d 个月', '%d found': '找到 %d 条',
  'Select a chat to read it here.': '选择一个会话，在这里阅读。',
  'Select an attachment to see where it is.': '选择一个附件，查看它保存在哪里。',
  'No attachments match. f and t change the filters, / searches; M rescans.': '没有匹配的附件。f 和 t 切换筛选，/ 搜索；M 重新扫描。',
  'No chats match. / changes the filter, F the kinds, H shows hidden ones.': '没有匹配的会话。/ 修改筛选，F 切换类型，H 显示已隐藏的。',
  'none: press a': '未设置：按 a', 'Who is this?': '这是谁？', 'Earlier names': '曾用名', 'Shared groups': '共同群聊',
  'Recent messages': '最近消息', '%d direct · %d in groups': '单聊 %d 条 · 群里 %d 条',
  '%d with chats · %d group-only': '%d 个有会话 · %d 个仅在群里',
  ' · ● alias set  ○ none · [ ] view · n/p next to triage': ' · ● 已设备注名  ○ 未设 · [ ] 视图 · n/p 下一个待整理',
  'Nobody here. [ and ] change the view, F the scope.': '这里没有人。[ 和 ] 切换视图，F 调整范围。',
  Context: '上下文', "The selected message's day shows here; enter opens it in Chats.": '这里显示所选消息当天的对话；enter 在会话中打开。',
  "Type to search every chat's messages and file names; all words must match.": '输入文字即可搜索所有会话的消息和文件名；所有词都须匹配。',
  'No messages match. c, t and H change the filters.': '没有匹配的消息。c、t 和 H 切换筛选。',
  'Vault overview': '存档库概览', 'Messages by kind': '按类型统计消息', 'Protected vault data': '受保护的存档数据',
  'Cache & working copies': '缓存与工作副本', Exports: '导出', Backups: '备份', 'Details & vault overview': '详情与存档库概览',
  'Storage · demo folder': '存储 · 演示文件夹', 'vault total': '存档库总计', reclaimable: '可回收', '%s safe to clean': '%s 可安全清理',
  empty: '空', '%s in %d files': '%s，%d 个文件', 'protected · never deleted': '受保护 · 永不删除', 'd clean this item': 'd 清理此项',
  'already clean': '已经是干净的', '✓ auto-cleanup left zero residual files': '✓ 自动清理后没有残留文件',
  '%d messages · %d chats · %d contacts': '%d 条消息 · %d 个会话 · %d 位联系人', '%d · %d chats': '%d · %d 个会话',
  '%d/%d stored': '已保存 %d/%d',
  'None, and none needed: exports are optional. This screen and MCP clients read the vault directly.': '没有，也不需要：导出是可选的。本界面和 MCP 客户端直接读取存档库。',
  'For Markdown or JSONL files as well: chatvault export add <name>': '如果还想要 Markdown 或 JSONL 文件：chatvault export add <名称>',
  'none: chatvault backup add': '无：chatvault backup add',
  'safe cleanup: freed %s in %d files across %d items': '安全清理：释放了 %s（%d 个文件），共 %d 项',
  '%s: freed %s in %d files': '%s：释放了 %s（%d 个文件）', '%s is protected and never deleted': '%s 受保护，永远不会被删除',
  '%s is already clean': '%s 已经是干净的', 'safe cleanup: nothing to clean': '安全清理：没有需要清理的',
  'rebuilt automatically on the next sync': '下次同步时自动重建',
  'demo storage reset: the cleaned items are back': '演示存储已重置：清理过的项目已恢复', 'r reset demo': 'r 重置演示',
  'Curator card': '策展卡', curated: '精选', full: '完整', custom: '自定义', active: '活跃', marked: '已标记', id: 'ID', activity: '活跃时间',
  'Curated %d / %d': '已策展 %d / %d', ' active → Sync · TUI · MCP': ' 活跃 → 同步 · TUI · MCP', 'preset %s': '预设 %s',
  'backfill %d': '待补回 %d', '%d cold archive': '%d 个冷归档', '%d cold archives': '%d 个冷归档', 'u %s · %d listed': 'u %s · 列出 %d 个',
  '%d msgs': '%d 条', 'seen %d': '上游 %d', 'words, #tag': '关键词，#标签', 'enter opens the chat': 'enter 打开会话',
  '◆ curated by hand · ● in with its track · ◌ cold archive · · chat list only': '◆ 人工精选 · ● 随轨道纳入 · ◌ 冷归档 · · 仅目录',
  'No chat here: ← → switch tracks, u the slice, esc clears the filter.': '这里没有会话：← → 切换轨道，u 切换切片，esc 清除筛选。',
  'Select a chat to see why it is in or out.': '选中一个会话，查看它为何纳入或排除。',
  'The vault has no message of it: i puts it in and the next sync fetches them.': '库中还没有它的消息：i 纳入后，下次同步会拉取。',
  '◆ Curated by hand': '◆ 人工精选', " · overrides the %s track's default (off)": ' · 覆盖「%s」默认关闭', 'i put it in; c clears the mark': '由 i 纳入；c 清除标记',
  '● In with the %s track': '● 随「%s」轨道纳入', 'the %s track takes every chat; x leaves this one out': '「%s」轨道纳入全部会话；x 可单独排除',
  'the account takes every chat; x leaves this one out': '该账号纳入全部会话；x 可单独排除',
  "◌ Cold archive · the vault keeps %d messages, out of sync and MCP's default view": '◌ 冷归档 · 本地保留 %d 条历史，不进入同步与 MCP 默认视野',
  '· Chat list only · about %d messages upstream, not synced': '· 仅目录 · 上游约 %d 条，未同步', '· Chat list only · not synced': '· 仅目录 · 未同步',
  'the %s track takes only picked chats; i puts this one in': '「%s」轨道只纳入精选会话；i 纳入此会话', 'x left it out; c clears the mark': '由 x 排除；c 清除标记',
  'the next sync reads the account again to backfill it': '下次同步会重读该账号以补全它',
  "m sets one track's mode: ← → pick a track first, or P switches the whole account": 'm 设置单条轨道的模式：先用 ← → 选轨道，或用 P 切换整个账号',
  'track %s now takes %s': '轨道「%s」现为%s', 'preset curated: direct chats in, other tracks take only picked chats': '精选预设：单聊全部纳入，其他轨道只纳入精选会话',
  'preset full: every chat syncs but the excluded ones': '完整预设：除已排除的会话外全部同步', ' · %d picked': ' · 已选 %d 个',
  'Curated chats are what sync stores, the TUI shows and MCP reads by default. Leaving one out keeps what the vault has (a cold archive); putting it back in backfills on the next sync.': '已策展的会话会被同步保存、在 TUI 中显示，并默认供 MCP 读取。排除某个会话时，库中已有的消息会保留（冷归档）；重新纳入后，下次同步会补全。',
  'chat list sync': '会话列表同步', 'demo: nothing is exported here': '演示：这里不会导出任何文件',
  'Sources · demo': '来源 · 演示', Details: '详情', 'Environment & version checks': '环境与版本检查', 'How setup works': '设置步骤',
  'Account %s': '账号 %s', self: '本人', state: '状态', here: '本机', 'made up: nothing on this computer is read': '虚构账号：不读取这台电脑上的任何内容',
  'last sync %s': '上次同步 %s', '%d chats · %d messages · ': '%d 个会话 · %d 条消息 · ', WeChat: '微信', demo: '演示',
  'demo · made-up data': '演示 · 虚构数据', 'demo · %d msgs': '演示 · %d 条消息', Demo: '演示', 'Your apps': '你的应用',
  'K re-run setup': 'K 重新设置', 's sync this account': 's 同步此账号', setup: '设置', sync: '同步', rescan: '重新扫描',
  'Made-up sample account: nothing on this computer is read.': '虚构的示例账号：不会读取这台电脑上的任何数据。',
  'This account and its messages are generated sample data in a temporary folder.': '这个账号和它的消息都是生成的示例数据，存放在一个临时文件夹里。',
  'Not checked in the demo. Quit the demo and run chatvault to set up your own accounts.': '演示中不检查。退出演示并运行 chatvault，即可设置你自己的账号。',
  "In your own vault, chatvault finds the app's local data and asks you to set the account up once.": '在你自己的存档库里，chatvault 会找到应用的本地数据，并请你为账号做一次设置。',
  'Then s syncs: messages are copied into one plaintext vault you own.': '然后按 s 同步：消息会被复制到一个属于你的明文存档库。',
  "demo: %s is off here (it would read this computer's apps); run chatvault without demo to use your own": '演示：此处已关闭%s（它会读取这台电脑上的应用）；不带 demo 运行 chatvault 即可使用你自己的数据',
  'demo: the made-up files are not opened here': '演示：虚构的文件不会在这里打开',
  '%s is missing: download it in WeChat, then press M to rescan': '%s 缺失：请先在微信里下载它，再按 M 重新扫描',
  '%s is pending (not decoded yet): press M to rescan, or see `chatvault media missing --pending`': '%s 待解码（尚未解码）：按 M 重新扫描，或查看 `chatvault media missing --pending`',
  'enter open · O reveal in Finder': 'enter 打开 · O 在访达中显示',
  '? keys': '? 按键', '1-7 screens': '1-7 切换页面', '↑↓ move': '↑↓ 移动', 'enter open': 'enter 打开', 'f status': 'f 状态',
  't kind': 't 类型', '/ search': '/ 搜索', '/ filter': '/ 筛选', 'tab pane': 'tab 切换窗格', 'H hidden': 'H 显示隐藏',
  'a alias': 'a 备注名', 't tags': 't 标签', 'N note': 'N 备注', 'h hide': 'h 隐藏', 'v reviewed': 'v 已整理', '[ ] view': '[ ] 视图',
  'space pick': '空格 选择', 'i include': 'i 包含', 'x exclude': 'x 排除', 'c clear': 'c 清除', 'm track mode': 'm 轨道模式',
  'P preset': 'P 预设', 'u slice': 'u 切片', '← → track': '← → 轨道', 'tab card': 'tab 策展卡', 'f folder': 'f 文件夹', 'C chat list': 'C 会话列表', 'E export': 'E 导出',
  'A account': 'A 切换账号', 'X clean safe': 'X 安全清理', 'd clean': 'd 清理', 'esc back': 'esc 返回', 'F kinds': 'F 类型',
  '[ ] month': '[ ] 换月', 'enter keep': 'enter 保留', 'esc clear': 'esc 清除', 'K setup': 'K 设置', 's sync': 's 同步',
  'browse: Chats, Contacts, Media, Search': '浏览：会话、联系人、媒体、搜索',
  'curate: choose the chats sync stores, the TUI shows and MCP reads': '策展：选择同步保存、TUI 显示、MCP 读取哪些会话',
  'control: Sources (apps, accounts, setup), Storage (disk use, cleanup, exports)': '管理：来源（应用、账号、设置）、存储（磁盘占用、清理、导出）',
  'search messages': '搜索消息', '中文 / English: switch the screen\'s language': '中文 / English：切换界面语言',
  'take the guided tour of the seven screens (T again ends it)': '跟随导览认识七个页面（再按 T 结束）', 'this guide': '本指南',
  'quiet or detailed hints': '简洁或详细提示', 'tour: next and back': '导览：下一步和上一步', 'close, go back': '关闭、返回',
  'language: %s · L switches back': '语言：%s · 按 L 切换回去', 'I hints': 'I 说明',
  'hints: detailed · I makes them quiet': '提示：详细 · 按 I 改为简洁', 'hints: quiet · I shows more': '提示：简洁 · 按 I 显示更多',
  'Tour %d/%d': '导览 %d/%d', back: '上一步', next: '下一步', finish: '完成', end: '结束', 'T tour': 'T 导览',
  'tour ended · T takes it again': '导览已结束 · 按 T 重新开始', '← back': '← 返回',
  '%s saved in this page only (a reload resets it)': '%s 仅保存在此页面（刷新后恢复）', '%s: enter keeps, esc cancels': '%s：enter 保存，esc 取消',
  'One vault for your WeChat and QQ chats, on your own Mac.': '把微信和 QQ 聊天记录存进你自己 Mac 上的一个存档库。',
  'Made-up data. Nothing leaves this page.': '数据是虚构的，不会离开此页面。', copy: '复制', 'copied ✓': '已复制 ✓',
  Project: '项目主页', Docs: '文档', Homepage: '作者主页',
  'Could not load data.json: serve this folder over http (see README.md).': '无法加载 data.json：请用 http 方式提供此文件夹（见 README.md）。',
  // intros, shown with detailed hints (the terminal UI's own tour texts), in screen order
  'Choose the chats sync stores, the TUI shows and MCP reads: every chat, or only the curated set (P). Archiving a chat keeps what is already in the vault.': '选择同步保存、TUI 显示、MCP 读取哪些会话：全部，或只要精选（P）。把会话移入冷归档后，已在存档库里的记录仍会保留。',
  'Chats from every account, newest first. / filters by name, the pills pick kinds, enter reads a chat, A switches account.': '所有账号的会话，最新的在前。/ 按名称筛选，标签按类型筛选，enter 阅读会话，A 切换账号。',
  'Everyone you have chatted with, their earlier names, and the groups you share. Add aliases, tags and notes; / searches all of them, i and x curate their chats.': '所有和你聊过天的人、他们曾用的名字，以及你们共同的群。可添加备注名、标签和备注；/ 可搜索全部内容，i 和 x 策展其会话。',
  'Archived files and images, and those still missing or pending. enter opens one; M looks for missing ones again.': '已存档的文件和图片，以及仍缺失或待解码的。enter 打开；M 重新查找缺失的文件。',
  'Find words or file names in every chat; one or two characters work too. / types, enter jumps to the message. ctrl+k opens it from anywhere.': '在所有会话里查找文字或文件名，一两个字也行。/ 输入，enter 跳到该消息。任何界面按 ctrl+k 都能打开搜索。',
  'WeChat and QQ on this computer: their checks, your accounts, setup (K), the chat list (C) and sync (s).': '这台电脑上的微信和 QQ：检查结果、你的账号、设置（K）、会话列表（C）和同步（s）。',
  'What the vault uses on disk. X cleans what is safe to clean; messages and media are never cleaned.': '存档库占用的磁盘空间。X 清理可安全清理的部分；消息和媒体永远不会被清理。',
};
const NAMES = [, 'Curate', 'Chats', 'Contacts', 'Media', 'Search', 'Sources', 'Storage'];
const INTRO = [, ...Object.keys(ZH).slice(-7)];

let D, L, lang = Q.get('lang') === 'zh' || (Q.get('lang') !== 'en' && /^zh/i.test(navigator.language)) ? 'zh' : 'en';
const T = (s) => (lang === 'zh' && ZH[s] != null ? ZH[s] : s);
// Tf formats like Go: %d, %s, %7d and the explicit %[2]s.
const Tf = (f, ...a) => {
  let i = 0;
  return T(f).replace(/%(?:\[(\d)\])?(\d*)([ds])/g, (_, n, w, c) => String(n ? a[n - 1] : a[i++]).padStart(+w || 0));
};
const E = (s) => String(s ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);

// Times are minutes since the epoch of the demo's wall clock: read as UTC.
const dt = (t) => new Date(t * 60000);
const p2 = (n) => String(n).padStart(2, '0');
const ymd = (t) => { const d = dt(t); return `${d.getUTCFullYear()}-${p2(d.getUTCMonth() + 1)}-${p2(d.getUTCDate())}`; };
const hm = (t) => { const d = dt(t); return `${p2(d.getUTCHours())}:${p2(d.getUTCMinutes())}`; };
const WD = { en: 'Sun Mon Tue Wed Thu Fri Sat'.split(' '), zh: '周日 周一 周二 周三 周四 周五 周六'.split(' ') };
const dayHeading = (t) => `${ymd(t)} ${WD[lang][dt(t).getUTCDay()]}`;
const human = (b) => (b >= 1048576 ? (b / 1048576).toFixed(1) + ' MB' : b >= 1024 ? (b / 1024).toFixed(1) + ' KB' : b + ' B');
const wide = (c) => /[ᄀ-ᅟ⺀-꓏가-힣豈-﫿︰-﹏＀-｠￠-￦]/.test(c) || c.codePointAt(0) > 0x1f000;
const cells = (s) => [...s].reduce((n, c) => n + (wide(c) ? 2 : 1), 0);
const fit = (s, n) => s + ' '.repeat(Math.max(0, n - cells(s)));
const trunc = (s, n) => { if (cells(s) <= n) return s; let o = ''; for (const c of s) { if (cells(o + c) > n - 1) break; o += c; } return o + '…'; };
const cycle = (arr, v, d = 1) => arr[(arr.indexOf(v) + d + arr.length) % arr.length];

// The screen's state, keyed so it survives a language switch.
const S = {
  scr: 1, det: false, pane: 0, detailed: false, guide: false, tour: -1, toast: null,
  chat: { cur: null, kind: 'all', hidden: false, q: '', month: {}, hit: 0 },
  con: { cur: null, view: 'all', q: '', edits: {}, edit: null },
  med: { cur: null, f: 'all', t: 'all kinds' },
  srch: { q: '', cur: null },
  scope: { src: 1, tr: 0, slice: 'all', q: '', marks: {}, modes: {}, edits: {}, edit: null, pick: new Set(), cur: null },
  srcs: { cur: 1 },
  stor: { cur: 'core:db', cleaned: new Set() },
};

const src = (id) => L.sources.find((s) => s.id === id);
const chatOf = (key) => L.chats.find((c) => c.key === key);
const ce = (c, f) => S.scope.edits[c.key]?.[f] ?? c[f]; // a chat's field with this page's edits
const chatName = (c) => ce(c, 'alias') || c.name;
const real = () => L.chats.filter((c) => !c.catalog); // chats with messages in the vault
const kindName = (k) => T(k);
const acct = (sid) => { const s = src(sid); return fit(trunc((s.platform === 'qq' ? 'QQ' : 'WX') + ':' + s.self, 12), 12) + '  '; };
const words = (q) => q.toLowerCase().split(/\s+/).filter(Boolean);
const matches = (text, q) => { const t = text.toLowerCase(); return words(q).every((w) => t.includes(w)); };
const reEsc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
// hl escapes text and marks each word of q in it.
const hl = (text, q) => {
  const ws = words(q);
  if (!ws.length) return E(text);
  return String(text).split(new RegExp(`(${ws.map(reEsc).join('|')})`, 'gi')).map((p, i) => (i % 2 ? `<mark>${E(p)}</mark>` : E(p))).join('');
};
const st = (s) => ({ stored: 'ok', ok: 'ok', in: 'ok', pending: 'pend', backfill: 'pend', missing: 'warn', warn: 'warn', 'out·kept': 'warn', out: 'm', error: 'err' })[s] || '';

function attLabel(a, text) {
  if (a.role === 'image') return T({ hd: 'HD', std: 'std', thumb: 'thumb' }[a.variant] || 'image');
  if (a.role === 'thumb') return T('thumb');
  if (a.role === 'file' && a.filename && !text.includes(a.filename)) return trunc(a.filename, 32);
  return a.ext || T(a.role);
}
const badges = (m) => (m.attachments || []).map((a) => ` <span class="badge ${a.status}">[${E(attLabel(a, m.text))} · ${E(T(a.status))}]</span>`).join('');
function who(m, c) {
  if (m.self) return T('me');
  if (m.sender === c.chat) return chatName(c);
  return m.sender_name || m.sender || '?';
}
function msgLine(m, c, q = '', hit = false, full = false) {
  const t = full ? `${ymd(m.time).slice(5)} ${hm(m.time)}` : hm(m.time);
  const qt = m.quote ? `<span class="quote">${E(m.quote.self ? T('me') : m.quote.sender_name || '?')}: ${E(m.quote.text)}</span>` : '';
  return `<div class="msg${hit ? ' hit' : ''}" data-mid="${m.id}" data-chat="${E(c.key)}"><span class="t">${t}</span>  <span class="w${m.self ? ' me' : ''}">${E(who(m, c))}</span>: ${hl(m.text.replaceAll('\n', ' ⏎ '), q)}${badges(m)}${m.recalled ? `<span class="m">${E(T(' [recalled]'))}</span>` : ''}${qt}</div>`;
}

// HTML pieces.
const row = (id, left, right, sel, cls = '') => `<div class="row${sel ? ' sel' : ''}${cls ? ' ' + cls : ''}" data-id="${E(id)}"><span class="g">${left}</span><span class="r">${right}</span></div>`;
const line = (html, cls = '') => `<div class="line${cls ? ' ' + cls : ''}">${html}</div>`;
const hd = (s) => `<div class="hd">${E(s)}</div>`;
const gap = '<div class="gap"></div>';
const kv = (pairs) => `<div class="kv">${pairs.map(([k, v]) => `<span>${E(T(k))}</span><span>${v}</span>`).join('')}</div>`;
const keyBtn = (k, label) => `<button type="button" data-k="${E(k)}">${E(T(label))}</button>`;
// editBox is the field being edited, and editVal its value as stored.
const editBox = (e) => (e ? `<div class="edit"><span class="acc">${E(T(e.f))}</span><input data-in="edit" value="${E(e.v)}" autocomplete="off" spellcheck="false"></div>` + line(E(Tf('%s: enter keeps, esc cancels', T(e.f))), 'm') : '');
const editVal = (e) => (e.f === 'tags' ? e.v.split(/[,，\s]+/).filter(Boolean) : e.v.trim());
const panel = (cls, title, info, head, body, focus) =>
  `<section class="panel ${cls}${focus ? ' focus' : ''}"><div class="ptitle"><span class="pt">${E(title)}</span>${info ? `<span class="pi">${E(info)}</span>` : ''}</div>` +
  (cls === 'detail' ? `<button type="button" class="back" data-act="back">${E(T('← back'))}</button>` : '') +
  `${head}<div class="scroll">${body}</div></section>`;
const input = (id, value, ph = '') => `<div class="q"><span class="acc">/</span><input data-in="${id}" value="${E(value)}" placeholder="${E(ph)}" autocomplete="off" spellcheck="false"></div>`;
const bar = (n, max, width = 20) => { const f = max ? Math.round((n / max) * width) : 0; return `<span class="bar1"><i>${'█'.repeat(f)}</i><u>${'░'.repeat(width - f)}</u></span>`; };

function toast(text, cls = '') {
  S.toast = { text, cls };
  clearTimeout(toast.t);
  toast.t = setTimeout(() => { S.toast = null; render(); }, 5000);
}
const refuse = (what) => toast(Tf("demo: %s is off here (it would read this computer's apps); run chatvault without demo to use your own", T(what)), 'warn');

// ---- 2 Chats ---------------------------------------------------------------
const KINDS = ['all', 'direct', 'group', 'official'];
const Chats = {
  ids: () => real().filter((c) => (S.chat.hidden || !c.hidden) && (S.chat.kind === 'all' || c.kind === S.chat.kind) &&
    matches([c.name, ce(c, 'alias'), ce(c, 'folder'), c.chat].join(' '), S.chat.q)).sort((a, b) => b.last_time - a.last_time).map((c) => c.key),
  get: () => S.chat.cur,
  set: (id) => { if (id !== S.chat.cur) S.chat.hit = 0; S.chat.cur = id; },
  hints: ['↑↓ move', 'enter open', '/ filter', 'F kinds', 'H hidden', '[ ] month', 'tab pane'],
  months(c) { return [...new Set(L.messages[c.key].map((m) => ymd(m.time).slice(0, 7)))]; },
  list(ids) {
    const total = real().length, msgs = L.sources.reduce((n, s) => n + s.messages, 0);
    const pills = `<div class="pills">${KINDS.map((k) => `<button type="button" data-act="kind:${k}" class="${S.chat.kind === k ? 'on' : ''}">${E(kindName(k))}</button>`).join('')}` +
      `<span class="f">·</span><button type="button" data-act="hidden" class="${S.chat.hidden ? 'on' : ''}">${S.chat.hidden ? '☑' : '☐'} ${E(T('hidden'))}</button></div>`;
    const head = line(E(Tf('%d messages · %d chats', msgs, total))) + pills + input('chat-q', S.chat.q, T('/ filter')) + line(E(Tf('%d shown', ids.length)), 'm');
    const rows = ids.map((k) => {
      const c = chatOf(k);
      const f = ce(c, 'folder'), name = (f ? f + '/' : '') + chatName(c) + (c.hidden ? T(' (hidden)') : '');
      return row(k, E(name), E(acct(c.source_id) + fit(kindName(c.kind), 8) + String(c.message_count).padStart(7) + '  ' + ymd(c.last_time)), k === S.chat.cur);
    }).join('') || line(E(T('No chats match. / changes the filter, F the kinds, H shows hidden ones.')), 'm');
    let title = T('Chats');
    if (S.chat.kind !== 'all' || S.chat.hidden || S.chat.q) title += ` · ${S.chat.kind === 'all' ? T('all') : kindName(S.chat.kind)} · ${ids.length}/${total}`;
    return panel('list', title, '', head, rows, S.pane === 0);
  },
  detail() {
    const c = chatOf(S.chat.cur);
    if (!c) return panel('detail', T('Chats'), '', '', line(E(T('Select a chat to read it here.')), 'm'), S.pane === 1);
    const ms = this.months(c), all = L.messages[c.key];
    let mi = S.chat.month[c.key] ?? ms.length - 1;
    const hit = all.find((m) => m.id === S.chat.hit);
    if (hit) mi = ms.indexOf(ymd(hit.time).slice(0, 7));
    S.chat.month[c.key] = mi;
    const shown = all.filter((m) => ymd(m.time).slice(0, 7) === ms[mi]);
    let day = '', body = '';
    for (const m of shown) {
      const d = dayHeading(m.time);
      if (d !== day) { day = d; body += `<div class="day">── ${E(d)} ──</div>`; }
      body += msgLine(m, c, '', m.id === S.chat.hit);
    }
    return panel('detail', `${chatName(c)} · ${c.chat}`, Tf('%s (%d) · month %d/%d', ms[mi], shown.length, mi + 1, ms.length), '', body, S.pane === 1);
  },
  key(k) {
    const c = chatOf(S.chat.cur);
    if (k === 'F') S.chat.kind = cycle(KINDS, S.chat.kind);
    else if (k === 'H') S.chat.hidden = !S.chat.hidden;
    else if ((k === '[' || k === ']') && c) {
      const n = this.months(c).length;
      S.chat.hit = 0;
      S.chat.month[c.key] = Math.min(n - 1, Math.max(0, (S.chat.month[c.key] ?? n - 1) + (k === ']' ? 1 : -1)));
    } else if (k === '/') return focusIn('chat-q');
    else return false;
    return true;
  },
};

// ---- 3 Contacts -------------------------------------------------------------
const VIEWS = ['all', 'unaliased', 'drifted', 'collisions', 'group-only'];
const cid = (c) => c.source_id + ':' + c.username;
const conOf = (id) => L.contacts.find((c) => cid(c) === id);
const cv = (c, f) => S.con.edits[cid(c)]?.[f] ?? c[f];
const inView = (c, v) => v === 'all' || (v === 'unaliased' && !cv(c, 'alias') && !cv(c, 'hidden')) || (v === 'drifted' && c.drifted) ||
  (v === 'collisions' && c.collides) || (v === 'group-only' && c.group_only);
const conText = (c) => [c.name, c.remark, c.nickname, cv(c, 'alias'), cv(c, 'note'), c.username, ...cv(c, 'tags'), ...c.former_names].join(' ');
const Contacts = {
  ids: () => L.contacts.filter((c) => inView(c, S.con.view) && matches(conText(c), S.con.q))
    .sort((a, b) => b.direct_messages + b.group_messages - a.direct_messages - a.group_messages || a.name.localeCompare(b.name)).map(cid),
  get: () => S.con.cur,
  set: (id) => { S.con.cur = id; S.con.edit = null; },
  hints: ['↑↓ move', '/ filter', '[ ] view', 'a alias', 't tags', 'N note', 'i include', 'x exclude', 'h hide', 'v reviewed'],
  list(ids) {
    const n = (v) => L.contacts.filter((c) => inView(c, v)).length;
    const views = `<div class="pills">${VIEWS.map((v) => `<button type="button" data-act="view:${v}" class="${S.con.view === v ? 'on' : ''}">${E(T(v))} ${n(v)}</button>`).join('')}</div>`;
    const go = L.contacts.filter((c) => c.group_only).length;
    const head = views + line(E(Tf('%d with chats · %d group-only', L.contacts.length - go, go) + T(' · ● alias set  ○ none · [ ] view · n/p next to triage')), 'm') + input('con-q', S.con.q, T('/ filter'));
    const rows = ids.map((id) => {
      const c = conOf(id), a = cv(c, 'alias');
      let left = `${a ? '●' : '○'} ${E(a || c.name)}`;
      if (c.drifted) left += ` <span class="warn">${E(T('drift'))}</span>`;
      if (c.collides) left += ` <span class="err">${E(T('same name'))}</span>`;
      if (c.folder) left += ` <span class="m">${E(c.folder)}/</span>`;
      for (const t of cv(c, 'tags')) left += ` <span class="pend">#${E(t)}</span>`;
      if (cv(c, 'hidden')) left += `<span class="m">${E(T(' (hidden)'))}</span>`;
      return row(id, left, E(acct(c.source_id) + fit(T(c.group_only ? 'group-only' : c.kind), 10) + String(c.direct_messages + c.group_messages).padStart(5)), id === S.con.cur);
    }).join('') || line(E(T('Nobody here. [ and ] change the view, F the scope.')), 'm');
    return panel('list', T('Contacts'), ids.length > 0 ? `${ids.indexOf(S.con.cur) + 1}/${ids.length}` : '', head, rows, S.pane === 0);
  },
  detail() {
    const c = conOf(S.con.cur);
    if (!c) return panel('detail', T('Who is this?'), '', '', '', S.pane === 1);
    const a = cv(c, 'alias'), tags = cv(c, 'tags'), e = S.con.edit;
    let body = kv([
      ['username', E(c.username)], ['remark', E(c.remark || '-')], ['nickname', E(c.nickname || '-')],
      ['alias', a ? `<span class="acc b">${E(a)}</span>` : `<span class="m">${E(T('none: press a'))}</span>`],
      ['folder', E(c.folder || '-')], ['tags', tags.length ? tags.map((t) => `<span class="pend">#${E(t)}</span>`).join(' ') : '-'],
      ['note', E(cv(c, 'note') || '-')], ['hidden', E(T(cv(c, 'hidden') ? 'yes' : 'no'))],
    ]);
    body += editBox(e);
    body += gap + line(E(Tf('%d direct · %d in groups', c.direct_messages, c.group_messages) + (c.first ? ` · ${ymd(c.first)} → ${ymd(c.last)}` : '')));
    if (c.former_names.length) body += hd(T('Earlier names')) + line(E(c.former_names.join(' · ')));
    if (c.shared_groups.length) body += hd(T('Shared groups')) + c.shared_groups.map((g) => line(E(`${g.name} (${g.messages})`))).join('');
    if (c.recent.length) body += hd(T('Recent messages')) + c.recent.map((r) => line(`<span class="m">${ymd(r.time).slice(5)} ${hm(r.time)}</span>  <span class="acc">${E(r.chat_name)}</span>: ${E(r.text)}`)).join('');
    body += gap + `<div class="pills">${['a alias', 't tags', 'N note', 'h hide', 'v reviewed'].map((h) => keyBtn(h[0], h)).join('')}</div>`;
    return panel('detail', `${T('Who is this?')} · ${a || c.name}`, kindName(c.kind) + (cv(c, 'reviewed') ? ' · ✓' : ''), '', body, S.pane === 1);
  },
  edit(f) {
    const c = conOf(S.con.cur);
    if (!c) return false;
    const v = cv(c, f);
    S.con.edit = { f, v: Array.isArray(v) ? v.join(', ') : v };
    return focusIn('edit');
  },
  save() {
    const c = conOf(S.con.cur), e = S.con.edit;
    (S.con.edits[cid(c)] ||= {})[e.f] = editVal(e);
    S.con.edit = null;
    toast(Tf('%s saved in this page only (a reload resets it)', T(e.f)), 'ok');
  },
  key(k) {
    const c = conOf(S.con.cur);
    if (k === '[' || k === ']') S.con.view = cycle(VIEWS, S.con.view, k === ']' ? 1 : -1);
    else if (k === 'a') return this.edit('alias');
    else if (k === 't') return this.edit('tags');
    else if (k === 'N') return this.edit('note');
    else if ((k === 'i' || k === 'x') && c && chatOf(cid(c))) {
      const ch = chatOf(cid(c));
      S.scope.marks[ch.key] = k === 'i' ? 'include' : 'exclude';
      toast(`${chatName(ch)} → ${T(scopeState(ch))}`);
    } else if ((k === 'h' || k === 'v') && c) { const f = k === 'h' ? 'hidden' : 'reviewed'; (S.con.edits[cid(c)] ||= {})[f] = !cv(c, f); }
    else if (k === 'n' || k === 'p') {
      const ids = this.ids(), d = k === 'n' ? 1 : -1;
      for (let i = 1; i <= ids.length; i++) {
        const id = ids[(ids.indexOf(S.con.cur) + d * i + ids.length * 2) % ids.length], x = conOf(id);
        if (!cv(x, 'alias') && !cv(x, 'reviewed') && !cv(x, 'hidden')) { S.con.cur = id; break; }
      }
    } else if (k === '/') return focusIn('con-q');
    else return false;
    return true;
  },
};

// ---- 4 Media ------------------------------------------------------------------
const MF = ['all', 'stored', 'missing', 'pending'], MT = ['all kinds', 'image', 'video', 'voice', 'file'];
const medOf = (id) => L.media.find((m) => String(m.id) === String(id));
const Media = {
  ids: () => L.media.filter((m) => (S.med.f === 'all' || m.status === S.med.f) && (S.med.t === 'all kinds' || m.role === S.med.t))
    .sort((a, b) => b.time - a.time).map((m) => String(m.id)),
  get: () => S.med.cur,
  set: (id) => { S.med.cur = id; },
  hints: ['↑↓ move', 'enter open', 'f status', 't kind', 'tab pane'],
  list(ids) {
    const head = `<div class="pills">${keyBtn('f', 'f ' + T(S.med.f))}<span class="f">·</span>${keyBtn('t', 't ' + T(S.med.t))}<span class="f">·</span><span>${E(Tf('%d shown', ids.length))}</span></div>`;
    const rows = ids.map((id) => {
      const m = medOf(id);
      return row(id, E(`${ymd(m.time)}  ${attLabel(m, m.message_text)}  ${m.chat_name}`), E(acct(m.source_id) + T(m.status)), id === S.med.cur, st(m.status));
    }).join('') || line(E(T('No attachments match. f and t change the filters, / searches; M rescans.')), 'm');
    return panel('list', T('Media'), '', head, rows, S.pane === 0);
  },
  detail() {
    const m = medOf(S.med.cur);
    if (!m) return panel('detail', T('Attachment'), '', '', line(E(T('Select an attachment to see where it is.')), 'm'), S.pane === 1);
    const label = attLabel(m, m.message_text), name = m.filename || label;
    const lab = label !== T(m.role) ? ` · ${label}` : '';
    let body = kv([
      ['chat', E(`${m.chat_name} (${m.chat}) · ${kindName(m.chat_kind)}`)], ['date', E(`${ymd(m.time)} ${hm(m.time)}`)],
      ['kind', E(T(m.role) + lab)], ['file', E(m.filename || '-')], ['size', E(human(m.size))],
      ['status', `<span class="${st(m.status)}">${E(T(m.status))}</span>`], ['vault', E(m.rel_path || '-')], ['message', E(m.message_text)],
    ]) + gap;
    if (m.status === 'stored') body += line(E(T('enter open · O reveal in Finder')), 'm');
    else if (m.status === 'pending') body += line(E(Tf('%s is pending (not decoded yet): press M to rescan, or see `chatvault media missing --pending`', name)), 'warn');
    else body += line(E(Tf('%s is missing: download it in WeChat, then press M to rescan', name)), 'warn');
    return panel('detail', T('Attachment'), '', '', body, S.pane === 1);
  },
  open() { if (medOf(S.med.cur)?.status === 'stored') toast(T('demo: the made-up files are not opened here')); },
  key(k) {
    if (k === 'f') S.med.f = cycle(MF, S.med.f);
    else if (k === 't') S.med.t = cycle(MT, S.med.t);
    else if (k === 'O') this.open();
    else if (k === 'M') refuse('rescan');
    else if (k === '/') return go(5), focusIn('srch');
    else return false;
    return true;
  },
};

// ---- 5 Search -----------------------------------------------------------------
function hits() {
  if (!words(S.srch.q).length) return [];
  const out = [];
  for (const c of real()) {
    for (const m of L.messages[c.key]) {
      const files = (m.attachments || []).map((a) => a.filename).filter(Boolean);
      if (matches(m.text + ' ' + files.join(' '), S.srch.q)) out.push({ m, c, files });
    }
  }
  return out.sort((a, b) => b.m.time - a.m.time);
}
const Search = {
  ids: () => hits().map((h) => String(h.m.id)),
  get: () => S.srch.cur,
  set: (id) => { S.srch.cur = id; },
  hints: ['/ search', '↑↓ move', 'enter open', 'esc back'],
  list(ids) {
    const all = hits(), q = S.srch.q;
    const rows = all.map(({ m, c, files }) => {
      const f = files.filter((n) => !m.text.includes(n));
      return row(String(m.id), `<span class="acc">${E(chatName(c))}</span> · ${E(who(m, c))}: ${hl(m.text, q)}${f.length ? ' ' + hl(`[${f.join(', ')}]`, q) : ''}`,
        E(acct(c.source_id) + ymd(m.time)), String(m.id) === S.srch.cur);
    }).join('') || line(E(T(q.trim() ? 'No messages match. c, t and H change the filters.' : "Type to search every chat's messages and file names; all words must match.")), 'm');
    return panel('list', T('Search'), q.trim() ? Tf('%d found', ids.length) : '', input('srch', q, T('/ search')), rows, S.pane === 0);
  },
  detail() {
    const h = hits().find((x) => String(x.m.id) === S.srch.cur);
    if (!h) return panel('detail', T('Context'), '', '', line(E(T("The selected message's day shows here; enter opens it in Chats.")), 'm'), S.pane === 1);
    const day = ymd(h.m.time);
    const body = L.messages[h.c.key].filter((m) => ymd(m.time) === day).map((m) => msgLine(m, h.c, S.srch.q, m.id === h.m.id)).join('') +
      gap + line(E(T("The selected message's day shows here; enter opens it in Chats.")), 'm');
    return panel('detail', chatName(h.c), dayHeading(h.m.time), '', body, S.pane === 1);
  },
  open() {
    const h = hits().find((x) => String(x.m.id) === S.srch.cur);
    if (h) jump(h.c.key, h.m.id);
  },
  key(k) {
    if (k !== '/') { S.srch.q += k; S.srch.cur = null; }
    return focusIn('srch');
  },
};
// jump opens a chat in Chats with one message highlighted.
function jump(key, mid) {
  const c = chatOf(key);
  S.scr = 2;
  S.chat.q = '';
  S.chat.kind = 'all';
  if (c.hidden) S.chat.hidden = true;
  S.chat.cur = key;
  S.chat.hit = mid;
  S.det = true;
  S.pane = 1;
}

// ---- 1 Curate -----------------------------------------------------------------
// A chat is in when an include mark puts it in, or its track (kind) takes every
// chat and no exclude mark leaves it out; the track's mode falls back to the account's.
const SK = ['direct', 'group', 'openim', 'official', 'system', 'other'];
const PK = { wechat: SK.slice(0, 4), qq: ['direct', 'group', 'system'] };
const SLICES = ['all', 'active', 'out', 'marked'];
const KS = { direct: 'dir', group: 'grp', official: 'off', openim: 'oim', system: 'sys', other: 'oth' }, KSZ = { official: '公号', openim: '企微' };
const kindShort = (k) => (lang === 'zh' ? KSZ[k] || T(k) : KS[k] || k);
const mark = (c) => S.scope.marks[c.key] ?? c.scope_mark;
const scp = (sid) => (S.scope.modes[sid] ||= { mode: src(sid).scope_mode || 'all', kinds: { ...src(sid).kind_modes } });
const trackMode = (sid, k) => scp(sid).kinds[k] || scp(sid).mode;
const inScope = (c) => { const m = mark(c); return m !== 'exclude' && (m === 'include' || trackMode(c.source_id, c.kind) === 'all'); };
const scopeState = (c) => (inScope(c) ? (c.skipped ? 'backfill' : 'in') : c.message_count > 0 ? 'out·kept' : 'out');
const preset = (sid) => { const s = scp(sid); return s.mode === 'selected' ? 'curated' : Object.values(s.kinds).includes('selected') ? 'custom' : 'full'; };
const srcChats = (sid) => L.chats.filter((c) => c.source_id === sid).sort((a, b) => b.message_count - a.message_count || (b.seen || 0) - (a.seen || 0));
const tracks = (sid) => { const p = PK[src(sid).platform] || SK, s = scp(sid); return ['', ...SK.filter((k) => p.includes(k) || s.kinds[k] || L.chats.some((c) => c.source_id === sid && c.kind === k))]; };
const curTrack = () => tracks(S.scope.src)[S.scope.tr] ?? '';
const inSlice = (c) => ({ all: true, active: inScope(c), out: !inScope(c), marked: !!mark(c) })[S.scope.slice];
const curMatch = (c) => {
  const t = [c.name, ce(c, 'alias'), ce(c, 'folder'), ce(c, 'note'), c.chat].join(' ').toLowerCase(), tags = ce(c, 'tags') || [];
  return words(S.scope.q).every((w) => (w[0] === '#' ? tags.some((x) => x.toLowerCase().startsWith(w.slice(1))) : t.includes(w)));
};
const glyph = (c) => (inScope(c) ? (mark(c) === 'include' ? '<span class="acc b">◆</span>' : '●') : c.message_count > 0 ? '<span class="m">◌</span>' : '<span class="f">·</span>');
const Curate = {
  ids: () => srcChats(S.scope.src).filter((c) => (!curTrack() || c.kind === curTrack()) && inSlice(c) && curMatch(c)).map((c) => c.key),
  get: () => S.scope.cur,
  set: (id) => { S.scope.cur = id; S.scope.edit = null; },
  hints: ['← → track', '↑↓ move', 'space pick', 'i include', 'x exclude', 'c clear', 'm track mode', 'P preset', 'u slice', 'tab card', '/ filter', 'a alias', 'f folder', 't tags', 'N note', 'C chat list', 'E export', 'A account'],
  list(ids) {
    const s = src(S.scope.src), sid = s.id, all = srcChats(sid), nIn = all.filter(inScope).length;
    const accts = `<div class="pills">${L.sources.map((x) => `<button type="button" data-act="src:${x.id}" class="${x.id === sid ? 'on' : ''}">${E(x.label)}</button>`).join('')}</div>`;
    const trs = `<div class="pills">${tracks(sid).map((k, i) => {
      const cs = all.filter((c) => !k || c.kind === k), n = cs.filter(inScope).length;
      const g = k ? (trackMode(sid, k) !== 'selected' ? '● ' : n ? '◐ ' : '○ ') : '';
      return `<button type="button" data-act="track:${i}" class="${i === S.scope.tr ? 'on' : ''}">${g}${E(T(k || 'All'))} ${n}/${cs.length}</button>`;
    }).join('')}</div>`;
    const back = all.filter((c) => scopeState(c) === 'backfill').length, cold = all.filter((c) => scopeState(c) === 'out·kept').length;
    let head = accts + trs + line(`<span class="acc b">${E(Tf('Curated %d / %d', nIn, all.length))}</span><span class="m">${E(T(' active → Sync · TUI · MCP'))} · ${E(Tf('preset %s', T(preset(sid))))}</span>` +
      (back ? ` <span class="warn">· ${E(Tf('backfill %d', back))}</span>` : '') + (cold ? ` <span class="m">· ${E(Tf(cold === 1 ? '%d cold archive' : '%d cold archives', cold))}</span>` : ''));
    head += line(keyBtn('u', Tf('u %s · %d listed', T(S.scope.slice), ids.length)) + (S.scope.pick.size ? `<span class="ok">${E(Tf(' · %d picked', S.scope.pick.size))}</span>` : ''), 'm');
    if (S.detailed) head += line(E(T('◆ curated by hand · ● in with its track · ◌ cold archive · · chat list only')), 'm');
    head += input('cur-q', S.scope.q, T('words, #tag'));
    const w = lang === 'zh' ? 11 : 8;
    const rows = ids.map((key) => {
      const c = chatOf(key), state = scopeState(c), f = ce(c, 'folder');
      let left = `${S.scope.pick.has(key) ? '<span class="ok">✓</span>' : '&nbsp;'} ${glyph(c)} ${f ? `<span class="m">${E(f)}/</span>` : ''}${E(chatName(c))}`;
      for (const t of ce(c, 'tags') || []) left += ` <span class="pend">#${E(t)}</span>`;
      const amt = c.message_count ? Tf('%d msgs', c.message_count) : Tf('seen %d', c.seen || 0);
      return row(key, left, E(fit(kindShort(c.kind), 5) + fit(T(state), w) + ' '.repeat(Math.max(0, 9 - cells(amt))) + amt), key === S.scope.cur,
        { backfill: 'warn', 'out·kept': 'm', out: 'm' }[state]);
    }).join('') || line(E(T('No chat here: ← → switch tracks, u the slice, esc clears the filter.')), 'm');
    const foot = gap + line(E(T('Curated chats are what sync stores, the TUI shows and MCP reads by default. Leaving one out keeps what the vault has (a cold archive); putting it back in backfills on the next sync.')), 'm');
    return panel('list', `${T('Curate')} · ${s.label}`, ids.length ? `${ids.indexOf(S.scope.cur) + 1}/${ids.length}` : '', head, rows + foot, S.pane === 0);
  },
  detail() {
    const c = chatOf(S.scope.cur);
    if (!c) return panel('detail', T('Curator card'), '', '', line(E(T('Select a chat to see why it is in or out.')), 'm'), S.pane === 1);
    const state = scopeState(c), mk = mark(c), sid = c.source_id, k = T(c.kind), sel = trackMode(sid, c.kind) === 'selected';
    let head, why;
    if (inScope(c) && mk === 'include') { head = T('◆ Curated by hand') + (sel ? Tf(" · overrides the %s track's default (off)", k) : ''); why = T('i put it in; c clears the mark'); }
    else if (inScope(c)) { head = Tf('● In with the %s track', k); why = scp(sid).kinds[c.kind] || scp(sid).mode !== 'all' ? Tf('the %s track takes every chat; x leaves this one out', k) : T('the account takes every chat; x leaves this one out'); }
    else {
      head = c.message_count > 0 ? Tf("◌ Cold archive · the vault keeps %d messages, out of sync and MCP's default view", c.message_count)
        : c.seen ? Tf('· Chat list only · about %d messages upstream, not synced', c.seen) : T('· Chat list only · not synced');
      why = mk === 'exclude' ? T('x left it out; c clears the mark') : Tf('the %s track takes only picked chats; i puts this one in', k);
    }
    let body = line(`<span class="${st(state) || 'm'} b">${E(head)}</span>`) + line(E(why), 'm');
    if (state === 'backfill') body += line(E(T('the next sync reads the account again to backfill it')), 'warn');
    const con = c.kind === 'direct' ? L.contacts.find((x) => x.source_id === sid && x.username === c.chat) : null, a = ce(c, 'alias'), tags = ce(c, 'tags') || [];
    body += gap + kv([
      ['id', E(c.chat)], ...(con ? [['remark', E(con.remark || '-')], ['nickname', E(con.nickname || '-')]] : []),
      ['alias', a ? `<span class="acc b">${E(a)}</span>` : `<span class="m">${E(T('none: press a'))}</span>`], ['folder', E(ce(c, 'folder') || '-')],
      ['tags', tags.length ? tags.map((t) => `<span class="pend">#${E(t)}</span>`).join(' ') : '-'], ['note', E(ce(c, 'note') || '-')],
      ['activity', E(c.first_time ? `${ymd(c.first_time)} → ${ymd(c.last_time)}` : '-')],
    ]) + editBox(S.scope.edit);
    if (con?.former_names?.length) body += hd(T('Earlier names')) + line(E(con.former_names.join(' · ')));
    if (!c.message_count) body += gap + line(E(T('The vault has no message of it: i puts it in and the next sync fetches them.')), 'm');
    else body += hd(T('Recent messages')) + (L.messages[c.key] || []).slice(-4).map((m) => msgLine(m, c, '', false, true)).join('') + line(E(T('enter opens the chat')), 'm');
    body += gap + `<div class="pills">${['i include', 'x exclude', 'c clear', 'm track mode', 'P preset'].map((h) => keyBtn(h[0], h)).join('')}</div>`;
    return panel('detail', `${T('Curator card')} · ${chatName(c)}`, `${kindShort(c.kind)} · ${T(state)}`, '', body, S.pane === 1);
  },
  edit(f) {
    const c = chatOf(S.scope.cur);
    if (!c) return false;
    const v = ce(c, f) ?? '';
    S.scope.edit = { f, v: Array.isArray(v) ? v.join(', ') : v };
    S.det = true; S.pane = 1;
    return focusIn('edit');
  },
  save() {
    const e = S.scope.edit;
    (S.scope.edits[S.scope.cur] ||= {})[e.f] = editVal(e);
    S.scope.edit = null;
    toast(Tf('%s saved in this page only (a reload resets it)', T(e.f)), 'ok');
  },
  pick(key) { const p = S.scope.pick; p.has(key) ? p.delete(key) : p.add(key); },
  open() { const c = chatOf(S.scope.cur); if (c?.message_count) jump(c.key, 0); },
  key(k) {
    const sid = S.scope.src, s = scp(sid), n = tracks(sid).length, tr = curTrack();
    const targets = S.scope.pick.size ? [...S.scope.pick] : S.scope.cur ? [S.scope.cur] : [];
    if (k === 'ArrowLeft' || k === 'ArrowRight' || k === '[' || k === ']') S.scope.tr = (S.scope.tr + (k === 'ArrowRight' || k === ']' ? 1 : -1) + n) % n;
    else if (k === 'u') S.scope.slice = cycle(SLICES, S.scope.slice);
    else if (k === ' ' && S.scope.cur) { this.pick(S.scope.cur); move(1); }
    else if ((k === 'i' || k === 'x' || k === 'c') && targets.length) {
      for (const key of targets) S.scope.marks[key] = { i: 'include', x: 'exclude', c: '' }[k];
      S.scope.pick.clear();
      if (targets.length === 1) toast(`${chatName(chatOf(targets[0]))} → ${T(scopeState(chatOf(targets[0])))}`);
    } else if (k === 'm') {
      if (!tr) return toast(T("m sets one track's mode: ← → pick a track first, or P switches the whole account"), 'warn'), true;
      const m = trackMode(sid, tr) === 'all' ? 'selected' : 'all';
      if (m === s.mode) delete s.kinds[tr]; else s.kinds[tr] = m;
      toast(Tf('track %s now takes %s', T(tr), T(m)));
    } else if (k === 'P') {
      const full = preset(sid) !== 'full';
      S.scope.modes[sid] = full ? { mode: 'all', kinds: {} } : { mode: 'selected', kinds: { direct: 'all' } };
      toast(T(full ? 'preset full: every chat syncs but the excluded ones' : 'preset curated: direct chats in, other tracks take only picked chats'));
    } else if (k === 'A') { S.scope.src = cycle(L.sources.map((x) => x.id), sid); S.scope.tr = 0; S.scope.pick.clear(); }
    else if (k === 'a') return this.edit('alias');
    else if (k === 'f') return this.edit('folder');
    else if (k === 't') return this.edit('tags');
    else if (k === 'N') return this.edit('note');
    else if (k === '/') return focusIn('cur-q');
    else if (k === 'C') refuse('chat list sync');
    else if (k === 'E') toast(T('demo: nothing is exported here'));
    else return false;
    return true;
  },
};

// ---- 6 Sources ----------------------------------------------------------------
const platName = (p) => (p === 'qq' ? 'QQ (NTQQ)' : T('WeChat'));
const Sources = {
  ids: () => L.sources.map((s) => String(s.id)),
  get: () => String(S.srcs.cur),
  set: (id) => { S.srcs.cur = +id; },
  hints: ['↑↓ move', 'K setup', 's sync', 'tab pane'],
  list() {
    let rows = '';
    for (const s of L.sources) {
      rows += line(`<span class="acc b">${E(platName(s.platform))}</span><span class="m"> · ${E(T('demo · made-up data'))}</span>`);
      rows += row(String(s.id), E(`  ${s.account} (${s.self})`), E(Tf('demo · %d msgs', s.messages)), s.id === S.srcs.cur, 'ok') + gap;
    }
    return panel('list', T('Sources · demo'), '', '', rows, S.pane === 0);
  },
  detail() {
    const s = src(S.srcs.cur);
    const check = (ok, name, detail) => line(`<span class="${ok ? 'ok' : 'm'}">${ok ? '✓' : '·'} ${E(T(name))}</span>`) + line(`  <span class="m">${E(T(detail))}</span>`);
    const body = line(`<span class="acc b">${E(platName(s.platform))}</span> <span class="chipo">${E(T('demo'))}</span>`) +
      line(E(T('Made-up sample account: nothing on this computer is read.')), 'm') +
      hd(T('Environment & version checks')) +
      check(true, 'Demo', 'This account and its messages are generated sample data in a temporary folder.') +
      check(false, 'Your apps', 'Not checked in the demo. Quit the demo and run chatvault to set up your own accounts.') +
      hd(Tf('Account %s', s.account)) +
      kv([['self', E(s.self)], ['state', `<span class="ok">${E(T('demo'))}</span>`],
        ['vault', E(Tf('%d chats · %d messages · ', s.chats, s.messages) + Tf('last sync %s', `${ymd(s.last_time)} ${hm(s.last_time)}`))],
        ['here', E(T('made up: nothing on this computer is read'))]]) +
      hd(T('How setup works')) +
      line(E("1. " + T("In your own vault, chatvault finds the app's local data and asks you to set the account up once."))) +
      line(E('2. ' + T('Then s syncs: messages are copied into one plaintext vault you own.'))) + gap +
      `<div class="pills ok">${keyBtn('K', 'K re-run setup')}${keyBtn('s', 's sync this account')}</div>`;
    return panel('detail', `${platName(s.platform)} · ${s.account}`, '', '', body, S.pane === 1);
  },
  key(k) {
    if (k === 'K' || k === 's') refuse(k === 'K' ? 'setup' : 'sync');
    else return false;
    return true;
  },
};

// ---- 7 Storage ----------------------------------------------------------------
const ent = (id) => {
  const e = L.storage.find((x) => x.id === id);
  return S.stor.cleaned.has(id) ? { ...e, bytes: 0, files: 0 } : e;
};
const tag = (e) => (e.protected ? 'protected' : e.auto_cleaned ? 'auto-cleaned' : e.safe ? 'safe' : 'optional');
const tagCls = (t) => ({ safe: 'ok', 'auto-cleaned': 'ok', optional: 'warn', protected: 'acc' })[t];
const sum = (f) => L.storage.map((e) => ent(e.id)).filter(f).reduce((n, e) => n + e.bytes, 0);
const Storage = {
  ids: () => L.storage.filter((e) => e.protected).concat(L.storage.filter((e) => !e.protected)).map((e) => e.id),
  get: () => S.stor.cur,
  set: (id) => { S.stor.cur = id; },
  hints: ['↑↓ move', 'd clean', 'X clean safe', 'r reset demo'],
  list() {
    const total = sum(() => true);
    let head = line(E(fit(T('vault total'), 13) + human(total)));
    head += line(E(fit(T('protected'), 13) + human(sum((e) => e.protected))));
    head += line(E(fit(T('reclaimable'), 13) + human(sum((e) => e.cleanable))) + ` · <span class="ok">${E(Tf('%s safe to clean', human(sum((e) => e.safe))))}</span>`);
    const group = (title, f) => hd(T(title)) + L.storage.filter(f).map((x) => {
      const e = ent(x.id), t = tag(e);
      return row(e.id, E(e.label), `${E(e.bytes || e.files ? human(e.bytes).padStart(9) : fit(T('empty'), 9))}  <span class="${tagCls(t)}">${E(T(t))}</span>`, e.id === S.stor.cur);
    }).join('');
    let rows = group('Protected vault data', (e) => e.protected) + group('Cache & working copies', (e) => !e.protected);
    if (S.stor.cleaned.size) rows += gap + `<div class="pills">${keyBtn('r', 'r reset demo')}</div>`;
    return panel('list', T('Storage · demo folder'), human(total), head, rows, S.pane === 0);
  },
  detail() {
    const e = ent(S.stor.cur), t = tag(e);
    let body = line(`<span class="acc b">${E(e.label)}</span>`) + line(E(e.path), 'm') +
      line(E(Tf('%s in %d files', human(e.bytes), e.files)) + `<span class="m"> · ${E(T(t))}</span>`) + line(E(e.summary));
    if (e.auto_cleaned && !e.bytes && !e.files) body += line(E(T('✓ auto-cleanup left zero residual files')), 'ok');
    body += line(E(e.impact), 'm');
    body += e.protected ? line(E(T('protected · never deleted')), 'acc') : e.bytes || e.files ? line(keyBtn('d', 'd clean this item'), 'warn') : line(E(T('already clean')), 'ok');
    body += line('─'.repeat(40), 'f');
    // the vault overview
    const msgs = L.sources.reduce((n, s) => n + s.messages, 0);
    body += hd(T('Vault overview')) + line(E(Tf('%d messages · %d chats · %d contacts', msgs, real().length, L.contacts.length)));
    const kinds = ['direct', 'group', 'official'].map((k) => { const cs = real().filter((c) => c.kind === k); return [k, cs.reduce((n, c) => n + c.message_count, 0), cs.length]; });
    const max = Math.max(...kinds.map((k) => k[1]));
    body += hd(T('Messages by kind')) + `<div class="bars">${kinds.map(([k, n, c]) => `<span>${E(fit(T(k), 9))}</span>${bar(n, max)}<span class="m">${E(Tf('%d · %d chats', n, c))}</span>`).join('')}</div>`;
    const by = (s) => L.media.filter((m) => m.status === s);
    const cnt = (s, cls) => { const ms = by(s); return `<span class="${cls}">${E(`${T(s)} ${ms.length}`)}${s === 'stored' ? E(` (${human(ms.reduce((n, m) => n + m.size, 0))})`) : ''}</span>`; };
    body += hd(T('Media')) + line(`${cnt('stored', 'ok')} · ${cnt('pending', 'pend')} · ${cnt('missing', 'warn')}`);
    const roles = [...new Set(L.media.map((m) => m.role))];
    body += `<div class="bars s4">${roles.map((r) => {
      const all = L.media.filter((m) => m.role === r), ok = all.filter((m) => m.status === 'stored').length;
      return `<span>${E(fit(T(r), 9))}</span>${bar(ok, all.length)}<span class="m">${E(Tf('%d/%d stored', ok, all.length))}</span>`;
    }).join('')}</div>`;
    body += hd(T('Exports')) + line(E(T('None, and none needed: exports are optional. This screen and MCP clients read the vault directly.')), 'm') +
      line(E(T('For Markdown or JSONL files as well: chatvault export add <name>')), 'm');
    body += hd(T('Backups')) + line(E(T('none: chatvault backup add')), 'm');
    return panel('detail', T('Details & vault overview'), '', '', body, S.pane === 1);
  },
  clean(e) {
    const note = e.note ? ` (${T(e.note)})` : '';
    S.stor.cleaned.add(e.id);
    return Tf('%s: freed %s in %d files', e.label, human(e.bytes), e.files) + note;
  },
  key(k) {
    const e = ent(S.stor.cur);
    if (k === 'd') {
      if (e.protected) toast(Tf('%s is protected and never deleted', e.label), 'warn');
      else if (!e.cleanable || (!e.bytes && !e.files)) toast(Tf('%s is already clean', e.label));
      else toast(this.clean(e), 'ok');
    } else if (k === 'X') {
      const todo = L.storage.map((x) => ent(x.id)).filter((x) => x.safe && (x.bytes || x.files));
      if (!todo.length) toast(T('safe cleanup: nothing to clean'));
      else {
        const b = todo.reduce((n, x) => n + x.bytes, 0), f = todo.reduce((n, x) => n + x.files, 0);
        todo.forEach((x) => this.clean(x));
        toast(Tf('safe cleanup: freed %s in %d files across %d items', human(b), f, todo.length), 'ok');
      }
    } else if (k === 'r' && S.stor.cleaned.size) { S.stor.cleaned.clear(); toast(T('demo storage reset: the cleaned items are back')); }
    else return false;
    return true;
  },
};

const SCR = [, Curate, Chats, Contacts, Media, Search, Sources, Storage];

// ---- frame: nav bar, tour, footer, guide -----------------------------------------
function nav() {
  const tabs = NAMES.slice(1).map((n, i) => `<button type="button" class="tab s${i + 1}${S.scr === i + 1 ? ' on' : ''}" data-scr="${i + 1}"><b>${i + 1}</b>${E(T(n))}</button>`).join('');
  return `<div class="bar"><span class="brand">chatvault</span>${tabs}<span class="sp"></span><span class="chip demo">${E(T('DEMO'))}</span>` +
    `<button type="button" class="chipo lang" data-act="lang" title="L"><b>L</b> ${lang === 'zh' ? 'English' : '中文'}</button></div>`;
}
function tourBar() {
  if (S.tour < 0) return '';
  const st = L.tour[S.tour], n = L.tour.length, last = S.tour === n - 1;
  return `<div class="tour"><div class="tk"><span class="th">${E(Tf('Tour %d/%d', S.tour + 1, n))} · ${E(st.title)}</span><span class="sp"></span>` +
    `<button type="button" data-act="tback"${S.tour ? '' : ' disabled'}>, ${E(T('back'))}</button><button type="button" data-act="tnext">. ${E(T(last ? 'finish' : 'next'))}</button>` +
    `<button type="button" data-act="tend">T ${E(T('end'))}</button></div><div class="tb">${E(st.body)}</div></div>`;
}
function footer(sc, status) {
  const hs = S.detailed ? sc.hints : sc.hints.slice(0, 4);
  const keys = hs.map((h) => `<span>${E(T(h))}</span>`).join(' · ');
  return `<div class="status ${status[1] || 'm'}">${E(status[0] || '')}</div><div class="keys">${keys} <span class="f">│</span> ` +
    `<button type="button" data-act="guide">${E(T('? keys'))}</button> · <span>${E(T('1-7 screens'))}</span> · <button type="button" data-act="hints"><b>I</b> ${E(T('I hints').slice(2))}</button> · <button type="button" data-act="tour">${E(T('T tour'))}</button></div>`;
}
function guide(sc) {
  const r = (k, d) => `<span class="acc">${E(k)}</span><span>${E(T(d))}</span>`;
  const body = hd(T('Everywhere')) + `<div class="kv">` + r('1', 'curate: choose the chats sync stores, the TUI shows and MCP reads') +
    r('2 3 4 5', 'browse: Chats, Contacts, Media, Search') + r('6 7', 'control: Sources (apps, accounts, setup), Storage (disk use, cleanup, exports)') +
    r('ctrl+k', 'search messages') + r('L', "中文 / English: switch the screen's language") + r('I', 'quiet or detailed hints') +
    r('T', 'take the guided tour of the seven screens (T again ends it)') + r('. ,', 'tour: next and back') +
    r('? / F1', 'this guide') + r('esc', 'close, go back') + `</div>` + gap + hd(T(NAMES[S.scr])) +
    `<div class="kv">${sc.hints.map((h) => { const [, k, d] = T(h).match(/^(\[ \]|← →|\S+) (.*)$/); return r(k, d); }).join('')}</div>`;
  return `<div class="modal" data-act="close"><section class="panel focus"><div class="ptitle"><span class="pt">${E(T('Keyboard guide'))}</span><span class="pi">esc</span></div><div class="scroll">${body}</div></section></div>`;
}

function statusFor() {
  const ed = edSt()?.edit;
  if (S.scr === 5 && S.srch.q.trim()) return [Tf('%d found', Search.ids().length)];
  if (ed) return [Tf('%s: enter keeps, esc cancels', T(ed.f)), 'acc'];
  return [''];
}

function render() {
  if (!L) return;
  const sc = SCR[S.scr], ids = sc.ids();
  if (!ids.includes(sc.get())) sc.set(ids[0] ?? null);
  const fe = document.activeElement, fid = fe?.dataset?.in, pos = fe?.selectionStart;
  let h = nav() + tourBar();
  if (S.detailed) h += `<div class="intro">${E(T(INTRO[S.scr]))}</div>`;
  h += `<div class="body${sc.wide ? ' wide' : ''}">${sc.list(ids)}${sc.detail()}</div>` + footer(sc, statusFor());
  if (S.toast) h += `<div class="toast ${S.toast.cls}">${E(S.toast.text)}</div>`;
  if (S.guide) h += guide(sc);
  app.className = `term s${S.scr}${S.det ? ' det' : ''}`;
  app.innerHTML = h;
  const want = S.focus || fid;
  S.focus = null;
  const n = want && app.querySelector(`[data-in="${want}"]`);
  if (n) {
    n.focus();
    const p = want === fid ? pos : n.value.length;
    n.setSelectionRange(p, p);
  }
  app.querySelectorAll('.row.sel, .msg.hit').forEach((n) => n.scrollIntoView({ block: 'nearest' }));
}

// ---- input --------------------------------------------------------------------------
// focusIn asks the next render to put the caret in a text field.
function focusIn(id) {
  S.focus = id;
  return true;
}
function go(n) {
  if (n !== S.scr) { S.scr = n; S.det = false; S.pane = 0; S.con.edit = S.scope.edit = null; }
}
// edSt is the state that holds the screen's field edit, if it has one.
const edSt = () => (S.scr === 1 ? S.scope : S.scr === 3 ? S.con : null);
function move(d) {
  const sc = SCR[S.scr], ids = sc.ids();
  if (!ids.length) return;
  const i = ids.indexOf(sc.get());
  sc.set(ids[Math.min(ids.length - 1, Math.max(0, i < 0 ? 0 : i + d))]);
}
function open() {
  const sc = SCR[S.scr];
  sc.open?.();
  if (S.scr !== 5 && !sc.wide) { S.det = true; S.pane = 1; }
}
function tourGo(i) {
  const stop = L.tour[i];
  if (!stop) return;
  S.tour = i;
  go(stop.screen);
  S.guide = false;
  if (stop.chat) { S.chat.kind = 'all'; S.chat.q = ''; S.chat.cur = stop.chat; S.chat.hit = 0; }
  if (stop.screen === 3) { S.con.view = 'all'; S.con.q = ''; S.con.cur = cid(L.contacts.find((c) => c.username === chatOf(L.tour.find((s) => s.chat)?.chat)?.chat) || L.contacts[0]); }
  if (stop.query) { S.srch.q = stop.query; S.srch.cur = null; }
  if (stop.source) { // Curate: the account, on the group in the cold archive
    Object.assign(S.scope, { src: stop.source, tr: 0, slice: 'all', q: '' });
    S.scope.pick.clear();
    S.scope.cur = srcChats(stop.source).find((c) => c.kind === 'group' && scopeState(c) === 'out·kept')?.key ?? null;
  }
}
function tourEnd() { S.tour = -1; toast(T('tour ended · T takes it again')); }
const tourQuery = (l) => l?.tour.find((s) => s.query)?.query;
function setLang(l) {
  const old = L;
  lang = l;
  L = D[lang];
  if (old && S.srch.q === tourQuery(old)) S.srch.q = tourQuery(L); // keep the tour's search in step
  document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  document.querySelectorAll('[data-i18n]').forEach((n) => { n.textContent = T(n.dataset.i18n); });
  $('#copied').textContent = T('copy');
}

const ACT = {
  lang() { setLang(lang === 'zh' ? 'en' : 'zh'); toast(Tf('language: %s · L switches back', lang === 'zh' ? '中文' : 'English')); },
  hints() { S.detailed = !S.detailed; toast(T(S.detailed ? 'hints: detailed · I makes them quiet' : 'hints: quiet · I shows more')); },
  guide() { S.guide = !S.guide; },
  close() { S.guide = false; },
  tour() { S.tour < 0 ? tourGo(0) : tourEnd(); },
  tnext() { S.tour < 0 ? tourGo(0) : S.tour === L.tour.length - 1 ? tourEnd() : tourGo(S.tour + 1); },
  tback() { if (S.tour > 0) tourGo(S.tour - 1); },
  tend() { tourEnd(); },
  back() { S.det = false; S.pane = 0; },
  hidden() { S.chat.hidden = !S.chat.hidden; },
};

// key handles one key press outside a text field; true means re-render.
function key(k) {
  if (S.guide) { if (k === 'Escape' || k === '?' || k === 'F1') S.guide = false; return true; }
  if (k.length === 1 && k >= '1' && k <= '7') { go(+k); return true; }
  const sc = SCR[S.scr];
  // On Search, letters start the query, as the terminal's search box does.
  if (S.scr === 5 && k.length === 1 && !/[LIT?.,<> ]/.test(k)) return Search.key(k);
  switch (k) {
    case 'ArrowDown': case 'j': move(1); return true;
    case 'ArrowUp': case 'k': move(-1); return true;
    case 'PageDown': move(10); return true;
    case 'PageUp': move(-10); return true;
    case 'Home': move(-1e9); return true;
    case 'End': move(1e9); return true;
    case 'Enter': open(); return true;
    case 'Tab': S.pane = 1 - S.pane; S.det = S.pane === 1; return true;
    case 'Escape':
      if (S.det || S.pane) ACT.back();
      else if (S.scr === 2 && (S.chat.hit || S.chat.q)) { S.chat.hit = 0; S.chat.q = ''; }
      else if (S.scr === 1 && S.scope.pick.size) S.scope.pick.clear();
      else if (S.scr === 1) S.scope.q = '';
      return true;
    case 'L': ACT.lang(); return true;
    case 'I': ACT.hints(); return true;
    case 'T': ACT.tour(); return true;
    case '.': case '>': if (S.tour >= 0) { ACT.tnext(); return true; } break;
    case ',': case '<': if (S.tour >= 0) { ACT.tback(); return true; } break;
    case '?': case 'F1': S.guide = true; return true;
  }
  return sc.key(k);
}

function onKey(e) {
  const t = e.target, id = t.dataset?.in;
  if (!L || e.metaKey || e.altKey) return;
  if (t !== document.body && !app.contains(t) && (t.closest('a,input') || /^(Tab|Enter| )$/.test(e.key))) return; // the page's own links and buttons
  if (e.ctrlKey) {
    if (e.key === 'k') { e.preventDefault(); go(5); focusIn('srch'); render(); }
    if (e.key === 'a' && S.scr === 1 && !id) { e.preventDefault(); Curate.ids().forEach((k) => S.scope.pick.add(k)); render(); }
    return;
  }
  if (id) {
    if (e.isComposing) return;
    if (e.key === 'Escape' || e.key === 'Enter') {
      e.preventDefault();
      if (id === 'edit') { if (e.key === 'Enter') SCR[S.scr].save(); else edSt().edit = null; }
      else if (id === 'srch' && e.key === 'Enter') { t.blur(); Search.open(); }
      else if (e.key === 'Escape' && id !== 'srch') { if (id === 'chat-q') S.chat.q = ''; else if (id === 'cur-q') S.scope.q = ''; else S.con.q = ''; }
      t.blur();
      app.focus();
      render();
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      move(e.key === 'ArrowDown' ? 1 : -1);
      render();
    }
    return;
  }
  if (t.closest?.('a') || (t.tagName === 'BUTTON' && (e.key === 'Enter' || e.key === ' '))) return;
  if (key(e.key) !== false) { e.preventDefault(); render(); }
}

function onInput(e) {
  const id = e.target.dataset?.in;
  if (!id) return;
  const v = e.target.value;
  if (id === 'chat-q') S.chat.q = v;
  else if (id === 'con-q') S.con.q = v;
  else if (id === 'cur-q') S.scope.q = v;
  else if (id === 'srch') { S.srch.q = v; S.srch.cur = null; }
  else if (id === 'edit') { edSt().edit.v = v; return; }
  if (!e.isComposing) render();
}

function onClick(e) {
  const t = e.target;
  const a = t.closest('[data-act],[data-scr],[data-k],[data-id],.msg[data-mid]');
  if (!a) return;
  if (a.dataset.act === 'theme') return theme(true);
  if (a.dataset.act === 'copy') return copy();
  if (!L) return;
  if (a.dataset.act === 'close' && t !== a) return; // a click inside the guide
  const [act, arg] = (a.dataset.act || '').split(':');
  if (act === 'kind') S.chat.kind = arg;
  else if (act === 'view') S.con.view = arg;
  else if (act === 'src') { S.scope.src = +arg; S.scope.tr = 0; S.scope.pick.clear(); }
  else if (act === 'track') S.scope.tr = +arg;
  else if (ACT[act]) ACT[act]();
  else if (a.dataset.scr) { go(+a.dataset.scr); if (S.scr === 5) focusIn('srch'); }
  else if (a.dataset.k) key(a.dataset.k);
  else if (a.dataset.id) {
    const sc = SCR[S.scr], was = sc.get() === a.dataset.id;
    sc.set(a.dataset.id);
    if (S.scr === 1) { if (was) Curate.pick(a.dataset.id); else if (narrow.matches) { S.det = true; S.pane = 1; } } // a second click picks
    else if (S.scr === 5 ? was : !sc.wide) open();
  } else if (a.dataset.mid && S.scr === 5) jump(a.dataset.chat, +a.dataset.mid);
  else return;
  if (!t.closest('input')) app.focus({ preventScroll: true });
  render();
}

// ---- page: theme, embed, copy, load -----------------------------------------------------
const dark = matchMedia('(prefers-color-scheme: dark)'), narrow = matchMedia('(max-width: 859px)');
let themeSet = Q.get('theme');
function theme(toggle) {
  if (toggle) themeSet = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  document.documentElement.dataset.theme = themeSet === 'dark' || themeSet === 'light' ? themeSet : dark.matches ? 'dark' : 'light';
}
function copy() {
  const text = $('#brew').textContent;
  const done = () => { $('#copied').textContent = T('copied ✓'); setTimeout(() => { $('#copied').textContent = T('copy'); }, 1600); };
  if (navigator.clipboard) return navigator.clipboard.writeText(text).then(done, () => {});
  const r = document.createRange(); // no clipboard API (plain http): select it for ⌘C
  r.selectNodeContents($('#brew'));
  getSelection().removeAllRanges();
  getSelection().addRange(r);
}

theme(false);
dark.addEventListener('change', () => theme(false));
if (Q.get('embed') === '1') document.body.classList.add('embed');
document.addEventListener('keydown', onKey);
document.addEventListener('click', onClick);
app.addEventListener('input', onInput);
app.addEventListener('compositionend', onInput);

fetch('data.json').then((r) => r.json()).then((d) => {
  D = d;
  setLang(lang);
  if (Q.get('tour') !== '0') tourGo(0);
  render();
  if (Q.get('embed') !== '1') app.focus({ preventScroll: true });
}).catch(() => {
  app.innerHTML = `<p class="loading">${E(T('Could not load data.json: serve this folder over http (see README.md).'))}</p>`;
});
