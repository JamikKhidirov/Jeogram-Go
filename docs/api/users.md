<p align="center">
  <img src="../assets/hdr-chat.svg" width="100%" alt="Пользователи, профиль, контакты"/>
</p>
# Пользователи, профиль, настройки, контакты

Префикс: `/user` (профиль/настройки/присутствие) и `/users` (публичный профиль),
`/contacts` — контакты. Все эндпоинты требуют `Bearer`.

## Публичный профиль

`GET /users/{user_id}` — доступен любому авторизованному пользователю.

```json
{
  "success": true,
  "data": {
    "id": "uuid",
    "username": "alice",
    "display_name": "Алиса",
    "avatar_url": "http://192.168.31.15:8080/media/avatar/...",
    "bio": "привет",
    "status": "online",
    "role": "user",
    "online": true,
    "last_seen_at": null,
    "created_at": "2026-01-01T12:00:00Z"
  }
}
```

- `bio` и `last_seen_at` могут быть `null`; `online`/`last_seen_at` подчиняются
  настройкам приватности (см. «Присутствие»).
- Приватные поля `email` и `phone` **никогда** не возвращаются.
- Несуществующий, удалённый или забаненный пользователь → `404 not_found`.

## Мой профиль и аватар

- `GET /user/profile` — текущий профиль (`PublicUser`, включает `email`, `phone`,
  `avatar_url`, `bio`, `online`, `last_seen_at`, ...).
- `GET /user/me` — алиас `/user/profile`.
- `PUT /user/profile`

```json
{ "display_name": "Алиса", "avatar_url": "https://...", "bio": "привет" }
```

- `POST /user/avatar` — обновить аватар:
  - `application/json` — алиас `PUT /user/profile` (поля профиля, включая `avatar_url`);
  - `multipart/form-data` — загрузка файла (поле `file` или `avatar`), как в `/user/avatar/upload`.
- `POST /user/avatar/upload` — загрузка аватара (`multipart/form-data`): поле `file`
  (запасной вариант — `avatar`). Возвращает обновлённый профиль с `avatar_url`
  вида `<MEDIA_BASE_URL>/avatar/<uuid>.<ext>`.
- `DELETE /user/avatar` — удалить аватар (очищает `avatar_url`).

При любом изменении профиля/аватара заинтересованным пользователям (сам пользователь,
его контакты и собеседники по чатам) рассылается WebSocket-событие `profile.updated`:
`{ user_id, fields, user }`.

## Настройки

- `GET /user/settings` — текущие настройки:
  `{ user_id, theme, language, notifications_enabled, online_visible, updated_at }`.
- `PUT /user/settings`

```json
{ "theme": "dark", "language": "ru", "notifications_enabled": true, "online_visible": false }
```

`online_visible=false` сохраняется на сервере (в том числе при значении по умолчанию
`false` в запросе) и **скрывает присутствие** пользователя: для других он всегда
`online: false`, `last_seen: null` / `last_seen_at: null`.

## Поиск пользователей

`GET /user/search?q=alice` — результаты содержат `PublicUser` с полями `bio`,
`online`, `last_seen_at`.

## Присутствие (онлайн)

`GET /user/presence?ids=u1,u2` — статусы пользователей (без `ids` — все онлайн-пользователи).
Ответ:

```json
{
  "online":   { "u1": true, "u2": false },
  "last_seen":{ "u1": null, "u2": "2026-01-01T12:00:00Z" },
  "last_seen_at": { "u1": null, "u2": "2026-01-01T12:00:00Z" }
}
```

`last_seen` и `last_seen_at` — одинаковые карты (алиасы). Для онлайн-пользователя
`last_seen_at` = `null`, для оффлайн — время последней активности (ISO 8601).

- `GET /user/online` — список **онлайн-друзей** (контактов со статусом `online`).
  Пользователи со статусом `invisible` или `online_visible=false` скрываются,
  оффлайн-контакты не возвращаются.
- `POST /user/status` — установить статус присутствия:
  `{ "status": "online" | "dnd" | "invisible" }`.
  `dnd` — «не беспокоить», `invisible` — «невидимка» (скрывает присутствие:
  `online: false`, `last_seen: null`). Событие `user.status`:
  `{ user_id, status, online, last_seen_at }`; при смене присутствия также
  рассылается `presence`: `{ user_id, online, last_seen_at }`
  (`last_seen_at: null` когда online, ISO-время когда offline).

## Блокировки

- `POST /user/block` — `{ "user_id": "uuid" }`
- `GET /user/blocks` — список заблокированных.
- `DELETE /user/block/{user_id}` — разблокировать.

## Экспорт данных (GDPR)

`GET /user/export` — выгрузка всех данных пользователя.

## Мои устройства

- `GET /user/devices` — список активных устройств (платформа, модель, ОС, IP,
  время регистрации/обновления). Основано на записях токенов уведомлений
  (`notification_device_tokens`).
- `DELETE /user/devices/{platform}` — удалить регистрацию устройства
  (удалённый выход с устройства). `platform` — `ios` / `android` / `web`.

## Удаление аккаунта

`DELETE /user/account` — soft-delete аккаунта (после этого публичный профиль → `404`).

## Контакты

Префикс `/contacts`.

- `GET /contacts` — мои контакты (с `PublicUser`: `avatar_url`, `bio`, `online`,
  `last_seen_at`).
- `POST /contacts` — `{ "user_id": "uuid" }` (добавить/запросить).
- `GET /contacts/requests` — входящие заявки.
- `GET /contacts/{user_id}` — контакт по id; если пользователь не является
  контактом → `404 not_found`.
- `POST /contacts/{user_id}/accept` — принять заявку.
- `DELETE /contacts/{user_id}` — удалить контакт.
- `POST /contacts/sync` — массовая синхронизация с телефонной книгой:
  `{ "user_ids": ["uuid1", "uuid2", ...] }`. Добавляет только реально существующих
  пользователей, которых ещё нет в контактах; возвращает `{ "added": N }`.
- `POST /contacts/{user_id}/block` — заблокировать пользователя (привязка к чёрному
  списку аккаунта `user_blocklist`).
