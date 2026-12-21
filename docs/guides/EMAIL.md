# Отправка кодов на email (Gmail SMTP)

В проекте уже реализована отправка 6-значного кода подтверждения на email.
По умолчанию (без SMTP) код **не уходит на почту**, а печатается в лог сервера —
это dev-режим. Чтобы письмо реально пришло на Gmail/другой ящик, нужно включить
SMTP и указать Gmail-аккаунт + пароль приложения.

---

## 1. Как работает подтверждение email

1. Клиент вызывает `POST /auth/register`:

   ```json
   {
     "email": "user@example.com",
     "username": "user",
     "password": "Passw0rd!23"
   }
   ```

2. Сервер:
   - создаёт пользователя (`email_verified=false`);
   - генерирует 6-значный код (`AUTH_OTP_LENGTH`, по умолчанию 6);
   - сохраняет код в таблицу `verification_codes` с TTL `AUTH_CODE_TTL`
     (по умолчанию 10 минут) и назначением `email_verify`;
   - отправляет письмо через `internal/pkg/mail` (SMTP);
   - шлёт WebSocket-событие `auth.code_sent` (`{email, purpose}`).

   Ответ `201` содержит `user`, `access_token` и `refresh_token` — токены выдаются
   сразу, чтобы клиент мог вызвать `/auth/verify-email`.

3. Клиент подтверждает email кодом из письма:

   ```http
   POST /auth/verify-email
   Authorization: Bearer <access_token>
   Content-Type: application/json

   { "code": "123456" }
   ```

   Успех: `{"success":true,"data":{"status":"email_verified"}}`.
   Повторно использованный/просроченный/неверный код отклоняется.

4. Если нужно **запретить вход** до подтверждения email, задайте в `.env`:

   ```dotenv
   AUTH_REQUIRE_EMAIL_VERIFIED=true
   ```

   Тогда `POST /auth/login` для неподтверждённого пользователя вернёт ошибку
   `email not verified` (при этом `/auth/verify-email` продолжит работать).

5. Повторная отправка кода (требует Bearer):

   ```http
   POST /auth/resend-verification
   Authorization: Bearer <access_token>
   ```

   Тело пустое. Работает, только пока `email_verified=false`.

Те же SMTP-настройки используются для кодов сброса пароля
(`/auth/forgot-password`), смены email и смены телефона.

---

## 2. Dev-режим: как проверить без реальной почты

Пока `SMTP_ENABLED=false`, письмо не отправляется, а в лог контейнера пишется
строка вида:

```text
mail (dev mode): письмо не отправлено, вывод в лог
  to=user@example.com subject=Код подтверждения Jeogram body="... Ваш код ...: 123456 ..."
```

Посмотреть (PowerShell):

```powershell
docker logs jeogram-app --tail 200 2>&1 | Select-String -Pattern "mail \(dev mode\)|Ваш код"
```

Код также всегда лежит в БД (удобно для отладки):

```powershell
docker exec jeogram-postgres psql -U jeogram -d jeogram -c "SELECT target, purpose, code, expires_at, used FROM verification_codes ORDER BY created_at DESC LIMIT 5;"
```

---

## 3. Включение реальной отправки через Gmail

### Шаг 1. Подготовьте Google-аккаунт

Можно использовать отдельный аккаунт, созданный специально для отправки писем.

