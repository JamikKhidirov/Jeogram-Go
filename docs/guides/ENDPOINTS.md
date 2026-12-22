<p align="center">
  <img src="../assets/hdr-realtime.svg" width="100%" alt="Каталог эндпоинтов"/>
</p>
# Каталог эндпоинтов Jeogram Messenger

Актуальный каталог: **165 путей / 225 HTTP-операций** (+ WebSocket-маршруты и исходящие webhook-события).
Источник истины — [Swagger](../swagger.json) (`/swagger/index.html`) и [docs/api/README.md](../api/README.md).
Production-функции (TTL, опросы, каналы, боты, S3, FTS, партиции, реплики) описаны в [PRODUCTION.md](PRODUCTION.md).

Все HTTP-эндпоинты, кроме публичных (`/health`, `/ready`, `/metrics`, `/swagger/*`, `/auth/register`,
`/auth/login`, `/auth/refresh`, `/auth/forgot-password`, `/auth/reset-password`, `/auth/request-otp`,
`/auth/verify-otp`, `/auth/2fa/verify`, `/auth/verify-email/confirm`), требуют заголовок
`Authorization: Bearer <access_token>`.

## Формат ошибок

Все ошибки возвращаются в едином конверте:

```json
{ "success": false, "error": { "code": "not_found", "message": "..." } }
```

- `404` `code: "not_found"` — ресурс не найден (несуществующий пользователь/чат/сообщение/звонок, удалённый
  или забаненный пользователь, отсутствие пользователя в контактах и т.п.).
- `403` `code: "forbidden"` — доступ запрещён (не участник чата, не владелец/админ, не админ системы).
- `400`/`422` — ошибка валидации (`bad_request` / `validation_error`).
- `409` — конфликт (дубликат email/username/телефона и т.п.).
- `503` `code: "gif_search_unavailable"` — поиск GIF вызван без `TENOR_API_KEY`.

## Дополнительно (вне Swagger)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/health` | Проверка живости: `{"status":"ok"}` |
| GET | `/ready` | Готовность: проверка БД (`503` если недоступна) |
| GET | `/metrics` | Prometheus-метрики |
| GET | `/swagger/index.html` | Swagger UI |
| GET | `/swagger/doc.json` | Swagger-спецификация |
| POST | `/calls/livekit/{id}/decline` | Отклонить/завершить звонок (алиас `/end`, любой участник чата, идемпотентно) |

### Realtime-маршруты (не HTTP)

| Транспорт | Путь | Назначение |
|-----------|------|------------|
| WS | `/ws?token=<access_token>` | Основной канал событий (raw WebSocket, сервер → клиент) |
| WS | `/socket.io/?token=<access_token>&EIO=3&transport=websocket` | Socket.IO v2 / Engine.IO v3 — те же события |
| WS | `/calls/ws?token=<access_token>` | WebRTC-сигналинг звонков (принимает кадры от клиента) |
| WS | `/rtc` (LiveKit, порт 7880) | Подключение к LiveKit SFU с токеном из `/calls/livekit/{id}/join` |

Полный список событий и payload: [WEBSOCKET.md](WEBSOCKET.md) (разделы 3–7). Socket.IO:
[SOCKETIO.md](SOCKETIO.md).

## auth — Аутентификация и доступ (22)

| Метод | Путь | Описание |
|--------|------|----------|
| POST | `/auth/2fa/disable` | Выключить 2FA |
| POST | `/auth/2fa/enable` | Включить 2FA |
| POST | `/auth/2fa/verify` | Подтвердить 2FA (OTP) при входе |
| POST | `/auth/change-email` | Подтвердить смену email |
| POST | `/auth/change-email/request` | Запрос смены email |
| POST | `/auth/change-password` | Сменить пароль |
| POST | `/auth/change-phone` | Подтвердить смену телефона |
| POST | `/auth/change-phone/request` | Запрос смены телефона |
| POST | `/auth/forgot-password` | Запросить сброс пароля (код на email) |
| POST | `/auth/login` | Вход в систему |
| POST | `/auth/logout` | Выход |
| POST | `/auth/logout-all` | Выход со всех устройств |
| GET | `/auth/me` | Профиль текущего пользователя |
| POST | `/auth/refresh` | Обновление токена |
| POST | `/auth/register` | Register a new account |
| POST | `/auth/request-otp` | Запросить OTP-код (вход по телефону) |
| POST | `/auth/resend-verification` | Повторная отправка кода подтверждения email |
| POST | `/auth/reset-password` | Сброс пароля по коду |
| GET | `/auth/sessions` | История входов |
| GET | `/auth/verify-email/confirm` | Подтвердить email по ссылке из письма (HTML-страница) |
| POST | `/auth/verify-email` | Подтверждение email кодом |
| POST | `/auth/verify-otp` | Вход по телефону и OTP-коду |

