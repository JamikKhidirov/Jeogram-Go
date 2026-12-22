# Realtime: Raw WebSocket (`/ws`)

Jeogram доставляет события в реальном времени через **raw WebSocket**.
Это основной транспорт для реалтайм-коммуникации между клиентом и сервером.

> **Коротко:** сервер слушает `0.0.0.0:8080` (все интерфейсы), WebSocket `/ws`
> работает на том же порту. С телефона подключайтесь к
> `ws://<IP-компьютера>:8080/ws?token=<access_token>`.

---

## 0. Быстрая проверка по Wi-Fi / LAN (телефон, другой ПК)

WebSocket не требует отдельного порта: он живёт на том же HTTP-сервере
(`HTTP_HOST:HTTP_PORT`, по умолчанию `0.0.0.0:8080`). Если HTTP доступен с
телефона, то и `/ws` доступен.

### 1) Узнайте IPv4 компьютера

Windows: `ipconfig` → «IPv4-адрес» активного адаптера (например,
`192.168.31.15`). Телефон и компьютер должны быть в **одной** Wi-Fi-сети.

### 2) Пропишите адрес в `.env`

```dotenv
LAN_IP=192.168.31.15
HTTP_HOST=0.0.0.0
PUBLIC_BASE_URL=http://192.168.31.15:8080
```

- `HTTP_HOST=0.0.0.0` — слушать все интерфейсы (Wi-Fi, Ethernet, localhost).
  `HTTP_HOST=localhost` или `127.0.0.1` — сервер будет виден **только** с этого ПК.
- `LAN_IP` — чтобы ссылки на медиа и LiveKit не указывали на `localhost`.
  Сервер сам подставит этот IP в `MEDIA_BASE_URL` и `LIVEKIT_PUBLIC_URL`,
  если там стоит `localhost`.
- `PUBLIC_BASE_URL` — один постоянный адрес сервиса (IP, имя или домен).
  Если задан, Swagger и ссылки в баннере используют его; для HTTPS-домена
  WebSocket автоматически будет `wss://`. Подробно — [NETWORKING.md](NETWORKING.md).

Всё это (плюс правило брандмауэра) делает скрипт:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/start-lan-local.ps1
```

### 3) Проверьте, что порт слушается на всех интерфейсах

```powershell
netstat -ano | findstr :8080
```

Правильно: `0.0.0.0:8080` или `[::]:8080`.
Неправильно: `127.0.0.1:8080` — значит, в `.env` стоит `HTTP_HOST=localhost`.

### 4) Разрешите порт в брандмауэре Windows (один раз)

PowerShell от администратора:

```powershell
netsh advfirewall firewall add rule name="Jeogram API 8080" dir=in action=allow protocol=TCP localport=8080 profile=any
```

### 5) Адреса с других устройств

Подставьте свой IP:

| Что | Адрес |
|-----|-------|
| Swagger UI | `http://192.168.31.15:8080/swagger/index.html` |
| Health | `http://192.168.31.15:8080/health` |
| WebSocket | `ws://192.168.31.15:8080/ws?token=<access_token>` |
| Socket.IO | `ws://192.168.31.15:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket` |
| WebRTC-сигналинг | `ws://192.168.31.15:8080/calls/ws?token=<access_token>` |

### 6) Готовые проверки

Полный end-to-end тест (создаёт двух пользователей, чат, отправляет сообщение
и ждёт `message.new`; нужен Go):

```powershell
go run ./scripts/wsprobe -base http://192.168.31.15:8080
```

Только подключение к `/ws` и приём событий (Go не нужен, достаточно PowerShell):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://192.168.31.15:8080
```

Проверка из браузера на телефоне (DevTools → Console):

```js
const ws = new WebSocket("ws://192.168.31.15:8080/ws?token=" + prompt("access_token"));
ws.onopen = () => console.log("WS OK:", ws.readyState);
ws.onmessage = (e) => console.log("EVENT:", e.data);
ws.onerror = (e) => console.error("WS ERROR:", e);
```

---

## 1. Подключение

**URL:** `ws://localhost:8080/ws` (локально) или `ws://<IP-компьютера>:8080/ws`
(с телефона/другого ПК в той же Wi-Fi-сети). Для HTTPS-продакшена — `wss://`.

