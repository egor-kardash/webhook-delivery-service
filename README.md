# Webhook Delivery Service

Сервис доставки webhook-событий: принимает событие, находит активные подписки, ставит доставки в очередь и отправляет HTTP POST с HMAC-подписью. Гарантия - at-least-once.

## Статус

Реализованы health/ready, каркас HTTP-слоя (request id, access log, JSON-ошибки), схема БД с миграциями, создание подписок `POST /subscriptions`, публикация событий `POST /events`, worker доставки с retry/backoff, `dead` и ручной retry, HMAC-подпись исходящих запросов, `GET /deliveries/{id}` и dev-receiver.

## Требования

- Go 1.27+
- Docker с compose (Postgres и golang-migrate запускаются контейнерами)
- golangci-lint - для `make lint` и `make check`

## Быстрый старт

1. Создать `.env` и заполнить переменные `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`:

       cp .env.example .env

2. Поднять Postgres, накатить миграции и запустить приложение:

       make dev

3. В другом терминале проверить:

       curl -s localhost:8080/healthz
       curl -s localhost:8080/readyz

   `/readyz` отвечает `503`, если БД недоступна.

4. Создать подписку и сохранить `secret_key` из ответа - второй раз сервер его не отдаст:

       curl -s -X POST localhost:8080/subscriptions \
         -H 'Content-Type: application/json' \
         -d '{"target_url":"https://example.com","event_types":["user.created"]}'

5. Опубликовать событие (заголовок `Idempotency-Key` обязателен):

       curl -s -X POST localhost:8080/events \
         -H 'Content-Type: application/json' \
         -H 'Idempotency-Key: demo-idempotency-key' \
         -d '{"event_type":"user.created","payload":{"id":1}}'

   Ответ `202` для нового события или `200` для повтора; `deliveries` - количество доставок по событию (для нового события - созданных, для повтора - уже существующих).

6. Остановить приложение (`Ctrl+C` в терминале с `make dev`) и контейнеры, сохранив данные:

       make dev-down

## Конфигурация

Переменные окружения.

| Переменная                     | Обязательна | По умолчанию |
|--------------------------------|-------------|--------------|
| POSTGRES_DB                    | да          | -            |
| POSTGRES_USER                  | да          | -            |
| POSTGRES_PASSWORD              | да          | -            |
| POSTGRES_HOST                  | нет         | localhost    |
| POSTGRES_PORT                  | нет         | 5433         |
| POSTGRES_SSLMODE               | нет         | disable      |
| HTTP_ADDR                      | нет         | :8080        |
| HTTP_READ_HEADER_TIMEOUT       | нет         | 5s           |
| HTTP_READ_TIMEOUT              | нет         | 5s           |
| HTTP_WRITE_TIMEOUT             | нет         | 10s          |
| HTTP_IDLE_TIMEOUT              | нет         | 60s          |
| HTTP_SHUTDOWN_TIMEOUT          | нет         | 10s          |
| DELIVERY_POLL_INTERVAL         | нет         | 1s           |
| DELIVERY_MAX_PER_TICK          | нет         | 5            |
| DELIVERY_HTTP_TIMEOUT          | нет         | 5s           |
| DELIVERY_LEASE                 | нет         | 30s          |
| DELIVERY_ALLOW_PRIVATE_TARGETS | нет         | false        |
| DELIVERY_MAX_ATTEMPTS          | нет         | 5            |
| DELIVERY_RETRY_BASE_DELAY      | нет         | 1s           |
| DELIVERY_RETRY_MAX_DELAY       | нет         | 1m           |
| LOG_LEVEL                      | нет         | info         |
| LOG_FORMAT                     | нет         | text         |

Пустая необязательная переменная = применяется значение по умолчанию. Пустая обязательная - ошибка при старте.

`DELIVERY_LEASE` должен быть больше `DELIVERY_HTTP_TIMEOUT`: иначе lease истечет, пока HTTP-запрос еще выполняется, и доставку может забрать другой worker.

`DELIVERY_MAX_PER_TICK` - сколько доставок worker обрабатывает за один тик. Обработка последовательная; конкурентности пока нет.

