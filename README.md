# 🚀 Jeogram

<p align="center">
  <img src="docs/assets/hero.svg" width="100%" alt="Jeogram — анимированный логотип и название" />
</p>

<p align="center">
  <sub>Профессиональный бэкенд мессенджера на Go с чистой архитектурой</sub>
</p>

<p align="center">
  <img src="docs/assets/typing.svg" width="100%" alt="Возможности Jeogram — печатающаяся анимированная строка" />
</p>

<p align="center">
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/stargazers">
    <img src="https://img.shields.io/github/stars/JamikKhidirov/Jeogram-Go?style=flat" alt="Stars" />
  </a>
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/network">
    <img src="https://img.shields.io/github/forks/JamikKhidirov/Jeogram-Go?style=flat" alt="Forks" />
  </a>
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/blob/main/LICENSE">
    <img src="https://img.shields.io/badge/License-MIT-yellow.svg" alt="License" />
  </a>
</p>

<p align="center">
  <img src="docs/assets/divider.svg" width="100%" alt="Анимированный разделитель" />
</p>

## ✨ Главное

- **Спецпроект:** Jeogram — это мессенджер будущего
  с интеграцией LiveKit для аудио/видео звонков + предустановленной
  архитектурой, чтобы быстро разрабатывать собственных ботов и чат-ботов

- **Включает:** готовый продакшн, PostgreSQL (партиционирование, FTS, read-реплики),
  Redis, Kafka, LiveKit, Prometheus+Grafana, Docker+Kubernetes, S3/MinIO

- **Полностью готов к продакшну:** архитектура, документация, тесты

## 🏗️ Архитектура

<p align="center">
  <img src="docs/assets/architecture.svg" width="100%" alt="Анимированная схема архитектуры Jeogram" />
</p>

<p align="center">
  <img src="docs/assets/divider.svg" width="100%" alt="Анимированный разделитель" />
</p>

```
Cmd (entry)
├── Internal/
│   ├── config/
│   ├── pkg/              → переиспользуемые библиотеки
│   │   ├── logger        → zerolog
│   │   ├── database      → GORM + PostgreSQL / SQLite
│   │   ├── cache         → Redis (опционально)
│   │   ├── events        → Kafka producer/consumer (опционально)
│   │   ├── auth          → JWT + bcrypt
│   │   ├── response      → единый JSON-конверт ответа
│   │   ├── validator     → валидация запросов
│   │   ├── middleware    → auth, логирование, recover, метрики
│   │   ├── ws           → WebSocket-хаб (реалтайм-доставка)
│   ├── modules/          → бизнес-модули (domain/repository/service/handler)
│   │   ├── auth
│   │   ├── user
│   │   ├── chat            → чаты + роли/права
│   │   ├── message         → сообщения + реакции/закрепы/ответы/пересылка/поиск/печать
│   │   ├── media
│   │   ├── notification  → Kafka-консьюмер + push (iOS/Android)
│   │   ├── calls           → WebRTC-сигналинг
│   ├── server            → роутер, миграции, монтаж модулей
```

## 📁 Структура репозитория

```
Jeogram-Go/
├── Dockerfile                    # сборка образа (используется compose/CI/k8s)
├── main.go / go.mod / go.sum     # точка входа и Go-модуль
├── internal/                     # код приложения (config, pkg, modules, server)
├── deploy/                       # Docker Compose и инфраструктура
│   ├── docker-compose.yml        # полный стек (+ профили infra / ssl / tunnel / s3)
│   ├── docker-compose.lite.yml   # лёгкий стек (PostgreSQL + Redis + LiveKit + Egress + app)
│   ├── prometheus.yml
│   ├── traefik.yml
│   └── k8s/                      # Kubernetes-манифесты
├── scripts/                      # запуск, проверки, генераторы (start-docker.ps1, wsprobe, ...)
├── docs/                         # документация: api/, guides/, swagger, assets
├── postman/                      # Postman-коллекция и окружение
├── start.cmd / stop.cmd          # запуск и остановка Docker-стека в один клик
├── Makefile                      # команды разработки (build/test/swagger/postman/docker)
└── .env.example                  # шаблон конфигурации (скопировать в .env)
```

> Конфигурация и секреты (`.env`) лежат в корне; `bin/`, `uploads/` и `*.db` — локальные runtime-файлы и в git не попадают.

## 🌟 Возможности

<p align="center">
  <img src="docs/assets/messenger.svg" width="100%" alt="Анимированный чат Jeogram: сообщения, голосовые, реакции" />
