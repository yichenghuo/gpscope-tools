-- Run inside the gpscope schema, with a single writer per database.
CREATE SCHEMA IF NOT EXISTS gpscope;
SET LOCAL search_path TO gpscope;

CREATE TABLE IF NOT EXISTS crawl_state (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    account_digest bytea CHECK (octet_length(account_digest) = 32),
    resume_after timestamptz
);
INSERT INTO crawl_state DEFAULT VALUES ON CONFLICT DO NOTHING;

-- The two job types share a FIFO. Resolving aliases never resets a history cursor.
CREATE SEQUENCE IF NOT EXISTS frontier_order;
CREATE TABLE IF NOT EXISTS peers (
    peer_id bigint PRIMARY KEY CHECK (peer_id > 0),
    kind text NOT NULL CHECK (kind IN ('broadcast', 'megagroup')),
    username text NOT NULL CHECK (username <> ''),
    title text NOT NULL,
    access_hash bigint NOT NULL CHECK (access_hash <> 0),
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS peer_versions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    peer_id bigint NOT NULL REFERENCES peers,
    kind text NOT NULL,
    username text NOT NULL,
    title text NOT NULL,
    observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS peer_version_order ON peer_versions(peer_id, id DESC);

CREATE TABLE IF NOT EXISTS links (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('username', 'invite')),
    value text NOT NULL,
    is_seed boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'resolved', 'skipped')),
    peer_id bigint REFERENCES peers,
    queue_no bigint NOT NULL DEFAULT nextval('frontier_order'),
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz,
    UNIQUE (kind, value),
    CHECK ((status = 'resolved') = (peer_id IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS pending_links ON links(queue_no) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS target_links ON links(peer_id);

CREATE TABLE IF NOT EXISTS history_jobs (
    peer_id bigint PRIMARY KEY REFERENCES peers,
    offset_id integer NOT NULL DEFAULT 0 CHECK (offset_id >= 0),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'done', 'unavailable')),
    queue_no bigint NOT NULL DEFAULT nextval('frontier_order'),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS pending_history ON history_jobs(queue_no) WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS history_pages (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    peer_id bigint NOT NULL REFERENCES peers,
    request_offset_id integer NOT NULL,
    next_offset_id integer,
    message_count integer NOT NULL,
    observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS pages_by_peer ON history_pages(peer_id, id);

CREATE TABLE IF NOT EXISTS messages (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    peer_id bigint NOT NULL REFERENCES peers,
    telegram_id integer NOT NULL CHECK (telegram_id > 0),
    grouped_id bigint,
    sent_at timestamptz NOT NULL,
    UNIQUE (peer_id, telegram_id)
);
CREATE INDEX IF NOT EXISTS message_time ON messages(peer_id, sent_at, telegram_id);

-- A version represents distinct observed content. Multiple pages can refer to it.
CREATE TABLE IF NOT EXISTS message_versions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id bigint NOT NULL REFERENCES messages,
    content_hash bytea NOT NULL CHECK (octet_length(content_hash) = 32),
    text text NOT NULL,
    pinned boolean NOT NULL,
    sender_peer_kind text,
    sender_telegram_id bigint,
    post_author text,
    edit_date timestamptz,
    observed_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    raw_tl bytea,
    raw_tl_codec smallint NOT NULL CHECK (raw_tl_codec IN (0, 1)),
    raw_tl_size bigint NOT NULL CHECK (raw_tl_size >= 0),
    UNIQUE (message_id, content_hash)
);
CREATE INDEX IF NOT EXISTS version_order ON message_versions
    (message_id, edit_date DESC NULLS LAST, last_seen_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS version_sender ON message_versions(sender_peer_kind, sender_telegram_id);
CREATE TABLE IF NOT EXISTS message_sources (
    message_version_id bigint NOT NULL REFERENCES message_versions,
    page_id bigint NOT NULL REFERENCES history_pages,
    PRIMARY KEY (message_version_id, page_id)
);
CREATE INDEX IF NOT EXISTS page_messages ON message_sources(page_id);
CREATE TABLE IF NOT EXISTS link_sources (
    link_id bigint NOT NULL REFERENCES links,
    message_version_id bigint NOT NULL REFERENCES message_versions,
    PRIMARY KEY (link_id, message_version_id)
);
CREATE INDEX IF NOT EXISTS version_links ON link_sources(message_version_id);

-- A late observation of an older edit cannot replace a newer edit.
CREATE OR REPLACE VIEW current_messages AS
SELECT m.peer_id, m.telegram_id, m.grouped_id, m.sent_at, v.id AS version_id,
       v.text, v.pinned, v.sender_peer_kind, v.sender_telegram_id,
       v.post_author, v.edit_date, v.observed_at, v.last_seen_at
FROM messages m
CROSS JOIN LATERAL (
    SELECT * FROM message_versions WHERE message_id = m.id
    ORDER BY edit_date DESC NULLS LAST, last_seen_at DESC, id DESC LIMIT 1
) v;
