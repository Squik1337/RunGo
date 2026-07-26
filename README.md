# RunGo

Кроссплатформенное беговое приложение с игровой механикой захвата территорий
(Android, iOS, PWA, Telegram Mini App).

Репозиторий находится в стадии проектирования: здесь публикуется проектная
документация, на основе которой будет вестись разработка MVP.

## Документация

| Документ | Описание |
|---|---|
| [docs/architecture.md](docs/architecture.md) | Архитектура системы, сервисы, потоки данных |
| [docs/db-schema.md](docs/db-schema.md) | ER-диаграмма и схема PostgreSQL/PostGIS |
| [docs/api/openapi.yaml](docs/api/openapi.yaml) | Спецификация REST API (OpenAPI 3.0.3) |
| [docs/repo-structure.md](docs/repo-structure.md) | Структура монорепозитория и конвенции |
| [docs/algorithms.md](docs/algorithms.md) | Алгоритмы захвата территорий, рангов, античита |
| [docs/roadmap.md](docs/roadmap.md) | Дорожная карта по фазам |

## Просмотр OpenAPI

```bash
npx @redocly/cli preview-docs docs/api/openapi.yaml
npx @redocly/cli lint docs/api/openapi.yaml
```