`DELIVERY_ALLOW_PRIVATE_TARGETS=true` снимает блокировку с loopback/private адресов; по умолчанию `false`; нужно для локального receiver.

## Worker доставки

Раз в `DELIVERY_POLL_INTERVAL` worker берет доставки в статусе `pending` (`FOR UPDATE SKIP LOCKED` + lease `DELIVERY_LEASE`) и обрабатывает до `DELIVERY_MAX_PER_TICK` штук последовательно.

- `2xx` - `delivered`;
- `3xx` - `failed`: клиент не следует редиректам;
- `4xx`, кроме `408`/`429` - `failed`;
- `408`/`429`, `5xx`, сеть/таймаут - `pending` с backoff и jitter; после `DELIVERY_MAX_ATTEMPTS` попыток - `dead`;
- `POST /deliveries/{id}/retry` сбрасывает `attempts` и возвращает доставку в `pending`.

## Подпись запросов

Каждый исходящий webhook подписывается HMAC-SHA256 секретом подписки.

Заголовки:

- `X-Event-ID` - ID события, стабилен между retry;
- `X-Delivery-ID` - ID доставки, стабилен между retry;
- `X-Signature` - `t=<unix-seconds>,v1=<hex>`.

Подпись считается по строке `<timestamp>.<raw body>`, где body - ровно те байты, которые уходят в HTTP-запрос. Секрет - `secret_key` из `POST /subscriptions`.

Получатель должен:

1. проверить `t` в допустимом окне (в dev-receiver по умолчанию ±5 минут);
2. посчитать HMAC-SHA256 с тем же секретом;
3. сравнить через `hmac.Equal`;
4. дедуплицировать по `X-Delivery-ID`.

`X-Event-ID` и `X-Delivery-ID` в подпись не входят, это metadata.

Дедупликация - ответственность получателя. `cmd/receiver` ее не делает, он только проверяет подпись и отвечает `200` на каждый валидный запрос, состояния у него нет.

## SSRF-защита

Перед отправкой worker резолвит host и подключается к уже resolved IP, а не к hostname. По умолчанию блокируются loopback, private, link-local, multicast и unspecified адреса: это закрывает `127.0.0.1`, внутренние сети и metadata-сервисы. Клиент не следует редиректам.

`DELIVERY_ALLOW_PRIVATE_TARGETS=true` снимает блокировку только с loopback/private; link-local, multicast и unspecified блокируются всегда. Включать флаг стоит только для доставки на локальный receiver; в остальных окружениях он должен быть `false`.

## Локальный receiver

`cmd/receiver` - dev-only получатель для проверки подписи.

Для демо создать подписку с `target_url`, указывающим на receiver:

    curl -s -X POST localhost:8080/subscriptions \
      -H 'Content-Type: application/json' \
      -d '{"target_url":"http://localhost:9090/hook","event_types":["user.created"]}'

Для доставки на локальный receiver, в `.env` нужно выставить `DELIVERY_ALLOW_PRIVATE_TARGETS=true`, иначе адрес будет заблокирован и доставка станет `failed`.

Сохранить `secret_key` из ответа в `RECEIVER_SECRET` в `.env`, затем запустить receiver в отдельном терминале:

    make receiver

Адрес - `RECEIVER_ADDR` (по умолчанию `:9090`). Если `RECEIVER_SECRET` пуст, `make receiver` завершится с ошибкой и не стартует.

Эндпоинт - `POST /hook`, проверка: `200` - валидная подпись, `401` - неверная или просроченная, `400` - отсутствующие/битые заголовки, `413` - тело больше 1 MiB.

Флаг `-tolerance` задает окно timestamp, по умолчанию `5m`. `make receiver` не передает флаг и использует это значение; для другого окна запустить `go run ./cmd/receiver` с явным `-tolerance`.

## Схема БД

Схема `webhook`, три таблицы:

