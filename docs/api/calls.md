<p align="center">
  <img src="../assets/calls.svg" width="100%" alt="Звонки"/>
</p>
# Звонки (LiveKit + WebRTC)

Префикс: `/calls`. Все эндпоинты требуют `Bearer`. Ошибки: несуществующий звонок →
`404 not_found`, пользователь не участник чата звонка → `403 forbidden`.

## LiveKit (аудио/видео звонки с записью)

### Создание звонка

`POST /calls/livekit/start` — создать LiveKit комнату и начать звонок:
`{ "chat_id": "uuid", "type": "audio" | "video", "group": false }`.
Возвращает `{ call, room_name }`. Имя комнаты — `jeogram_<call_id>`
(префикс настраивается `LIVEKIT_ROOM_PREFIX`). При `group: true` — групповой режим
до 50 участников. Всем участникам чата (включая инициатора) рассылается `call.started`:

```json
{
  "type": "call.started",
  "payload": {
    "call": { "id": "uuid", "chat_id": "uuid", "status": "active", "initiator": "uuid", "type": "video" },
    "call_id": "uuid",
    "chat_id": "uuid",
    "initiator": "uuid",
    "initiator_id": "uuid",
    "room_name": "jeogram_<call_id>"
  }
}
```

### Управление

- `POST /calls/livekit/{id}/end` — завершить звонок. Доступно **любому участнику чата**,
  не только инициатору. Если завершает не инициатор, звонок получает
  `reason: "declined"`. Повторный вызов идемпотентен (`200`). Комната LiveKit удаляется
  (best-effort), звонок переходит в `status: "ended"` с `ended_at`.
- `POST /calls/livekit/{id}/decline` — алиас `/end` (отклонить/завершить звонок).
- `POST /calls/livekit/{id}/join` — присоединиться к групповому звонку, получить
  `token`, `room_name` и `client_url`.
- `GET /calls/livekit/{id}/token` — получить JWT-токен для входа в LiveKit комнату.
- `GET /calls/livekit/{id}/participants` — список участников LiveKit комнаты.
- `POST /calls/livekit/{id}/mute` — мьют микрофона/камеры: `{ "kind": "audio" | "video", "muted": true }`.

При завершении/отклонении/истечении TTL всем участникам чата рассылается `call.ended`:

```json
{
  "type": "call.ended",
  "payload": {
    "call_id": "uuid",
    "chat_id": "uuid",
    "status": "ended",
    "ended_by": "uuid",
    "reason": "ended",
    "ended_at": "2026-01-01T12:00:00Z"
  }
}
```

`reason`: `ended` (инициатор), `declined` (другой участник), `timeout` (stale cleanup,
статус звонка при этом `missed`). `client_url` всегда нормализуется до `ws://` или
`wss://` (значение `LIVEKIT_PUBLIC_URL`).

### Запись

- `POST /calls/livekit/{id}/record/start` — запустить серверную запись комнаты.
- `POST /calls/livekit/{id}/record/stop` — остановить запись, получить `recording_url`.
- `GET /calls/livekit/{id}/recording` — получить ссылку на запись.

### Комнаты и ICE

- `GET /calls/livekit/rooms` — список активных LiveKit комнат.
- `GET /calls/livekit/ice-servers` — ICE-серверы для WebRTC + `client_url`:

```json
{
  "ice_servers": [ { "urls": "stun:stun.l.google.com:19302" } ],
  "client_url": "ws://192.168.31.15:7880",
  "recording_enabled": false
}
```

### Устаревшие звонки (stale cleanup)

Фоновый воркер (ticker 30с) завершает зависшие звонки без активности участников
(для LiveKit — проверка `ListParticipants`) по истечении `RTC_CALL_STALE_TTL`
(по умолчанию `2m`): звонок получает `status: "missed"`, `reason: "timeout"`,
`ended_at`, и рассылается `call.ended`. `GET /calls/active` возвращает только
активные (не завершённые) звонки пользователя по его чатам.

## WebRTC-сигналинг (опционально)

`WS /calls/ws` — WebSocket-соединение для обмена SDP/ICE между участниками.
Клиент шлёт JSON `{ "type": "offer|answer|ice|call|hangup", "chat_id": "...", "to": "userID", "payload": {...} }`,
сервер пересылает остальным участникам чата (кроме отправителя) как
событие `call.signal`.

## WebRTC-звонки без LiveKit

- `POST /calls` — начать звонок (`{ "chat_id": "uuid", "type": "audio" | "video", "mode": "..." }`);
  рассылает `call.started` (`call`, `call_id`, `chat_id`, `initiator`, `initiator_id`).
- `GET /calls/active` — активные звонки пользователя (завершённые/отклонённые не входят).
- `GET /calls/history` — история звонков.
- `GET /calls/{id}` — звонок по id (поля `status`, `ended_by`, `reason`, `ended_at`,
  `recording`, `recording_url`, ...).
- `POST /calls/{id}/join` — присоединиться (событие `call.joined`).
- `POST /calls/{id}/mute` — мьют (`call.participant_muted`).
- `POST /calls/{id}/end` — завершить звонок (любой участник чата; не-инициатор →
  `reason: "declined"`; повторный вызов идемпотентен 200; рассылает `call.ended`).
- `GET /calls/ice-servers` — ICE-серверы (без `client_url`:

```json
{
  "ice_servers": [
    { "urls": "stun:stun.l.google.com:19302" },
    { "urls": "turn:turn.example.com:3478", "username": "...", "credential": "..." }
  ],
  "recording_enabled": false
}
```

).
Конфигурируется env: `RTC_STUN_SERVERS`, `RTC_TURN_SERVERS`, `RTC_TURN_USER`,
`RTC_TURN_PASSWORD`, `RTC_RECORDING_ENABLED`, `RTC_RECORDING_DIR`,
`RTC_CALL_STALE_TTL`.

## Запись звонка (WebRTC, без LiveKit)

`POST /calls/{id}/record` (только инициатор) — `{ "action": "start" | "stop" }`.
Обновляет поле `recording` звонка.
`POST /calls/{id}/recording` — `{ "url": "https://.../rec.webm" }`.
Сохраняет ссылку на запись в поле `recording_url` звонка (доступно через `GET /calls/{id}`).
