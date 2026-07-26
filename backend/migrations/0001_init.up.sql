-- Базовая схема RunGo: пользователи, пробежки, территории.
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE users (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email            text UNIQUE,
    password_hash    text,
    username         text NOT NULL UNIQUE,
    avatar_url       text,
    telegram_id      bigint UNIQUE,
    rank_level       int NOT NULL DEFAULT 0 CHECK (rank_level BETWEEN 0 AND 12),
    score            numeric(14, 2) NOT NULL DEFAULT 0,
    total_area_m2    numeric(16, 2) NOT NULL DEFAULT 0,
    total_distance_m numeric(14, 2) NOT NULL DEFAULT 0,
    captures_count   int NOT NULL DEFAULT 0,
    duel_wins        int NOT NULL DEFAULT 0,
    is_pro           boolean NOT NULL DEFAULT false,
    settings         jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz,
    CONSTRAINT users_credentials_present CHECK (
        password_hash IS NOT NULL OR email IS NULL
    )
);

CREATE TABLE oauth_accounts (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider         text NOT NULL CHECK (provider IN ('google', 'apple', 'telegram')),
    provider_user_id text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, provider_user_id)
);

CREATE TABLE devices (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    vendor       text NOT NULL CHECK (vendor IN (
        'xiaomi', 'amazfit', 'huawei', 'garmin', 'suunto', 'generic_ble')),
    model        text,
    protocol     text NOT NULL CHECK (protocol IN ('ble', 'ant_plus', 'file_import')),
    external_id  text,
    last_sync_at timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE runs (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_run_id     uuid NOT NULL,
    status            text NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'finished', 'processing', 'invalid')),
    started_at        timestamptz NOT NULL,
    finished_at       timestamptz,
    distance_m        numeric(12, 2) NOT NULL DEFAULT 0,
    duration_s        int NOT NULL DEFAULT 0,
    avg_pace_s_per_km numeric(8, 2),
    max_speed_mps     numeric(8, 2),
    elevation_gain_m  numeric(8, 2),
    avg_heart_rate    int,
    avg_cadence       int,
    captured_area_m2  numeric(16, 2) NOT NULL DEFAULT 0,
    source            text NOT NULL DEFAULT 'app_android',
    duel_id           uuid,
    is_suspicious     boolean NOT NULL DEFAULT false,
    anticheat_reason  text,
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_runs_client_id ON runs (user_id, client_run_id);
CREATE INDEX idx_runs_user_started ON runs (user_id, started_at DESC);

CREATE TABLE run_points (
    id          bigserial PRIMARY KEY,
    run_id      uuid NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    recorded_at timestamptz NOT NULL,
    point       geography(POINT, 4326) NOT NULL,
    altitude_m  numeric(8, 2),
    accuracy_m  numeric(8, 2),
    speed_mps   numeric(8, 2),
    heart_rate  int,
    cadence     int,
    UNIQUE (run_id, recorded_at)
);

CREATE INDEX idx_run_points_run_time ON run_points (run_id, recorded_at);
CREATE INDEX idx_run_points_geo ON run_points USING GIST (point);

CREATE TABLE territories (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id      uuid REFERENCES users (id) ON DELETE SET NULL,
    origin_run_id uuid REFERENCES runs (id) ON DELETE SET NULL,
    clan_id       uuid,
    geom          geometry(POLYGON, 4326) NOT NULL,
    area_m2       numeric(16, 2) NOT NULL CHECK (area_m2 >= 100),
    captured_at   timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    CONSTRAINT territories_geom_valid CHECK (ST_IsValid(geom))
);

CREATE INDEX idx_territories_geom ON territories USING GIST (geom);
CREATE INDEX idx_territories_owner ON territories (owner_id);
CREATE INDEX idx_territories_expires ON territories (expires_at);

CREATE TABLE territory_captures (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    territory_id           uuid NOT NULL REFERENCES territories (id) ON DELETE CASCADE,
    from_user_id           uuid REFERENCES users (id) ON DELETE SET NULL,
    to_user_id             uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    run_id                 uuid REFERENCES runs (id) ON DELETE SET NULL,
    perimeter_covered_pct  numeric(5, 2) NOT NULL DEFAULT 0,
    captured_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_territory_captures_territory ON territory_captures (territory_id, captured_at DESC);
