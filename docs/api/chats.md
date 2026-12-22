<p align="center">
  <img src="../assets/hdr-chat.svg" width="100%" alt="Чаты"/>
</p>
# Чаты

Префикс: `/chats`. Все эндпоинты требуют `Bearer`. Ошибки: несуществующий чат →
`404 not_found`, существующий чат без участия → `403 forbidden`.

## Список и создание

- `GET /chats` — мои чаты (по умолчанию без архивных).
- `GET /chats?archived=true` / `GET /chats?archived=false` — только архивные /
  только неархивные. Каждый чат приходит как `PublicChat`.
- `POST /chats/private` — `{ "user_id": "uuid" }` (приватный чат 1-на-1, идемпотентно).
- `POST /chats/group`

```json
{
  "title": "Команда",
  "participant_ids": ["uuid1", "uuid2"],
  "description": "Рабочий чат",
  "avatar_url": "https://..."
}
```

Поддерживаются оба имени списка участников: `participant_ids` и `user_ids`.
Создатель становится `owner`.

### `PublicChat` (снимок чата для пользователя)

```json
{
  "id": "uuid",
  "title": "Команда",
  "avatar_url": "http://192.168.31.15:8080/media/avatar/...",
  "description": "Рабочий чат",
  "invite_code": "a1b2c3d4e5f6",
  "encryption": "none",
  "participants": ["uuid1", "uuid2"],
  "members": [
    { "user_id": "uuid1", "username": "alice", "display_name": "alice",
      "avatar_url": "", "role": "owner", "joined_at": "2026-01-01T12:00:00Z" }
  ],
  "pinned": false,
  "archived": false,
  "muted": false,
  "unread_count": 2,
  "last_message": {
    "id": "uuid", "sender_id": "uuid", "type": "text", "text": "Привет",
    "media_url": "", "status": "sent", "created_at": "2026-01-01T12:00:00Z"
  },
  "created_at": "2026-01-01T12:00:00Z",
  "type": "group"
}
```

`unread_count` — непрочитанные для текущего пользователя, `last_message` — последнее
сообщение (может быть `null`), `pinned`/`archived`/`muted` — персональные для пользователя.

### Обновление чата и аватар

- `GET /chats/{chat_id}` — информация о чате.
- `PUT /chats/{chat_id}` — только `owner`/`admin`:
  `{ "title": "...", "avatar_url": "...", "description": "..." }`.
- `POST /chats/{chat_id}/avatar` — обновить аватар:
  - `application/json` — `{ "avatar_url": "..." }`;
  - `multipart/form-data` — загрузка файла (поле `file` или `avatar`).
- `POST /chats/{chat_id}/avatar/upload` — загрузка аватара (`multipart/form-data`,
  поле `file` или `avatar`).
- `DELETE /chats/{chat_id}/avatar` — удалить аватар.
- `GET /chats/search?q=команда` — поиск чатов.

## Участники и группы

- `GET /chats/{chat_id}/participants` — список id участников.
- `GET /chats/{chat_id}/members` — участники с профилями (`ChatMember`):
  `{ user_id, username, display_name, avatar_url, role, joined_at }`.
- `POST /chats/{chat_id}/participants` — только `owner`/`admin`:
  `{ "user_id": "uuid" }` (или `user_ids`). Событие `chat.participant_added`.
- `POST /chats/{chat_id}/participants/{user_id}/promote` — сделать админом чата.
- `POST /chats/{chat_id}/participants/{user_id}/demote` — снять админа.
- `DELETE /chats/{chat_id}/participants/{user_id}` — удалить участника (событие
  `chat.participant_removed`).
- `POST /chats/{chat_id}/leave` — выйти из чата. Если уходит `owner`, владение
  передаётся следующему участнику (`chat.left` содержит `new_owner_id`).
- `POST /chats/{chat_id}/transfer-owner` — только владелец:
  `{ "user_id": "uuid" }` (или `{"new_owner_id": "uuid"}`) — передать права владельца.
- `POST /chats/{chat_id}/e2ee/enable` — включить сквозное шифрование (E2EE) для
  чата (только `admin`/`owner`). Проставляет `encryption=e2ee`; после этого сервер
  хранит только шифротекст сообщений.

