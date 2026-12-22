# Один постоянный адрес сервиса для мобильного клиента

Цель: в мобильном приложении один раз записать `BASE_URL` и больше никогда его
не менять — ни при перезагрузке компьютера, ни при смене Wi-Fi, ни при
пересборке Docker.

Коротко: **IP внутри Docker для этого не подходит**. Ниже — почему и как сделать
правильно.

---

## 1. Почему «привязать IP к контейнеру» не решает задачу

Docker выдаёт контейнеру адрес во внутренней сети, например `172.20.0.5`.
Этот адрес:

- виден только другим контейнерам и самому Docker-хосту;
- **не виден телефону** — телефон не умеет маршрутизировать трафик во внутреннюю
  сеть Docker;
- меняется при пересоздании контейнера, если не настраивать статическую сеть.

Наружу Docker публикует **порт на IP хоста**:

```yaml
ports:
  - "8080:8080"   # слушать на всех IP хоста
```

Поэтому телефон подключается не к `172.20.0.5`, а к `192.168.31.15` (IP самого
компьютера в Wi-Fi). А этот IP выдаёт роутер по DHCP, и он может измениться
после перезагрузки роутера.

Статический IP контейнера имеет смысл только для связи **между контейнерами**
(и то обычно проще обращаться по имени сервиса: `http://app:8080`,
`http://livekit:7880`). Для мобильного клиента нужен постоянный адрес **хоста**:
IP, имя в локальной сети или домен.

Вывод: выбрать один из трёх вариантов ниже.

---

## 2. Вариант A — постоянный IP в домашней сети (быстро)

Подходит, если клиент будет работать только в вашей Wi-Fi-сети.

### Шаг 1. Узнать MAC-адрес компьютера

Windows:

```powershell
getmac /v
```

или:

```powershell
Get-NetAdapter | Select-Object Name, MacAddress, Status
```

### Шаг 2. Закрепить IP на роутере

В админке роутера найдите **DHCP Reservation** / **Static Lease** /
«Привязка IP по MAC» и закрепите, например, `192.168.31.15` за MAC-адресом
компьютера.

Это надёжнее, чем вручную прописывать статический IP в Windows: ноутбук
продолжит нормально работать в других сетях.

### Шаг 3. Указать адрес в `.env`

```dotenv
LAN_IP=192.168.31.15
HTTP_HOST=0.0.0.0
PUBLIC_BASE_URL=http://192.168.31.15:8080
```

`PUBLIC_BASE_URL` — это и есть адрес, который вы записываете в мобильный клиент.

### Шаг 4. Запустить

Один клик: двойной клик по `start.cmd` в корне проекта (или в PowerShell —
`start.cmd -NoBrowser`). Скрипт сам соберёт образ и поднимет контейнеры.

Вручную:

```powershell
docker compose --env-file .env -f deploy/docker-compose.lite.yml up -d --build
# или
go run .
```

### Шаг 5. Проверить

```powershell
docker compose --env-file .env -f deploy/docker-compose.lite.yml ps
curl http://192.168.31.15:8080/health
```

С телефона в той же Wi-Fi-сети откройте `http://192.168.31.15:8080/health`.
В логе сервера будет строка `ПУБЛИЧНЫЙ АДРЕС ... BASE_URL: http://192.168.31.15:8080`.

### Про `ports: "192.168.31.15:8080:8080"`

Так тоже можно, но **не нужно**:

- если IP закреплён на роутере — достаточно `8080:8080`;
- если IP изменится, контейнер вообще не стартует (порт привязан к несуществующему адресу);
- привязка к IP не делает адрес постоянным, постоянным его делает DHCP-reservation.

---

## 3. Вариант B — постоянное имя в локальной сети

Вместо IP клиент использует имя, например `jeogram.lan` или `jeogram.home`.
Тогда смена IP не важна — главное, чтобы имя резолвилось в актуальный адрес.

### Как сделать