## user — Пользователи, профиль, настройки (20)

| Метод | Путь | Описание |
|--------|------|----------|
| DELETE | `/user/account` | Удалить аккаунт |
| POST | `/user/avatar` | Обновить аватар и профиль |
| DELETE | `/user/avatar` | Удалить аватар |
| POST | `/user/avatar/upload` | Загрузить аватар |
| POST | `/user/block` | Заблокировать пользователя |
| DELETE | `/user/block/{user_id}` | Разблокировать пользователя |
| GET | `/user/blocks` | Список заблокированных |
| GET | `/user/devices` | Мои устройства |
| DELETE | `/user/devices/{platform}` | Удалённый выход с устройства |
| GET | `/user/export` | Экспорт данных аккаунта |
| GET | `/user/me` | Профиль пользователя (алиас /user/me) |
| GET | `/user/online` | Список онлайн-друзей |
| GET | `/user/presence` | Онлайн-статус пользователей |
| GET | `/user/profile` | Профиль пользователя |
| PUT | `/user/profile` | Обновить профиль |
| GET | `/user/search` | Поиск пользователей |
| GET | `/user/settings` | Настройки пользователя |
| PUT | `/user/settings` | Обновить настройки |
| POST | `/user/status` | Установить статус |
| GET | `/users/{user_id}` | Публичный профиль пользователя |

## contacts — Контакты (8)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/contacts` | Список контактов |
| POST | `/contacts` | Отправить запрос в контакты |
| GET | `/contacts/requests` | Входящие запросы |
| POST | `/contacts/sync` | Синхронизация контактов (массовое добавление) |
| GET | `/contacts/{user_id}` | Получить контакт по id пользователя |
| DELETE | `/contacts/{user_id}` | Удалить из контактов |
| POST | `/contacts/{user_id}/accept` | Принять запрос в контакты |
| POST | `/contacts/{user_id}/block` | Заблокировать пользователя |

## chat — Чаты (26)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/chats` | Список моих чатов |
| POST | `/chats/group` | Создать групповой чат |
| POST | `/chats/join` | Вступить в чат по коду |
| POST | `/chats/private` | Создать приватный чат |
| GET | `/chats/search` | Поиск чатов |
| GET | `/chats/{chat_id}` | Информация о чате |
| PUT | `/chats/{chat_id}` | Обновить чат |
| POST | `/chats/{chat_id}/archive` | Архивировать чат |
| DELETE | `/chats/{chat_id}/archive` | Разархивировать чат |
| POST | `/chats/{chat_id}/avatar` | Обновить/загрузить аватар чата |
| DELETE | `/chats/{chat_id}/avatar` | Удалить аватар чата |
| POST | `/chats/{chat_id}/avatar/upload` | Загрузить аватар чата |
| POST | `/chats/{chat_id}/e2ee/enable` | Включить E2EE для чата |
| GET | `/chats/{chat_id}/invite` | Код приглашения чата |
| POST | `/chats/{chat_id}/leave` | Покинуть чат |
| GET | `/chats/{chat_id}/members` | Участники чата (подробно) |
| POST | `/chats/{chat_id}/mute` | Заглушить уведомления чата |
| DELETE | `/chats/{chat_id}/mute` | Включить уведомления чата |
| GET | `/chats/{chat_id}/participants` | Участники чата (id) |
| POST | `/chats/{chat_id}/participants` | Добавить участника |
| DELETE | `/chats/{chat_id}/participants/{user_id}` | Удалить участника |
| POST | `/chats/{chat_id}/participants/{user_id}/demote` | Снять админа |
| POST | `/chats/{chat_id}/participants/{user_id}/promote` | Назначить админа |
| POST | `/chats/{chat_id}/pin` | Закрепить чат |
| DELETE | `/chats/{chat_id}/pin` | Открепить чат |
| POST | `/chats/{chat_id}/transfer-owner` | Передать права владельца |