**Аутентификация:** JWT-токен передаётся либо в заголовке, либо в query-параметре:

```text
ws://localhost:8080/ws?token=<access_token>
```

Или через заголовок:

```
Authorization: Bearer <access_token>
```

> Для браузеров кастомный заголовок на WebSocket поставить нельзя — используйте query-параметр `?token=`. Сервер читает токен и из заголовка, и из query.

### Пример подключения (JavaScript / browser)

```js
const ws = new WebSocket("ws://localhost:8080/ws?token=" + accessToken);

ws.onopen = () => console.log("WebSocket connected");
ws.onmessage = (e) => {
  const event = JSON.parse(e.data);
  console.log("Received:", event.type, event.payload);
};
ws.onclose = () => console.log("WebSocket disconnected");
ws.onerror = (err) => console.error("WebSocket error:", err);
```

### Пример подключения (Node.js, `ws` библиотека)

```js
const WebSocket = require("ws");

const ws = new WebSocket("ws://localhost:8080/ws?token=" + accessToken);

ws.on("open", () => console.log("connected"));
ws.on("message", (data) => {
  const event = JSON.parse(data);
  console.log(event.type, event.payload);
});
```

---

## 2. Формат событий

Каждое событие — это JSON-объект:

```json
{
  "type": "<event_name>",
  "payload": { ... }
}
```

`type` — имя события, `payload` — данные события (разная структура для разных типов).

---

## 3. Входящие события (сервер → клиент)

| Событие | Когда приходит | Содержимое `payload` |
|---------|---------------|----------------------|
| `chat.created` | Создан личный или групповой чат | `{ chat_id, chat, created_by? }` (`chat` — снимок `PublicChat` для получателя) |
| `chat.updated` | Изменены название/аватар/описание/E2EE/роль/владелец/mute/invite_code | `{ chat_id, chat, updated_by, fields: [...], ... }` (доп. поля: `user_id`, `role`, `owner_id`, `muted`, `invite_code`) |
| `chat.participant_added` | Участник добавлен в группу или вступил по коду | `{ chat_id, chat, user_id, added_by, joined? }` |
| `chat.participant_removed` | Участник удалён из группы | `{ chat_id, chat, user_id, removed_by }` |
| `chat.left` | Пользователь вышел из чата (при передаче прав — `new_owner_id`) | `{ chat_id, chat, user_id, new_owner_id? }` |
| `chat.pinned` / `chat.unpinned` | Чат закреплён/откреплён у пользователя | `{ chat_id, chat, user_id, pinned }` |
| `chat.archived` / `chat.unarchived` | Чат архивирован/разархивирован у пользователя | `{ chat_id, chat, user_id, archived }` |
| `message.new` | Новое сообщение в чате | `PublicMessage` объект |
| `message.edited` | Сообщение отредактировано | `PublicMessage` объект |
| `message.deleted` | Сообщение удалено (у себя или «для всех») | `{ chat_id, message_id, user_id, deleted_for_all, deleted_at?, deleted_for_all_at? }` |
| `message.deleted_for_all` | Сообщение удалено «для всех» | `{ chat_id, message_id, user_id }` (+ дублирующее `message.deleted` с `deleted_for_all: true`) |
| `message.read` | Сообщение прочитано (receipt) | `{ chat_id, message_id, user_id, reader_id }` (`reader_id = user_id`) |
| `message.reaction` | Реакция добавлена/убрана | `{ chat_id, message_id, emoji, user_id, action: "add"\|"remove", reactions: [...] }` |
| `message.pinned` / `message.unpinned` | Сообщение закреплено/откреплено | `{ chat_id, message_id, user_id, pinned }` |
| `message.typing` | Кто-то печатает в чате | `{ chat_id, user_id, typing: true }` |
| `message.recording` | Кто-то записывает аудио/видео в чате | `{ chat_id, user_id, recording: true\|false, type: "audio"\|"video" }` |
| `call.started` | Начат аудио/видео звонок (LiveKit или WebRTC) | `{ call, call_id, chat_id, initiator, initiator_id, room_name? }` (`room_name` — для LiveKit) |
| `call.joined` | Участник присоединился к звонку | `{ call_id, user_id }` |
| `call.signal` | WebRTC/SDP сигнал звонка | `{ from, type, chat_id, data }` |
| `call.ended` | Звонок завершён/отклонён/истёк по TTL | `{ call_id, chat_id, status, ended_by, reason, ended_at? }` |
| `call.participant_muted` | Участник отключил микрофон/камеру | `{ call_id, user_id, kind, muted }` |
| `message.recording` | Кто-то записывает аудио/видео в чате | `{ chat_id, user_id, recording: true\|false, type: "audio"\|"video" }` |
| `notification` | Новое in-app уведомление | `Notification` объект |
| `presence` | Изменение онлайн-присутствия | `{ user_id, online, last_seen_at }` (`last_seen_at: null` при online; скрывается при `invisible`/`online_visible=false`) |
| `user.status` | Смена статуса (`POST /user/status`) или присутствия (presence-hook) | `{ user_id, status?, online, last_seen_at }` (`status` есть только у `POST /user/status`: `online\|dnd\|invisible`) |
| `admin.broadcast` | Рассылка от администратора | `{ title, body }` |
| `auth.code_sent` | Код подтверждения отправлен на email | `{ email, purpose }` |
| `profile.updated` | Профиль пользователя обновлён | `{ user_id, fields, user }` |

