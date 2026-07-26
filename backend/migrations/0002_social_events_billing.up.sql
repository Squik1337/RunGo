-- Социальные функции, дуэли, ивенты и монетизация.
CREATE TABLE clans (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name          text NOT NULL UNIQUE,
    tag           text NOT NULL UNIQUE CHECK (char_length(tag) BETWEEN 2 AND 6),
    description   text,
    owner_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    members_limit int NOT NULL DEFAULT 50,
    total_area_m2 numeric(16, 2) NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE territories
    ADD CONSTRAINT territories_clan_fk FOREIGN KEY (clan_id) REFERENCES clans (id) ON DELETE SET NULL;

CREATE TABLE clan_members (
    id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    clan_id   uuid NOT NULL REFERENCES clans (id) ON DELETE CASCADE,
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role      text NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'officer', 'member')),
    joined_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (clan_id, user_id),
    UNIQUE (user_id)
);

CREATE TABLE clan_messages (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    clan_id    uuid NOT NULL REFERENCES clans (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_clan_messages_clan ON clan_messages (clan_id, created_at DESC);

CREATE TABLE posts (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    run_id         uuid REFERENCES runs (id) ON DELETE SET NULL,
    body           text,
    media_urls     text[] NOT NULL DEFAULT '{}',
    likes_count    int NOT NULL DEFAULT 0,
    comments_count int NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_posts_created ON posts (created_at DESC);

CREATE TABLE comments (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    post_id    uuid NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_comments_post ON comments (post_id, created_at);

CREATE TABLE likes (
    post_id    uuid NOT NULL REFERENCES posts (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (post_id, user_id)
);

CREATE TABLE duels (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    challenger_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    opponent_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    distance_m         int NOT NULL CHECK (distance_m IN (1000, 5000)),
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending', 'accepted', 'running', 'finished', 'declined', 'expired')),
    winner_id          uuid REFERENCES users (id) ON DELETE SET NULL,
    run_challenger_id  uuid REFERENCES runs (id) ON DELETE SET NULL,
    run_opponent_id    uuid REFERENCES runs (id) ON DELETE SET NULL,
    stake_territory_id uuid REFERENCES territories (id) ON DELETE SET NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    finished_at        timestamptz,
    CONSTRAINT duels_distinct_participants CHECK (challenger_id <> opponent_id)
);

CREATE INDEX idx_duels_participants ON duels (challenger_id, opponent_id, status);

ALTER TABLE runs
    ADD CONSTRAINT runs_duel_fk FOREIGN KEY (duel_id) REFERENCES duels (id) ON DELETE SET NULL;

CREATE TABLE events (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    type       text NOT NULL CHECK (type IN ('district_battle', 'weekend_marathon', 'challenge')),
    title      text NOT NULL,
    rules      jsonb NOT NULL DEFAULT '{}'::jsonb,
    starts_at  timestamptz NOT NULL,
    ends_at    timestamptz NOT NULL,
    CONSTRAINT events_period CHECK (ends_at > starts_at)
);

CREATE TABLE event_participants (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id uuid NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    progress numeric(14, 2) NOT NULL DEFAULT 0,
    place    int,
    reward   jsonb,
    UNIQUE (event_id, user_id)
);

CREATE TABLE subscriptions (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            uuid NOT NULL UNIQUE REFERENCES users (id) ON DELETE CASCADE,
    plan               text NOT NULL DEFAULT 'free'
        CHECK (plan IN ('free', 'pro_monthly', 'pro_yearly')),
    store              text CHECK (store IN ('google_play', 'app_store', 'stripe')),
    status             text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'grace', 'canceled', 'expired')),
    current_period_end timestamptz,
    updated_at         timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE purchases (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    sku               text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('skin', 'boost', 'consumable')),
    amount            numeric(12, 2) NOT NULL,
    currency          text NOT NULL DEFAULT 'RUB',
    store_receipt_id  text NOT NULL UNIQUE,
    purchased_at      timestamptz NOT NULL DEFAULT now()
);