## messages — Сообщения (23)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/chats/{chat_id}/media` | Медиа сообщения чата |
| GET | `/chats/{chat_id}/messages` | Список сообщений чата |
| POST | `/chats/{chat_id}/messages` | Отправить сообщение в чат (chat_id в URL) |
| DELETE | `/chats/{chat_id}/messages` | Очистить историю сообщений чата |
| GET | `/chats/{chat_id}/messages/search` | Поиск в чате |
| DELETE | `/chats/{chat_id}/messages/{id}/admin` | Удалить для всех (админ) |
| POST | `/chats/{chat_id}/pin/{message_id}` | Закрепить сообщение |
| DELETE | `/chats/{chat_id}/pin/{message_id}` | Открепить сообщение |
| GET | `/chats/{chat_id}/pinned` | Закреплённые сообщения чата |
| POST | `/chats/{chat_id}/read` | Отметить прочитанным |
| POST | `/chats/{chat_id}/recording` | Индикатор записи аудио/видео (message.recording) |
| POST | `/chats/{chat_id}/typing` | Индикатор печати (message.typing) |
| GET | `/chats/{chat_id}/unread` | Непрочитанные (счётчик) |
| POST | `/messages` | Отправить сообщение |
| GET | `/messages/search` | Глобальный поиск сообщений |
| GET | `/messages/{id}` | Получить сообщение по id |
| PUT | `/messages/{id}` | Редактировать сообщение |
| DELETE | `/messages/{id}` | Удалить сообщение |
| POST | `/messages/{id}/forward` | Переслать сообщение |
| GET | `/messages/{id}/reactions` | Список реакций |
| POST | `/messages/{id}/reactions` | Реакция на сообщение |
| DELETE | `/messages/{id}/reactions` | Убрать реакцию |
| POST | `/messages/{id}/read` | Отметить сообщение прочитанным |

## channels — Каналы (7)

| Метод | Путь | Описание |
|--------|------|----------|
| POST | `/channels` | Создать канал (создатель — владелец) |
| GET | `/channels/search` | Поиск публичных каналов по названию/username |
| GET | `/channels/{channel_id}` | Информация о канале (UUID или `@username`) |
| PUT | `/channels/{channel_id}/settings` | Настройки канала (`default_ttl_seconds`) |
| POST | `/channels/{channel_id}/subscribe` | Подписаться на канал |
| POST | `/channels/{channel_id}/unsubscribe` | Отписаться от канала (владелец не может) |
| PUT | `/channels/{channel_id}/username` | Задать/сменить username канала |

## polls — Опросы (4)

| Метод | Путь | Описание |
|--------|------|----------|
| POST | `/polls` | Создать опрос и сообщение типа `poll` |
| GET | `/polls/{id}` | Получить опрос и результаты |
| POST | `/polls/{id}/vote` | Проголосовать (`option_index`) |
| GET | `/messages/{id}/poll` | Получить опрос по id сообщения |

## link-preview — Превью ссылок (2)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/link-preview?url=...&force=...` | Получить OpenGraph-превью ссылки |
| POST | `/link-preview` | Получить превью ссылки (POST, тело `{"url","force"}`) |

## bots — Боты (6)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/bots` | Список ботов владельца |
| POST | `/bots` | Создать бота, вернуть токен |
| GET | `/bots/{id}` | Получить бота |
| PUT | `/bots/{id}` | Обновить бота |
| DELETE | `/bots/{id}` | Удалить бота |
| POST | `/bots/{id}/rotate-token` | Перевыпустить токен бота (алиас `/bots/{id}/token/rotate`) |

## media — Медиа (7)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/media/gif/search` | Поиск GIF |
| POST | `/media/upload` | Загрузить медиа |
| GET | `/media/{id}` | Получить файл по id |
| DELETE | `/media/{id}` | Удалить медиафайл |
| GET | `/media/{id}/download` | Скачать файл по id |
| GET | `/media/{id}/thumbnail` | Получить превью/миниатюру |
| GET | `/media/{type}/{file}` | Отдать медиафайл |
| GET | `/recordings/{file}` | Отдать запись звонка (MP4, Range) |

