<p align="center">
  <img src="../assets/messenger.svg" width="100%" alt="Сообщения и медиа"/>
</p>
# Сообщения

Префикс: `/messages` и `/chats/{chat_id}/messages`. Все эндпоинты требуют `Bearer`.
Несуществующий чат/сообщение → `404 not_found`, чужой чат → `403 forbidden`.

## Отправка и чтение

- `POST /messages`

```json
{ "chat_id": "uuid", "type": "text", "text": "Привет!", "reply_to_id": "uuid" }
```

Поддерживаемые `type`: `text`, `voice`, `image`, `video`, `document`, `gif`, `sticker`.
Для всех типов кроме `text` обязателен `media_url` (файл из `POST /media/upload`).
Ответ-цитата задаётся `reply_to_id` (также принимается `reply_to`); в сообщении
возвращается `reply_preview`.
После отправки всем участникам чата через WebSocket приходит событие `message.new`.

### Отложенная отправка (scheduled)

В `POST /messages` можно передать `scheduled_at` (RFC3339, в будущем):

```json
{ "chat_id": "uuid", "type": "text", "text": "Напоминание", "scheduled_at": "2026-01-01T12:00:00Z" }
```

Сообщение сохраняется со `status: scheduled` и **не доставляется** сразу. Фоновый
воркер сервера (ticker 5с) публикует наступившие сообщения, переводя их в `sent` и
рассылая `message.new`.

### `PublicMessage`

```json
{
  "id": "uuid",
  "chat_id": "uuid",
  "sender_id": "uuid",
  "type": "text",
  "text": "Привет!",
  "media_url": "",
  "reply_to_id": null,
  "reply_preview": null,
  "reactions": [ { "emoji": "👍", "count": 1, "users": ["uuid"] } ],
  "pinned": false,
  "created_at": "2026-01-01T12:00:00Z",
  "edited_at": null,
  "edit_version": 0,
  "deleted_for_all_at": null,
  "scheduled_at": null,
  "status": "sent",
  "read_by": ["uuid"]
}
```

- `reactions` — всегда массив (не `null`), агрегат по эмодзи: `emoji`, `count`, `users`.
- `read_by` — список пользователей, прочитавших сообщение (persisted receipts).
- `status`: `sent` / `scheduled` / `read`. `read` выставляется автоматически, если
  сообщение прочитал хотя бы один другой участник чата.

- `GET /chats/{chat_id}/messages?limit=50&offset=0` — история (пагинация).
- `GET /messages/{id}` — одно сообщение.
- `PUT /messages/{id}` — редактирование (в пределах окна `MESSAGE_EDIT_WINDOW`):

```json
{ "text": "Изменено" }
```

Возвращает сообщение с `edit_version` и `edited_at`. Всем участникам уходит
событие `message.edited`.

## Удаление

- `DELETE /messages/{id}` — удалить у себя (soft-delete для текущего пользователя).
  Рассылается событие `message.deleted`:
  `{ chat_id, message_id, user_id, deleted_for_all: false }`.
- `DELETE /chats/{chat_id}/messages/{id}/admin` — удалить **для всех** (только админ/владелец
  чата, в пределах окна `MESSAGE_DELETE_FOR_ALL_WINDOW`). Проставляется
  `deleted_for_all_at`, рассылаются `message.deleted_for_all`
  (`{ chat_id, message_id, user_id }`) и дублирующее `message.deleted` с
  `deleted_for_all: true`.

## Реакции

- `POST /messages/{id}/reactions` — добавить реакцию: `{ "emoji": "👍" }`.
- `DELETE /messages/{id}/reactions` — убрать реакцию (`?emoji=👍` или тело `{ "emoji": "👍" }`).
- `GET /messages/{id}/reactions` — агрегированный список реакций сообщения.

При добавлении/удалении всем участникам чата приходит `message.reaction`:

```json
{
  "type": "message.reaction",
  "payload": {
    "chat_id": "uuid", "message_id": "uuid", "emoji": "👍",
    "user_id": "uuid", "action": "add",
    "reactions": [ { "emoji": "👍", "count": 1, "users": ["uuid"] } ]
  }
}
```

`action`: `add` | `remove`. Повторное добавление/удаление идемпотентно.

## Закрепление сообщений

- `POST /chats/{chat_id}/pin/{message_id}` — закрепить (событие `message.pinned`:
  `{ chat_id, message_id, user_id, pinned: true }`).
- `DELETE /chats/{chat_id}/pin/{message_id}` — открепить (событие `message.unpinned`).
- `GET /chats/{chat_id}/pinned` — закреплённые сообщения чата.

## Прочитанное (read receipts)

- `POST /chats/{chat_id}/read` — отметить сообщения прочитанными:

```json
{ "message_ids": ["uuid1", "uuid2"] }
```