1. Войдите в аккаунт Google.
2. Включите **двухэтапную аутентификацию**:
   [myaccount.google.com/security](https://myaccount.google.com/security) →
   «Двухэтапная аутентификация» / «2-Step Verification».
3. Создайте **пароль приложения** (App Password):
   [myaccount.google.com/apppasswords](https://myaccount.google.com/apppasswords)
   (или Google Account → Безопасность → Пароли приложений).
   - Название: например, `Jeogram`.
   - Google покажет 16-значный пароль вида `abcd efgh ijkl mnop`.
   - Сохраните его — это и есть `SMTP_PASSWORD`. **Обычный пароль Google
     для SMTP не подходит.**

### Шаг 2. Пропишите `.env`

В корне проекта откройте `.env` и укажите:

```dotenv
SMTP_ENABLED=true
SMTP_HOST=smtp.gmail.com
SMTP_PORT=587
SMTP_USER=your.jeogram.account@gmail.com
SMTP_PASSWORD=abcd efgh ijkl mnop
SMTP_FROM=
SMTP_SSL=false
```

- `SMTP_USER` — полный адрес Gmail-аккаунта.
- `SMTP_PASSWORD` — 16-значный пароль приложения (пробелы можно не убирать —
  сервер сам удалит их для Gmail).
- `SMTP_FROM` можно оставить пустым — подставится `SMTP_USER`. Если заполняете,
  для Gmail это должен быть тот же адрес, что и `SMTP_USER`.
- Порт `587` + `SMTP_SSL=false` — это STARTTLS (используется по умолчанию).
  Для Яндекс/Mail.ru обычно порт `465` и `SMTP_SSL=true`.

### Шаг 3. Перезапустите контейнер приложения

`.env` читается при создании контейнера, поэтому недостаточно просто
перезапустить процесс — нужно пересоздать контейнер `app`:

```powershell
docker compose --env-file .env -f deploy/docker-compose.lite.yml up -d --force-recreate app
```

Или целиком одной кнопкой:

```powershell
start.cmd -Recreate
```

Проверьте, что переменные попали в контейнер:

```powershell
docker exec jeogram-app printenv | Select-String -Pattern "SMTP_|AUTH_REQUIRE"
```

Ожидается `SMTP_ENABLED=true`, ваш `SMTP_USER` и т.д.

### Шаг 4. Проверьте отправку

Зарегистрируйте пользователя с реальным email, на который хотите получить код:

```powershell
curl.exe -X POST http://localhost:8080/auth/register `
  -H "Content-Type: application/json" `
  -d '{\"email\":\"user@example.com\",\"username\":\"testmail\",\"password\":\"Passw0rd!23\"}'
```

Через несколько секунд проверьте почту (и папку «Спам»). Письмо приходит с темой
«Код подтверждения Jeogram» и кодом внутри.

Если письмо не пришло, смотрите лог приложения:

```powershell
docker logs jeogram-app --tail 100 2>&1 | Select-String -Pattern "не удалось отправить|smtp|mail"
```

При ошибке SMTP сервер пишет `не удалось отправить код подтверждения на email`
с деталями (`smtp auth`, `smtp dial`, `smtp starttls` и т.п.).

Затем подтвердите email:

```powershell
curl.exe -X POST http://localhost:8080/auth/verify-email `
  -H "Authorization: Bearer <access_token>" `
  -H "Content-Type: application/json" `
  -d '{\"code\":\"123456\"}'
```

---

## 4. Переменные окружения

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `SMTP_ENABLED` | `false` | `true` — отправлять письма по SMTP; `false` — писать код в лог |
| `SMTP_HOST` | `smtp.gmail.com` | SMTP-сервер (Gmail: `smtp.gmail.com`; Яндекс: `smtp.yandex.ru`; Mail.ru: `smtp.mail.ru`) |
| `SMTP_PORT` | `587` | Порт: `587` — STARTTLS, `465` — SSL |
| `SMTP_SSL` | `false` | `true` — implicit TLS (порт 465); `false` — обычное подключение + STARTTLS, если сервер его поддерживает |
| `SMTP_USER` | — | Логин SMTP (для Gmail — полный адрес аккаунта) |
| `SMTP_PASSWORD` | — | Пароль приложения (для Gmail — 16-значный App Password) |
| `SMTP_FROM` | `SMTP_USER` | Адрес отправителя; для Gmail должен совпадать с `SMTP_USER` |
| `AUTH_REQUIRE_EMAIL_VERIFIED` | `false` | Запрещать вход по паролю, пока email не подтверждён |
| `AUTH_OTP_LENGTH` | `6` | Длина кода |
| `AUTH_CODE_TTL` | `10m` | Срок жизни кода |

Все эти переменные уже проброшены в `app` в обоих `deploy/docker-compose.yml` и
`deploy/docker-compose.lite.yml` — достаточно заполнить `.env` и пересоздать `app`.

---

## 5. Частые проблемы

| Симптом / ошибка в логе | Причина и решение |
| --- | --- |
| В логе `mail (dev mode)` | `SMTP_ENABLED` всё ещё `false` или контейнер не пересоздан после правки `.env`. Выполните `up -d --force-recreate app`. |
| `smtp auth: 535 5.7.8 Username and Password not accepted` | Использован обычный пароль Google вместо пароля приложения, либо в аккаунте не включена 2FA. Создайте App Password и обновите `SMTP_PASSWORD`. |
| `smtp dial ... connection refused/timeout` | Неверный `SMTP_HOST`/`SMTP_PORT` или контейнеру закрыт исходящий доступ к 587/465. Порт `465` требует `SMTP_SSL=true`, порт `587` — `SMTP_SSL=false`. |
| `first record does not look like a TLS handshake` | Порт `465`, но `SMTP_SSL=false`. Поставьте `SMTP_SSL=true` и пересоздайте `app`. |
| Письмо не пришло, ошибок нет | Проверьте папку «Спам», правильность адреса получателя и что `SMTP_FROM`/`SMTP_USER` совпадают. Логи Gmail-аккаунта: «Безопасность → Недавняя активность». |
| `email not verified` при логине | Включён `AUTH_REQUIRE_EMAIL_VERIFIED=true` — сначала подтвердите email через `/auth/verify-email`. |
| Код истёк | Код живёт `AUTH_CODE_TTL` (10 минут). Запросите новый: `POST /auth/resend-verification` с Bearer. |

---

## 6. Где это в коде

- `internal/pkg/mail/mail.go` — SMTP-клиент (STARTTLS/SSL, UTF-8 тема и тело,
  логирование ошибок).
- `internal/config/config.go` — чтение `SMTP_*`; для Gmail подставляется
  `SMTP_FROM=SMTP_USER` и удаляются пробелы из пароля приложения.
- `internal/modules/auth/service/auth_service.go` — генерация и отправка кодов,
  `VerifyEmail`, `ResendVerification`, сброс пароля/смена email и телефона.
- `docs/api/auth.md` — описание HTTP-эндпоинтов.