---

## 4. Исходящие сообщения (клиент → сервер)

**Важно:** `/ws` — односторонний канал «сервер → клиент». Сервер читает
входящие кадры только для того, чтобы заметить обрыв, и **игнорирует их
содержимое**. Отправлять JSON в `/ws` (например, `typing`) бессмысленно —
события не будет.

Все действия выполняются обычными HTTP-запросами, а результат приходит
событием в WebSocket:

| Действие | HTTP-запрос | Событие в `/ws` |
|----------|-------------|-----------------|
| «Печатает…» | `POST /chats/{chat_id}/typing` | `message.typing` |
| «Записывает аудио/видео» | `POST /chats/{chat_id}/recording` (`{ "recording": true\|false, "type": "audio"\|"video" }`, тело необязательно) | `message.recording` |
| Отметить прочитанным | `POST /chats/{chat_id}/read` или `POST /messages/{id}/read` | `message.read` |
| Отправить сообщение | `POST /messages` / `POST /chats/{chat_id}/messages` | `message.new` |
| Редактировать сообщение | `PUT /messages/{id}` | `message.edited` |
| Удалить у себя | `DELETE /messages/{id}` | `message.deleted` |
| Удалить «для всех» | `DELETE /chats/{chat_id}/messages/{id}/admin` | `message.deleted_for_all` + `message.deleted` |
| Реакция | `POST /messages/{id}/reactions` / `DELETE ...?emoji=` | `message.reaction` |
| Закрепить/открепить сообщение | `POST`/`DELETE /chats/{chat_id}/pin/{message_id}` | `message.pinned` / `message.unpinned` |
| Создать чат | `POST /chats/private`, `POST /chats/group` | `chat.created` |
| Обновить чат | `PUT /chats/{chat_id}`, аватар, E2EE, роли, invite, mute | `chat.updated` |
| Добавить/удалить участника | `POST /chats/{chat_id}/participants`, `DELETE .../participants/{user_id}`, `POST /chats/join` | `chat.participant_added` / `chat.participant_removed` |
| Выйти из чата | `POST /chats/{chat_id}/leave` | `chat.left` |
| Закрепить/архивировать чат | `POST /chats/{chat_id}/pin`, `POST /chats/{chat_id}/archive` и `DELETE`-варианты | `chat.pinned`/`chat.unpinned`, `chat.archived`/`chat.unarchived` |
| Начать звонок | `POST /calls` или `POST /calls/livekit/start` | `call.started` |
| Завершить/отклонить звонок | `POST /calls/{id}/end`, `POST /calls/livekit/{id}/end` или `/decline` | `call.ended` |
| Сменить статус | `POST /user/status` | `user.status` |
| Обновить профиль/аватар | `PUT /user/profile`, `POST /user/avatar`, `POST /user/avatar/upload`, `DELETE /user/avatar` | `profile.updated` |

Единственный WebSocket, который **принимает** сообщения от клиента, — это
`/calls/ws` (WebRTC-сигналинг). Формат кадра:

```json
{
  "type": "offer",
  "chat_id": "<chat_id>",
  "to": "<user_id, необязательно>",
  "payload": { "sdp": "..." }
}
```

