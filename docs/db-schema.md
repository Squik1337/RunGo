# Схема базы данных RunGo

PostgreSQL 16 + PostGIS 3.4. Все идентификаторы — `uuid` (`gen_random_uuid()`),
все временные метки — `timestamptz` в UTC. Геометрия хранится в SRID 4326,
площади считаются через `ST_Area(geom::geography)` в м².

## 1. ER-диаграмма

```mermaid
erDiagram
  users ||--o{ oauth_accounts : "имеет"
  users ||--o{ runs : "совершает"
  users ||--o{ territories : "владеет"
  users ||--o{ devices : "подключает"
  users ||--o{ purchases : "оплачивает"
  users ||--o| subscriptions : "имеет"
  users ||--o{ clan_members : "состоит"
  users ||--o{ posts : "публикует"
  users ||--o{ comments : "пишет"
  users ||--o{ likes : "ставит"
  users ||--o{ event_participants : "участвует"

  clans ||--o{ clan_members : "включает"
  clans ||--o{ clan_messages : "содержит"

  runs ||--o{ run_points : "состоит из"
  runs ||--o{ territories : "порождает"
  runs ||--o| posts : "публикуется как"

  territories ||--o{ territory_captures : "история"

  duels ||--|| runs : "run_challenger"
  duels ||--|| runs : "run_opponent"
  users ||--o{ duels : "участвует"

  events ||--o{ event_participants : "имеет"

  users {
    uuid id PK
    text email UK "nullable при OAuth-only"
    text password_hash "bcrypt, nullable"
    text username UK
    text avatar_url
    bigint telegram_id UK "nullable"
    int rank_level "0..12"
    numeric score
    numeric total_area_m2
    numeric total_distance_m
    int captures_count
    bool is_pro
    timestamptz created_at
    timestamptz deleted_at "soft delete, GDPR"
  }

  oauth_accounts {
    uuid id PK
    uuid user_id FK
    text provider "google|apple|telegram"
    text provider_user_id
    timestamptz created_at
  }

  devices {
    uuid id PK
    uuid user_id FK
    text vendor "xiaomi|amazfit|huawei|garmin|suunto|generic_ble"
    text model
    text protocol "ble|ant_plus|file_import"
    text external_id
    timestamptz last_sync_at
  }

  runs {
    uuid id PK
    uuid user_id FK
    uuid client_run_id UK "идемпотентность офлайн-синка"
    text status "active|finished|processing|invalid"
    timestamptz started_at
    timestamptz finished_at
    numeric distance_m
    int duration_s
    numeric avg_pace_s_per_km
    numeric max_speed_mps
    numeric elevation_gain_m
    int avg_heart_rate
    int avg_cadence
    numeric captured_area_m2
    text source "app_android|app_ios|pwa|import_gpx|import_fit|import_tcx"
    bool is_suspicious
    text anticheat_reason
  }

  run_points {
    bigserial id PK
    uuid run_id FK
    timestamptz recorded_at
    geography point "POINT(4326)"
    numeric altitude_m
    numeric accuracy_m
    numeric speed_mps
    int heart_rate
    int cadence
  }

  territories {
    uuid id PK
    uuid owner_id FK
    uuid origin_run_id FK
    geometry geom "POLYGON(4326)"
    numeric area_m2
    timestamptz captured_at
    timestamptz expires_at "captured_at + 7 дней"
    uuid clan_id FK "nullable"
  }

  territory_captures {
    uuid id PK
    uuid territory_id FK
    uuid from_user_id FK "nullable"
    uuid to_user_id FK
    uuid run_id FK
    numeric perimeter_covered_pct
    timestamptz captured_at
  }

  clans {
    uuid id PK
    text name UK
    text tag UK
    text description
    uuid owner_id FK
    int members_limit "50"
    numeric total_area_m2
    timestamptz created_at
  }

  clan_members {
    uuid id PK
    uuid clan_id FK
    uuid user_id FK
    text role "owner|officer|member"
    timestamptz joined_at
  }

  clan_messages {
    uuid id PK
    uuid clan_id FK
    uuid user_id FK
    text body
    timestamptz created_at
  }

  posts {
    uuid id PK
    uuid user_id FK
    uuid run_id FK "nullable"
    text body
    text[] media_urls
    int likes_count
    int comments_count
    timestamptz created_at
  }

  comments {
    uuid id PK
    uuid post_id FK
    uuid user_id FK
    text body
    timestamptz created_at
  }

  likes {
    uuid post_id FK
    uuid user_id FK
    timestamptz created_at
  }

  duels {
    uuid id PK
    uuid challenger_id FK
    uuid opponent_id FK
    int distance_m "1000|5000"
    text status "pending|accepted|running|finished|declined|expired"
    uuid winner_id FK "nullable"
    uuid run_challenger_id FK "nullable"
    uuid run_opponent_id FK "nullable"
    uuid stake_territory_id FK "nullable"
    timestamptz created_at
    timestamptz finished_at
  }

  events {
    uuid id PK
    text type "district_battle|weekend_marathon|challenge"
    text title
    jsonb rules
    timestamptz starts_at
    timestamptz ends_at
  }

  event_participants {
    uuid id PK
    uuid event_id FK
    uuid user_id FK
    numeric progress
    int place "nullable"
    jsonb reward
  }

  subscriptions {
    uuid id PK
    uuid user_id FK
    text plan "free|pro_monthly|pro_yearly"
    text store "google_play|app_store|stripe"
    text status "active|grace|canceled|expired"
    timestamptz current_period_end
  }

  purchases {
    uuid id PK
    uuid user_id FK
    text sku
    text kind "skin|boost|consumable"
    numeric amount
    text currency
    text store_receipt_id UK
    timestamptz purchased_at
  }
```