- `subscriptions` - подписки: `target_url`, `secret_key`, `event_types text[]`, `active`;
- `events` - события: `event_type`, `payload` (JSON-объект), `idempotency_key`. `idempotency_key` уникален: повторная публикация с тем же ключом не создает событие;
- `deliveries` - доставки: `status`, `attempts`, `next_attempt_at`, `locked_until`, `last_status_code`, `last_error`. Пара `(event_id, subscription_id)` уникальна: одна доставка на событие и подписку.

Публикация события создает одну доставку на каждую активную подписку, у которой в `event_types` есть тип события. Событие и его доставки пишутся в одной транзакции.

Индексы рассчитаны на три запроса: GIN по `event_types` (только активные подписки), частичный по `next_attempt_at` для `pending` (claim) и частичный по `locked_until` для `in_progress` (подхват после падения worker). `next_attempt_at` и `locked_until` считает БД через `now()`.

Внешние ключи - `ON DELETE RESTRICT`: история доставок не теряется.

## Миграции

golang-migrate, файлы в `migrations/`, применяются контейнером `migrate`.

    make migrate-create seq=<name>   # новая пара up/down
    make migrate-up                  # накатить все
    make migrate-down                # откатить один шаг
    make migrate-down steps=2        # откатить два

- `migrate-down` полностью удаляет схему `webhook` вместе с данными.

## Эндпоинты

| Метод | Путь             | Ответ                                                                                    |
|-------|------------------|------------------------------------------------------------------------------------------|
| GET   | /healthz         | 200 `{"status":"ok"}`                                                                    |
| GET   | /readyz          | 200 `{"status":"ready"}` / 503 `{"error":{"code":"database_unavailable"}}`               |
| POST  | /subscriptions   | 201 + `Location`, тело с `secret_key`; ошибки 400/413/415/500/503                        |
| POST  | /events          | 202/200, `event_id` и `deliveries` (количество); ошибки 400/413/415/500/503               |
| GET   | /deliveries/{id} | 200 с полями доставки; 400/404/500/503                                                    |
| POST  | /deliveries/{id}/retry | 202 + доставка; 400/404/409/500/503                                                  |

Ошибки - единый envelope `{"error":{"code":"...","message":"..."}}`. `fields` появляется только при ошибках валидации. Неизвестный маршрут → JSON 404, неподдерживаемый метод → JSON 405 + `Allow`.

### POST /subscriptions

Создает подписку. Повторный `POST` с теми же данными создаст **еще одну** подписку: идемпотентности у этого пути нет.

Запрос (`Content-Type: application/json` или `*+json`, тело не больше 1 MiB, ровно один JSON-объект, неизвестные поля запрещены):

    {"target_url":"https://example.com","event_types":["user.created","user.updated"]}

Ответ `201`:

    {
      "id": 1,
      "target_url": "https://example.com",
      "secret_key": "<generated-secret>",
      "event_types": ["user.created", "user.updated"],
      "active": true,
      "created_at": "2026-11-19T18:00:00Z"
    }

Заголовки ответа: `Location: /subscriptions/1`, `Cache-Control: no-store`, `Pragma: no-cache` - секрет нельзя кэшировать.

Правила:

- `target_url` - только `http`/`https` с непустым host; пробелы по краям обрезаются, схема и host приводятся к нижнему регистру;
- `event_types` - минимум один непустой тип; пробелы обрезаются, дубликаты удаляются, порядок сохраняется;
- `secret_key` генерируется сервером, возвращается **только в этом ответе**, в логах не появляется и позже не отдается;
- `active` у новой подписки всегда `true`; `id` и `created_at` присваивает БД.

`GET /subscriptions/{id}` пока не реализован: `Location` указывает на будущий ресурс, сейчас такой запрос вернет JSON `404 not_found`.

Коды ошибок `POST /subscriptions`:

| Статус | `code`                   | Когда                                                              |
|--------|--------------------------|--------------------------------------------------------------------|
| 400    | `invalid_json`           | не JSON, не объект, несколько значений, неизвестное поле, неверный тип |
| 400    | `validation_failed`      | `target_url`/`event_types`; причины - в `error.fields`              |
| 413    | `request_too_large`      | тело больше 1 MiB                                                  |
| 415    | `unsupported_media_type` | нет `Content-Type: application/json` (или `*+json`)                 |
| 500    | `internal_error`         | внутренняя ошибка, включая ошибки БД, не классифицированные как временные |
| 503    | `service_unavailable`    | таймаут или отмена запроса к зависимости                            |

