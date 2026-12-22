# Realtime: WebSocket и Socket.IO

Сервер поддерживает **два** транспорта для одних и тех же событий:
1. **Raw WebSocket** — `ws://localhost:8080/ws` (рекомендуется, легко тестировать в Postman)
2. **Socket.IO** — `ws://localhost:8080/socket.io/` (для клиентов на `socket.io-client@2.x`)

Функционально они эквивалентны — используйте то, что удобнее для клиента.

> **Доступ по Wi-Fi/LAN.** Сервер слушает `0.0.0.0:8080`, поэтому с телефона
> или другого ПК используйте IP компьютера, а не `localhost`:
> `ws://192.168.1.50:8080/ws?token=<access_token>`.
> Нужно задать `LAN_IP=192.168.1.50` и `HTTP_HOST=0.0.0.0` в `.env`, а также
> разрешить порт 8080 в брандмауэре Windows. Подробности и диагностика —
> в [WEBSOCKET.md](../guides/WEBSOCKET.md), раздел 0 и 14.

---

## WebSocket (`/ws`)

**Подключение:**

```
ws://localhost:8080/ws?token=<access_token>
```

Для другого устройства в той же сети: `ws://<IP-компьютера>:8080/ws?token=<access_token>`.

Аутентификация: заголовок `Authorization: Bearer <token>` либо query-параметр `?token=`.

`/ws` — канал «сервер → клиент». Действия (отправка сообщения, «печатает…»,
прочтение) выполняются по HTTP, а результат приходит событием. Единственный
WebSocket, принимающий кадры от клиента, — `/calls/ws` (WebRTC-сигналинг).

Подробная документация со всеми событиями: [WEBSOCKET.md](../guides/WEBSOCKET.md).

---

## Socket.IO (`/socket.io/`)

```
ws://localhost:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket
```

Клиент должен быть строго версии **2.x**:
```bash
npm install socket.io-client@2.3.1
```

## 5. События (payload)

Полная таблица событий и `payload` — в [WEBSOCKET.md](../guides/WEBSOCKET.md), раздел 3.

---

## События в реальном времени

Все события (payload и поля) детально описаны в [WEBSOCKET.md](../guides/WEBSOCKET.md), раздел 3.

| Событие | Когда | Канал | Push |
|---------|-------|-------|------|
| `chat.created` | Создан чат | WebSocket + Socket.IO | ❌ |
| `chat.updated` | Изменён чат (название/аватар/описание/E2EE/роль/владелец/mute/invite) | WebSocket + Socket.IO | ❌ |
| `chat.participant_added` / `chat.participant_removed` | Изменён состав участников | WebSocket + Socket.IO | ❌ |
| `chat.left` | Выход из чата (с `new_owner_id` при передаче прав) | WebSocket + Socket.IO | ❌ |
| `chat.pinned` / `chat.unpinned` | Закреплён/откреплён чат у пользователя | WebSocket + Socket.IO | ❌ |
| `chat.archived` / `chat.unarchived` | Архив чата у пользователя | WebSocket + Socket.IO | ❌ |
| `message.new` | Новое сообщение | WebSocket + Socket.IO | ✅ FCM + APNs |
| `message.edited` | Редактирование | WebSocket + Socket.IO | ❌ |
| `message.deleted` | Удаление у себя или «для всех» | WebSocket + Socket.IO | ❌ |
| `message.deleted_for_all` | Удаление «для всех» | WebSocket + Socket.IO | ❌ |
| `message.read` | Прочтение (`chat_id`, `message_id`, `reader_id`, `user_id`) | WebSocket + Socket.IO | ❌ |
| `message.reaction` | Реакция добавлена/убрана (`action: add|remove`, `reactions`) | WebSocket + Socket.IO | ❌ |
| `message.pinned` / `message.unpinned` | Закреп/откреп сообщения | WebSocket + Socket.IO | ❌ |
| `message.typing` | Индикатор печати | WebSocket + Socket.IO | ❌ |
| `message.recording` | Индикатор записи аудио/видео (`recording`, `type: audio|video`) | WebSocket + Socket.IO | ❌ |
| `call.started` | Начат звонок (`call`, `call_id`, `chat_id`, `initiator`, `initiator_id`, `room_name`) | WebSocket + Socket.IO | ✅ FCM + APNs |
| `call.joined` | Участник присоединился | WebSocket + Socket.IO | ❌ |
| `call.signal` | WebRTC/SDP сигнал | WebSocket + Socket.IO | ❌ |
| `call.participant_muted` | Мьют участника | WebSocket + Socket.IO | ❌ |
| `call.ended` | Завершён/отклонён/истёк TTL (`status`, `ended_by`, `reason`, `ended_at`) | WebSocket + Socket.IO | ❌ |
| `notification` | Новое уведомление | WebSocket + Socket.IO | ✅ FCM + APNs |
| `presence` | Изменение присутствия (`user_id`, `online`, `last_seen_at`) | WebSocket + Socket.IO | ❌ |
| `user.status` | Смена статуса/присутствия (`user_id`, `status?`, `online`, `last_seen_at`) | WebSocket + Socket.IO | ❌ |
| `admin.broadcast` | Админ-рассылка | WebSocket + Socket.IO | ✅ FCM + APNs |
| `auth.code_sent` | Код на email | WebSocket + Socket.IO | ❌ |
| `profile.updated` | Обновлён профиль (`user_id`, `fields`, `user`) | WebSocket + Socket.IO | ❌ |

---

## Push-уведомления

Все push-уведомления отправляются через:
- **Android** — Firebase Cloud Messaging (FCM)
- **iOS** — Apple Push Notification service (APNs)

Настройка: [notifications.md](notifications.md)

---

## Звонки (LiveKit + WebRTC)

### LiveKit (аудио/видео звонки с записью)

- `POST /calls/livekit/start` — создать звонок (создаёт LiveKit комнату, рассылает `call.started`)
- `POST /calls/livekit/{id}/end` — завершить звонок (любой участник чата, идемпотентно)
- `POST /calls/livekit/{id}/decline` — отклонить/завершить звонок (алиас `/end`)
- `POST /calls/livekit/{id}/join` — присоединиться к групповому звонку (`token`, `room_name`, `client_url`)
- `GET /calls/livekit/{id}/token` — получить LiveKit JWT-токен
- `POST /calls/livekit/{id}/mute` — мьют микрофона/камеры (`kind`, `muted`, опционально `track_sid`; best-effort forwarding в LiveKit)
- `POST /calls/livekit/{id}/record/start` — запустить запись (`RoomCompositeEgress`; без Egress → `503 recording_unavailable`, неактивный звонок → `409 call_not_active`)
- `POST /calls/livekit/{id}/record/stop` — остановить запись (те же ошибки; сохраняет `recording`, `recording_url`, `recorded_at`; локальный файл доступен по `GET /recordings/{file}`)
- `GET /calls/livekit/{id}/recording` — получить `{ call_id, recording, recording_url, recorded_at }`
- `GET /calls/livekit/rooms` — список активных комнат
- `GET /calls/livekit/ice-servers` — ICE-серверы + `client_url` (`ws://`/`wss://`) + `recording_enabled`
- `GET /recordings/{file}` — публичная раздача MP4-записи звонка из `RTC_RECORDING_DIR` (Range/206)

### WebRTC-сигналинг

- `WS /calls/ws` — WebSocket для обмена SDP/ICE между участниками

### Админ-рассылка

- `POST /admin/broadcast` — отправить уведомление всем онлайн-пользователям