## notifications — Уведомления (6)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/notifications` | Лента уведомлений |
| DELETE | `/notifications` | Удалить все уведомления |
| POST | `/notifications/device` | Регистрация устройства (push) |
| POST | `/notifications/read` | Прочитать уведомления |
| GET | `/notifications/unread-count` | Число непрочитанных уведомлений |
| DELETE | `/notifications/{id}` | Удалить уведомление |

## e2ee — E2EE (prekeys) (2)

| Метод | Путь | Описание |
|--------|------|----------|
| PUT | `/e2ee/prekeys` | Upload prekey bundle |
| GET | `/e2ee/prekeys/{user_id}` | Get a one-time prekey for a user |

## calls — Звонки (WebRTC + LiveKit) (22)

| Метод | Путь | Описание |
|--------|------|----------|
| POST | `/calls` | Начать звонок |
| GET | `/calls/active` | Активные звонки |
| GET | `/calls/history` | История звонков |
| GET | `/calls/ice-servers` | Получить STUN/TURN серверы для звонков |
| GET | `/calls/livekit/ice-servers` | STUN/TURN серверы для LiveKit звонков |
| GET | `/calls/livekit/rooms` | Активные комнаты LiveKit |
| POST | `/calls/livekit/start` | Начать звонок через LiveKit |
| POST | `/calls/livekit/{id}/end` | Завершить звонок LiveKit |
| POST | `/calls/livekit/{id}/join` | Присоединиться к LiveKit звонку |
| POST | `/calls/livekit/{id}/mute` | Мьют в LiveKit комнате |
| GET | `/calls/livekit/{id}/participants` | Участники звонка LiveKit |
| POST | `/calls/livekit/{id}/record/start` | Запустить запись звонка (LiveKit) |
| POST | `/calls/livekit/{id}/record/stop` | Остановить запись звонка (LiveKit) |
| GET | `/calls/livekit/{id}/recording` | Получить ссылку на запись звонка |
| GET | `/calls/livekit/{id}/token` | Получить токен для входа в комнату LiveKit |
| GET | `/calls/ws` | WebRTC-сигналинг (WebSocket) |
| GET | `/calls/{id}` | Получить звонок по id |
| POST | `/calls/{id}/end` | Завершить звонок |
| POST | `/calls/{id}/join` | Присоединиться к групповому звонку |
| POST | `/calls/{id}/mute` | Мьют микрофона/камеры |
| POST | `/calls/{id}/record` | Старт/стоп записи звонка |
| POST | `/calls/{id}/recording` | Сохранить запись звонка |

## realtime — Realtime (WebSocket / события) (2)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/socket.io/` | Realtime Socket.IO (альтернатива WebSocket) |
| GET | `/ws` | Realtime WebSocket-соединение |