### POST /events

Публикует событие и создает доставки всем активным подпискам, у которых в `event_types` есть тип события. `Idempotency-Key` обязателен.

Повторный запрос с тем же ключом не создает новое событие и новые доставки: возвращается `200` и существующее событие с тем же количеством доставок. Если тот же ключ пришел с другим `payload`, payload не сравнивается - возвращается уже сохраненное событие.

Запрос (`Content-Type: application/json` или `*+json`, тело не больше 1 MiB, ровно один JSON-объект, неизвестные поля запрещены):

    {
      "event_type": "user.created",
      "payload": {"id": 1}
    }

Ответ `202` для нового события или `200` для повторного:

    {
      "event_id": 42,
      "deliveries": 1
    }

`deliveries` - количество доставок по событию, а не массив ID:

- `0` - подходящих активных подписок не было; событие при этом сохранено;
- `N` - с событием связано N доставок; для нового события они созданы, для повтора - уже существовали.

Правила:

- `event_type` - непустая строка, пробелы по краям обрезаются;
- `payload` - только JSON-объект; массив, скаляр или `null` отклоняются;
- `Idempotency-Key` - обязательный непустой заголовок; его значение обрезается по краям;
- доставки создаются только активным подпискам, у которых `event_types` содержит тип события.

Коды ошибок `POST /events`:

| Статус | `code`                   | Когда                                                              |
|--------|--------------------------|--------------------------------------------------------------------|
| 400    | `invalid_json`           | не JSON, не объект, несколько значений, неизвестное поле, неверный тип |
| 400    | `validation_failed`      | `event_type`, `payload` или `idempotency_key`; причины - в `error.fields` |
| 413    | `request_too_large`      | тело больше 1 MiB                                                  |
| 415    | `unsupported_media_type` | нет `Content-Type: application/json` (или `*+json`)                 |
| 500    | `internal_error`         | внутренняя ошибка, включая ошибки БД, не классифицированные как временные |
| 503    | `service_unavailable`    | таймаут или отмена запроса к зависимости                            |

### GET /deliveries/{id}

Отладочный endpoint, авторизации нет. `POST /events` возвращает только количество доставок. ID можно взять из БД.

Ответ `200`:

    {
      "id": 1,
      "event_id": 42,
      "subscription_id": 7,
      "status": "pending",
      "attempts": 0,
      "next_attempt_at": "2026-11-27T12:00:00Z",
      "last_status_code": 0,
      "last_error": "",
      "created_at": "2026-11-27T11:59:00Z",
      "updated_at": "2026-11-27T11:59:00Z"
    }

- `status` - `pending`, `in_progress`, `delivered`, `failed` или `dead`;
- `attempts` - сколько попыток уже записано;
- `last_status_code = 0` и пустой `last_error` означают, что ответа от получателя еще не было;
- `next_attempt_at` имеет смысл для `pending`, для терминальных статусов это не расписание.

Ошибки: `400 validation_failed` для невалидного `id`, `404 not_found` для отсутствующей доставки, `500 internal_error`, `503 service_unavailable`.

### POST /deliveries/{id}/retry

Ручной retry доступен только для `failed`/`dead`. Сбрасывает `attempts` в 0, `last_status_code`/`last_error` очищает и возвращает доставку в `pending` с `next_attempt_at = now()`; worker подхватит ее на следующем тике.

Ответ `202` + обновленная доставка. Ошибки: `400 validation_failed` для невалидного `id`, `404 not_found`, `409 delivery_not_retryable` для остальных статусов, `500 internal_error`, `503 service_unavailable`.

## Команды

`make help` - полный список. Основное: `dev`, `dev-down`, `db-up`, `db-reset`, `migrate-up`, `migrate-down`, `receiver`, `test`, `check`.
