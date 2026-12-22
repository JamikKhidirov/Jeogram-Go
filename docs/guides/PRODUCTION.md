# Production-возможности Jeogram

Документ описывает продакшн-функции бэкенда, появившиеся в миграции
`000006_production_features.sql`, их API, настройки `.env` и проверку.

## 1. PostgreSQL: партиционирование, индексы и полнотекстовый поиск

### Партиционирование `messages`

На PostgreSQL таблица `messages` разбита на месячные range-партиции по
`created_at` (`PARTITION BY RANGE (created_at)`):

- первичный ключ — `(id, created_at)` (`messages_partitioned_pkey`);
- партиции называются `messages_YYYYMM` (например, `messages_202612`);
- при миграции создаются партиции с месяца самого старого сообщения (минус
  один месяц) до текущего месяца **+12 месяцев**, плюс `messages_default`
  (DEFAULT-партиция, куда попадут сообщения вне диапазона);
- SQL-функция `ensure_message_partition(date)` создаёт нужную месячную
  партицию по требованию; воркер раз в час досоздаёт партиции на 12 месяцев
  вперёд (`migrate.EnsureMessagePartitions`);
- при старте приложения `AutoMigrate` пропускает модель `messages`, если
  таблица уже партиционирована (`relkind = 'p'`), чтобы не ломать схему.

Миграция идемпотентна: если таблица уже партиционирована, DDL-блок
пропускается. Переименование старой таблицы и создание новой выполняется в
одном `DO $$ ... END $$` блоке с явным именем PK, поэтому конфликтов имён с
legacy-таблицей нет.

Полезные проверки:

```sql
-- Таблица партиционирована?
SELECT relname, relkind FROM pg_class WHERE relname = 'messages';

-- Список партиций
SELECT relname FROM pg_class
WHERE relname LIKE 'messages_20%' OR relname = 'messages_default'
ORDER BY relname;

-- Индексы (включая GIN по search_vector)
SELECT indexname FROM pg_indexes WHERE tablename = 'messages' ORDER BY indexname;

-- Применить миграции вручную (обычно делает приложение при старте)
-- Версия 000006 отмечается в schema_migrations автоматически.
```

### Индексы

Миграция создаёт индексы под основные запросы:

- `idx_messages_chat_created` — `(chat_id, created_at DESC)`;
- `idx_messages_chat_active_created` — активные сообщения чата;
- `idx_messages_sender_id`, `idx_messages_deleted_for_all`;
- частичный `idx_messages_expires_at` — для воркера исчезающих сообщений;
- частичные `idx_messages_poll_id`, `idx_messages_preview_hash`;
- `idx_messages_chat_type_created` — фильтр по типу (медиа/файлы);
- `idx_messages_search_vector` — **GIN** по `search_vector`.

### Полнотекстовый поиск

На PostgreSQL добавлена generated-колонка:

```sql
search_vector tsvector
  GENERATED ALWAYS AS (to_tsvector('simple', coalesce(text, ''))) STORED
```

Поиск в чате (`GET /chats/{chat_id}/messages/search?q=...`) и глобальный
поиск (`GET /messages/search?q=...`) на PostgreSQL используют
`search_vector @@ websearch_to_tsquery('simple', ?)` и GIN-индекс. На SQLite
(локальная разработка/тесты) остаётся fallback через `LIKE`.

Пример:

```http
GET /chats/<chat_id>/messages/search?q=postgres
Authorization: Bearer <access_token>
```

## 2. Репликация чтения (read replicas)

Поддерживается через `gorm.io/plugin/dbresolver`:

```dotenv
# host или host:port через запятую; можно несколько реплик
POSTGRES_REPLICAS=replica1:5432,replica2:5432
```

- все записи идут на primary;
- `SELECT`-запросы распределяются по доступным репликам (random policy);
- при старте каждая реплика пингуется; недоступные пропускаются с
  предупреждением в логе, приложение продолжает работать через primary;
- DDL, `AutoMigrate`, версионные миграции и создание партиций выполняются
  через primary-only handle (`database.Primary(db)`), поэтому не уходят на
  отстающую реплику.

Лог успешной регистрации:

```text
{"level":"info","message":"read replica registered","replica_index":0}
```

Если реплик нет или они недоступны, все запросы идут на primary.

## 3. Медиа: сжатие, EXIF, миниатюры и S3/MinIO

### Обработка изображений

Для `image/jpeg` и `image/png` при загрузке (`POST /media/upload`):

