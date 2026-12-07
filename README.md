# Гофермарт

Накопительная система лояльности: регистрация пользователей, приём номеров заказов, опрос внешней системы расчёта баллов и списание баллов. HTTP API описан в [API.md](API.md).

## Требования

- Go 1.27 (версия модуля указана в `go.mod`)
- PostgreSQL 10 или новее

## Сборка

Из корня репозитория:

```bash
go build -o bin/gophermart ./cmd/gophermart
```

Запуск без отдельной сборки:

```bash
go run ./cmd/gophermart -d 'postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable'
```

## База данных

Сервис сам создаёт таблицы при старте: миграция `migrations/00001_init.sql` применяется через goose внутри `storage.NewPostgres`. Отдельную команду миграции запускать не нужно. База должна уже существовать и быть пустой или содержать только предыдущие миграции этого сервиса.

Локальный PostgreSQL:

```bash
psql -d postgres -c "CREATE USER gophermart WITH PASSWORD 'gophermart'"
psql -d postgres -c "CREATE DATABASE gophermart OWNER gophermart"
```

Тот же экземпляр в Docker:

```bash
docker run --name gophermart-postgres \
  -e POSTGRES_USER=gophermart \
  -e POSTGRES_PASSWORD=gophermart \
  -e POSTGRES_DB=gophermart \
  -p 5432:5432 \
  -d postgres:16
```

Строка подключения:

```text
postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable
```

Без непустого `DATABASE_URI` (флаг `-d`) процесс завершается с кодом 2 и не слушает порт. В базе появляются таблицы `users`, `balances`, `orders` и `withdrawals`. Пароли хранятся как bcrypt-хеш, суммы — целыми центами.

## Запуск

```bash
./bin/gophermart \
  -a localhost:8080 \
  -d 'postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable' \
  -r http://localhost:8081
```

Те же параметры читаются из окружения. Если заданы и флаг, и переменная, переменная перекрывает флаг.

```bash
export RUN_ADDRESS=localhost:8080
export DATABASE_URI='postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable'
export ACCRUAL_SYSTEM_ADDRESS=http://localhost:8081
./bin/gophermart
```

| Параметр | Флаг | Переменная | По умолчанию |
| --- | --- | --- | --- |
| Адрес HTTP-сервера | `-a` | `RUN_ADDRESS` | `:8080` (все интерфейсы) |
| PostgreSQL | `-d` | `DATABASE_URI` | нет, параметр обязателен |
| Система расчёта баллов | `-r` | `ACCRUAL_SYSTEM_ADDRESS` | нет |

Пустой адрес системы расчёта допустим: сервис поднимается, а заказы остаются в статусе `NEW`. Пока адрес задан, фоновый опрос читает `GET {ACCRUAL_SYSTEM_ADDRESS}/api/orders/{number}`.

Остановка — `SIGINT` или `SIGTERM`: сервер дожидается текущих запросов и завершается.

Проверка, что процесс отвечает:

```bash
curl -s -D - -o /dev/null -X POST http://localhost:8080/api/user/register \
  -H 'Content-Type: application/json' \
  -d '{"login":"alice","password":"secret"}'
```

Ответ `200` и заголовок `Authorization` означают, что база доступна и регистрация прошла.
