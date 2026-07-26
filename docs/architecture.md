# Архитектура RunGo

## 1. Общая схема

```mermaid
flowchart LR
  subgraph Clients
    A[Android<br/>Kotlin]
    I[iOS<br/>Swift]
    W[PWA<br/>React + TS]
    T[Telegram Mini App<br/>React + TS]
    D[Носимые устройства<br/>BLE / ANT+]
  end

  A --- D
  I --- D

  A --> GW[API Gateway<br/>Nginx / Traefik]
  I --> GW
  W --> GW
  T --> GW

  GW --> AUTH[auth-service]
  GW --> TRACK[tracking-service]
  GW --> TERR[territory-service]
  GW --> SOCIAL[social-service]
  GW --> EVENT[event-service]
  GW --> BILL[billing-service]
  GW --> DEV[device-gateway]
  GW --> WS[realtime-service<br/>WebSocket]

  TRACK --> Q[(RabbitMQ)]
  Q --> TERR
  TERR --> PG[(PostgreSQL + PostGIS)]
  TRACK --> PG
  SOCIAL --> PG
  EVENT --> PG
  BILL --> PG
  AUTH --> PG

  TERR --> R[(Redis<br/>geo-cache, sessions)]
  WS --> R
  NOTIF[notification-service] --> TGB[Telegram Bot API]
  NOTIF --> FCM[FCM / APNs]
  Q --> NOTIF
```

## 2. Сервисы

| Сервис | Ответственность | Хранилища |
|---|---|---|
| `auth-service` | Регистрация, JWT (access 15 мин / refresh 30 дней), OAuth2 (Google, Apple, Telegram `initData`), GDPR-удаление аккаунта | PostgreSQL, Redis |
| `tracking-service` | Приём GPS-точек (batch и стрим), валидация, античит, сохранение трека, расчёт метрик (темп, сплиты, набор высоты) | PostgreSQL (+TimescaleDB опц.) |
| `territory-service` | Обнаружение замкнутых петель, построение полигонов, захват/перезахват, экспирация через 7 дней бездействия | PostgreSQL/PostGIS, Redis |
| `social-service` | Профили, лента, лайки, комментарии, кланы и клановый чат | PostgreSQL |
| `event-service` | Челленджи, еженедельные ивенты, дуэли, рейтинги и ранги | PostgreSQL, Redis (leaderboard ZSET) |
| `device-gateway` | Приём FIT/GPX/TCX, нормализация в единый формат трека, адаптеры Zepp/Mi Fitness/Huawei Health | S3, PostgreSQL |
| `billing-service` | Подписки Pro, покупки в магазине, валидация чеков Google Play / App Store | PostgreSQL |
| `notification-service` | Push (FCM/APNs) и Telegram-уведомления | Redis, RabbitMQ |
| `realtime-service` | WebSocket: дуэли в реальном времени, чат клана, live-позиции участников ивента | Redis Pub/Sub |

Все сервисы stateless и масштабируются горизонтально; состояние — только в
PostgreSQL/Redis/S3.

## 3. Потоки данных

### 3.1. Запись пробежки

1. Клиент создаёт сессию: `POST /v1/runs` → `run_id`, статус `active`.
2. Точки буферизуются локально (SQLite/Room/IndexedDB) и отправляются пачками
   по 30–60 сек: `POST /v1/runs/{runId}/points` (Protobuf или JSON+gzip).
3. `tracking-service` валидирует точки (античит), пишет в `run_points`.
4. `POST /v1/runs/{runId}/finish` → публикация события `run.finished` в очередь.
5. `territory-service` обрабатывает событие асинхронно: сглаживание, поиск
   петель, расчёт площади, захват территорий, начисление очков.
6. `notification-service` отправляет пользователю и «пострадавшим» владельцам
   уведомления о захвате.

### 3.2. Офлайн-режим

Трек полностью пишется локально. При появлении сети (по настройке — только
Wi-Fi) выполняется тот же поток с `client_run_id` (UUID, генерируемый клиентом)
для идемпотентности — повторная отправка не создаёт дубликат.

## 4. Кроссплатформенные решения

- **Формат обмена треками:** Protocol Buffers (`proto/run.proto`), JSON —
  fallback для веба и внешних интеграций.
- **Карты:** OpenStreetMap-тайлы через собственный кеширующий CDN; MapLibre GL
  на мобильных, Leaflet/MapLibre GL JS в вебе.
- **Тёмная тема по умолчанию**, минимальное разрешение 480x800, режим
  «энергосбережение» (GPS 0.5 Гц, без анимаций, упрощённые тайлы).

## 5. Нефункциональные ориентиры

| Параметр | Цель |
|---|---|
| Время холодного старта | ≤ 3 с на бюджетном Android |
| ОЗУ | ≤ 150 МБ фон, ≤ 300 МБ актив |
| Батарея | ≤ 10% за час GPS-записи |
| Размер APK / PWA | ≤ 50 МБ / ≤ 30 МБ |
| p95 latency REST | < 300 мс |
| Нагрузка | 10 000 одновременных пробежек |

## 6. Безопасность

- TLS 1.3 повсеместно, HSTS.
- Пароли — bcrypt (cost 12); refresh-токены хранятся хешированными.
- Валидация Telegram `initData` по HMAC-SHA256 с `bot_token`.
- Античит: скорость > 40 км/ч, скачок > 100 м/с, отсутствие акселерометра при
  движении, mock-location флаг Android — помечают пробежку `suspicious`.
- GDPR / 152-ФЗ: экспорт (`GET /v1/me/export`) и полное удаление данных
  (`DELETE /v1/me`) с каскадным освобождением территорий.
