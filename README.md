# jitLog

Telegram-бот для трекинга тренировок по джиу-джитсу.

## Стек

- Go, Telegram Bot API
- PostgreSQL (pgx), миграции — [goose](https://github.com/pressly/goose)
- Prometheus-метрики

## Запуск

```bash
cp .env.example .env   # указать TELEGRAM_TOKEN, DATABASE_URL и ADMIN_TELEGRAM_ID
go run ./cmd/service
```

Без любой из трёх переменных бот не запустится. `ADMIN_TELEGRAM_ID` — числовой
Telegram ID того, кому приходят заявки в каталог соревнований.

## Миграции

```bash
goose -dir migrations/postgresql/master postgres "$DATABASE_URL" up
```

## Тесты

```bash
go test -race ./...
```

Тесты репозиториев идут на настоящем Postgres и включаются тегом `integration`.
Им нужна отдельная база с применёнными миграциями и пользователь с правом
`CREATEDB`: каждый тест работает в своей временной копии этой базы, сама она не
меняется.

```bash
export TEST_DATABASE_URL="postgres://user:password@localhost:5432/jitlog_test?sslmode=disable"
goose -dir migrations/postgresql/master postgres "$TEST_DATABASE_URL" up
go test -race -tags=integration ./internal/repository/...
```

## Линтер

```bash
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
golangci-lint run ./...
```

Конфиг — `.golangci.yml`.