</p>

<p align="center">
  <img src="docs/assets/calls.svg" width="100%" alt="Анимированные звонки LiveKit: комната, запись, WebRTC-сигналинг" />
</p>

- **Аутентификация**: регистрация, вход, обновление токена (JWT access/refresh), выход, 2FA (TOTP), OTP
- **Пользователи**: профиль, настройки (тема, язык, уведомления, `online_visible`), публичный профиль `GET /users/{user_id}` без email/телефона, аватар (загрузка multipart/удаление), `bio`, поиск, блокировки, присутствие (`online`/`last_seen_at`, `dnd`, `invisible`)
- **Чаты**: приватные (1-на-1, дедупликация) и групповые; `PublicChat` с участниками, последним сообщением и `unread_count`; `archived=true|false`; персональные закрепление/архив/ mute
- **Групповые чаты и права**: роли `owner` / `admin` / `member`; описание, код приглашения (`GET /chats/{id}/invite`, `POST /chats/join`), список участников с профилями, назначение/понижение админов, удаление участников, передача владельца и автоматическая передача при выходе owner, аватар чата (загрузка/удаление), WebSocket-события `chat.*`
- **Сообщения**: текст, голосовые, изображения, видео, документы, GIF и стикеры; редактирование, удаление у себя и «для всех» (`message.deleted`, `message.deleted_for_all`), ответы, пересылка, реакции (`message.reaction`, `GET /messages/{id}/reactions`), закрепы, поиск, индикатор печати, сохранённые read receipts (`read_by`, `status: "read"`, `POST /chats/{id}/read` idempotent), счётчик непрочитанных, отложенная отправка, необязательный поиск GIF (Tenor, `TENOR_API_KEY`)
- **Production-функции**: исчезающие сообщения (`ttl_seconds`, `expires_at`, `default_ttl_seconds`, воркер удаления), опросы (`/polls`, голосование, `poll.updated`), превью ссылок OpenGraph с SSRF-защитой и кэшем, полнотекстовый поиск PostgreSQL (`search_vector` + GIN), партиционирование `messages` по месяцам, read-реплики (`POSTGRES_REPLICAS`), каналы (`/channels`, `@username`, подписки), боты (`/bots`, токены `scope=bot`, HMAC webhook-и)
- **Индикаторы чата**: `POST /chats/{chat_id}/typing` → `message.typing` и `POST /chats/{chat_id}/recording` → `message.recording` (`{ chat_id, user_id, recording, type: audio\|video }`, дефолты `recording: true`, `type: audio`, `422` на неверный тип, `403` для не-участника) — доставляются через WebSocket и Socket.IO
- **Медиа**: загрузка `image|voice|video|document|avatar|gif|sticker` с валидацией типа/размера, UUID-имена файлов, абсолютные URL с `PUBLIC_BASE_URL`; для изображений — удаление EXIF, сжатие/уменьшение, миниатюры (`thumbnail_url`, `width`, `height`), локальное хранение или S3/MinIO (профиль `s3`)
- **Уведомления**: Kafka-консьюмер, который при новом сообщении
  - сохраняет in-app уведомление,
  - отправляет **push** (iOS/APNs и Android/FCM) в зависимости от платформы устройства,
  - доставляет событие в реальном времени через **WebSocket**
- **Реалтайм**: сервер доставляет события одновременно
  через **raw WebSocket** (`/ws`) и через **Socket.IO** (`/socket.io`) — fan-out идёт через единый
  интерфейс `realtime.Broadcaster`. При отключённом Kafka доставка всё равно
  работает напрямую через оба транспорта.
- **Ответ из уведомления**: пуш содержит `chat_id`; клиент (например, Android) может
  сразу отправить ответ `POST /chats/{chat_id}/messages` с текстом — без доп. экранов.
- **Звонки**: WebRTC-сигналинг через WebSocket + LiveKit SFU (`jeogram_<call_id>`) и запись звонков через LiveKit Egress (`livekit-egress` → MP4 в общем volume `/out` → `GET /recordings/{file}`, `503 recording_unavailable` только при недоступном Egress); управление:
  отключение микрофона/камеры (`POST /calls/livekit/{id}/mute` с best-effort `MutePublishedTrack` и опциональным `track_sid`), старт/стоп записи
  (`POST /calls/livekit/{id}/record/start` и `/record/stop`, `GET /calls/livekit/{id}/recording`; также `POST /calls/{id}/record`), список активных звонков (`GET /calls/active`),
  присоединение к групповому звонку (`POST /calls/{id}/join`, LiveKit `join`/`token` с корректными грантами `roomJoin`, `room`, `canPublish`, `canSubscribe`, `canPublishData` и `409 call_not_active` для завершённого звонка); завершить/отклонить звонок может любой участник чата (`/end`, `/decline`, идемпотентно, `reason: declined`), `client_url` нормализуется до `ws://`/`wss://`, зависшие звонки закрываются cleanup-воркером (`RTC_CALL_STALE_TTL`)

