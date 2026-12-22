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
Возвращает `{ call, room_name, client_url }` (`client_url` нормализуется до `ws://`
или `wss://`). Имя комнаты — `jeogram_<call_id>` (префикс настраивается
`LIVEKIT_ROOM_PREFIX`). При `group: true` — групповой режим до 50 участников. Если
создать комнату LiveKit не удалось, звонок закрывается (`status: ended`,
`reason: livekit_error`), а запрос возвращает `502 livekit_unavailable`.
Всем участникам чата (включая инициатора) рассылается `call.started`:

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
- `POST /calls/livekit/{id}/join` — присоединиться к звонку, получить
  `{ token, room_name, client_url }`. Токен содержит `sub=<user_id>` и видеогранты
  `roomJoin: true`, `room: "<room_name>"`, `canPublish: true`, `canSubscribe: true`,
  `canPublishData: true` (внутри claim `video`); проверяется LiveKit
  `GET /rtc/validate?access_token=<token>` (`200 success`).
- `GET /calls/livekit/{id}/token` — получить JWT-токен для входа в LiveKit комнату
  (то же, что join, но без регистрации участника).
- `GET /calls/livekit/{id}/participants` — список участников LiveKit комнаты.
- `POST /calls/livekit/{id}/mute` — мьют микрофона/камеры:
  `{ "kind": "audio" | "video", "muted": true, "track_sid": "опционально" }`.
  Сервер best-effort вызывает LiveKit `MutePublishedTrack` для треков участника
  подходящего `kind` (или указанного `track_sid`); отсутствие трека/комнаты не ошибка.
  Рассылает `call.participant_muted { call_id, user_id, kind, muted }`.

Для завершённого/неактивного звонка `join`, `token`, `record/start` и `record/stop`
возвращают `409 call_not_active`. Несуществующий звонок → `404`, чужой чат → `403`.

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

В Docker-стеке (и lite, и full) поднимаются сервисы `livekit-egress` (LiveKit
Egress) и one-shot `livekit-egress-init`. Egress подключается к LiveKit и Redis,
пишет MP4-запись комнаты в локальный `/out` общего volume `recordings-data`,
а `app` раздаёт файлы по публичному `GET /recordings/{file}` (Range-запросы
поддерживаются). Включение: `RTC_RECORDING_ENABLED=true`,
`RTC_RECORDING_DIR=/out`. Требуется общий Redis у LiveKit (`--redis-host redis:6379`)
и Egress (`redis.address: redis:6379`); адрес LiveKit для Egress — `ws://livekit:7880`.

- `POST /calls/livekit/{id}/record/start` — запустить серверную Egress-запись комнаты:
  `RoomCompositeEgress` (`layout: speaker`, MP4 `file_outputs` в
  `<RTC_RECORDING_DIR>/<room_name>.mp4`). Возвращает `{ "status": "recording_started" }`,
  сохраняет `call.recording = true`. Если LiveKit не смог стартовать Egress
  (например, Egress не развёрнут или не подключён к Redis) → `503 recording_unavailable`;
  прочая ошибка LiveKit/Egress → `502 livekit_error`; неактивный/завершённый
  звонок → `409 call_not_active`.
- `POST /calls/livekit/{id}/record/stop` — остановить запись (`StopEgress`),
  дождаться готовности файла (опрос `ListEgress` до 20 с), сохранить
  `recording: false`, `recording_url` (ссылка вида
  `<PUBLIC_BASE_URL>/recordings/<файл>.mp4` для локального output или
  исходный HTTP(S)-URL для внешнего хранилища) и `recorded_at`. Возвращает
  `{ "status": "recording_stopped", "recording_url": "..." }`. Ошибки те же:
  `503 recording_unavailable`, `502 livekit_error` (включая неудачный статус
  Egress `EGRESS_FAILED`/`EGRESS_ABORTED`), `409 call_not_active`.
- `GET /calls/livekit/{id}/recording` — получить
  `{ call_id, recording, recording_url, recorded_at }`.
- `GET /recordings/{file}` — публичная раздача готового MP4 из
  `RTC_RECORDING_DIR` (`Content-Type: video/mp4`, `Range` → `206`); выход за
  пределы каталога и отсутствующие файлы → `404 not_found`.

### Комнаты и ICE

- `GET /calls/livekit/rooms` — список активных LiveKit комнат.
- `GET /calls/livekit/ice-servers` — ICE-серверы для WebRTC + `client_url`:

```json
{
  "ice_servers": [ { "urls": "stun:stun.l.google.com:19302" } ],
  "client_url": "ws://192.168.31.15:7880",
  "recording_enabled": true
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
