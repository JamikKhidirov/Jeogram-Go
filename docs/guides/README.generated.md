# 🚀 Jeogram

<p align="center">
  <img src="../assets/hero.svg" width="100%" alt="Jeogram — мессенджер на Go"/>
</p>

<p align="center">
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/stargazers"><img src="https://img.shields.io/github/stars/JamikKhidirov/Jeogram-Go?style=flat" alt="Stars"/></a>
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/network"><img src="https://img.shields.io/github/forks/JamikKhidirov/Jeogram-Go?style=flat" alt="Forks"/></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white" alt="Go"/>
  <img src="https://img.shields.io/badge/License-MIT-yellow.svg" alt="MIT"/>
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/actions/workflows/ci.yml"><img src="https://github.com/JamikKhidirov/Jeogram-Go/actions/workflows/ci.yml/badge.svg" alt="CI"/></a>
</p>

**Jeogram** — продакшн-бэкенд мессенджера на Go: чистая архитектура
(`domain → repository → service → handler`), HTTP API и raw WebSocket в реальном
времени, звонки через **LiveKit**, 2FA, сквозное шифрование (E2EE-prekeys),
push-уведомления и админка.

<p align="center"><img src="../assets/typing.svg" width="100%" alt="Анимированные возможности Jeogram"/></p>

<p align="center"><img src="../assets/divider.svg" width="100%" alt=""/></p>

## ⚡ Быстрый старт

<p align="center">
  <img src="../assets/flow.svg" width="100%" alt="5 шагов до первого сообщения"/>
</p>

<details>
<summary><b>Развернуть команды</b></summary>

```bash
# 1. Клон и настройки
git clone https://github.com/JamikKhidirov/Jeogram-Go.git
cd Jeogram-Go
cp .env.example .env
# задайте JWT_ACCESS_SECRET / JWT_REFRESH_SECRET  (openssl rand -base64 48)

# 2. Запуск: API + PostgreSQL
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build app postgres

# 3. Проверка
curl http://localhost:8080/health                         # {"status":"ok"}
# Swagger UI → http://localhost:8080/swagger/index.html

# 4. Регистрация и вход
curl -X POST localhost:8080/auth/register -H "Content-Type: application/json" \
  -d '{"email":"alice@example.com","username":"alice","password":"Passw0rd!23"}'

# 5. Чат и сообщение
curl -X POST localhost:8080/chats/private -H "Authorization: Bearer $TOKEN" -d '{"user_id":"<uuid>"}'
curl -X POST localhost:8080/messages      -H "Authorization: Bearer $TOKEN" -d '{"chat_id":"<uuid>","type":"text","text":"Привет!"}'
```

Без Docker: `DB_DRIVER=sqlite go run .` — локальная SQLite для разработки.

Windows, один клик: `start.cmd` (лёгкий стек `deploy/docker-compose.lite.yml`: app + PostgreSQL +
Redis + LiveKit; `start.cmd -Mode full` — полный стек, `stop.cmd` — остановка).
Один постоянный адрес для мобильного клиента задаётся `PUBLIC_BASE_URL` в `.env`
(например, `http://192.168.31.15:8080` или `https://api.example.com`) — см.
[NETWORKING.md](NETWORKING.md).

</details>

## 📡 Realtime

<p align="center">
  <img src="../assets/realtime.svg" width="100%" alt="Доставка событий в реальном времени"/>
</p>

- Два равнозначных транспорта для одних и тех же событий: **raw WebSocket**
  `ws://<host>:8080/ws?token=<access_token>` и **Socket.IO v2**
  `ws://<host>:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket`.
- Одно событие → все устройства участника: `chat.created`, `chat.updated`,
  `chat.participant_added`, `chat.participant_removed`, `chat.left`,
  `chat.pinned`/`chat.unpinned`, `chat.archived`/`chat.unarchived`, `message.new`,
  `message.edited`, `message.deleted`, `message.deleted_for_all`, `message.read`,
  `message.reaction`, `message.pinned`/`message.unpinned`, `message.typing`,
  `message.recording`,
  `call.started`, `call.joined`, `call.signal`, `call.participant_muted`,
  `call.ended`, `notification`, `presence`, `user.status`, `admin.broadcast`,
  `auth.code_sent`, `profile.updated`.
- HTTP-обработчики не зависят от Kafka: если брокер выключен, доставка всё равно
  работает через `realtime.Broadcaster` → `ws.Hub`.
- Полное описание событий и payload — [WEBSOCKET.md](WEBSOCKET.md);
  Socket.IO — [SOCKETIO.md](SOCKETIO.md).

<p align="center"><img src="../assets/divider.svg" width="100%" alt=""/></p>

## ✨ Возможности

<table>
<tr><td width="50%" valign="top">

**🔐 Доступ**
- JWT access/refresh + ротация, bcrypt
- подтверждение email и вход по OTP
- 2FA (TOTP) с `otpauth://` для QR-кода
- история входов, выход со всех устройств
- смена пароля / email / телефона

**👤 Пользователи**
- профиль, публичный профиль `GET /users/{user_id}` (без email/телефона)
- аватар: загрузка multipart, обновление, удаление; `bio`
- настройки, включая `online_visible`; поиск, блокировки, GDPR-экспорт
- контакты, заявки, синхронизация телефонной книги
- присутствие: `online`, `last_seen_at`, статусы `online`/`dnd`/`invisible`

</td><td width="50%" valign="top">