## 📦 Стэк технологий

<p align="center">
  <img src="docs/assets/stack.svg" width="100%" alt="Анимированный технологический стек Jeogram" />
</p>

| Категория | Инструмент | Версия |
|----------|------------|-------|
| Язык    | Go         | 1.26  |
| База данных | PostgreSQL     | 16    |
| Кэш      | Redis        | 7     |
| Сообщения | Kafka       | 3.6   |
| Наблюдение | Prometheus + Grafana | —    |
| Контейнеризация | Docker + Kubernetes | —    |

## 🚀 Быстрый старт

<p align="center">
  <img src="docs/assets/flow.svg" width="100%" alt="Анимированный быстрый старт: 5 шагов до первого сообщения" />
</p>

### ▶️ Один клик (Windows): `start.cmd`

Двойной клик по **`start.cmd`** в корне проекта — и всё поднимается само:

1. запускает Docker Desktop, если он выключен;
2. собирает образ `jeogram-api:latest` (виден в Docker Desktop → Images);
3. поднимает `jeogram-app`, `jeogram-postgres`, `jeogram-redis`, `jeogram-livekit` и `jeogram-livekit-egress` (+ one-shot `jeogram-livekit-egress-init` для подготовки `/out`);
4. ждёт, пока API ответит `/health`, и печатает `BASE_URL`, Swagger и WebSocket;
5. открывает Swagger UI в браузере.

По умолчанию используется облегчённый стек (достаточно ~4 ГБ памяти Docker).
Другие варианты запуска:

```powershell
start.cmd -Mode full -Infra   # + Kafka, Prometheus, Grafana, pgAdmin (~6 ГБ)
start.cmd -Mode full          # deploy/docker-compose.yml без infra-профиля
start.cmd -NoBrowser          # не открывать браузер
start.cmd -Recreate           # пересоздать контейнеры
stop.cmd                      # остановить стек (данные сохраняются)
stop.cmd / docker compose --env-file .env -f deploy/docker-compose.yml down -v   # остановить и удалить данные
```

То же самое вручную: `powershell -ExecutionPolicy Bypass -File scripts\start-docker.ps1`.

### Docker (вручную)

```bash
cp .env.example .env          # обязательно заполните JWT_ACCESS_SECRET / JWT_REFRESH_SECRET
docker compose --env-file .env -f deploy/docker-compose.yml up --build -d
```

По умолчанию поднимаются только необходимые сервисы: **PostgreSQL, Redis, LiveKit, LiveKit Egress (запись звонков) и app**.
Kafka, Prometheus, Grafana и pgAdmin вынесены в профиль `infra`:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml --profile infra up --build -d
```

### Docker (облегчённый стек: Postgres + Redis + LiveKit + Egress + app)

```bash
docker compose --env-file .env -f deploy/docker-compose.lite.yml up --build -d
```

Оба стека включают серверную запись звонков: `livekit-egress` пишет MP4 в общий
volume `recordings-data` (`/out`), `app` раздаёт записи по `GET /recordings/{file}`.
Первый запуск скачивает образ `livekit/egress:latest` (~1.2 ГБ).

### Доступ по Wi-Fi / локальной сети (телефон, другой ПК)

Сервер по умолчанию слушает `0.0.0.0` — это все интерфейсы (Wi-Fi, Ethernet,
localhost), поэтому HTTP и WebSocket доступны с телефона. Ссылки на медиа и
LiveKit при этом должны содержать адрес вашего компьютера в сети. Укажите его
IPv4 в `.env`:

```bash
# Windows: ipconfig → "IPv4-адрес" (например, 192.168.1.50)
LAN_IP=192.168.1.50
HTTP_HOST=0.0.0.0
```

`HTTP_HOST=localhost` или `127.0.0.1` — сервер будет виден **только** с этого
компьютера. `LAN_IP` сервер сам подставит в `MEDIA_BASE_URL` и
`LIVEKIT_PUBLIC_URL`, если там указан `localhost`.

Если вы пишете мобильный клиент и не хотите менять адрес при каждой сборке,
зафиксируйте **один** адрес сервиса:

```dotenv
# постоянный IP в Wi-Fi (закрепите его на роутере по MAC)
PUBLIC_BASE_URL=http://192.168.1.50:8080
# или публичный домен/туннель
# PUBLIC_BASE_URL=https://api.example.com
```

Сервер будет использовать его для ссылок на медиа, Swagger и в баннере.
Подробно (постоянный IP, имена в LAN, Cloudflare Tunnel, домен + Traefik,
настройка Android/Flutter) — [NETWORKING.md](docs/guides/NETWORKING.md).

Затем перезапустите стек:

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

Адреса с других устройств в той же Wi-Fi-сети (подставьте свой IP):

- API / Swagger — `http://192.168.1.50:8080/swagger/index.html`
- WebSocket — `ws://192.168.1.50:8080/ws?token=<access_token>`
- LiveKit — `ws://192.168.1.50:7880`
- MinIO (опционально, профиль `s3`) — API `http://192.168.1.50:9000`, консоль `http://192.168.1.50:9001`

