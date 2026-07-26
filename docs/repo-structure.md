# Структура репозитория

Монорепозиторий: бэкенд, веб-клиенты и мобильные приложения в одном дереве,
общие контракты (OpenAPI, protobuf) — единственный источник истины.

```
RunGo/
├── README.md
├── redocly.yaml                  # конфиг линта OpenAPI
├── docs/
│   ├── architecture.md
│   ├── db-schema.md
│   ├── repo-structure.md
│   ├── algorithms.md
│   ├── roadmap.md
│   └── api/
│       └── openapi.yaml          # OpenAPI 3.0.3 — контракт REST API
├── proto/
│   └── run.proto                 # Protobuf-формат треков (экономия трафика)
├── backend/                      # Go 1.22, чистая архитектура
│   ├── cmd/
│   │   ├── api/                  # HTTP + WebSocket entrypoint
│   │   ├── worker/               # консьюмеры RabbitMQ (обработка треков)
│   │   └── migrate/
│   ├── internal/
│   │   ├── auth/
│   │   ├── tracking/
│   │   ├── territory/            # ядро игровой логики (петли, площади)
│   │   ├── social/
│   │   ├── event/
│   │   ├── billing/
│   │   ├── device/               # парсеры FIT/GPX/TCX
│   │   ├── notification/
│   │   └── platform/             # db, redis, queue, logger, config, httpx
│   ├── migrations/               # NNNN_*.up.sql / *.down.sql
│   └── test/                     # интеграционные тесты (testcontainers)
├── web/                          # PWA: React + TS + Vite
│   ├── src/
│   │   ├── app/                  # роутинг, провайдеры, тема
│   │   ├── features/             # map, run, profile, feed, clans, shop
│   │   ├── entities/             # модели домена, генерируемый API-клиент
│   │   ├── shared/               # ui-kit, hooks, utils
│   │   └── workers/              # Service Worker, IndexedDB-синк
│   └── public/
├── telegram-mini-app/            # React + TS, лёгкий дашборд
│   └── src/
├── mobile/
│   ├── android/                  # Kotlin, Coroutines, Room, MapLibre
│   │   └── app/src/main/kotlin/app/rungo/{data,domain,presentation}/
│   └── ios/                      # Swift, CoreLocation, CoreData
│       └── RunGo/{Data,Domain,Presentation}/
├── deploy/
│   ├── docker/                   # Dockerfile'ы сервисов
│   ├── compose/                  # локальное окружение (postgis, redis, rabbitmq)
│   └── k8s/                      # helm-чарты, ingress, HPA
└── .github/workflows/            # CI: lint, test, build, openapi-lint
```

## Конвенции

| Область | Правило |
|---|---|
| Слои | `presentation → domain ← data`; domain не зависит ни от чего |
| Паттерны | Repository, Dependency Injection, Use Case на операцию |
| Язык кода | Английский; комментарии — русский |
| Go | `golangci-lint`, `gofumpt`, ошибки через `fmt.Errorf("...: %w", err)` |
| TypeScript | ESLint + Prettier, strict-режим, без `any` |
| Kotlin | Detekt + ktlint |
| Swift | SwiftLint |
| API-клиенты | Генерируются из `docs/api/openapi.yaml` (openapi-generator), руками не правятся |
| Ветки | `feat/*`, `fix/*`, `docs/*`; Conventional Commits |
| Тесты | Unit-покрытие алгоритмов территорий ≥ 90%, интеграционные — на PR |
| Лицензии | Только открытые (MIT/Apache-2.0/BSD), проприетарные SDK — опциональные модули |

## CI (GitHub Actions)

| Workflow | Триггер | Шаги |
|---|---|---|
| `openapi.yml` | изменения в `docs/api/**` | `redocly lint`, публикация docs-артефакта |
| `backend.yml` | `backend/**` | `golangci-lint`, `go test ./...` с postgis-сервисом |
| `web.yml` | `web/**`, `telegram-mini-app/**` | `eslint`, `tsc --noEmit`, `vitest`, `vite build` |
| `android.yml` | `mobile/android/**` | `detekt`, `./gradlew testDebugUnitTest assembleDebug` |
| `ios.yml` | `mobile/ios/**` | `swiftlint`, `xcodebuild test` |