Сервер проверит, что отправитель — участник чата, и перешлёт кадр остальным
участникам как событие `call.signal`:

```json
{
  "type": "call.signal",
  "payload": { "from": "<user_id>", "type": "offer", "chat_id": "<chat_id>", "data": { "sdp": "..." } }
}
```

---

## 5. Email-коды подтверждения (через WebSocket)

При регистрации, смене email или сброса пароля сервер отправляет код на email пользователя. Событие `auth.code_sent` приходит через WebSocket, чтобы клиент знал, что код отправлен.

### Регистрация

1. Клиент отправляет `POST /auth/register` с email
2. Сервер создаёт пользователя и отправляет код подтверждения на email
3. Через WebSocket приходит событие:

```json
{
  "type": "auth.code_sent",
  "payload": { "email": "user@example.com", "purpose": "registration" }
}
```

4. Клиент подтверждает код через `POST /auth/verify-email`

### Смена email

1. Клиент отправляет `POST /auth/change-email/request` с новым email
2. Сервер отправляет код на новый email
3. Через WebSocket приходит:

```json
{
  "type": "auth.code_sent",
  "payload": { "email": "new@example.com", "purpose": "email_change" }
}
```

4. Клиент подтверждает через `POST /auth/change-email`

---

## 6. Редактирование профиля (через WebSocket)

При обновлении профиля через HTTP (`PUT /user/profile`, `POST /user/avatar`, `POST /user/avatar/upload`, `DELETE /user/avatar`) сервер рассылает событие `profile.updated` заинтересованным пользователям (сам пользователь, его контакты и собеседники по чатам):

```json
{
  "type": "profile.updated",
  "payload": { "user_id": "<uuid>", "fields": ["username", "avatar_url"], "user": { "id": "<uuid>", "...": "..." } }
}
```

Это позволяет синхронизировать профиль на всех устройствах в реальном времени.

---

## 7. Звонки и Push-уведомления (LiveKit + WebRTC)

### Создание звонка

1. Клиент отправляет `POST /calls/livekit/start` (или `POST /calls` для WebRTC)
2. Сервер создаёт звонок в базе данных (PostgreSQL) со статусом `active`
3. Через LiveKit создаётся комната для аудио/видео звонка (`jeogram_<call_id>`)
4. Через WebSocket всем участникам чата приходит событие `call.started`:

```json
{
  "type": "call.started",
  "payload": {
    "call": { "id": "<uuid>", "chat_id": "<uuid>", "status": "active", "...": "..." },
    "call_id": "<uuid>",
    "chat_id": "<uuid>",
    "initiator": "<user_id>",
    "initiator_id": "<user_id>",
    "room_name": "jeogram_<call_id>"
  }
}
```

### Push-уведомления о звонке

При создании звонка сервер отправляет push-уведомления всем участникам чата:

- **Android** — через Firebase Cloud Messaging (FCM)
- **iOS** — через Apple Push Notification service (APNs)

Пуш содержит информацию о звонке, чтобы пользователь мог принять или отклонить его.

### Присоединение к звонку

1. Клиент вызывает `POST /calls/livekit/{id}/join` или `GET /calls/livekit/{id}/token`
2. Сервер возвращает LiveKit JWT-токен, имя комнаты и `client_url`
   (`{ token, room_name, client_url }`). Токен содержит `sub=<user_id>` и видеогранты
   `roomJoin: true`, `room: "<room_name>"`, `canPublish: true`, `canSubscribe: true`,
   `canPublishData: true` (внутри claim `video`) — такой токен принимает
   `GET /rtc/validate` самого LiveKit.
3. Клиент подключается к `ws://<livekit_host>/rtc?access_token=<token>&autoSubscribe=1`
   (адрес берётся из `client_url`).
4. Если звонок уже завершён/неактивен, `join` и `token` возвращают `409 call_not_active`;
   чужой чат — `403`, несуществующий звонок — `404`.

### Завершение и отклонение звонка

1. Завершить/отклонить звонок может **любой участник чата**:
   `POST /calls/livekit/{id}/end`, `POST /calls/livekit/{id}/decline` (алиас) или `POST /calls/{id}/end`
