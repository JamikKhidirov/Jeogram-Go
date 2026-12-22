<p align="center">
  <img src="../assets/hdr-deploy.svg" width="100%" alt="Деплой и эксплуатация"/>
</p>
# Деплой и эксплуатация Jeogram

## 1. База данных: PostgreSQL в Docker (по умолчанию)

По умолчанию поднимается **PostgreSQL в Docker** (сервис `postgres` в
`deploy/docker-compose.yml`). Данные хранятся в именованном volume `postgres-data`,
поэтому при пересоздании контейнера история сообщений **не теряется**.

> ⚠️ **SQLite (`sqlite lite`) — это НЕ основной вариант.** Он нужен только для
> локальной разработки без Docker (`DB_DRIVER=sqlite`, файл `jeogram.db`). В
> продакшене и в `deploy/docker-compose.yml` используется именно **Postgres**. Не
> путайте: `deploy/docker-compose.lite.yml` тоже поднимает **Postgres** (просто без
> Kafka/Prometheus/Grafana), а не SQLite.

Переменные (уже заданы в `deploy/docker-compose.yml`, меняйте пароли в `.env`):

```
DB_DRIVER=postgres
POSTGRES_HOST=postgres
POSTGRES_PORT=5432
POSTGRES_USER=jeogram
POSTGRES_PASSWORD=jeogram
POSTGRES_DB=jeogram
POSTGRES_SSLMODE=disable
```

---

## 2. Сколько ресурсов нужно серверу (VPS)

| Состав стека                     | vCPU | RAM   | Диск (SSD)            | Когда |
|----------------------------------|------|-------|-----------------------|-------|
| Только приложение + Postgres     | 2    | 4 ГБ  | 20 ГБ                 | тест/старт, малый трафик |
| Lite-стек (+ Redis, LiveKit, Egress) | 2–4 | 4–8 ГБ | 40 ГБ | звонки с записью, без Kafka/мониторинга |
| Полный стек (Postgres+Redis+Kafka+LiveKit+Egress+Prometheus+Grafana) | 4 | 8 ГБ | 40 ГБ+ | продакшен с метриками и очередью |
| + pgAdmin                        | +0.2 | +0.3 ГБ | —                   | если нужен GUI к БД |

Рекомендация для старта: **2 vCPU / 4 ГБ / 20 ГБ SSD** (Ubuntu 22.04); для
серверной записи звонков (Egress/Chrome) закладывайте **4 ГБ RAM и +1 ГБ disk**
на запись (MP4 хранятся в volume `recordings-data`). Образ `livekit/egress:latest`
занимает ~1.2 ГБ на диске.
Диск под Postgres растёт вместе с сообщениями — закладывайте запас под историю.
Kafka нужна, только если используете асинхронные события/масштабирование; для
одного инстанса realtime работает и без неё (через WebSocket-хаб напрямую).

---

## 3. Шаги деплоя на VPS

```bash
# 1. Ставим Docker + Compose (Ubuntu 22.04)
sudo apt update && sudo apt install -y docker.io docker-compose-plugin
sudo usermod -aG docker $USER   # выйти и зайти заново

# 2. Клонируем проект и настраиваем env
git clone https://github.com/JamikKhidirov/Jeogram-Go.git
cd Jeogram-Go
cp .env.example .env
# отредактируйте .env: задайте JWT_ACCESS_SECRET/JWT_REFRESH_SECRET (openssl rand -base64 48)
# и смените POSTGRES_PASSWORD / пароли pgAdmin на свои

# 3. Поднимаем весь стек
docker compose --env-file .env -f deploy/docker-compose.yml up --build -d

# 4. Проверяем
docker compose --env-file .env -f deploy/docker-compose.yml ps
curl http://localhost:8080/health    # {"status":"ok"}
```

Открыть в браузере:
- API + Swagger: `http://<server-ip>:8080/swagger/index.html`
- Grafana: `http://<server-ip>:3000` (admin/admin)
- Prometheus: `http://<server-ip>:9090`
- **pgAdmin**: `http://<server-ip>:5050` (admin@jeogram.local / admin)

---

## 4. Доступ к PostgreSQL

### Через pgAdmin (GUI, порт 5050)
1. Откройте `http://<server-ip>:5050`, войдите (admin@jeogram.local / admin).
2. Add New Server → General → Name: `jeogram`.
3. Connection → Host: `postgres`, Port: `5432`, Username: `jeogram`,
   Password: `<POSTGRES_PASSWORD>`, Save.
4. Слева: `jeogram` → Databases → `jeogram` → Schemas → Tables — видны все таблицы
   (`users`, `chats`, `chat_participants`, `messages`, `read_receipts`, …).

### Через psql (консоль)
```bash
docker exec -it jeogram-postgres psql -U jeogram -d jeogram
# \dt                    -- список таблиц
# SELECT count(*) FROM messages;
# \q
```