- выполняется перекодирование без метаданных — **EXIF/GPS удаляется**;
- изображение уменьшается до `MEDIA_IMAGE_MAX_DIMENSION` (по большей стороне);
- генерируется миниатюра до `MEDIA_THUMBNAIL_DIMENSION`;
- GIF/WebP сохраняются как есть (миниатюра для них не генерируется).

В ответе загрузки и в `GET /media/{id}` доступны поля:

- `width`, `height` — размеры основного изображения;
- `thumbnail_url` — абсолютный URL миниатюры (`GET /media/{id}/thumbnail`);
- `content_type`, `url`, `size`, `storage_key`.

Настройки:

```dotenv
MEDIA_STRIP_EXIF=true
MEDIA_IMAGE_MAX_DIMENSION=2048
MEDIA_THUMBNAIL_DIMENSION=320
MEDIA_IMAGE_QUALITY=82
```

### S3/MinIO (опционально)

По умолчанию файлы лежат локально в `MEDIA_UPLOAD_DIR` (в Docker —
volume `uploads-data`). Для S3-совместимого хранилища:

```dotenv
MEDIA_S3_ENABLED=true
MEDIA_S3_ENDPOINT=minio:9000
MEDIA_S3_ACCESS_KEY=jeogram
MEDIA_S3_SECRET_KEY=jeogram-secret
MEDIA_S3_BUCKET=jeogram-media
MEDIA_S3_USE_SSL=false
MEDIA_S3_REGION=us-east-1
```

В compose-файлах MinIO вынесен в профиль `s3`:

```bash
# запустить MinIO вместе с lite-стеком
docker compose --env-file .env -f deploy/docker-compose.lite.yml --profile s3 up -d
```

- API MinIO: `http://<host>:9000`, консоль: `http://<host>:9001`;
- bucket создаётся автоматически при старте приложения, если его нет;
- скачивание и миниатюры по-прежнему проксируются через `/media/{id}/download`
  и `/media/{id}/thumbnail`, клиенту не нужен прямой доступ к S3.

> В compose используется образ `pgsty/minio:latest` — поддерживаемый форк
> MinIO (официальный `minio/minio` больше не публикуется в Docker Hub).
> Подойдёт любой S3-совместимый сервис (AWS S3, MinIO, Garage и т.п.) —
> достаточно указать endpoint и ключи.

## 4. Исчезающие сообщения (TTL)

- В `POST /messages` (или `POST /chats/{chat_id}/messages`) можно передать
  `ttl_seconds` — время жизни сообщения в секундах;
- если `ttl_seconds` не задан, берётся `default_ttl_seconds` чата/канала;
- в ответе сообщения появляются `ttl_seconds` и `expires_at` (RFC3339);
- сообщения с истёкшим `expires_at` не возвращаются в чтении/списках/поиске;
- воркер раз в 10 секунд помечает истёкшие сообщения удалёнными
  (`deleted_at`, `deleted_for_all_at`) и рассылает события удаления.

Пример:

```json
POST /messages
{
  "chat_id": "<uuid>",
  "type": "text",
  "text": "сгорит через минуту",
  "ttl_seconds": 60
}
```

Для чата/канала TTL по умолчанию задаётся через
`PUT /channels/{channel_id}/settings` (`{"default_ttl_seconds": 30}`).

## 5. Опросы (polls)

Эндпоинты:

| Метод | Путь | Назначение |
|-------|------|------------|
| POST | `/polls` | Создать опрос и сообщение типа `poll` |
| GET | `/polls/{id}` | Получить результаты опроса |
| POST | `/polls/{id}/vote` | Проголосовать (`option_index`) |
| GET | `/messages/{id}/poll` | Получить опрос по id сообщения |

Создание:

```json
POST /polls
{
  "chat_id": "<uuid>",
  "question": "Где обедаем?",
  "options": ["Пицца", "Суши"],
  "multiple": false,
  "anonymous": false,
  "closes_at": "2026-12-31T23:59:59Z"
}
```

Голосование:

```json
POST /polls/{id}/vote
{ "option_index": 0 }
```

Правила:

- `multiple=false` — один вариант; повторный голос заменяет предыдущий,
  повторный клик по тому же варианту снимает голос;
- `multiple=true` — можно выбрать несколько вариантов;
- после `closes_at` голосование отклоняется;
- результаты содержат `options[].votes`, `total_votes`, `voted_by_me`,
  `question`, `multiple`, `anonymous`, `closes_at`;
