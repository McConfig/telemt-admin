# Архитектура TeleMT Admin

Документ описывает компоненты, границы доверия, поток данных и точки
расширения. Он нужен разработчику, который впервые открывает репозиторий,
и оператору, который оценивает риски развёртывания.

## Компоненты

```mermaid
flowchart LR
  User[Браузер] -->|HTTPS, cookie, CSRF| RP[Reverse-proxy]
  RP -->|HTTP 8090| UI[tgadmin: Go + SPA]
  UI -->|Control API 9091| Telemt[telemt]
  UI -->|RESP| Valkey[(Valkey)]
  UI -->|mmdb| Geo[GeoLite2 / DB-IP]
  Prom[Prometheus] -->|/metrics| UI
  Prom -->|метрики| Telemt
  Telemt -->|MTProto| TG[Telegram]
```

- **tgadmin** — один Go-бинарник. Отдаёт JSON API, встроенную SPA и
  `/metrics`; раз в `TGADMIN_COLLECT_INTERVAL` опрашивает Control API
  telemt. Фоновый планировщик раз в 30 секунд проверяет расписания
  автосброса квот.
- **telemt** — MTProto-прокси с FakeTLS. Единственный компонент, который
  знает секреты клиентов и ходит в Telegram.
- **Valkey** — пользователи UI, сессии, CSRF, TOTP, аудит, история
  адресов, страны, трафик, доверенные адреса и настройки.
- **GeoIP** — офлайн-базы mmdb, только чтение.
- **Prometheus и Grafana** — внешнее наблюдение; доступ к `/metrics`
  ограничен сетями.

## Аутентификация

Запросы с cookie приводятся к пользователю UI, запросы с
`Authorization: Bearer` — к сервисному аккаунту. Оба варианта дают единый
principal с именем, типом, ролью и scope. Cookie-сессия дополнительно
несёт CSRF; Bearer-токен CSRF не требует. Права `read`, `write`, `admin`
проверяются по scope и явному списку разрешённых путей. Управление
сервисами и токенами доступно только из cookie-сессии администратора.
Секреты токенов хранятся в Valkey как SHA-256.

## Интерфейс

SPA построена на Gravity UI: `Provider` задаёт тему и русскую локаль,
`AsideHeader` из `@gravity-ui/navigation` формирует боковое меню, аккаунт
и выход. Поддерживаются темы `system`, `light`, `dark`, `light-hc`,
`dark-hc`; выбор хранится в `localStorage`. Формы используют `TextInput`,
`Select`, `Checkbox`, `TextArea`, `DateField`, таблицы данных —
`@gravity-ui/table`.

## Второй фактор

Кроме TOTP поддерживаются passkeys WebAuthn. Публичные credential records
хранятся в Valkey, приватные ключи остаются на устройстве. RP ID и origin
берутся из `TGADMIN_BASE_URL`; passkey считается полноценной 2FA и не
обходит allowlist CIDR.

## Локализация

Интерфейс по умолчанию русский. `LocaleProvider` хранит язык в
`localStorage` и даёт `useLocale()` с функцией `t()`. Общие строки UI
пока остаются в компонентах; для подсказок параметров прокси уже
используется словарь `frontend/src/i18n/proxy.ru.ts`. Описания из схемы
telemt английские и служат fallback для путей, которых нет в словаре.

Словарь генерируется из официального `CONFIG_PARAMS.ru.md` telemt
скриптом `hack/gen-proxy-descriptions.py`; ручные дополнения лежат в
`hack/proxy-descriptions.ru.extra.json`.

## Обмен конфигурацией

`internal/configx` собирает YAML-бандл `tgadmin.telemt/v1`, строит план
импорта с diff и применяет выбранные блоки. Настройки берутся из
`internal/settings`, данные — из Valkey, конфигурация прокси — из Control
API telemt. Планы импорта живут в Valkey 15 минут и привязаны к
пользователю и сессии.

Прокси не монтируется в контейнер: tgadmin читает `GET /v1/config`,
проверяет кандидат через `POST /v1/config/validate` и применяет
`PATCH /v1/config` с `If-Match` и `reload`. Порт, bind-адреса,
`auth_header` и `access.*` недоступны через API и остаются в файле.

### Применение конфигурации прокси

Решение от 2026-12-05. Control API telemt применяет патч частично: поля
с `apply.reload = "process_restart"` записываются в файл, но вступают в
силу только после перезапуска процесса. Ответ `PATCH /v1/config`
содержит `restart_required`, `process_restart_required` и
`deferred_process_fields`. Админка разбирает все три признака и отдаёт
их клиенту в `POST /api/proxy/apply`. `process_restart_required` —
точный признак перезапуска процесса; legacy-флаг `restart_required`
бывает `true` и при перезагрузке поколения, поэтому используется только
как fallback при `runtime_reload_required=false`.

Интерфейс различает три исхода: «Применено» — только когда перезапуск не
требуется; предупреждение со списком отложенных путей и командой
`docker compose restart telemt` — когда требуется; ошибка — при отказе
Control API. Параметры со `apply.reload = "process_restart"` помечены в
таблице подписью «нужен перезапуск».

