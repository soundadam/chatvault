package vault

// migrations[i] takes the vault from schema version i to i+1 (PRAGMA
// user_version). Released migrations are never edited: a change of layout
// is a new entry at the end. docs/data-model.md describes the tables.
var migrations = []string{
	// 1: the first layout.
	`
CREATE TABLE sources (
    id       INTEGER PRIMARY KEY,
    platform TEXT NOT NULL,          -- 'wechat'
    account  TEXT NOT NULL,          -- the platform's account directory or ID
    self     TEXT,                   -- the account's own username
    UNIQUE (platform, account)
);

CREATE TABLE runs (
    id           INTEGER PRIMARY KEY,
    source_id    INTEGER NOT NULL REFERENCES sources(id),
    started_at   INTEGER NOT NULL,   -- unix seconds
    finished_at  INTEGER,
    tool_version TEXT,
    added        INTEGER NOT NULL DEFAULT 0,
    revised      INTEGER NOT NULL DEFAULT 0
);

-- Layer 1, imported: only ever added to. A message is first seen once; when
-- the platform later shows it different (recalled, edited, status changed),
-- the new form goes to revisions and this row keeps the original.
CREATE TABLE messages (
    id          INTEGER PRIMARY KEY,
    source_id   INTEGER NOT NULL REFERENCES sources(id),
    chat        TEXT NOT NULL,       -- the conversation's username
    msg_key     TEXT NOT NULL,       -- stable identity, see Message.Key
    server_id   INTEGER,
    local_id    INTEGER,
    sort_seq    INTEGER,
    type        INTEGER NOT NULL,    -- low 32 bits of WeChat's local_type
    subtype     INTEGER NOT NULL,    -- high 32 bits (the appmsg type for 49)
    time        INTEGER NOT NULL,    -- unix seconds
    sender      TEXT,                -- sender username, NULL if unknown
    content     BLOB,                -- as stored by the platform (maybe zstd)
    source_xml  BLOB,
    packed_info BLOB,
    origin      TEXT,                -- the platform file it came from
    hash        BLOB NOT NULL,       -- of type and content, to spot revisions
    run_id      INTEGER NOT NULL REFERENCES runs(id),
    UNIQUE (source_id, chat, msg_key)
);
CREATE INDEX messages_chat_time ON messages (source_id, chat, time);
CREATE INDEX messages_run ON messages (run_id);

CREATE TABLE revisions (
    message_id  INTEGER NOT NULL REFERENCES messages(id),
    run_id      INTEGER NOT NULL REFERENCES runs(id),
    type        INTEGER NOT NULL,
    subtype     INTEGER NOT NULL,
    content     BLOB,
    source_xml  BLOB,
    hash        BLOB NOT NULL,
    PRIMARY KEY (message_id, hash)
);
CREATE INDEX revisions_run ON revisions (run_id);

-- Contacts and group names as last seen; contact_history keeps each
-- distinct earlier form, so renames are not lost.
CREATE TABLE contacts (
    source_id INTEGER NOT NULL REFERENCES sources(id),
    username  TEXT NOT NULL,
    name      TEXT,                  -- remark, else nickname, else alias
    remark    TEXT,
    nickname  TEXT,
    alias     TEXT,
    raw       TEXT NOT NULL,         -- every non-blob column, as JSON
    run_id    INTEGER NOT NULL REFERENCES runs(id),
    PRIMARY KEY (source_id, username)
);
CREATE TABLE contact_history (
    source_id INTEGER NOT NULL,
    username  TEXT NOT NULL,
    run_id    INTEGER NOT NULL,
    raw       TEXT NOT NULL,
    PRIMARY KEY (source_id, username, run_id)
);

-- Layer 2, derived: rebuilt whenever the parser version moves on.
CREATE TABLE chats (
    source_id     INTEGER NOT NULL,
    chat          TEXT NOT NULL,
    kind          TEXT NOT NULL,     -- direct, group, official, openim, other
    first_time    INTEGER,
    last_time     INTEGER,
    message_count INTEGER NOT NULL,
    PRIMARY KEY (source_id, chat)
);
CREATE TABLE parsed (
    message_id INTEGER PRIMARY KEY REFERENCES messages(id),
    parser     INTEGER NOT NULL,     -- parse.Version that wrote the row
    kind       TEXT NOT NULL,        -- text, image, link, file, quote, system, ...
    text       TEXT,                 -- readable form
    data       TEXT,                 -- kind-specific fields, JSON
    sender     TEXT                  -- sender from a group message's text prefix
);
CREATE INDEX parsed_parser ON parsed (parser);

-- Layer 3, the user's own: never written by an import.
CREATE TABLE chat_prefs (
    source_id  INTEGER NOT NULL,
    chat       TEXT NOT NULL,
    alias      TEXT,                 -- overrides the contact name everywhere
    folder     TEXT,                 -- groups chats in exports, e.g. family/
    hidden     INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (source_id, chat)
);

-- Export targets and the files each one wrote, so an export can redo only
-- what changed and remove what it no longer produces.
CREATE TABLE exports (
    name       TEXT PRIMARY KEY,
    format     TEXT NOT NULL,        -- jsonl, md
    dir        TEXT NOT NULL,
    config     TEXT NOT NULL,        -- JSON; a change rebuilds the target
    run_id     INTEGER NOT NULL DEFAULT 0,   -- newest run exported
    parser     INTEGER NOT NULL DEFAULT 0,
    prefs_at   INTEGER NOT NULL DEFAULT 0,   -- newest chat_prefs.updated_at seen
    updated_at INTEGER
);
CREATE TABLE export_files (
    export   TEXT NOT NULL REFERENCES exports(name),
    path     TEXT NOT NULL,          -- relative to the target's dir
    source_id INTEGER NOT NULL,
    chat     TEXT NOT NULL,
    month    TEXT NOT NULL,          -- YYYY-MM
    messages INTEGER NOT NULL,
    PRIMARY KEY (export, path)
);
CREATE INDEX export_files_chat ON export_files (export, source_id, chat, month);
`,
	// 2: backup targets.
	`
-- Backup targets: a directory that gets a compressed (and, with recipients,
-- age-encrypted) copy of vault.sqlite whenever the vault changed.
CREATE TABLE backups (
    name       TEXT PRIMARY KEY,
    dir        TEXT NOT NULL,
    config     TEXT NOT NULL,        -- JSON: recipients, keep
    state      TEXT NOT NULL DEFAULT '',  -- what the vault held at the last backup
    last_file  TEXT,
    updated_at INTEGER
);
`,
	// 3: media attachments and incremental export tracking for stored assets.
	`
CREATE TABLE attachments (
    id          INTEGER PRIMARY KEY,
    message_id  INTEGER NOT NULL REFERENCES messages(id),
    source_id   INTEGER NOT NULL REFERENCES sources(id),
    role        TEXT NOT NULL,            -- file, video, thumb, voice, image
    variant     TEXT NOT NULL DEFAULT '', -- hd, std, thumb, orig
    status      TEXT NOT NULL,            -- stored, pending, missing
    sha256      TEXT,                     -- lowercase hex digest when stored
    ext         TEXT,                     -- lowercase extension without leading dot
    filename    TEXT,                     -- display filename when known
    size        INTEGER NOT NULL DEFAULT 0,
    rel_path    TEXT,                     -- relative to vault dir, e.g. media/ab/abcdef....pdf
    source_path TEXT,                     -- relative path inside the platform account dir
    updated_at  INTEGER NOT NULL,
    UNIQUE (message_id, role)
);
CREATE INDEX attachments_source_status ON attachments (source_id, role, status);
CREATE INDEX attachments_updated ON attachments (updated_at);

ALTER TABLE exports ADD COLUMN media_at INTEGER NOT NULL DEFAULT 0;
`,
	// 4: contact organisation. Tags, a note and the review snapshot do not
	// change exports, so setting them alone leaves chat_prefs.updated_at
	// (UnixNano, compared with exports.prefs_at) as it was.
	`
ALTER TABLE chat_prefs ADD COLUMN tags TEXT;          -- normalised, comma-separated: work,audio
ALTER TABLE chat_prefs ADD COLUMN note TEXT;          -- free-form user note
ALTER TABLE chat_prefs ADD COLUMN reviewed_name TEXT; -- contacts.name when last reviewed
ALTER TABLE chat_prefs ADD COLUMN reviewed_at INTEGER; -- unix seconds of that review
`,
	// 5: full-text search index. Derived (layer 2) like parsed: one row per
	// parsed message, rowid = messages.id, kept current by Reparse and
	// UpsertAttachments. An existing vault's rows are indexed in batches by
	// EnsureSearchIndex; until search_state.complete is 1, Search scans.
	`
CREATE VIRTUAL TABLE messages_fts USING fts5(
    text,   -- parsed.text
    files,  -- the message's attachment filenames, space-separated
    content = '', contentless_delete = 1, tokenize = 'trigram'
);
CREATE TABLE search_state (
    id       INTEGER PRIMARY KEY CHECK (id = 1),
    upto     INTEGER NOT NULL DEFAULT 0, -- parsed rows through this message_id are indexed
    complete INTEGER NOT NULL DEFAULT 0  -- 1 once every parsed row is
);
INSERT INTO search_state (id, upto, complete) SELECT 1, 0, NOT EXISTS (SELECT 1 FROM parsed);
`,
	// 6: UI view preferences. The user's saved defaults for the interactive
	// screen's list filters (see uiprefs.go). They change neither exports nor
	// chat_prefs.updated_at; backups hash them into their state.
	`
CREATE TABLE ui_prefs (
    key        TEXT PRIMARY KEY,      -- e.g. view.chats, view.contacts
    value      TEXT NOT NULL,         -- JSON
    updated_at INTEGER NOT NULL       -- unix seconds of the last change
);
`,
	// 7: multi-platform parsing contract and stable read-only SQL views.
	// - parsed.recalled moves recall semantics into the derived layer (backfilled
	//   for existing WeChat rows without forcing a full reparse).
	// - exports.parser_versions records per-platform parser versions (JSON map)
	//   so bumping one platform's parser does not rebuild another platform's files.
	// - v_sources, v_chats, v_messages, v_attachments form the stable read-only
	//   SQL contract for external tools and MCP readers (see docs/vault-contract.md).
	`
ALTER TABLE parsed ADD COLUMN recalled INTEGER NOT NULL DEFAULT 0;
UPDATE parsed SET recalled = 1
 WHERE EXISTS (SELECT 1 FROM revisions r WHERE r.message_id = parsed.message_id AND r.type = 10000);

ALTER TABLE exports ADD COLUMN parser_versions TEXT NOT NULL DEFAULT '';

CREATE VIEW v_sources AS
SELECT s.id,
       s.platform,
       s.account,
       coalesce(s.self, '') AS self,
       (SELECT count(*) FROM chats c WHERE c.source_id = s.id) AS chat_count,
       (SELECT coalesce(sum(message_count), 0) FROM chats c WHERE c.source_id = s.id) AS message_count,
       (SELECT coalesce(max(finished_at), 0) FROM runs r WHERE r.source_id = s.id) AS last_run_at
FROM sources s;

CREATE VIEW v_chats AS
SELECT c.source_id,
       s.platform,
       s.account,
       c.chat,
       c.kind,
       coalesce(nullif(p.alias, ''), nullif(ct.name, ''), c.chat) AS display_name,
       coalesce(p.alias, '') AS alias,
       coalesce(ct.name, '') AS contact_name,
       coalesce(p.folder, '') AS folder,
       coalesce(p.hidden, 0) AS hidden,
       coalesce(p.tags, '') AS tags,
       coalesce(p.note, '') AS note,
       c.message_count,
       coalesce(c.first_time, 0) AS first_time,
       coalesce(c.last_time, 0) AS last_time
FROM chats c
JOIN sources s ON s.id = c.source_id
LEFT JOIN contacts ct ON ct.source_id = c.source_id AND ct.username = c.chat
LEFT JOIN chat_prefs p ON p.source_id = c.source_id AND p.chat = c.chat;

CREATE VIEW v_messages AS
SELECT m.id,
       m.source_id,
       s.platform,
       s.account,
       m.chat,
       coalesce(c.kind, '') AS chat_kind,
       m.time,
       coalesce(m.sender, pa.sender, '') AS sender,
       coalesce(nullif(sp.alias, ''), nullif(sct.name, ''), coalesce(m.sender, pa.sender, '')) AS sender_name,
       coalesce(pa.kind, 'pending') AS kind,
       coalesce(pa.text, '') AS text,
       coalesce(pa.data, '') AS data,
       coalesce(pa.recalled, 0) AS recalled
FROM messages m
JOIN sources s ON s.id = m.source_id
LEFT JOIN parsed pa ON pa.message_id = m.id
LEFT JOIN chats c ON c.source_id = m.source_id AND c.chat = m.chat
LEFT JOIN contacts sct ON sct.source_id = m.source_id AND sct.username = coalesce(m.sender, pa.sender)
LEFT JOIN chat_prefs sp ON sp.source_id = m.source_id AND sp.chat = coalesce(m.sender, pa.sender);

CREATE VIEW v_attachments AS
SELECT a.id,
       a.message_id,
       a.source_id,
       s.platform,
       s.account,
       m.chat,
       a.role,
       a.variant,
       a.status,
       coalesce(a.filename, '') AS filename,
       coalesce(a.ext, '') AS ext,
       a.size,
       coalesce(a.rel_path, '') AS rel_path,
       coalesce(a.sha256, '') AS sha256
FROM attachments a
JOIN sources s ON s.id = a.source_id
JOIN messages m ON m.id = a.message_id;
`,
	// 8: selective sync. sync_scope holds a source's mode ('all', the default
	// when there is no row, or 'selected', a whitelist) and sync_scope_chats
	// the per-chat include / exclude marks: user settings (layer 3), keyed by
	// source_id, which `sync --catalog` creates before any message is taken.
	// chat_catalog is sync bookkeeping: every chat a source offered to the
	// vault, with skipped = 1 once some of its messages were left out by the
	// scope, so re-including it can make the next sync re-read the source.
	// v_chat_scope is the read-only contract view over the three.
	`
CREATE TABLE sync_scope (
    source_id  INTEGER PRIMARY KEY REFERENCES sources(id),
    mode       TEXT NOT NULL DEFAULT 'all' CHECK (mode IN ('all', 'selected')),
    updated_at INTEGER NOT NULL      -- unix seconds of the last change
);
CREATE TABLE sync_scope_chats (
    source_id  INTEGER NOT NULL REFERENCES sources(id),
    chat       TEXT NOT NULL,
    mark       TEXT NOT NULL CHECK (mark IN ('include', 'exclude')),
    updated_at INTEGER NOT NULL,     -- unix seconds
    PRIMARY KEY (source_id, chat)
);
CREATE TABLE chat_catalog (
    source_id  INTEGER NOT NULL REFERENCES sources(id),
    chat       TEXT NOT NULL,
    kind       TEXT NOT NULL,
    seen       INTEGER NOT NULL DEFAULT 0, -- most messages one run was offered
    first_time INTEGER,
    last_time  INTEGER,
    skipped    INTEGER NOT NULL DEFAULT 0, -- 1: messages were left out since the last full read
    run_id     INTEGER NOT NULL,           -- the last run that was offered the chat
    PRIMARY KEY (source_id, chat)
);

CREATE VIEW v_chat_scope AS
WITH ids AS (
    SELECT source_id, chat FROM chats
    UNION SELECT source_id, chat FROM chat_catalog
    UNION SELECT source_id, chat FROM sync_scope_chats
)
SELECT ids.source_id,
       s.platform,
       s.account,
       ids.chat,
       coalesce(c.kind, cc.kind, '') AS kind,
       coalesce(sc.mode, 'all') AS mode,
       coalesce(x.mark, '') AS mark,
       CASE WHEN x.mark = 'exclude' THEN 0
            WHEN coalesce(sc.mode, 'all') = 'all' THEN 1
            WHEN x.mark = 'include' THEN 1
            ELSE 0 END AS in_scope,
       coalesce(c.message_count, 0) AS message_count,
       coalesce(cc.seen, 0) AS seen,
       coalesce(cc.skipped, 0) AS skipped,
       max(coalesce(c.last_time, 0), coalesce(cc.last_time, 0)) AS last_time
FROM ids
JOIN sources s ON s.id = ids.source_id
LEFT JOIN chats c ON c.source_id = ids.source_id AND c.chat = ids.chat
LEFT JOIN chat_catalog cc ON cc.source_id = ids.source_id AND cc.chat = ids.chat
LEFT JOIN sync_scope sc ON sc.source_id = ids.source_id
LEFT JOIN sync_scope_chats x ON x.source_id = ids.source_id AND x.chat = ids.chat;
`,
	// 9: per-kind scope. sync_scope_kinds overrides a source's mode for one
	// chat kind (direct, group, openim, official, system, other): user
	// settings (layer 3). A chat's own mark still wins, then its kind's mode,
	// then the source's. v_chat_scope keeps its twelve columns in order and
	// adds kind_mode, the kind's override or ''. With no sync_scope_kinds
	// rows it decides exactly as v8 did.
	`
CREATE TABLE sync_scope_kinds (
    source_id  INTEGER NOT NULL REFERENCES sources(id),
    kind       TEXT NOT NULL,
    mode       TEXT NOT NULL CHECK (mode IN ('all', 'selected')),
    updated_at INTEGER NOT NULL,     -- unix seconds
    PRIMARY KEY (source_id, kind)
);

DROP VIEW v_chat_scope;
CREATE VIEW v_chat_scope AS
WITH ids AS (
    SELECT source_id, chat FROM chats
    UNION SELECT source_id, chat FROM chat_catalog
    UNION SELECT source_id, chat FROM sync_scope_chats
),
base AS (
    SELECT ids.source_id,
           s.platform,
           s.account,
           ids.chat,
           coalesce(nullif(c.kind, ''), nullif(cc.kind, ''), '') AS kind,
           coalesce(sc.mode, 'all') AS mode,
           coalesce(x.mark, '') AS mark,
           coalesce(c.message_count, 0) AS message_count,
           coalesce(cc.seen, 0) AS seen,
           coalesce(cc.skipped, 0) AS skipped,
           max(coalesce(c.last_time, 0), coalesce(cc.last_time, 0)) AS last_time
    FROM ids
    JOIN sources s ON s.id = ids.source_id
    LEFT JOIN chats c ON c.source_id = ids.source_id AND c.chat = ids.chat
    LEFT JOIN chat_catalog cc ON cc.source_id = ids.source_id AND cc.chat = ids.chat
    LEFT JOIN sync_scope sc ON sc.source_id = ids.source_id
    LEFT JOIN sync_scope_chats x ON x.source_id = ids.source_id AND x.chat = ids.chat
)
SELECT b.source_id,
       b.platform,
       b.account,
       b.chat,
       b.kind,
       b.mode,
       b.mark,
       CASE WHEN b.mark = 'exclude' THEN 0
            WHEN b.mark = 'include' THEN 1
            WHEN coalesce(sk.mode, b.mode, 'all') = 'all' THEN 1
            ELSE 0 END AS in_scope,
       b.message_count,
       b.seen,
       b.skipped,
       b.last_time,
       coalesce(sk.mode, '') AS kind_mode
FROM base b
LEFT JOIN sync_scope_kinds sk ON sk.source_id = b.source_id AND sk.kind = b.kind;
`,
}