**💬 Чаты и сообщения**
- приватные (идемпотентно) и групповые чаты; архив `?archived=true|false`
- роли `owner` / `admin` / `member`, описание группы, инвайт-код и вступление,
  список участников с профилями, передача владельца (в т.ч. при выходе owner)
- аватар чата (загрузка/удаление), персональные pin/archive/mute
- текст, голосовые, изображения, видео, документы, **GIF и стикеры**
- ответы, пересылка, реакции (WS `message.reaction`), закрепы, поиск, печать
- read receipts (`read_by`, `status: read`, `POST /chats/{id}/read` идемпотентно)
- индикаторы `message.typing` и `message.recording` (аудио/видео) через `POST /chats/{id}/typing` и `/recording`
- отложенная отправка, редактирование и удаление «для всех»
- E2EE: prekey-бандлы и шифротекст на сервере

**📞 Звонки и уведомления**
- LiveKit: аудио/видео, группы до 50, запись через Egress (`livekit-egress` → MP4 → `GET /recordings/{file}`, `503 recording_unavailable` при недоступном Egress), корректные токены (`roomJoin`, `room`, `canPublish`, `canSubscribe`, `canPublishData`), best-effort mute (`MutePublishedTrack`), `409 call_not_active`, `client_url` нормализуется до `ws://`/`wss://`
- WebRTC-сигналинг `WS /calls/ws`, STUN/TURN, завершение/отклонение любым участником
- cleanup зависших звонков (`RTC_CALL_STALE_TTL`), `GET /calls/active` только активные
- push APNs/FCM + in-app лента, webhook-события, необязательный поиск GIF (Tenor)

</td></tr>
</table>

## 🏗️ Архитектура

<p align="center">
  <img src="../assets/architecture.svg" width="100%" alt="Архитектура Jeogram"/>
</p>

<details>
<summary><b>Структура каталогов</b></summary>

```
main.go                  — точка входа
internal/
├── config/              — конфигурация из env
├── server/              — роутер, миграции, монтаж модулей
├── pkg/                 — переиспользуемые библиотеки
│   ├── logger           — zerolog
│   ├── database         — GORM (PostgreSQL / SQLite)
│   ├── cache            — Redis (опционально)
│   ├── events           — Kafka producer/consumer (опционально)
│   ├── auth             — JWT + bcrypt
│   ├── realtime         — Broadcaster (fan-out событий)
│   ├── ws               — WebSocket-хаб
│   ├── mail             — SMTP-отправка кодов
│   ├── ratelimit        — лимиты (Redis / память)
│   ├── middleware       — auth, recover, метрики
│   ├── response         — единый конверт ответа
│   ├── validator        — валидация запросов
│   └── webhook          — исходящие webhook-события
└── modules/             — бизнес-модули
    ├── auth  user  contact  chat  message  media
    ├── notification  calls  phone  e2ee  admin
    └── (в каждом: domain / repository / service / handler)
```

</details>

## 🧰 Технологический стек

<p align="center">
  <img src="../assets/stack.svg" width="100%" alt="Технологический стек"/>
</p>

<p align="center"><img src="../assets/divider.svg" width="100%" alt=""/></p>

## 📚 Документация

| Раздел | Файл |
| --- | --- |
| 🗂 **Хаб документации** | [docs/README.md](../README.md) |
| 🔌 API (все группы) | [docs/api/README.md](../api/README.md) |
| 🧾 Swagger UI | http://localhost:8080/swagger/index.html |
| 📬 Postman-коллекция | [postman/Jeogram API.postman_collection.json](../../postman/Jeogram%20API.postman_collection.json) |
| 📃 Полный каталог эндпоинтов | [ENDPOINTS.md](ENDPOINTS.md) |
| 📡 WebSocket | [WEBSOCKET.md](WEBSOCKET.md) |
| 🔌 Socket.IO | [SOCKETIO.md](SOCKETIO.md) |
| 🌐 Один адрес для мобильного клиента | [NETWORKING.md](NETWORKING.md) |
| 🛡 Админка | [ADMIN.md](ADMIN.md) |
| 🚢 Деплой и эксплуатация | [DEPLOYMENT.md](DEPLOYMENT.md) |
| 📊 Схема API | [docs/api/deployment.md](../api/deployment.md) |

## 🧪 Тесты и качество

```bash
go test ./... -race -count=1   # юнит- и интеграционные тесты (SQLite in-memory)
go vet ./...                   # статический анализ
make lint test build swagger   # основные цели Makefile
go run ./scripts/smoke         # e2e smoke-проверка realtime (13 × [PASS])
```

Все тесты используют in-memory SQLite и не требуют внешней инфраструктуры.
CI (GitHub Actions): `lint → test → build (+swagger check) → docker build → deploy`.

## 🛡️ Безопасность

- JWT с коротким TTL и ротацией refresh-токенов
- bcrypt-хэширование паролей, TOTP-2FA
- валидация всех запросов (`validator`), rate-limiting
- path-traversal-safe загрузка медиа (UUID-имена файлов)
- опциональный HTTPS из коробки (Traefik + Let's Encrypt)

## 📄 Лицензия

MIT © 2024 Jeogram Dev · автор — [JamikKhidirov](https://github.com/JamikKhidirov)

<p align="center">
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/stargazers">
    <img src="../assets/star-cta.svg" width="100%" alt="Поставьте звезду проекту Jeogram"/>
  </a>
</p>

<p align="center">
  <img src="../assets/divider.svg" width="100%" alt=""/>
  <br>
  <sub>Jeogram — это начало, а не конец. Твоя помощь сделает его лучше! 🌟</sub>
</p>
