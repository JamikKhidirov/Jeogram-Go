<p align="center">
  <img src="../assets/hdr-deploy.svg" width="100%" alt="Развёртывание"/>
</p>
# Развёртывание (Docker)

На Windows проще всего **один клик** (Docker Desktop запускается сам, если выключен):

```powershell
start.cmd            # лёгкий стек: app + PostgreSQL + Redis + LiveKit (~4 ГБ RAM)
start.cmd -Mode full # полный стек deploy/docker-compose.yml (Kafka/Prometheus/Grafana/pgAdmin — профиль infra)
start.cmd -NoBrowser # не открывать Swagger в браузере
start.cmd -Recreate  # пересоздать контейнеры
stop.cmd             # остановить стек (данные сохраняются)
```

`start.cmd` собирает образ `jeogram-api:latest`, поднимает контейнеры `jeogram-app`,
`jeogram-postgres`, `jeogram-redis`, `jeogram-livekit` и `jeogram-livekit-egress`
(+ one-shot `jeogram-livekit-egress-init`, который готовит volume `/out`), ждёт `/health`
и печатает `BASE_URL`, Swagger и WebSocket-ссылки. По умолчанию используется
облегчённый стек `deploy/docker-compose.lite.yml` (PostgreSQL, а не SQLite).

Вручную:

```bash
# лёгкий стек
docker compose --env-file .env -f deploy/docker-compose.lite.yml up -d --build
# полный стек (deploy/docker-compose.yml)
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build
```

После старта:

- API: `http://<IP-компьютера>:8080` (по умолчанию `PUBLIC_BASE_URL=http://192.168.31.15:8080`)
- Swagger UI: `<PUBLIC_BASE_URL>/swagger/index.html`
- PostgreSQL: `localhost:5432` (jeogram/jeogram)
- Redis: `localhost:6379`
- LiveKit: `ws://<IP-компьютера>:7880`
- Записи звонков (Egress): общий volume `recordings-data` (`/out` в `app` и
  `livekit-egress`), файлы доступны по `<PUBLIC_BASE_URL>/recordings/<файл>.mp4`
- Kafka / Prometheus / Grafana / pgAdmin — только в полном стеке / профиле `infra`.

## Запись звонков (LiveKit Egress)

Оба compose-файла (`deploy/docker-compose.lite.yml` и `deploy/docker-compose.yml`)
включают сервис `livekit-egress` и one-shot `livekit-egress-init`:

- `livekit-egress-init` (`alpine:3.20`) создаёт `/out` в volume `recordings-data`
  и выдаёт `chmod 0777`, т.к. Egress работает под пользователем `egress`.
- `livekit-egress` (`livekit/egress:latest`) получает YAML через
  `EGRESS_CONFIG_BODY`: `api_key: devkey`, `api_secret: secret`,
  `ws_url: ws://livekit:7880`, `insecure: true`, `health_port: 7981`,
  `redis.address: redis:6379`, лимит `file_output_max_duration: 2h`,
  `shm_size: 1gb`. Healthcheck: `curl -fsS http://localhost:7981/`.
- LiveKit запускается с `--redis-host redis:6379` (общий Redis с Egress) и
  зависит от healthy `redis`.
- `app` получает `RTC_RECORDING_ENABLED=true`, `RTC_RECORDING_DIR=/out`, монтирует
  `recordings-data:/out` и раздаёт записи через `GET /recordings/{file}`.