- при голосовании рассылается realtime-событие `poll.updated`.

## 6. Превью ссылок (OpenGraph)

Эндпоинты:

- `GET /link-preview?url=<url>&force=true|false`
- `POST /link-preview` с телом `{"url": "...", "force": false}`

При отправке текстового сообщения сервер сам находит первую http(s)-ссылку,
безопасно загружает страницу, извлекает OpenGraph/HTML-метаданные (`title`,
`description`, `site_name`, `image_url`) и прикрепляет `preview` к сообщению.

Безопасность:

- по умолчанию блокируются приватные/loopback/link-local адреса и
  нестандартные схемы (SSRF-защита);
- ограничения по таймауту и размеру ответа;
- кэширование в таблице `link_previews` по `url_hash` (SHA-256), в сообщении
  хранится `preview_url_hash`; `force=true` обновляет кэш.

Настройки:

```dotenv
LINK_PREVIEW_ENABLED=true
LINK_PREVIEW_TIMEOUT=4s
LINK_PREVIEW_ALLOW_PRIVATE=false   # true только для локальной отладки
LINK_PREVIEW_MAX_BYTES=524288
```

## 7. Каналы

Публичные каналы — это чаты с `type = "channel"`, публичным `username`
(4–32 символа: `a-z`, `0-9`, `_`) и настройкой `default_ttl_seconds`.

| Метод | Путь | Назначение |
|-------|------|------------|
| POST | `/channels` | Создать канал (создатель — `owner`) |
| GET | `/channels/search?q=...` | Поиск публичных каналов по названию/username |
| GET | `/channels/{channel_id}` | Информация о канале (id или `@username`) |
| POST | `/channels/{channel_id}/subscribe` | Подписаться |
| POST | `/channels/{channel_id}/unsubscribe` | Отписаться (владелец не может) |
| PUT | `/channels/{channel_id}/username` | Задать/сменить username |
| PUT | `/channels/{channel_id}/settings` | Настройки (TTL по умолчанию) |

Создание:

```json
POST /channels
{
  "title": "Новости",
  "username": "@news",
  "description": "Обновления проекта",
  "default_ttl_seconds": 0
}
```

Особенности:

- публиковать сообщения в канале могут только `owner` и `admin`
  (подписчик получает `403 forbidden`);
- `GET /channels/{id}` и subscribe/unsubscribe принимают UUID или
  `@username`;
- в `PublicChat` канала есть поля `username`, `default_ttl_seconds`,
  `subscribers`;
- менять username и настройки может только владелец/админ.

## 8. Боты и webhook-и

Бот — это пользователь с ролью `bot` (`users.role = 'bot'`) и записью в
таблице `bots`. Управление доступно только владельцу и только по обычному
пользовательскому токену (токен бота не может управлять ботами).

| Метод | Путь | Назначение |
|-------|------|------------|
| POST | `/bots` | Создать бота, вернуть `token` |
| GET | `/bots` | Список ботов владельца |
| GET | `/bots/{id}` | Получить бота |
| PUT | `/bots/{id}` | Обновить имя/описание/webhook/active |
| DELETE | `/bots/{id}` | Удалить бота |
| POST | `/bots/{id}/rotate-token` | Перевыпустить токен (алиас: `/bots/{id}/token/rotate`) |

Создание:

```json
POST /bots
{
  "name": "Helper",
  "username": "helper_bot",
  "description": "Отвечает на команды",
  "webhook_url": "https://example.com/jeogram/webhook"
}
```

Токен бота:

- JWT с `scope: "bot"`, `tv` (версия токена) и TTL `BOT_TOKEN_TTL`
  (по умолчанию `8760h` — 365 дней);
- принимается обычным `Authorization: Bearer <bot_token>` в API;
- проверяется по активности бота (`active=true`) и совпадению версии токена;
- после `rotate-token` старые токены сразу отклоняются (`401`);
- `2FA`-токены и refresh-токены не принимаются как access.

Webhook-и:

- при создании сообщения в чате, где участником является активный бот
  (кроме сообщений самого бота), сервер отправляет `POST` на `webhook_url`;
- тело:

```json
{
  "event": "message.created",
  "bot_id": "<uuid>",
  "message": {
    "id": "<uuid>",
    "chat_id": "<uuid>",
    "sender_id": "<uuid>",
    "type": "text",
    "text": "ping",
    "media_url": "",
    "created_at": "2026-12-21T20:00:00Z"
  }
}
```