Ответ: `{ "updated": N, "status": "read" }`. Пустой `message_ids` → `422`.
Повторное прочтение идемпотентно. Всем участникам чата рассылается `message.read`:

```json
{ "chat_id": "uuid", "message_id": "uuid", "reader_id": "uuid", "user_id": "uuid" }
```

- `POST /messages/{id}/read` — отметить одно сообщение прочитанным; ответ
  `{ "updated": 1, "status": "read" }`, то же событие `message.read`.
- Прочтения сохраняются в БД (`read_by`) и возвращаются в `PublicMessage`.

## Индикаторы «печатает…» и «записывает…»

- `POST /chats/{chat_id}/typing` — сообщить, что пользователь печатает. Тело не требуется.
  Остальным участникам чата через WebSocket/Socket.IO уходит `message.typing`:
  `{ "chat_id": "uuid", "user_id": "uuid", "typing": true }`. Не участник чата → `403`.
- `POST /chats/{chat_id}/recording` — сообщить, что пользователь записывает аудио или
  видео. Тело необязательно:

```json
{ "recording": true, "type": "video" }
```

  `recording` по умолчанию `true`, `type` — `audio` (по умолчанию) или `video`.
  Ответ: `{ "status": "recording", "recording": true, "type": "video" }`.
  Неверный `type` → `422 validation_error`, не участник чата → `403`.
  Остальным участникам чата уходит `message.recording`:

```json
{
  "type": "message.recording",
  "payload": {
    "chat_id": "uuid", "user_id": "uuid", "recording": true, "type": "video"
  }
}
```

  `recording: false` сообщает об остановке записи.

## Медиа-файлы и GIF

Префикс `/media`. Все эндпоинты требуют `Bearer` (кроме публичной раздачи по
`/media/{type}/{file}`, если storage публичный).

- `POST /media/upload` — загрузка файла (multipart `file` + `type`:
  `image` / `voice` / `video` / `document` / `avatar` / `gif` / `sticker`).
  Возвращает `{ "id": "uuid", "url": "/media/{type}/{file}" }` (абсолютный URL с
  `MEDIA_BASE_URL`). Имя файла генерируется как UUID, чтобы исключить коллизии и
  path-traversal. Поддерживаются изображения, голосовые, видео, документы, аватары,
  GIF и стикеры (ограничения — `MEDIA_ALLOWED_TYPES`/`MEDIA_ALLOWED_EXT`).
- `GET /media/gif/search?q=cat&limit=20` — поиск GIF через Tenor (опционально).
  Требует `TENOR_API_KEY`. Ответ: `{ "results": [ { "id", "url", "preview_url", "title", "width", "height" } ] }`.
  Без `q` → `400 bad_request`; без `TENOR_API_KEY` →
  `503 { "code": "gif_search_unavailable" }`; ошибка Tenor → `502 gif_search_failed`.
- `GET /media/{id}` — метаданные загруженного файла (по записи `media`).
- `GET /media/{id}/download` — скачивание файла (`Content-Disposition: attachment`).
- `GET /media/{id}/thumbnail` — отдача миниатюры (для изображений — уменьшенная копия;
  для остальных типов — сам файл/заглушка).
- `DELETE /media/{id}` — удаление своего файла и записи `media`.
- `GET /media/{type}/{file}` — прямая отдача файла (обратная совместимость).

Конфигурация env: `MEDIA_BASE_URL` (переопределяется на `<PUBLIC_BASE_URL>/media` при
заданном `PUBLIC_BASE_URL`), `MEDIA_DIR`, `MEDIA_MAX_SIZE`, `MEDIA_ALLOWED_TYPES`,
`MEDIA_ALLOWED_EXT`, `TENOR_API_KEY`.

## Пересылка и поиск

- `POST /messages/{id}/forward` — `{ "chat_id": "uuid" }`.
- `GET /chats/{chat_id}/messages/search?q=привет` — поиск по чату.
- `GET /messages/search?q=привет` — глобальный поиск по своим чатам.

## Конфигурация (env)

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `MESSAGE_EDIT_WINDOW` | `24h` | окно редактирования сообщения |
| `MESSAGE_DELETE_FOR_ALL_WINDOW` | `24h` | окно удаления «для всех» |
| `TENOR_API_KEY` | (пусто) | ключ Tenor для `GET /media/gif/search` |

## Кэширование истории сообщений

`GET /chats/{chat_id}/messages` кэшируется в Redis под ключом
`msgs:chat:{chatID}:{limit}:{offset}` (TTL 30с). Кэш сбрасывается при отправке,
редактировании, удалении, пересылке, очистке истории, закрепе/открепе, прочтении
(read receipts) и изменении реакций. Также сбрасываются списки чатов участников
(`chats:user:{id}` и архивные варианты). При `REDIS_ENABLED=false` кэш прозрачно
отключается.