### Инвайты и вступление по коду

- `GET /chats/{chat_id}/invite` — получить код приглашения (только для групповых чатов,
  доступно любому участнику). Ответ: `{ "chat_id": "uuid", "invite_code": "...", "code": "..." }`
  (`invite_code` и `code` — одно и то же значение).
- `POST /chats/join` — вступить в групповой чат по коду:

```json
{ "invite_code": "a1b2c3d4e5f6" }
```

Поддерживается также имя поля `code`. Пустой/неизвестный код → `422`/`404`.
После вступления участнику приходит `chat.participant_added`, остальным — обновлённый
`PublicChat`.

### Закрепление и архив (персонально для пользователя)

- `POST /chats/{chat_id}/pin` / `DELETE /chats/{chat_id}/pin` — закрепить/открепить
  чат у себя. События `chat.pinned` / `chat.unpinned` (`{ chat_id, chat, user_id, pinned }`).
- `POST /chats/{chat_id}/archive` / `DELETE /chats/{chat_id}/archive` — архивировать/
  разархивировать чат у себя. События `chat.archived` / `chat.unarchived`
  (`{ chat_id, chat, user_id, archived }`).

## WebSocket-события чатов

- `chat.created` — `{ chat_id, chat, created_by? }`.
- `chat.updated` — `{ chat_id, chat, updated_by, fields, ... }` (изменения названия,
  аватара, описания, E2EE, роли, владельца, mute, invite_code).
- `chat.participant_added` / `chat.participant_removed` /
  `chat.left` — соответствующие изменения состава.
- `chat.pinned` / `chat.unpinned` / `chat.archived` / `chat.unarchived` — персональные
  флаги (`payload` содержит обновлённый `chat` для получателя).

Полная таблица payload — [WEBSOCKET.md](../guides/WEBSOCKET.md), раздел 3.

## Кэширование списка чатов

`GET /chats` кэшируется в Redis под ключом `chats:user:{userID}` (и вариантами
`:archived:true` / `:archived:false`, TTL 60с). Кэш сбрасывается при любой мутации
чата (создание, изменения состава/названия/аватара/описания/E2EE/ролей/владельца,
pin/archive/mute, новое сообщение, прочтение, реакции и удаление сообщений).
При отключённом Redis (`REDIS_ENABLED=false`) кэш прозрачно отключается.

## Mute и прочитанное

- `POST /chats/{chat_id}/mute` / `DELETE /chats/{chat_id}/mute`.
- `GET /chats/{chat_id}/unread` — число непрочитанных.
- `POST /chats/{chat_id}/read` — отметить прочитанным:

```json
{ "message_ids": ["uuid1", "uuid2"] }
```

Ответ: `{ "updated": N, "status": "read" }`. Пустой массив `message_ids` → `422`.
Уже прочитанные сообщения идемпотентны (повторный вызов возвращает 200). Кэш сообщений
и списков чатов сбрасывается, каждому прочитанному сообщению рассылается `message.read`.
- `POST /chats/{chat_id}/typing` — индикатор «печатает»: другим участникам чата
  уходит `message.typing` (`{ chat_id, user_id, typing: true }`). Не участник чата → `403`.
- `POST /chats/{chat_id}/recording` — индикатор записи аудио/видео: другим участникам
  чата уходит `message.recording` (`{ chat_id, user_id, recording, type }`).
  Тело необязательно: `recording` (по умолчанию `true`), `type` — `audio|video`
  (по умолчанию `audio`). Неверный `type` → `422 validation_error`, не участник
  чата → `403`. Пример тела: `{ "recording": true, "type": "video" }`.

## Закреплённые сообщения

- `POST /chats/{chat_id}/pin/{message_id}` / `DELETE /chats/{chat_id}/pin/{message_id}`.
  События `message.pinned` / `message.unpinned`.
- `GET /chats/{chat_id}/pinned`.

## Медиа чата

- `GET /chats/{chat_id}/media` — медиа-сообщения чата.
- `DELETE /chats/{chat_id}/messages` — очистить историю (soft-delete).
