# RunGo

Кроссплатформенное беговое приложение с захватом территорий. Стадия: проектирование и разработка backend.

Документация: [API](docs/api/openapi.yaml), [схема БД](docs/db-schema.md), [архитектура](docs/architecture.md), [алгоритмы](docs/algorithms.md).

## Запуск backend

```bash
docker compose -f deploy/docker-compose.yml up --build
```

Хранилище по умолчанию — PostgreSQL/PostGIS; миграции лежат в `backend/migrations`.
Для локального прогона без базы: `RUNGO_STORAGE=memory go run ./cmd/api`.

### Переменные окружения

| Переменная | Назначение |
| --- | --- |
| `RUNGO_ADDR` | адрес HTTP-сервера, по умолчанию `:8080` |
| `RUNGO_STORAGE` | `postgres` (по умолчанию) или `memory` |
| `RUNGO_DATABASE_URL` | DSN PostgreSQL с расширением PostGIS |
| `RUNGO_JWT_SECRET` | секрет подписи токенов; если не задан, генерируется временный |
| `RUNGO_TELEGRAM_BOT_TOKEN` | токен бота для проверки `initData` Telegram Mini App |
| `RUNGO_FREE_DAILY_CAPTURES` | суточный лимит захватов на free-тарифе, по умолчанию 5 |

Секреты в репозитории не хранятся.

## Авторизация

Регистрация и вход по email (`POST /v1/auth/register`, `POST /v1/auth/login`), вход из
Telegram Mini App по подписанным `initData` (`POST /v1/auth/telegram`), обновление пары
токенов (`POST /v1/auth/refresh`). Остальные эндпоинты требуют заголовок
`Authorization: Bearer <access_token>`.

## Тесты

```bash
cd backend
go test ./... -race -cover
```

Интеграционные тесты репозитория требуют PostGIS и включаются переменной
`RUNGO_TEST_DATABASE_URL`, иначе пропускаются:

```bash
docker run -d --name rungo-pg -e POSTGRES_USER=rungo -e POSTGRES_PASSWORD=rungo \
  -e POSTGRES_DB=rungo -p 5432:5432 postgis/postgis:16-3.4
RUNGO_TEST_DATABASE_URL='postgres://rungo:rungo@localhost:5432/rungo?sslmode=disable' \
  go test ./internal/store/postgres/... -count=1
```