Если устройства не подключаются, разрешите порты в брандмауэре Windows
(PowerShell от администратора):

```powershell
netsh advfirewall firewall add rule name="Jeogram API 8080" dir=in action=allow protocol=TCP localport=8080 profile=any
netsh advfirewall firewall add rule name="Jeogram LiveKit 7880" dir=in action=allow protocol=TCP localport=7880 profile=any
netsh advfirewall firewall add rule name="Jeogram LiveKit 7881" dir=in action=allow protocol=TCP localport=7881 profile=any
netsh advfirewall firewall add rule name="Jeogram LiveKit 7882 UDP" dir=in action=allow protocol=UDP localport=7882 profile=any
```

Для запуска **без Docker** (`go run .`) есть готовый скрипт:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/start-lan-local.ps1
```

Он определяет IP компьютера, прописывает `LAN_IP` и `HTTP_HOST=0.0.0.0` в
`.env`, открывает порт 8080 в брандмауэре (если запущен от администратора) и
запускает `go run .` (или `bin\server.exe` с флагом `-UseBinary`).

Проверьте, что сервер слушает все интерфейсы:

```powershell
netstat -ano | findstr :8080   # ожидается 0.0.0.0:8080, а не 127.0.0.1:8080
```

Проверка realtime (HTTP + WebSocket) по адресу в LAN:

```powershell
go run ./scripts/wsprobe -base http://192.168.1.50:8080
powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://192.168.1.50:8080
```

Подробно про WebSocket (события, авторизация, проверка по Wi-Fi, диагностика) —
[WEBSOCKET.md](docs/guides/WEBSOCKET.md).

### Локальный запуск без Docker

```bash
# A: поднять только инфраструктуру в Docker
docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres redis
# + Kafka (профиль infra)
docker compose --env-file .env -f deploy/docker-compose.yml --profile infra up -d zookeeper kafka
cp .env.example .env
go run .