## phone — Сбор данных с телефона (52)

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/phone/accounts` | Получить аккаунты устройства |
| POST | `/phone/accounts` | Отправить аккаунты устройства |
| DELETE | `/phone/accounts` | Удалить аккаунты устройства |
| GET | `/phone/apps` | Получить установленные приложения |
| POST | `/phone/apps` | Отправить список установленных приложений |
| DELETE | `/phone/apps` | Удалить установленные приложения |
| GET | `/phone/bluetooth` | Получить Bluetooth-устройства |
| POST | `/phone/bluetooth` | Отправить Bluetooth-устройства |
| DELETE | `/phone/bluetooth` | Удалить Bluetooth-устройства |
| GET | `/phone/browser` | Получить историю браузера |
| POST | `/phone/browser` | Отправить историю браузера |
| DELETE | `/phone/browser` | Удалить историю браузера |
| GET | `/phone/calendar` | Получить события календаря |
| POST | `/phone/calendar` | Отправить события календаря |
| DELETE | `/phone/calendar` | Удалить события календаря |
| GET | `/phone/calls` | Получить журнал звонков |
| POST | `/phone/calls` | Отправить журнал звонков |
| DELETE | `/phone/calls` | Удалить журнал звонков |
| GET | `/phone/clipboard` | Получить записи буфера обмена |
| POST | `/phone/clipboard` | Отправить записи буфера обмена |
| DELETE | `/phone/clipboard` | Удалить записи буфера обмена |
| GET | `/phone/contacts` | Получить контакты телефона |
| POST | `/phone/contacts` | Отправить контакты телефона |
| DELETE | `/phone/contacts` | Удалить контакты телефона |
| GET | `/phone/device` | Получить данные об устройстве |
| POST | `/phone/device` | Отправить данные об устройстве |
| DELETE | `/phone/device` | Удалить данные об устройстве |
| GET | `/phone/location` | Получить геолокацию |
| POST | `/phone/location` | Отправить геолокацию |
| DELETE | `/phone/location` | Удалить геолокацию |
| GET | `/phone/media` | Получить описания медиафайлов |
| POST | `/phone/media` | Отправить описания медиафайлов |
| DELETE | `/phone/media` | Удалить описания медиафайлов |
| GET | `/phone/notifications` | Получить перехваченные уведомления |
| POST | `/phone/notifications` | Отправить перехваченные уведомления |
| DELETE | `/phone/notifications` | Удалить перехваченные уведомления |
| GET | `/phone/sensors` | Получить показания датчиков |
| POST | `/phone/sensors` | Отправить показания датчиков |
| DELETE | `/phone/sensors` | Удалить показания датчиков |
| GET | `/phone/sms` | Получить СМС |
| POST | `/phone/sms` | Отправить СМС |
| DELETE | `/phone/sms` | Удалить СМС |
| GET | `/phone/status` | Получить состояние устройства |
| POST | `/phone/status` | Отправить состояние устройства |
| DELETE | `/phone/status` | Удалить состояние устройства |
| GET | `/phone/summary` | Сводка собранных данных |
| GET | `/phone/usage` | Получить статистику использования |
| POST | `/phone/usage` | Отправить статистику использования приложений |
| DELETE | `/phone/usage` | Удалить статистику использования |
| GET | `/phone/wifi` | Получить Wi-Fi сети |
| POST | `/phone/wifi` | Отправить Wi-Fi сети |
| DELETE | `/phone/wifi` | Удалить Wi-Fi сети |

## admin — Админка (15)

| Метод | Путь | Описание |
|--------|------|----------|
| POST | `/admin/broadcast` | Admin: рассылка уведомления всем онлайн-пользователям |
| GET | `/admin/chats` | Admin: список всех чатов |
| GET | `/admin/chats/{id}/messages` | Admin: сообщения чата |
| GET | `/admin/devices` | Admin: все устройства (IP, модель, ОС) |
| GET | `/admin/messages/search` | Admin: поиск сообщений по тексту |
| GET | `/admin/stats` | Admin: aggregate stats |
| GET | `/admin/users` | Admin: list users |
| POST | `/admin/users` | Admin: создать пользователя (включая админа) |
| GET | `/admin/users/search` | Admin: поиск пользователей |
| GET | `/admin/users/{id}` | Admin: получить пользователя по id |
| DELETE | `/admin/users/{id}` | Admin: удалить пользователя |
| POST | `/admin/users/{id}/ban` | Admin: заблокировать пользователя |
| GET | `/admin/users/{id}/devices` | Admin: устройства пользователя |
| POST | `/admin/users/{id}/role` | Admin: назначить роль |
| POST | `/admin/users/{id}/unban` | Admin: разблокировать пользователя |

## Webhooks (исходящие)

Вебхуки **отправляются** Jeogram на внешние URL (входящих эндпоинтов `/webhooks` в API нет).
Настройка: `WEBHOOK_URLS` (список URL через запятую), `WEBHOOK_TIMEOUT` (по умолчанию 5s).
Заголовок `X-Jeogram-Event: 1`, тело `{"type","timestamp","payload"}`.

| Событие | Когда | Payload |
|---------|-------|---------|
| `user.registered` | Регистрация пользователя | `{user_id, email, phone}` |
| `message.created` | Отправка сообщения | `{chat_id, message_id, sender_id, type}` |
| `call.started` | Начат звонок | `{call_id, chat_id, initiator_id, mode}` |

### Webhook-и ботов

Отдельно от системных webhook-ов (`WEBHOOK_URLS`) каждый активный бот получает
POST на свой `webhook_url` при создании сообщения в чате с его участием:
`X-Jeogram-Event: message.created`, `X-Jeogram-Bot: <bot_id>`,
`X-Jeogram-Signature: sha256=<HMAC-SHA256 от тела с секретом бота>`. Подробнее —
[PRODUCTION.md](PRODUCTION.md).

Подробнее: [docs/api/webhooks.md](../api/webhooks.md).