Кнопка «Перезапустить telemt» работает через отдельный сервис
`telemt-restart` (`cmd/telemt-restart`). `tgadmin` не получает Docker
socket: он обращается к сервису с Bearer-токеном по unix-сокету
`/run/telemt-restart/restart.sock` в общем volume `restart-run` (либо по
`https://` с проверяемым сертификатом). Открытый HTTP запрещён: клиент
отклоняет такой адрес до отправки заголовка и не следует
перенаправлениям. Сервис принимает только `POST /restart`, проверяет
токен за постоянное время и вызывает Docker API ровно для контейнера из
`RESTART_TARGET`; имя контейнера проверяется регулярным выражением,
частота запросов ограничена.

Важно различать ограничения HTTP-обработчика и полномочия процесса:
Docker socket монтируется в контейнер `telemt-restart`, поэтому сам
процесс имеет доступ ко всему Docker API, а не только к операции
перезапуска. Ограничение «ровно один контейнер и один маршрут»
действует для штатных запросов через `/restart`. При компрометации
процесса или его окружения ограничения обработчика не защитят Docker
API: злоумышленник сможет выполнять любые операции, разрешённые сокетом.
Поэтому сервис запускается только профилем `restart`, не публикует порт
наружу и обменивается токеном лишь по защищённому каналу. Токен и адрес
задаются переменными `TGADMIN_RESTART_URL` и `TGADMIN_RESTART_TOKEN`;
пустые значения выключают кнопку.

## Границы доверия

1. **Браузер ↔ reverse-proxy** — HTTPS, HSTS, cookie `Secure`/`HttpOnly`,
   CSRF-токен для изменяющих запросов.
2. **Reverse-proxy ↔ tgadmin** — сеть `TGADMIN_ALLOWED_CIDRS`; адрес
   источника берётся из `X-Forwarded-For` только от
   `TGADMIN_TRUSTED_PROXIES`.
3. **tgadmin ↔ telemt** — внутренняя сеть или localhost, необязательный
   токен Control API.
4. **telemt ↔ Telegram** — MTProto через WireGuard/BGP на домашнем
   роутере; наружу открыт только порт прокси.
5. **Оператор ↔ базы GeoIP** — файлы читаются локально, сеть не нужна.

## Поток данных

1. Пользователь входит: пароль проверяется Argon2id, при включённой 2FA
   создаётся короткоживущая ожидающая сессия, затем TOTP-код обменивается
   на обычную сессию в Valkey.
2. Каждый сбор: `tgadmin` получает список клиентов из Control API,
   обогащает активные адреса страной/ASN, пишет историю и агрегаты в
   Valkey, обновляет метрики.
3. UI читает агрегаты из Valkey и Control API; полные адреса и ссылки
   видит только роль `admin`.
4. Аудит пишется в Valkey-поток `audit:events`; экспорт — CSV.

## Хранилище

| Префикс | Назначение | Срок |
|---|---|---|
| `auth:user:*` | пользователи UI, пароли, 2FA | бессрочно |
| `auth:session:*` | сессии | TTL сессии |
| `auth:totp:*` | ожидающие 2FA | 5 минут |
| `audit:events` | аудит | 10 000 последних |
| `iphist:*` | история IP, страны, трафик | 30 дней |
| `trusted:*` | доверенные страны и адреса | бессрочно |
| `risk:user:*` | пороги риска клиента | бессрочно |
| `settings:*` | глобальные настройки и версия | бессрочно |
| `limit:*` | шаблоны лимитов и шаблон по умолчанию | бессрочно |
| `config:plan:*` | временные планы импорта | 15 минут |

Схема совместима внутри линии 1.x; изменения описываются в
[UPGRADE.md](UPGRADE.md).

## Безопасность

- Пароли — Argon2id с солью; TOTP-секреты шифруются AES-GCM ключом
  `TGADMIN_TOTP_KEY`.
- Все входные JSON-тела ограничены 1 МиБ и валидируются.
- Имена клиентов и IP проверяются регулярными выражениями и
  `netip.ParseAddr`.
- SQL нет; Valkey-команды параметризованы.
- CSP, `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`,
  HSTS.
- Секреты не попадают в логи; сообщения telemt редактируются.
- Релизы подписаны cosign, к релизу приложены SBOM и provenance.

Подробнее — [SECURITY.md](../SECURITY.md) и
[ASSURANCE.md](ASSURANCE.md).

## Расширение

- Новый эндпоинт: `internal/web`, регистрация в `server.go`, тест в
  `api_*_test.go`, описание в [API.md](API.md).
- Новое поле клиента: `internal/telemt`, `apiUser`, UI-тип в
  `frontend/src/api.ts`.
- Новая метрика: `internal/collector`, затем панель в `mkt_monitoring`.
- Новый источник GeoIP: `internal/geoip`, интерфейс `Resolver`.