# Б: вообще без внешней инфраструктуры (SQLite)
DB_DRIVER=sqlite SQLITE_PATH=./jeogram.db \
REDIS_ENABLED=false KAFKA_ENABLED=false \
JWT_ACCESS_SECRET=dev-secret JWT_REFRESH_SECRET=dev-secret \
HTTP_PORT=8080 go run .
```

<p align="center">
  <img src="docs/assets/divider.svg" width="100%" alt="Анимированный разделитель" />
</p>

## 📚 Документация

- **API спецификация** → [Swagger UI](http://localhost:8080/swagger/index.html) · [swagger.json](docs/swagger.json)
- **Postman коллекция** → [Jeogram API.postman_collection.json](postman/Jeogram%20API.postman_collection.json)
- **Полная документация** → [docs/api/README.md](docs/api/README.md)
- **Отправка кодов на email (Gmail SMTP)** → [EMAIL.md](docs/guides/EMAIL.md)
- **Production-функции (TTL, опросы, каналы, боты, S3, FTS, партиции, реплики)** → [PRODUCTION.md](docs/guides/PRODUCTION.md)
- **Каталог всех эндпоинтов** → [ENDPOINTS.md](docs/guides/ENDPOINTS.md)
- **WebSocket события** → [WEBSOCKET.md](docs/guides/WEBSOCKET.md) · [SOCKETIO.md](docs/guides/SOCKETIO.md)
- **Один постоянный адрес сервиса** → [NETWORKING.md](docs/guides/NETWORKING.md)

### Основные разделы

- [Аутентификация и подтверждение](docs/api/auth.md)
- [Пользователи, профиль, контакты](docs/api/users.md)
- [Чаты](docs/api/chats.md)
- [Сообщения](docs/api/messages.md)
- [Звонки (LiveKit + WebRTC)](docs/api/calls.md)
- [Сбор данных с телефона](docs/api/phone.md)
- [Уведомления](docs/api/notifications.md)
- [Realtime: WebSocket и Socket.IO](docs/api/realtime.md)
- [Админка](docs/api/admin.md)
- [Развёртывание (Docker)](docs/api/deployment.md)
- [Webhook-уведомления](docs/api/webhooks.md)

## 📝 Приложение

Jeogram — это **полностью готовый к продакшну бэкенд мессенджера**, написанный на Go.

- **Модульный монолит**: удобный для масштабирования и поддержания
- **Чистая архитектура**: разделение на слои, интерфейсы и dependency injection
- **Полная документация**: Swagger API спецификация, Postman коллекция, markdown руководство
- **Docker-готовность**: полная и облегчённая compose-файлы
- **Команда разработчиков**:

| Роль | Имя |
|------|-----|
| Author | [Jeogram Dev](https://github.com/JamikKhidirov) |

## ⭐ Стартовые звёзды

<p align="center">
  <a href="https://github.com/JamikKhidirov/Jeogram-Go/stargazers">
    <img src="docs/assets/star-cta.svg" width="100%" alt="Поставьте звезду проекту Jeogram" />
  </a>
</p>

*Команда пока небольшая, но активно растёт!* 🚀

## 📸 Галерея проекта

```
📱 Jeogram Messenger
├── ☁ Infrastructure
│   ├── 🐘 PostgreSQL (SQL/TCP)
│   ├── 🔔 Redis (NoSQL/Key-Value)
│   └── 📡 Kafka (Сообщения)
│
├── 🎯 Backend
│   └── 💻 Go (Pure Architecture)
│
├── 🌐 Frontend
│   └── 🎨 WebSocket + Socket.IO + HTTP API
│
└── 📊 Мониторинг
    ├── 📈 Prometheus
    └── 📊 Grafana
```

## 🛡️ Безопасность

- **HTTPS из коробки** (опционально, Traefik + Let's Encrypt)
- **JWT токены** с коротким TTL, ротация
- **bcrypt хеширование паролей**
- **Валидация запросов** через пакет `validator`
- **Rate limiting** (опционально)
- **Безопасный HTTP headers** (CSP, HSTS)

## 🎯 Принцип работы

<p align="center">
  <img src="docs/assets/realtime.svg" width="100%" alt="Анимированная realtime-доставка событий через Broadcaster" />
</p>

1. **Клиент регистрируется/входит** → получает JWT токены
2. **HTTP API** обрабатывает все запросы → база данных PostgreSQL + Redis кэш
3. **WebSocket/Socket.IO** доставляет события в реальном времени
4. **Kafka** асинхронно отправляет уведомления и push-уведомления
4. **LiveKit** интеграция для аудио/видео звонков с серверной записью

## 🧪 Тесты

```bash
go test ./... -race -count=1
```

Все тесты используют in-memory SQLite, поэтому не требуют внешней инфраструктуры.

## 📄 Лицензия

MIT © 2024 Jeogram Dev

## ⭐ Благодарности

- [Go](https://go.dev/) — супер язык!
- [Chi](https://github.com/go-chi/chi) — крутой роутер
- [PostgreSQL](https://www.postgresql.org/) — отличная БД
- [Redis](https://redis.io/) — клевый кэш
- [Kafka](https://kafka.apache.org/) — распределённые логины
- [LiveKit](https://livekit.io/) — SFU для аудио/видео звонков
- И многим другим замечательным людям!

## 🌐 Социальные сети

💬 **Discord**: Присоединяйтесь к чату разработчиков: `https://discord.gg/Jeogram`

🐙 **GitHub Discussions**: Вопросы и предложения: `https://github.com/JamikKhidirov/Jeogram-Go/discussions`

📧 **Email**: Для коммерческих запросов: `contact@jeogram.dev`

---

<p align="center">
  <img src="docs/assets/divider.svg" width="100%" alt="Анимированный разделитель" />
</p>

<p align="center">
  <img src="docs/assets/logo.svg" width="120" alt="Анимированный логотип Jeogram" />
  <br>
  <sub>Jeogram — это начало, а не конец. Твоя помощь сделает его лучше! 🌟</sub>
</p>
