# 📚 Документация Jeogram

<p align="center">
  <img src="assets/hero.svg" width="100%" alt="Jeogram — документация"/>
</p>

<p align="center">
  <sub>Один источник правды по API, realtime, звонкам, админке и деплою</sub>
</p>

<p align="center"><img src="assets/divider.svg" width="100%" alt=""/></p>

<p align="center">
  <img src="assets/typing.svg" width="100%" alt="Ключевые возможности Jeogram — анимированная строка"/>
</p>

<p align="center"><img src="assets/divider.svg" width="100%" alt=""/></p>

## 🗺️ Карта документации

<p align="center">
  <img src="assets/architecture.svg" width="100%" alt="Архитектура Jeogram"/>
</p>

| Раздел | Файл | О чём |
| --- | --- | --- |
| 🔐 Аутентификация и доступ | [api/auth.md](api/auth.md) | register/login, OTP, 2FA, смена учётных данных, сессии |
| 📧 Email-коды (Gmail SMTP) | [guides/EMAIL.md](guides/EMAIL.md) | HTML-письма с кодом и кнопкой подтверждения, локализация `ru`/`en`, `GET /auth/verify-email/confirm`, dev-режим, Gmail App Password |
| ⚙️ Production-функции | [guides/PRODUCTION.md](guides/PRODUCTION.md) | партиционирование `messages` и FTS PostgreSQL, read-реплики, медиа (EXIF/миниатюры/S3-MinIO), TTL-сообщения, опросы, превью ссылок, каналы, боты и webhook-и |
| 👤 Пользователи и контакты | [api/users.md](api/users.md) | публичный профиль, аватар, `bio`, настройки (`online_visible`), контакты, присутствие, GDPR-экспорт |
| 💬 Чаты | [api/chats.md](api/chats.md) | приватные/групповые, описание, инвайты/вступление, участники, роли и передача владельца, аватар, архив/pin/mute, read receipts, E2EE |
| ✉️ Сообщения и медиа | [api/messages.md](api/messages.md) | отправка, GIF/стикеры, ответы, реакции, read receipts, поиск (FTS), пересылка, TTL, опросы, превью ссылок, загрузка файлов, поиск GIF (Tenor) |
| 📡 Realtime | [api/realtime.md](api/realtime.md) · [guides/WEBSOCKET.md](guides/WEBSOCKET.md) · [guides/SOCKETIO.md](guides/SOCKETIO.md) | raw WebSocket `/ws`, Socket.IO, полный список событий |
| 📞 Звонки | [api/calls.md](api/calls.md) | LiveKit (токены/валидация, mute, Egress-запись → `GET /recordings/{file}`, 409 call_not_active), запись, WebRTC-сигналинг, STUN/TURN, завершение/отклонение, stale cleanup |
| 🔔 Уведомления | [api/notifications.md](api/notifications.md) | push-токены, in-app лента |
| 🔒 E2EE | [api/e2ee.md](api/e2ee.md) | prekey-бандлы для сквозного шифрования |
| 📱 Телеметрия телефона | [api/phone.md](api/phone.md) | 17 категорий данных с устройства (batch) |
| 🛡 Админка | [api/admin.md](api/admin.md) · [guides/ADMIN.md](guides/ADMIN.md) | пользователи, устройства, статистика, broadcast |
| 🪝 Вебхуки | [api/webhooks.md](api/webhooks.md) | исходящие события для внешних систем |
| 🚢 Развёртывание | [api/deployment.md](api/deployment.md) · [guides/DEPLOYMENT.md](guides/DEPLOYMENT.md) | Docker Compose, MinIO/S3, реплики, Traefik, миграции (000006), VPS |
| 📃 Каталог эндпоинтов | [guides/ENDPOINTS.md](guides/ENDPOINTS.md) | таблица всех маршрутов |
| 🧾 Swagger / OpenAPI | [swagger.json](swagger.json) · [swagger.yaml](swagger.yaml) | машинно-читаемая спецификация |

## 🧭 С чего начать

<p align="center">
  <img src="assets/flow.svg" width="100%" alt="Быстрый старт"/>
</p>

1. **Запустите стек** — см. [api/deployment.md](api/deployment.md) (Windows: `start.cmd`; вручную: `docker compose --env-file .env -f deploy/docker-compose.lite.yml up -d --build`). Задайте `PUBLIC_BASE_URL` для мобильного клиента.
2. **Авторизуйтесь** — [api/auth.md](api/auth.md): `POST /auth/register` → `POST /auth/login`.
3. **Создайте чат** — [api/chats.md](api/chats.md): `POST /chats/private`.
4. **Отправьте сообщение** — [api/messages.md](api/messages.md): `POST /messages`.
5. **Подключите realtime** — [api/realtime.md](api/realtime.md): `ws://<host>:8080/ws?token=...`.

## 🧪 Быстрая проверка без Postman

```bash
go run ./scripts/smoke   # проверяет HTTP API и доставку событий message.new
```

<p align="center">
  <img src="assets/logo.svg" width="110" alt="Jeogram"/>
  <br>
  <sub>Документация обновляется вместе с кодом — при изменении API правьте и markdown, и Swagger.</sub>
</p>
