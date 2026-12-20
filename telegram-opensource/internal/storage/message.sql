-- Each observation records its history page even when content is unchanged.
WITH message AS (
    INSERT INTO messages(peer_id, telegram_id, grouped_id, sent_at)
    VALUES (@peer, @id, nullif(@album::bigint, 0), @sent)
    ON CONFLICT (peer_id, telegram_id) DO UPDATE
        SET grouped_id = coalesce(messages.grouped_id, excluded.grouped_id)
    RETURNING id
), version AS (
    INSERT INTO message_versions(
        message_id, content_hash, text, pinned, sender_peer_kind, sender_telegram_id,
        post_author, edit_date, raw_tl, raw_tl_codec, raw_tl_size
    )
    SELECT id, @hash, @text, @pinned, nullif(@sender_kind, ''), nullif(@sender::bigint, 0),
           nullif(@author, ''), @edit, @raw, @codec, @size
    FROM message
    ON CONFLICT (message_id, content_hash) DO UPDATE SET
        last_seen_at = now(),
        raw_tl = coalesce(message_versions.raw_tl, excluded.raw_tl),
        raw_tl_codec = CASE WHEN message_versions.raw_tl IS NULL
                            THEN excluded.raw_tl_codec ELSE message_versions.raw_tl_codec END,
        raw_tl_size = CASE WHEN message_versions.raw_tl IS NULL
                           THEN excluded.raw_tl_size ELSE message_versions.raw_tl_size END
    RETURNING id
), source AS (
    INSERT INTO message_sources(message_version_id, page_id)
    SELECT id, @page FROM version ON CONFLICT DO NOTHING
), identifiers AS (
    SELECT * FROM unnest(@kinds::text[], @values::text[]) AS t(kind, value)
), discovered AS (
    INSERT INTO links(kind, value)
    SELECT kind, value FROM identifiers ON CONFLICT DO NOTHING
    RETURNING id
), targets AS (
    -- The SELECT sees the pre-statement snapshot. RETURNING covers new links.
    SELECT id FROM discovered
    UNION ALL
    SELECT l.id FROM links l JOIN identifiers USING (kind, value)
)
INSERT INTO link_sources(link_id, message_version_id)
SELECT targets.id, version.id FROM targets CROSS JOIN version
ON CONFLICT DO NOTHING