1. В админке роутера найдите **Local DNS** / **DNS Hosts** / **Static DNS**.
2. Добавьте запись: `jeogram.lan → 192.168.31.15` (IP можно оставить DHCP).
3. В `.env`:

```dotenv
PUBLIC_BASE_URL=http://jeogram.lan:8080
```

4. В мобильном клиенте: `http://jeogram.lan:8080`.

Работает на телефоне, потому что телефон получает DNS-сервер от роутера.

### Про `jeogram.local` (mDNS)

- iPhone/iPad/macOS обычно резолвят `.local` через Bonjour.
- Android в обычных HTTP-клиентах `.local` часто **не резолвит** (mDNS есть
  только через `NsdManager`). Для Android лучше DNS-запись на роутере или
  вариант C.
- `hosts`-файл на компьютере телефону не поможет.

---

## 4. Вариант C — публичный HTTPS-домен (рекомендуется для мобильного клиента)

Клиент работает из любой сети (мобильный интернет, чужая Wi-Fi), а адрес
остаётся навсегда одним и тем же. Плюс HTTPS обязателен для нормальной работы
современных мобильных ОС.

### C1. Cloudflare Tunnel — без проброса портов и без «белого» IP

Нужен домен, добавленный в Cloudflare (бесплатного тарифа достаточно).

1. Cloudflare Zero Trust → **Networks → Tunnels → Create a tunnel**.
2. Выберите `cloudflared`, скопируйте **токен**.
3. В настройках туннеля добавьте **Public Hostname**:
   - домен: `api.example.com`
   - service: `http://app:8080`
4. В `.env`:

```dotenv
PUBLIC_BASE_URL=https://api.example.com
CLOUDFLARE_TUNNEL_TOKEN=вставьте_токен
LAN_IP=192.168.31.15
```

5. Запуск:

```powershell
docker compose --env-file .env -f deploy/docker-compose.yml --profile tunnel up -d --build
```

6. Мобильный клиент: `https://api.example.com`.

Что работает через туннель:

- HTTP API и загрузка медиа;
- WebSocket: `wss://api.example.com/ws?token=...`
  (Cloudflare Tunnel поддерживает WebSocket);
- Socket.IO: `wss://api.example.com/socket.io/...`.

Что **не** пройдёт через Cloudflare Tunnel:

- UDP-медиа LiveKit (порт 7882/udp). Для звонков с мобильного интернета нужен
  TURN-сервер или отдельный публичный IP с пробросом UDP. API, сообщения и
  realtime при этом работают.

Проверка:

```powershell
curl https://api.example.com/health
go run ./scripts/wsprobe -base https://api.example.com
```

### C2. Свой домен + проброс портов + Traefik (уже есть в проекте)

1. A-запись домена → публичный IP роутера.
2. Проброс на роутере: `80/tcp`, `443/tcp` → компьютер.
3. `.env`:

```dotenv
DOMAIN=api.example.com
PUBLIC_BASE_URL=https://api.example.com
ACME_EMAIL=you@example.com
```

4. Запуск:

```powershell
docker compose --env-file .env -f deploy/docker-compose.yml --profile ssl up -d --build
```

Traefik сам получит сертификат Let's Encrypt и будет проксировать HTTPS на
`app:8080`.

Если публичный IP роутера меняется — нужен DDNS (DuckDNS, No-IP, Cloudflare
DDNS), иначе домен перестанет указывать на ваш сервер.

---

## 5. Что делает `PUBLIC_BASE_URL` в бэкенде

`PUBLIC_BASE_URL` — единственный канонический адрес сервиса. Если он задан:

- `MEDIA_BASE_URL` автоматически становится `<PUBLIC_BASE_URL>/media`
  (ссылки на загруженные файлы корректны для телефона);
- Swagger UI получает этот хост и схему (`http`/`https`);
- в баннере при старте печатается блок «ПУБЛИЧНЫЙ АДРЕС» с готовыми `BASE_URL`,
  WebSocket и Socket.IO ссылками.