- заголовки:
  - `X-Jeogram-Event: message.created`
  - `X-Jeogram-Bot: <bot_id>`
  - `X-Jeogram-Signature: sha256=<hmac-sha256 hex>` — HMAC от сырого тела
    запроса с секретом `bots.webhook_secret` (генерируется случайно при
    создании бота).

## 9. Email: HTML-письма, локализация и подтверждение по ссылке

Письма с кодами (`email_verify`, `password_reset`, `email_change`,
`phone_otp`) отправляются как `multipart/alternative`:

- текстовая часть (fallback);
- HTML-письмо с кнопкой и запасной ссылкой;
- язык берётся из настроек пользователя (`user_settings.language`):
  поддерживаются `ru` (по умолчанию) и `en`.

Для подтверждения email в письме есть ссылка на публичный эндпоинт:

```http
GET /auth/verify-email/confirm?token=<token>
```

Он подтверждает email без Bearer-токена и возвращает локализованную
HTML-страницу (успех/недействительная ссылка, `ru`/`en` по
`Accept-Language`). Подробности SMTP и Gmail App Password — в
[EMAIL.md](EMAIL.md).

## 10. Проверка после запуска

```powershell
# health
Invoke-RestMethod http://localhost:8080/health

# миграция и партиции
docker exec jeogram-postgres psql -U jeogram -d jeogram -c "SELECT version FROM schema_migrations ORDER BY version;"
docker exec jeogram-postgres psql -U jeogram -d jeogram -c "SELECT relname, relkind FROM pg_class WHERE relname='messages';"

# тесты Go (SQLite)
go test ./...
```

Сценарии, проверенные на живом стеке: подтверждение email по ссылке,
полнотекстовый поиск, TTL-сообщения (удаление воркером), опросы, превью
ссылок и SSRF-защита, загрузка изображения с удалением EXIF и миниатюрой,
каналы и права публикации, боты (создание/ротация/запрет управления ботами
ботом/webhook с HMAC), S3/MinIO-загрузка с автосозданием bucket, чтение с
потоковой реплики PostgreSQL, индикаторы `message.typing`/`message.recording`
(WS + Socket.IO, дефолты, 422/403), а также LiveKit: создание комнаты,
список комнат, выдача клиентского токена (гранты `roomJoin`, `room`,
`canPublish`, `canSubscribe`, `canPublishData`, проверка `/rtc/validate`),
участники, best-effort mute, `503 recording_unavailable` при недоступном Egress,
запись через `livekit-egress` (`RoomCompositeEgress` → MP4 в общем volume `/out`
→ `GET /recordings/{file}`), `409 call_not_active` для завершённого звонка,
удаление комнаты и идемпотентное завершение звонка.

### LiveKit: что именно проверяется

- `POST /calls/livekit/start` создаёт звонок и комнату `jeogram_<call_id>`;
  при ошибке создания комнаты звонок закрывается с `reason: livekit_error`.
- `POST /calls/livekit/{id}/join` и `GET /calls/livekit/{id}/token` выдают JWT
  с `sub=<user_id>` и видеогрантами `roomJoin`, `room`, `canPublish`,
  `canSubscribe`, `canPublishData` внутри claim `video`. Токен должен проходить
  `GET http://localhost:7880/rtc/validate?access_token=<token>` (`200 success`).
- Для завершённого/неактивного звонка `join`, `token`, `record/start`,
  `record/stop` возвращают `409 call_not_active`; чужой чат — `403`, нет
  звонка — `404`.
- `POST /calls/livekit/{id}/mute` best-effort вызывает LiveKit
  `MutePublishedTrack` (по `kind` или `track_sid`) и рассылает
  `call.participant_muted` через WebSocket и Socket.IO.
- `record/start` и `record/stop` работают через `livekit-egress` (в lite- и
  full-стеке сервис подключён к LiveKit и Redis); при недоступном Egress —
  `503 recording_unavailable`, прочая ошибка LiveKit/Egress — `502 livekit_error`.
  Локальный output пишется в volume `recordings-data` (`/out`), `record/stop`
  сохраняет `recording: false`, `recording_url` (`<PUBLIC_BASE_URL>/recordings/<file>.mp4`),
  `recorded_at`; `GET .../recording` отдаёт `{ call_id, recording, recording_url, recorded_at }`,
  а `GET /recordings/{file}` раздаёт MP4 (Range/206).
- `GET /calls/livekit/rooms` отражает созданную комнату, а после `/end`
  комната удаляется.
