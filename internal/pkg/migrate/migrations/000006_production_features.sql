-- 000006_production_features.sql
-- Индексы, партиционирование messages по created_at, полнотекстовый поиск,
-- исчезающие сообщения, опросы, превью ссылок, каналы и боты.
-- Идемпотентно: безопасно применять на уже мигрированной базе.

-- ---------- Новые колонки ----------
ALTER TABLE messages ADD COLUMN IF NOT EXISTS ttl_seconds integer;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS expires_at timestamptz;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS preview_url_hash varchar(64);
ALTER TABLE messages ADD COLUMN IF NOT EXISTS poll_id uuid;

ALTER TABLE chats ADD COLUMN IF NOT EXISTS username varchar(64);
ALTER TABLE chats ADD COLUMN IF NOT EXISTS default_ttl_seconds integer NOT NULL DEFAULT 0;

ALTER TABLE media ADD COLUMN IF NOT EXISTS storage_key varchar(512);
ALTER TABLE media ADD COLUMN IF NOT EXISTS thumbnail_url varchar(512);
ALTER TABLE media ADD COLUMN IF NOT EXISTS thumbnail_key varchar(512);
ALTER TABLE media ADD COLUMN IF NOT EXISTS width integer NOT NULL DEFAULT 0;
ALTER TABLE media ADD COLUMN IF NOT EXISTS height integer NOT NULL DEFAULT 0;

ALTER TABLE verification_codes ADD COLUMN IF NOT EXISTS token varchar(128);

-- ---------- Партиционирование messages ----------
DO $$
DECLARE
    m timestamptz;
    min_month timestamptz;
    is_partitioned boolean;
BEGIN
    SELECT EXISTS (
        SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public' AND c.relname = 'messages' AND c.relkind = 'p'
    ) INTO is_partitioned;

    IF NOT is_partitioned AND EXISTS (
        SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public' AND c.relname = 'messages' AND c.relkind = 'r'
    ) THEN
        ALTER TABLE messages RENAME TO messages_legacy;

        CREATE TABLE messages (
            id uuid NOT NULL,
            chat_id uuid,
            sender_id uuid,
            type varchar(16) NOT NULL,
            status varchar(16) NOT NULL DEFAULT 'sent',
            text text,
            media_url varchar(512),
            reply_to_id uuid,
            scheduled_at timestamptz,
            created_at timestamptz NOT NULL DEFAULT now(),
            edited_at timestamptz,
            edit_version bigint DEFAULT 0,
            deleted_at timestamptz,
            deleted_for_all_at timestamptz,
            ttl_seconds integer,
            expires_at timestamptz,
            preview_url_hash varchar(64),
            poll_id uuid,
            CONSTRAINT messages_partitioned_pkey PRIMARY KEY (id, created_at)
        ) PARTITION BY RANGE (created_at);

        SELECT date_trunc('month', COALESCE(MIN(created_at), now())) - interval '1 month'
          INTO min_month FROM messages_legacy;
        m := min_month;
        WHILE m <= date_trunc('month', now()) + interval '12 months' LOOP
            EXECUTE format(
                'CREATE TABLE IF NOT EXISTS %I PARTITION OF messages FOR VALUES FROM (%L) TO (%L)',
                'messages_' || to_char(m, 'YYYYMM'), m, m + interval '1 month'
            );
            m := m + interval '1 month';
        END LOOP;

        CREATE TABLE IF NOT EXISTS messages_default PARTITION OF messages DEFAULT;

        INSERT INTO messages (
            id, chat_id, sender_id, type, status, text, media_url, reply_to_id,
            scheduled_at, created_at, edited_at, edit_version, deleted_at,
            deleted_for_all_at, ttl_seconds, expires_at, preview_url_hash, poll_id
        )
        SELECT
            id, chat_id, sender_id, type, status, text, media_url, reply_to_id,
            scheduled_at, COALESCE(created_at, now()), edited_at, COALESCE(edit_version, 0),
            deleted_at, deleted_for_all_at, ttl_seconds, expires_at, preview_url_hash, poll_id
        FROM messages_legacy;

        DROP TABLE messages_legacy;
    END IF;
END $$;

-- Полнотекстовый поиск: generated tsvector + GIN-индекс.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS search_vector tsvector
    GENERATED ALWAYS AS (to_tsvector('simple', coalesce(text, ''))) STORED;