Пример лога:

```text
ПУБЛИЧНЫЙ АДРЕС (его использует мобильный клиент):
  BASE_URL:       https://api.example.com
  Swagger:        https://api.example.com/swagger/index.html
  WebSocket:      wss://api.example.com/ws?token=<access_token>
```

Настройки, которые `PUBLIC_BASE_URL` **не** меняет:

- `LIVEKIT_PUBLIC_URL` — LiveKit живёт на отдельном хосте/порту, задайте его
  отдельно (`ws://192.168.31.15:7880` для LAN или `wss://livekit.example.com`
  для публичного доступа);
- `HTTP_HOST` и `HTTP_PORT` — сервер всё равно должен слушать `0.0.0.0:8080`
  (или тот порт, который публикует Docker).

`PUBLIC_BASE_URL` не «переключает» клиент сам — мобильное приложение всё равно
должно использовать этот адрес. Но он гарантирует, что все абсолютные ссылки,
которые возвращает сервер, указывают туда же.

---

## 6. Как правильно зашить BASE_URL в мобильный клиент

Не хардкодьте IP в коде — вынесите его в конфиг сборки, чтобы менять адрес без
правки исходников.

### Android (Kotlin/Java)

`app/build.gradle.kts`:

```kotlin
android {
    defaultConfig {
        buildConfigField("String", "BASE_URL", "\"https://api.example.com\"")
    }
    buildFeatures { buildConfig = true }
}
```

Использование:

```kotlin
val baseUrl = BuildConfig.BASE_URL
val wsUrl = baseUrl.replace("https://", "wss://").replace("http://", "ws://") + "/ws"
```

### Flutter

```powershell
flutter build apk --dart-define=API_BASE_URL=https://api.example.com
```

```dart
const apiBaseUrl = String.fromEnvironment('API_BASE_URL', defaultValue: 'http://localhost:8080');
```

### React Native

Используйте `react-native-config` или `--extra-params`, не хардкодьте IP.

### Android: HTTP или HTTPS?

- Для `http://...` в release-сборке Android по умолчанию **блокирует**
  cleartext-трафик. Нужно либо `android:usesCleartextTraffic="true"`, либо
  network security config, либо (правильнее) работать через `https://`.
- Для `https://` ничего дополнительно разрешать не нужно.
- WebSocket из `https`-страницы должен быть `wss://`, иначе браузер/ОС может
  заблокировать mixed content.

### iOS

Для `http://` нужен `NSAppTransportSecurity` (не рекомендуется). С публичным
HTTPS-доменом ничего настраивать не нужно.

---

## 7. Чек-лист «собрал один раз и работает»

1. Запуск одной кнопкой: `start.cmd` (Docker) — образ `jeogram-api:latest` + стек с PostgreSQL, Redis, LiveKit, LiveKit Egress и app (one-shot `livekit-egress-init` готовит `/out`).
2. Адрес закреплён:
   - LAN: DHCP reservation на роутере + `PUBLIC_BASE_URL=http://192.168.31.15:8080`;
   - или публичный домен + `PUBLIC_BASE_URL=https://api.example.com`.
3. `HTTP_HOST=0.0.0.0` (и в `.env`, и в Docker).
4. Docker публикует порт: `ports: "${APP_PORT:-8080}:8080"`.
5. `PUBLIC_BASE_URL` задан — сервер печатает его при старте.
6. `curl <PUBLIC_BASE_URL>/health` → `{"status":"ok"}`.
7. С телефона открывается `<PUBLIC_BASE_URL>/swagger/index.html`.
8. Realtime проверен: `go run ./scripts/wsprobe -base <PUBLIC_BASE_URL>`.
9. Загрузка медиа проверена: `POST /media/upload` возвращает URL на `<PUBLIC_BASE_URL>/media/...`, и он открывается с телефона.
10. После перезагрузки роутера/компьютера адрес не изменился.
