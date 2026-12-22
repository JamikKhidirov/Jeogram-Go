<p align="center">
  <img src="../assets/hdr-admin.svg" width="100%" alt="Админка и телеметрия"/>
</p>
# Админка и телеметрия устройств (Android / iOS)

## Назначение админа

Админ-доступ даётся по списку ID пользователей в переменной окружения
`ADMIN_USER_IDS` (через запятую). Все админ-роуты защищены middleware
`RequireAdmin`, который пропускает только перечисленных пользователей,
иначе возвращает `403 forbidden`.

```bash
# .env — только эти пользователи получают админ-доступ
ADMIN_USER_IDS=11111111-1111-1111-1111-111111111111,22222222-2222-2222-2222-222222222222
```

Для личного/self-hosted использования можно временно открыть админ-доступ
всем авторизованным пользователям (не для продакшена!):

```bash
ADMIN_USER_IDS=*
```

Свой ID пользователь узнаёт через `GET /auth/me` или `GET /user/me`
(поле `data.id`) и подставляет в `ADMIN_USER_IDS`, после чего перезапускает
приложение.

## Что клиент (Android / iOS) может отправить о себе

При регистрации push-токена (`POST /notifications/device`) клиент передаёт
дополнительную телеметрию устройства. Сервер **сам** дописывает IP
(из `X-Forwarded-For` / `RemoteAddr`) и `User-Agent` (из заголовка запроса).

| Поле запроса      | Откуда берётся у клиента (Android / iOS)                                                                 |
|-------------------|----------------------------------------------------------------------------------------------------------|
| `platform`        | `ios` / `android` / `web` (выбирается клиентом)                                                          |
| `token`           | Push-токен: Android — FCM `token`, iOS — APNs device token                                               |
| `device_model`    | Android: `Build.MODEL` / `Build.MANUFACTURER`; iOS: `UIDevice.current.model` + `utsname.machine`         |
| `os_version`      | Android: `Build.VERSION.RELEASE` (`SDK Int`); iOS: `UIDevice.current.systemVersion`                      |
| `app_version`     | Android: `PackageInfo.versionName`; iOS: `CFBundleShortVersionString` + `CFBundleVersion`                |
| `locale`          | Android: `Locale.getDefault()`; iOS: `Locale.current.languageCode`                                        |
| `timezone`        | Android: `TimeZone.getDefault().id`; iOS: `TimeZone.current.identifier`                                  |
| `last_ip`         | **сервер**: `X-Forwarded-For` → `RemoteAddr` (надёжно при прокси/Nginx/Load Balancer)                    |
| `user_agent`      | **сервер**: заголовок `User-Agent` (OkHttp/UA iOS и т.п.)                                                |

Сервер сохраняет всё это в таблицу `device_tokens` (одна запись на
`user_id`+`platform`, обновляется при каждом заходе). Поле `last_ip`
дублируется и в профиль пользователя (`users.last_seen_ip`, `user_agent`,
`last_seen_at`) при логине/регистрации устройства.

## Админ-эндпоинты

Все требуют `Authorization: Bearer <access_token>` админа.

| Метод | Путь | Описание |
|--------|------|----------|
| GET | `/admin/users` | Список пользователей (с `last_seen_ip`, `user_agent`) |
| POST | `/admin/users` | Создать пользователя (включая админа), `409` на дубликат |
| GET | `/admin/users/search?q=` | Поиск пользователей |
| GET | `/admin/users/{id}` | Полная информация о пользователе + агрегаты |
| GET | `/admin/users/{id}/devices` | Устройства пользователя (модель, ОС, app, локаль, IP, UA) |
| POST | `/admin/users/{id}/ban` | Заблокировать (`status=banned`) |
| POST | `/admin/users/{id}/unban` | Разблокировать |
| POST | `/admin/users/{id}/role` | Назначить роль (`admin` / `user`) |
| DELETE | `/admin/users/{id}` | Удалить пользователя |
| GET | `/admin/chats` | Все чаты системы |
| GET | `/admin/chats/{id}/messages` | Сообщения конкретного чата |
| GET | `/admin/messages/search?q=` | Глобальный поиск сообщений по тексту |
| GET | `/admin/devices` | Все устройства (IP, модель, ОС, локаль) |
| GET | `/admin/stats` | Агрегированная статистика (users/chats/messages/calls/devices) |
| POST | `/admin/broadcast` | Рассылка уведомления всем онлайн-пользователям (`admin.broadcast` + push) |

Пример (после того как свой ID добавлен в `ADMIN_USER_IDS`):

```bash
curl http://localhost:8080/admin/devices -H "Authorization: Bearer <admin_token>"
curl "http://localhost:8080/admin/messages/search?q=привет" -H "Authorization: Bearer <admin_token>"
curl http://localhost:8080/admin/stats -H "Authorization: Bearer <admin_token>"
```

## Реалтайм (WebSocket / Socket.IO)

Сервер доставляет **одни и те же события** параллельно через два транспорта:

- **raw WebSocket** — `ws://<host>:8080/ws?token=<access_token>` (или заголовок
  `Authorization: Bearer`) — удобно тестить прямо в Postman.
- **Socket.IO v2 / Engine.IO v3** — `ws://<host>:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket`
  (отключается `SOCKETIO_ENABLED=false`). См. [SOCKETIO.md](SOCKETIO.md).

События: `chat.created`, `chat.updated`, `chat.participant_added`,
`chat.participant_removed`, `chat.left`, `chat.pinned`/`chat.unpinned`,
`chat.archived`/`chat.unarchived`, `message.new`, `message.edited`,
`message.deleted`, `message.deleted_for_all`, `message.read`, `message.reaction`,
`message.pinned`/`message.unpinned`, `message.typing`, `message.recording`, `call.started`,
`call.joined`, `call.signal`, `call.participant_muted`, `call.ended`,
`notification`, `presence`, `user.status`, `admin.broadcast`, `auth.code_sent`,
`profile.updated`. Полные payload: [WEBSOCKET.md](WEBSOCKET.md),
[docs/api/realtime.md](../api/realtime.md).