-- ---------- Индексы ----------
CREATE INDEX IF NOT EXISTS idx_messages_chat_created ON messages (chat_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_messages_chat_active_created ON messages (chat_id, created_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_messages_sender_id ON messages (sender_id);
CREATE INDEX IF NOT EXISTS idx_messages_deleted_for_all ON messages (deleted_for_all_at);
CREATE INDEX IF NOT EXISTS idx_messages_expires_at ON messages (expires_at) WHERE expires_at IS NOT NULL AND deleted_for_all_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_messages_preview_hash ON messages (preview_url_hash) WHERE preview_url_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_poll_id ON messages (poll_id) WHERE poll_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_messages_chat_type_created ON messages (chat_id, type, created_at DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_messages_search_vector ON messages USING GIN (search_vector);

CREATE INDEX IF NOT EXISTS idx_message_reads_user ON message_reads (user_id, message_id);
CREATE INDEX IF NOT EXISTS idx_message_reactions_user ON message_reactions (user_id, message_id);
CREATE INDEX IF NOT EXISTS idx_pinned_messages_chat ON pinned_messages (chat_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_chats_type ON chats (type);
CREATE INDEX IF NOT EXISTS idx_chats_username_lower ON chats (LOWER(username)) WHERE username IS NOT NULL AND username <> '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_chats_username_unique ON chats (LOWER(username)) WHERE username IS NOT NULL AND username <> '';
CREATE INDEX IF NOT EXISTS idx_chat_participants_user_archived ON chat_participants (user_id, archived);

CREATE INDEX IF NOT EXISTS idx_users_username_lower ON users (LOWER(username));
CREATE INDEX IF NOT EXISTS idx_users_email_lower ON users (LOWER(email));
CREATE INDEX IF NOT EXISTS idx_users_phone ON users (phone) WHERE phone <> '';
CREATE INDEX IF NOT EXISTS idx_media_owner_type ON media (owner_id, type);
CREATE INDEX IF NOT EXISTS idx_verification_token ON verification_codes (token) WHERE token IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_verification_expires ON verification_codes (expires_at);

-- ---------- Опросы ----------
CREATE TABLE IF NOT EXISTS polls (
    id uuid PRIMARY KEY,
    message_id uuid NOT NULL,
    chat_id uuid NOT NULL,
    creator_id uuid NOT NULL,
    question text NOT NULL,
    options jsonb NOT NULL DEFAULT '[]'::jsonb,
    multiple boolean NOT NULL DEFAULT false,
    anonymous boolean NOT NULL DEFAULT false,
    closes_at timestamptz,
    closed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_polls_message_id ON polls (message_id);
CREATE INDEX IF NOT EXISTS idx_polls_chat_id ON polls (chat_id);

CREATE TABLE IF NOT EXISTS poll_votes (
    poll_id uuid NOT NULL,
    user_id uuid NOT NULL,
    option_index integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (poll_id, user_id, option_index)
);
CREATE INDEX IF NOT EXISTS idx_poll_votes_poll ON poll_votes (poll_id);

-- ---------- Превью ссылок ----------
CREATE TABLE IF NOT EXISTS link_previews (
    url_hash varchar(64) PRIMARY KEY,
    url text NOT NULL,
    title text,
    description text,
    image_url text,
    site_name text,
    type varchar(32),
    fetched_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz
);
CREATE INDEX IF NOT EXISTS idx_link_previews_expires ON link_previews (expires_at);

-- ---------- Боты ----------
CREATE TABLE IF NOT EXISTS bots (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL UNIQUE,
    owner_id uuid NOT NULL,
    name varchar(128) NOT NULL,
    username varchar(64) NOT NULL UNIQUE,
    description text,
    webhook_url varchar(512) NOT NULL DEFAULT '',
    webhook_secret varchar(128) NOT NULL DEFAULT '',
    token_version integer NOT NULL DEFAULT 1,
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_bots_owner_id ON bots (owner_id);

-- ---------- Обслуживание партиций ----------
CREATE OR REPLACE FUNCTION ensure_message_partition(p_month date) RETURNS void AS $$
DECLARE
    start_ts timestamptz := date_trunc('month', p_month)::timestamptz;
    end_ts timestamptz := (date_trunc('month', p_month) + interval '1 month')::timestamptz;
    part_name text := 'messages_' || to_char(p_month, 'YYYYMM');
BEGIN
    IF to_regclass('public.' || part_name) IS NOT NULL THEN
        RETURN;
    END IF;
    BEGIN
        EXECUTE format(
            'CREATE TABLE %I PARTITION OF messages FOR VALUES FROM (%L) TO (%L)',
            part_name, start_ts, end_ts
        );
    EXCEPTION WHEN check_violation THEN
        -- В default-партиции уже есть строки за этот месяц (например,
        -- отложенное сообщение на дальнюю дату). Оставляем их в default:
        -- данные не теряются, вставки продолжают работать.
        RAISE NOTICE 'jeogram: default partition contains rows for %, keeping them in default', part_name;
    END;
END;
$$ LANGUAGE plpgsql;

DO $$
DECLARE
    m date := date_trunc('month', now())::date;
BEGIN
    FOR i IN 0..12 LOOP
        PERFORM ensure_message_partition((m + (i || ' months')::interval)::date);
    END LOOP;
END $$;
