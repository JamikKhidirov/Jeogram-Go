<p align="center">
  <img src="../assets/hero.svg" width="100%" alt="Документация API Jeogram"/>
</p>
# Документация API Jeogram Messenger

Полная интерактивная спецификация доступна в Swagger UI:
`<BASE_URL>/swagger/index.html` (файл спецификации — `docs/swagger.json`,
165 путей / 225 HTTP-операций). Этот каталог содержит подробное описание
групп эндпоинтов на русском языке.

## Содержание

- [Аутентификация и подтверждение (auth)](auth.md)
- [Пользователи, профиль, настройки, контакты](users.md)
- [Чаты](chats.md)
- [Сообщения, реакции, GIF и медиа](messages.md)
- [Звонки (LiveKit + WebRTC)](calls.md)
- [Сбор данных с телефона](phone.md)
- [Уведомления](notifications.md)
- [Realtime: WebSocket и Socket.IO](realtime.md)
- [E2EE: prekeys](e2ee.md)
- [Админка](admin.md)
- [Webhook-уведомления](webhooks.md)
- [Развёртывание (Docker)](deployment.md)

Также: [WEBSOCKET.md](../guides/WEBSOCKET.md) (все события и payload),
[ENDPOINTS.md](../guides/ENDPOINTS.md) (полный каталог маршрутов),
[NETWORKING.md](../guides/NETWORKING.md) (один постоянный адрес для мобильного клиента).

## Базовый URL

Задаётся переменной `PUBLIC_BASE_URL` — один адрес для мобильного клиента:

```dotenv
PUBLIC_BASE_URL=http://192.168.31.15:8080   # Wi-Fi/LAN; IP хоста, а не контейнера
# PUBLIC_BASE_URL=https://api.example.com  # публичный домен / туннель
```

Запуск в один клик на Windows: `start.cmd` (облегчённый стек
`deploy/docker-compose.lite.yml`: app + PostgreSQL + Redis + LiveKit + Egress), остановка —
`stop.cmd`, полный стек — `start.cmd -Mode full`. Сервер слушает `0.0.0.0`,
поэтому телефон в той же сети открывает сервер по IP компьютера.

## Общий формат ответа

Все ответы обёрнуты в единый вид:

```json
{
  "success": true,
  "data": { },
  "meta": { "request_id": "..." }
}
```

Ошибки:

```json
{
  "success": false,
  "error": { "code": "not_found", "message": "..." }
}
```

Стандартные коды ошибок:

| HTTP | `code` | Когда |
|------|--------|-------|
| 400 / 422 | `bad_request` / `validation_error` | Некорректное тело/параметры (например, пустой `message_ids`) |
| 401 | `unauthorized` | Нет/просрочен access-токен |
| 403 | `forbidden` | Нет прав (не участник чата, не владелец/админ, не админ системы) |
| 404 | `not_found` | Ресурс не существует (пользователь, чат, сообщение, звонок; удалённый/забаненный пользователь; не контакт) |
| 409 | `conflict` | Дубликат email/username/телефона |
| 503 | `gif_search_unavailable` | Поиск GIF без `TENOR_API_KEY` |

## Авторизация

Большинство эндпоинтов требуют заголовок:

```
Authorization: Bearer <access_token>
```

Токен выдаётся при `/auth/register` (201), `/auth/login`, `/auth/verify-otp`.
AccessToken живёт 1 час (настраивается `JWT_ACCESS_TTL`), RefreshToken — 7 суток.

## Быстрый старт (через Postman)

Импортируй сначала окружение `postman/Jeogram.postman_environment.json`, затем коллекцию
`postman/Jeogram API.postman_collection.json`. Папка `01. Auth → Регистрация` автоматически
сохраняет токены в переменные `{{access_token}}` / `{{access_token_2}}` и `id` чатов/сообщений;
подставьте `{{base_url}}` = ваш `PUBLIC_BASE_URL`. В папке `10. Calls & LiveKit` — все эндпоинты
звонков, в `11. Realtime` — WebSocket/Socket.IO/LiveKit.