Первый `docker compose up` скачивает образ Egress (~1.2 ГБ). Для внешнего
хранилища вместо локального `/out` можно настроить `storage`/`backup` (S3/MinIO)
в `EGRESS_CONFIG_BODY` — тогда `recording_url` будет исходным HTTP(S)-URL.
Подробности API — в [calls.md](calls.md#запись).

## Один постоянный адрес для мобильного клиента

Сервер слушает `0.0.0.0`, Docker публикует порт на IP хоста — телефон в той же
Wi-Fi-сети подключается по IP компьютера, а не по `localhost` и не по IP контейнера.
Чтобы адрес не менялся, задайте `PUBLIC_BASE_URL` в `.env` (LAN-IP с DHCP reservation
на роутере, LAN-DNS-имя или публичный домен/туннель):

```dotenv
HTTP_HOST=0.0.0.0
LAN_IP=192.168.31.15
PUBLIC_BASE_URL=http://192.168.31.15:8080
# или
# PUBLIC_BASE_URL=https://api.example.com
```

`PUBLIC_BASE_URL` автоматически:

- переопределяет `MEDIA_BASE_URL` на `<PUBLIC_BASE_URL>/media` (ссылки на аватарки,
  GIF/стикеры и вложения открываются с телефона);
- задаёт host/scheme Swagger;
- печатает при старте готовые `BASE_URL`, Swagger, WebSocket (`ws://`/`wss://`) и
  Socket.IO адреса.

Подробно (постоянный IP, DNS роутера, Cloudflare Tunnel, HTTPS, Android/iOS) —
[NETWORKING.md](../guides/NETWORKING.md). Для Android в release-сборке `http://` требует
`usesCleartextTraffic` или network security config; для публичного доступа используйте
HTTPS-домен.

## Минимальный запуск (только API + БД)

```bash
docker compose --env-file .env -f deploy/docker-compose.yml up -d --build app postgres
```

В полном `deploy/docker-compose.yml` Kafka и Redis вынесены в профиль `infra`/отключены по
умолчанию: приложение корректно работает без них (in-memory rate-limit fallback,
реалтайм в процессе). Лёгкий стек `deploy/docker-compose.lite.yml` уже включает Redis и LiveKit.

## Переменные окружения (основные)

| Переменная | Назначение |
| --- | --- |
| `PUBLIC_BASE_URL` | Единственный публичный адрес сервиса (LAN IP / DNS / домен) |
| `HTTP_HOST` / `HTTP_PORT` / `APP_PORT` | Адрес и порт прослушивания (в Docker `0.0.0.0`, публикация `APP_PORT:8080`) |
| `LAN_IP` | IP компьютера в LAN (подставляется в медиа/LiveKit, если там `localhost`) |
| `MEDIA_BASE_URL` / `MEDIA_DIR` | Базовый URL и каталог медиа |
| `POSTGRES_*` | подключение к БД |
| `JWT_ACCESS_SECRET` / `JWT_REFRESH_SECRET` | секреты JWT (обязательно смените в проде) |
| `REDIS_ENABLED` / `REDIS_*` | кэш/ограничения |
| `KAFKA_ENABLED` / `KAFKA_*` | брокер событий |
| `SMTP_*` | отправка email (коды подтверждения) |
| `AUTH_REQUIRE_EMAIL_VERIFIED` | требовать подтверждение email для входа |
| `ADMIN_USER_IDS` | список admin UUID (`*` = все) |
| `SOCKETIO_ENABLED` | включить Socket.IO транспорт (по умолчанию `true`) |
| `LIVEKIT_ENABLED` / `LIVEKIT_API_KEY` / `LIVEKIT_API_SECRET` / `LIVEKIT_PUBLIC_URL` / `LIVEKIT_ROOM_PREFIX` | LiveKit SFU и публичный `client_url` (`ws://`/`wss://`) |
| `RTC_*` | STUN/TURN (`RTC_STUN_SERVERS`, `RTC_TURN_SERVERS`, `RTC_TURN_USER`, `RTC_TURN_PASSWORD`), `RTC_RECORDING_ENABLED`, `RTC_RECORDING_DIR` |
| `RTC_CALL_STALE_TTL` | через сколько завершать зависший звонок (`2m` по умолчанию) |
| `MESSAGE_EDIT_WINDOW` / `MESSAGE_DELETE_FOR_ALL_WINDOW` | окна редактирования/удаления |
| `TENOR_API_KEY` | ключ поиска GIF (`GET /media/gif/search`; без ключа — `503 gif_search_unavailable`) |
| `WEBHOOK_URLS` / `WEBHOOK_TIMEOUT` | исходящие webhook-события |

## Миграции

При старте на PostgreSQL применяются версионные миграции из
`internal/pkg/migrate/migrations/*.sql` (таблица `schema_migrations`), затем —
AutoMigrate для создания недостающих таблиц. На SQLite (тесты) используется
только AutoMigrate.

## Здоровье

- `GET /health` → `{"status":"ok"}`
- `GET /ready` → проверяет БД (`503` если недоступна)
- `GET /metrics` → Prometheus-метрики
- `GET /swagger/index.html` / `GET /swagger/doc.json` → Swagger UI и спецификация

## HTTPS через Traefik (авто-SSL, Let's Encrypt)

Сервер работает по HTTP (порт 8080). Для продакшена добавлен reverse-proxy
**Traefik**, который автоматически получает SSL-сертификат Let's Encrypt и
терминирует HTTPS, читая Docker-лейблы сервиса `app`.

1. В `.env` задайте домен и почту для ACME:

   ```dotenv
   DOMAIN=jeogram.example.com
   ACME_EMAIL=admin@example.com
   PUBLIC_BASE_URL=https://jeogram.example.com
   # ACME_CA_SERVER=https://acme-staging-v02.api.letsencrypt.org/directory  # для тестов (не банит лимиты)
   ```

2. Запустите стек с профилем `ssl`:

   ```bash
   docker compose --env-file .env -f deploy/docker-compose.yml --profile ssl up -d --build
   ```

   - Трафик на `80/443` принимает Traefik, `443` — HTTPS с авто-сертификатом.
   - `:8081` — дашборд Traefik (в `deploy/traefik.yml` включен `api.insecure`, для
     продакшена отключите и защитите).
   - Сертификаты хранятся в Volume `letsencrypt-data` (`/letsencrypt/acme.json`).

3. Если `DOMAIN` **пустой** — просто не используйте профиль `ssl`:

   ```bash
   docker compose --env-file .env -f deploy/docker-compose.yml up -d --build app postgres
   ```

   Приложение будет доступно по HTTP по IP/порту `8080` (для локальной разработки
   и тестов этого достаточно). Лейблы Traefik на сервисе `app` без запущенного
   Traefik игнорируются.

> Домен должен указывать (A/AAAA-запись) на публичный IP хоста, иначе Let's Encrypt
> не выпустит сертификат (HTTP-челлендж через порт 80).