## 2. Индексы

```sql
CREATE INDEX idx_territories_geom       ON territories USING GIST (geom);
CREATE INDEX idx_territories_owner      ON territories (owner_id) WHERE expires_at > now();
CREATE INDEX idx_territories_expires    ON territories (expires_at);
CREATE INDEX idx_run_points_run_time    ON run_points (run_id, recorded_at);
CREATE INDEX idx_run_points_geo         ON run_points USING GIST (point);
CREATE INDEX idx_runs_user_started      ON runs (user_id, started_at DESC);
CREATE UNIQUE INDEX uq_runs_client_id   ON runs (user_id, client_run_id);
CREATE INDEX idx_posts_created          ON posts (created_at DESC);
CREATE UNIQUE INDEX uq_clan_member      ON clan_members (clan_id, user_id);
CREATE INDEX idx_duels_participants     ON duels (challenger_id, opponent_id, status);
```

## 3. Ключевые ограничения

- `territories.geom` — валидный полигон: `CHECK (ST_IsValid(geom))`,
  минимальная площадь захвата — 100 м².
- `clan_members` — не более 50 строк на клан (проверка в триггере/сервисе).
- `runs.status` переходит только `active → finished → processing → (finished|invalid)`.
- Каскады при GDPR-удалении: `run_points`, `runs`, `posts`, `comments`, `likes`
  удаляются физически; `territories` — освобождаются (`owner_id = NULL` и
  немедленная экспирация), чтобы не ломать историю карты.

## 4. Миграции

Инструмент — `golang-migrate` (или `dbmate`), файлы в `backend/migrations/`,
нумерация `NNNN_description.up.sql` / `.down.sql`. Расширения включаются в
первой миграции:

```sql
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
```

## 5. Redis

| Ключ | Тип | Назначение | TTL |
|---|---|---|---|
| `sess:{user_id}:{jti}` | string | refresh-сессии | 30 д |
| `geo:tiles:{z}/{x}/{y}` | string | кеш GeoJSON территорий по тайлу | 60 с |
| `lb:global` / `lb:clan:{id}` | zset | лидерборды по score | — |
| `run:live:{run_id}` | stream | live-точки для дуэлей и наблюдателей | 2 ч |
| `ratelimit:{user_id}:{route}` | string | лимиты (5 захватов/день на free) | 24 ч |