2. Если завершает не инициатор, звонок получает `reason: "declined"`. Повторный вызов идемпотентен (200).
3. Сервер удаляет LiveKit-комнату (best-effort), переводит звонок в `status: "ended"` с `ended_at` и рассылает `call.ended`:

```json
{
  "type": "call.ended",
  "payload": {
    "call_id": "<uuid>",
    "chat_id": "<uuid>",
    "status": "ended",
    "ended_by": "<user_id>",
    "reason": "ended",
    "ended_at": "2026-01-01T12:00:00Z"
  }
}
```

Фоновый cleanup переводит зависшие звонки без активности в `missed` (`reason: "timeout"`) и тоже шлёт `call.ended` (`RTC_CALL_STALE_TTL`, по умолчанию `2m`).

### Мьют микрофона/камеры

1. Клиент вызывает `POST /calls/livekit/{id}/mute` с
   `{ "kind": "audio|video", "muted": true }` (опционально `track_sid` для конкретного трека)
2. Сервер best-effort вызывает LiveKit `MutePublishedTrack` для треков участника
   подходящего `kind` (или `track_sid`); если трек/комната ещё не найдены — это не ошибка.
3. Через WebSocket/Socket.IO рассылается `call.participant_muted`
   `{ call_id, user_id, kind, muted }`

### Запись звонка (LiveKit Egress)

1. `POST /calls/livekit/{id}/record/start` запускает Egress-запись комнаты
   (`RoomCompositeEgress`, MP4 в `/out/<room>.mp4`; `call.recording = true`).
   В lite- и full-стеке сервис `livekit-egress` уже подключён к LiveKit и Redis.
   Если Egress отсутствует/недоступен — ответ `503 recording_unavailable`; прочая
   ошибка LiveKit — `502 livekit_error`.
2. `POST /calls/livekit/{id}/record/stop` останавливает запись, дожидается
   готовности файла (опрос `ListEgress`) и сохраняет `recording: false`,
   `recording_url` (`<PUBLIC_BASE_URL>/recordings/<file>.mp4` для локального
   output), `recorded_at`. Ошибки те же: `503` без Egress, `502` при прочих
   ошибках/статусе `EGRESS_FAILED`.
3. `GET /calls/livekit/{id}/recording` возвращает
   `{ call_id, recording, recording_url, recorded_at }`.
4. `GET /recordings/{file}` раздаёт готовый MP4 из `RTC_RECORDING_DIR`
   (публичный, поддерживает `Range`).
5. Для завершённого/неактивного звонка `record/start` и `record/stop` возвращают
   `409 call_not_active`.

### Индикатор записи аудио/видео в чате

Клиент отправляет `POST /chats/{chat_id}/recording`:

```json
{ "recording": true, "type": "video" }
```

- Тело необязательно: по умолчанию `recording: true`, `type: "audio"`.
- Допустимые `type`: `"audio"` и `"video"`; иное значение → `422 validation_error`.
- Не участник чата → `403`.
- Остальные участники чата получают `message.recording`:

```json
{
  "type": "message.recording",
  "payload": {
    "chat_id": "<uuid>",
    "user_id": "<uuid>",
    "recording": true,
    "type": "video"
  }
}
```

---

## 8. Push-уведомления (Android / iOS)

### Регистрация устройства

Клиент регистрирует push-токен через `POST /notifications/device`:

```json
{
  "platform": "ios",
  "token": "<apns_device_token>",
  "device_model": "iPhone 14",
  "os_version": "17.0",
  "app_version": "1.0.0"
}
```

### Типы пуш-уведомлений

| Событие | Когда отправляется | Содержимое |
|---------|-------------------|------------|
| `call.incoming` | Входящий звонок | `call_id`, `chat_id`, `room_name`, `type`, `initiator` |
| `message.new` | Новое сообщение | `chat_id`, `message_id`, `text`, `sender_id` |
| `message.reaction` | Новая реакция | `message_id`, `emoji`, `user_id` |
| `system.alert` | Системное уведомление | `title`, `body` |

### Android (FCM)

Пуш отправляется через Firebase Cloud Messaging. Требуется `FCM_SERVER_KEY` или `FCM_OAUTH_TOKEN` в `.env`.

### iOS (APNs)