Бэкап/восстановление:
```bash
docker exec jeogram-postgres pg_dump -U jeogram jeogram > dump.sql
docker exec -i jeogram-postgres psql -U jeogram -d jeogram < dump.sql
```

---

## 5. Импорт в Postman (готовая коллекция)

1. Скачайте/склонируйте репозиторий. Импортируйте сначала окружение
   `postman/Jeogram.postman_environment.json`, затем коллекцию
   `postman/Jeogram API.postman_collection.json`.
2. В Postman: **Import** → выберите оба файла. В списке окружений выберите **Jeogram Local**.
3. В коллекции заданы переменные `{{base_url}}` (`http://localhost:8080`) и
   `{{access_token}}` (заполняется автоматически после Login).
4. Порядок проверки:
   - **Auth → Register** → **Auth → Login** (токен захватывается скриптом).
   - Далее любые защищённые запросы работают с `Bearer {{access_token}}`.
   - Realtime: см. папку **Realtime (WebSocket / Socket.IO)** и файл [WEBSOCKET.md](WEBSOCKET.md).
5. Swagger-спецификацию можно импортировать в Postman как OpenAPI:
   `http://<host>:8080/swagger/doc.json` (Postman → Import → Link).

---

## 5.1. Production-функции, миграция 000006 и MinIO

При старте приложения применяются версионные миграции из
`internal/pkg/migrate/migrations`. Миграция `000006_production_features.sql`
добавляет:

- партиционирование `messages` по месяцам (`messages_YYYYMM` + `messages_default`),
  функцию `ensure_message_partition(date)` и GIN-индекс по `search_vector`;
- таблицы `polls`, `poll_votes`, `link_previews`, `bots` и колонки TTL
  (`ttl_seconds`, `expires_at`), `preview_url_hash`, `poll_id`, `chats.username`,
  `chats.default_ttl_seconds`, `verification_codes.token`.

Миграция идемпотентна; `AutoMigrate` не трогает уже партиционированную таблицу
`messages`. Полное описание функций и проверок — в [PRODUCTION.md](PRODUCTION.md).

**S3/MinIO (опционально).** В обоих compose-файлах сервис `minio` вынесен в
профиль `s3` и использует образ `pgsty/minio:latest` (официальный `minio/minio`
больше не публикуется в Docker Hub). Запуск вместе со стеком:

```bash
docker compose --env-file .env -f deploy/docker-compose.lite.yml --profile s3 up -d
```

В `.env` включите `MEDIA_S3_ENABLED=true`, `MEDIA_S3_ENDPOINT=minio:9000`,
`MEDIA_S3_ACCESS_KEY`, `MEDIA_S3_SECRET_KEY`, `MEDIA_S3_BUCKET`. Порты MinIO:
`9000` (S3 API) и `9001` (консоль) — при необходимости откройте их в брандмауэре.
Без профиля `s3` медиа хранится локально в volume `uploads-data`.

**Read-реплики PostgreSQL.** Укажите `POSTGRES_REPLICAS=host1:5432,host2:5432` —
чтения распределяются через `dbresolver`, миграции и запись идут только на primary.
Недоступные реплики пропускаются при старте.

---

## 6. CI/CD

Автоматическая сборка, тесты и сборка образа описаны в
[`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) (GitHub Actions):
`lint` (go vet) → `test` (`go test ./...`) → `build` (`go build ./...`) →
`docker-build` (сборка образа по `Dockerfile`). См. раздел ниже и сам файл.

Локально те же шаги:
```bash
make lint        # go vet ./...
make test        # go test ./... -race -count=1
make build       # go build -o bin/server .
make swagger     # перегенерация docs/ (swag init)
make docker-up   # docker compose --env-file .env -f deploy/docker-compose.yml up --build -d
```

---

## 7. Каталог эндпоинтов (кратко)

Полный список (**164 пути / 224 HTTP-операции**) с параметрами — в
[ENDPOINTS.md](ENDPOINTS.md), [Swagger UI](http://localhost:8080/swagger/index.html)
и [docs/api/README.md](../api/README.md). Группы: **Auth, User, Contacts, Chats,
Messages, Channels, Polls, Link preview, Bots, Media, Notifications, E2EE,
Calls (WebRTC + LiveKit), Realtime (WebSocket + Socket.IO), Phone, Admin**,
плюс исходящие Webhooks.

Все защищённые эндпоинты требуют `Authorization: Bearer <access_token>`.
Ошибки — в едином конверте `{"success":false,"error":{"code":"not_found|forbidden|...","message":"..."}}`
(отсутствующий ресурс → `404 not_found`, нет прав → `403 forbidden`).

Postman-коллекция пересобирается командой `make postman` (или
`python scripts/genpostman_full.py`) и валидируется `make postman-test`
(`go run ./scripts/collectiontest`); в ней есть автосохранение токенов/ID,
папки под аватарки, группы/инвайты, реакции, GIF, чтения, звонки и WebSocket события.