Пуш отправляется через Apple Push Notification service. Требуется `APNS_KEY_ID`, `APNS_TEAM_ID`, `APNS_KEY_PATH`, `APNS_BUNDLE_ID` в `.env`.

---

## 9. Админ-рассылка пуш-уведомлений

Администратор может отправить push-уведомление всем онлайн-пользователям через `POST /admin/broadcast`:

```json
{
  "title": "Важное объявление",
  "body": "Приложение будет недоступно с 02:00 до 04:00 по техпричинам"
}
```

Сервер:
1. Сохраняет уведомление в базу данных
2. Рассылает через WebSocket событие `admin.broadcast`
3. Отправляет push-уведомления всем устройствам (Android + iOS)

---

## 10. Тестирование в Postman

1. Импортируйте **оба** файла: сначала окружение
   `postman/Jeogram.postman_environment.json`, затем коллекцию
   `postman/Jeogram API.postman_collection.json`
2. Выберите окружение `Jeogram Local` в правом верхнем углу Postman
3. Войдите: папка `01. Auth` → `POST /auth/register` или `POST /auth/login`
   (токен автоматически сохранится в `{{access_token}}`)
4. Откройте папку `12. Realtime — WebSocket и Socket.IO`:
   - `WS /ws — основной канал realtime` → **Connect** → `ws://localhost:8080/ws?token={{access_token}}`
   - `Socket.IO /socket.io — подключение` → **Connect** → отправьте кадр `40`
   - `WS /calls/ws — сигналинг WebRTC` → сигналинг offer/answer/ice
   - `LiveKit /rtc — сигналинг SFU` → подключение к комнате LiveKit
5. В другой вкладке выполните действие (отправьте сообщение, создайте звонок)
6. В окне WebSocket придёт соответствующее событие в реальном времени

Полный порядок работы по папкам: `00 Старт → 01 Auth → 02 Auth → 03 Users →
04 Contacts → 05 Chats → 06 Messages → 07 Media → 08 Notifications → 09 E2EE →
10 Calls → 11 Calls LiveKit → 12 Realtime → 13 Phone → 14 Admin → 15 Cleanup`.
Идентификаторы (`chat_id`, `message_id`, `call_id`, `livekit_token`) подставляются
автоматически тест-скриптами запросов.

---

## 11. Надёжность, таймауты и переподключение

### Что делает сервер

- **Проверка токена до upgrade.** Если `token` отсутствует или просрочен,
  сервер отвечает `HTTP 401` и WebSocket не открывается. В браузере это
  выглядит как `WebSocket connection failed` — смотрите Network/консоль.
- **Ping каждые 30 секунд.** Стандартные клиенты (`WebSocket` в браузере,
  `gorilla/websocket`, `ws` в Node.js, `ClientWebSocket` в .NET) отвечают
  `Pong` автоматически. Ping помогает обнаружить «мёртвое» соединение:
  ошибка записи закрывает его, после чего клиент должен переподключиться.
- **Лимит входящего кадра — 1 МБ.** В `/ws` входящие кадры всё равно
  игнорируются; лимит нужен только для защиты.
- **Буфер отправки — 64 сообщения.** Медленный клиент, который не читает
  сокет, отключается, чтобы не тормозить остальных.
- **Несколько устройств.** Один пользователь может держать несколько
  соединений одновременно; события приходят на все.
- **История не повторяется.** WebSocket доставляет только события «здесь и
  сейчас». Пропущенные сообщения клиент добирает обычными HTTP-запросами
  (`GET /chats/{chat_id}/messages`, `GET /notifications`).

### Переподключение на клиенте

Токен тот же, подключайтесь заново с увеличивающейся паузой. Пример:

```js
let attempt = 0;

function connect() {
  const ws = new WebSocket(`ws://192.168.31.15:8080/ws?token=${accessToken}`);

  ws.onopen = () => { attempt = 0; console.log("WS connected"); };

  ws.onclose = () => {
    const delay = Math.min(30000, 1000 * 2 ** attempt++);
    console.log(`WS closed, reconnect in ${delay} ms`);
    setTimeout(connect, delay);
  };

  ws.onmessage = (e) => {
    const ev = JSON.parse(e.data);
    // обработать ev.type / ev.payload
  };
}

connect();
```

### Отладка

- Логи сервера: `msg("ws client registered")` при подключении (уровень Debug).
- `netstat -ano | findstr :8080` — проверка, что порт открыт на `0.0.0.0`.
- `scripts/wsprobe` и `scripts/ws-check.ps1` — автоматические проверки.
- Если событий нет, но соединение открыто: проверьте, что действие сделано
  **по HTTP** (см. раздел 4), и что оба пользователя — участники чата.

---

## 12. Socket.IO — второй транспорт

Кроме raw WebSocket доступен Socket.IO-транспорт (`/socket.io`, протокол v2 /
Engine.IO v3). События те же самые, подключение:

```text
ws://localhost:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket
```

Подробности (handshake, кадры `40`/`42`, пример на socket.io-client) —
в [SOCKETIO.md](SOCKETIO.md).

---

## 13. LiveKit (SFU) — звонки через WebSocket

Для звонков с SFU-маршрутизацией клиент подключается к самому LiveKit:

```text
ws://{{livekit_host}}/rtc?access_token=<livekit_token>&autoSubscribe=1
```

Токен, имя комнаты и `client_url` берутся из `POST /calls/livekit/{id}/join`
(ответ: `{ token, room_name, client_url }`). `client_url` всегда нормализуется
до `ws://` или `wss://`; тот же адрес отдаёт `GET /calls/livekit/ice-servers`
вместе с `ice_servers` и `recording_enabled`. В Postman это запросы в папке
`11. Calls LiveKit` и WebSocket `LiveKit /rtc` в папке `12. Realtime`.

Токен доступа содержит `sub=<user_id>` и видеогранты `roomJoin`, `room=<room_name>`,
`canPublish`, `canSubscribe`, `canPublishData` внутри claim `video`; его можно
проверить запросом `GET http://<livekit_host>:7880/rtc/validate?access_token=<token>`
(ответ `200 success`). Завершённый/неактивный звонок не выдаёт токен (`409
call_not_active`), чужой чат — `403`, отсутствующий звонок — `404`.

---

## 14. Диагностика: почему не работает с телефона

| Симптом | Причина | Что сделать |
|---------|---------|-------------|
| `netstat` показывает `127.0.0.1:8080` | `HTTP_HOST=localhost` / `127.0.0.1` | Поставить `HTTP_HOST=0.0.0.0` в `.env` и перезапустить сервер |
| На ПК работает, с телефона `ERR_CONNECTION_REFUSED` | Брандмауэр Windows или разные сети | Разрешить порт 8080 (раздел 0), проверить, что Wi-Fi один и тот же |
| `ERR_CONNECTION_TIMED_OUT` с телефона | Гостевая Wi-Fi-сеть / изоляция клиентов (AP isolation) / VPN | Отключить VPN, использовать домашнюю сеть, проверить настройку роутера |
| WebSocket `HTTP 401` / `WebSocket connection failed` | Нет токена, истёк `JWT_ACCESS_TTL`, опечатка в параметре | Получить новый `access_token` через `/auth/login`, передать `?token=` или заголовок |
| `404` на `/ws` | Опечатка в пути или старый бинарник | Проверить `ws://IP:8080/ws?token=...`, пересобрать (`go build ./...`) |
| Соединение открыто, но события не приходят | `/ws` только принимает события от сервера; действие сделано не по HTTP | Смотреть раздел 4; проверить, что пользователь — участник чата |
| В браузере с HTTPS-страницы не подключается `ws://` | Mixed content | Использовать `wss://` (reverse proxy/Traefik) или открывать страницу по HTTP |
| С телефона не открываются картинки/медиа | `MEDIA_BASE_URL` указывает на `localhost` | Задать `LAN_IP`, сервер сам подставит его (или прописать `MEDIA_BASE_URL=http://IP:8080/media`) |
| Звонки не соединяются с телефона | `LIVEKIT_PUBLIC_URL` указывает на `localhost` | Задать `LAN_IP`; проверить `LIVEKIT_PUBLIC_URL=ws://IP:7880` |

Полезные команды:

```powershell
# кто слушает порт
netstat -ano | findstr :8080

# проверить HTTP с телефона/другого ПК (браузер)
#   http://<IP>:8080/health   -> {"status":"ok"}

# полный тест realtime
go run ./scripts/wsprobe -base http://<IP>:8080

# только подключение к WebSocket
powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://<IP>:8080
```

