# Telegram Notes Bot

[Notes для браузера и Telegram Mini App](docs/web.md) использует тот же
сервер Notes и HTTPS-вход через VPN.

Нативный клиент Android с локальными заметками и очередью отправки:
[API, подключение и ограничения](docs/android.md). Мобильный API включается
отдельно и доступен только через VPN.

Личный Telegram-бот для управления дневными заметками в формате Obsidian: текст, задачи, оценка дня, напоминания, голосовые сообщения и создание напоминаний через естественный язык.

Напоминания по входу и выходу из именованных мест: [настройка и доставка](docs/location-reminders.md).

Автоматизации Notes: [конструктор сценариев, прежние правила и включение](docs/automations.md).

[Дашборд дневника](docs/journal-grafana.md) показывает оценки, активность и связи по дневным заметкам.

Раздел [«Английский»](docs/english.md) объединяет слова, выражения и фразы в один Markdown-словарь с бесконечными кругами и самооценкой. Словарь можно пополнять вручную, текстом или голосом. Сервис английского хранит прогресс в отдельном PostgreSQL.

## Возможности

- **Заметки** — сохранение текстовых сообщений в дневную заметку Obsidian (`Daily/DD-Mmm-YYYY.md`)
- **Дерево хранилища** — откройте заметку через папки или поиск и нажмите «✏️ Дописать», чтобы добавить текст или голосовое. Голосовое сохраняет выбранный файл при приёме: последующая навигация и перезапуск бота не меняют адрес назначения. После сохранения можно дописать ещё или вернуться в ту же папку.
- **Задачи** — просмотр, отметка выполнения, добавление задач из заметки (`- [ ]` / `- [x]`)
- **Оценка дня** — запись числа от 0 до 10 в поле `Оценка:` в frontmatter заметки
- **Календарь** — навигация по месяцам, выбор любой даты, работа с заметкой за любой день
- **Напоминания** — создание напоминаний с расписанием (once / daily / weekly / monthly / yearly / каждые N дней), хранение в PostgreSQL
- Отправкой обычных напоминаний в Telegram управляет `DISABLE_TELEGRAM_REMINDERS`: `true` отключает сообщения, события очереди при этом подтверждаются. По умолчанию отправка включена; в конфигурации Russia она отключена. Настройка не влияет на расписания, создание задач и локальные уведомления iOS. Уведомления автоматизаций и мест используют отдельные пути доставки.
- **Создание напоминаний через ИИ** — описание напоминания произвольным текстом, разбор через локальный LLM (Ollama)
- **Голос** — транскрибация голосовых и видео-сообщений через faster-whisper
- **Оригиналы голосовых** — [архив файлов](docs/durable-voice.md#оригиналы-записей)
  из Telegram, Android, iOS и веба на ASUS.
- **Отложенная расшифровка** — задания и доставка сохраняются в PostgreSQL,
  переживают перезапуски и длительное отсутствие вычислительных воркеров.
- **Агентный поиск по заметкам** — планирование нескольких hybrid-запросов, навигация по компактным карточкам заметок, раскрытие исходных чанков и проверяемый ответ

Интерфейс полностью на inline-кнопках. Авторизован единственный пользователь (`ROOT_ID`).

## Архитектура

Сервисы в Docker взаимодействуют через gRPC, Kafka и HTTP.

```
[Telegram Bot] ──gRPC──► [Core Service]          :50051
               ──gRPC──► [Notifications Service]  :50052
               ──gRPC──► [Whisper Service]         :50053
               ──gRPC──► [English Service]         :50057
               ──HTTP──► [Ollama LLM]              :11434
               ──────────[Redis]                   :6379  (состояние пользователей)
                                  │
                          [PostgreSQL]              :5432

[English Service] ──gRPC──► [Core Service] ──► [Obsidian vault]
                  ────────► [English PostgreSQL]

[Notifications Service] ──Kafka──► topic: reminders_due ──► [Telegram Bot]
```

### Основные сервисы

| Сервис | Язык | Назначение |
|--------|------|-----------|
| `core` | Go | Работа с заметками: задачи, оценки, контент |
| `notifications` | Go | Напоминания: создание, расписание, хранение в БД, публикация в Kafka |
| `whisper` | Python | Голос → текст (faster-whisper) |
| `telegram` | Go | Telegram-бот, все обработчики, UI, consumer Kafka |
| `postgres` | — | База данных напоминаний |
| `english` | Go | Словарь и общая очередь повторения через gRPC |
| `postgres-english` | — | Прогресс и история оценок |
| `kafka` | — | Очередь событий напоминаний (Kafka 4.0, KRaft) |
| `redis` | — | Состояние пользователей (TTL 7 дней) |
| `ollama` | — | Локальная LLM для разбора напоминаний на естественном языке |

### Сервисы инструментирования (localhost-only)

| Сервис | Порт | Назначение |
|--------|------|-----------|
| `jaeger` | 16686 | Распределённый трейсинг (UI) |
| `prometheus` | 9090 | Сбор метрик |
| `grafana` | 3000 | Дашборды метрик |
| `redisinsight` | 5540 | Redis GUI |
| `kafka-ui` | 8080 | Kafka GUI |
| `pgadmin` | 5050 | PostgreSQL GUI |
| `open-webui` | 3001 | Чат-интерфейс для Ollama |

Подробная документация для разработки — в `CLAUDE.md`.

Внешние копии vault (включая Git и незакоммиченные файлы), обеих БД
и конфигурации Yandex Disk: [резервное копирование на ASUS](docs/BACKUPS.md).
[Синхронизация с Яндекс Диском](docs/yandex-sync.md): rclone на Russia,
официальный клиент на Mac, сохранение конфликтных и заменяемых версий.
При совместной работе с Yandex Disk задайте `NOTES_VAULT_USER` равным UID:GID
пользователя синхронизации и передайте ему владение локальным vault. Core и Search
будут читать те же файлы; новые lock-файлы Core с режимом 0600 останутся доступны
клиенту синхронизации. Значение UID нужно сверять через `id`, не копировать вслепую.

Порядок доставки, миграция, идемпотентность и ограничения описаны в
[durable voice](docs/durable-voice.md). Telegram теперь также использует существующую
PostgreSQL БД (`DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, обязательный `DB_PASSWORD`).
Для первого запуска или обновления используйте `make up`: он выполняет явную
миграцию журнала голосовых заданий перед запуском frontend. Предварительно
нужно обновить весь общий transcriber до версии с идемпотентным Submit и Ack.

## Отдельный сервер Transcriber

Общий Transcriber может работать на другой машине. Укажите в `.env`
`WHISPER_GRPC_HOST` и `WHISPER_GRPC_PORT` для его клиентского gRPC API через
доверенную VPN-сеть. По умолчанию используется `whisper-ingress:50053` —
локальный сервис либо совместимый forwarder. Сохранённые голосовые задания
продолжают обрабатываться после восстановления соединения.
Настройки транспорта и ограничения описаны в
[durable voice](docs/durable-voice.md#transcriber-на-другой-машине).

### Голосовой ввод Android и iOS

Нативные приложения используют прежнюю Bearer-сессию и VPN-адрес мобильного
API. HTTPS принимает аудио средствами клиента платформы, а внутренние вызовы
к Transcriber и Core идут по gRPC.

- `PUT /mobile/v1/voice/{uuid}` принимает multipart с файлом `audio`
  в M4A (`audio/mp4`, до 16 МиБ) и одним адресатом. Используйте `date`
  в ISO-формате `YYYY-MM-DD` для дневника или `path` для относительного
  пути Markdown-заметки. Также принимается формат даты из мобильного API
  `DD-Mon-YYYY`. Дневник создаётся по необходимости.
- Сервер возвращает 202 после сохранения файла и адресата в PostgreSQL.
  Повтор с тем же UUID, адресатом и байтами возвращает 200 с текущим
  состоянием. При расхождении сервер возвращает 409, при заполненной
  очереди — 429. Клиент сохраняет запись до подтверждения приёма.
- `GET /mobile/v1/voice/{uuid}` возвращает `id` и `status`
  (`queued`, `transcribing`, `saved`, `failed`) либо 404 для неизвестного
  UUID. Для терминальной ошибки `error` содержит текст для интерфейса.
  При `saved` клиент обновляет содержимое исходной заметки.

`make migrate-voice` подготавливает таблицы обоих фронтендов перед
запуском. Мобильный worker использует ту же БД Notes, отдельную очередь и
существующий адрес Transcriber. Он хранит аудио до подтверждения Transcriber,
затем сохраняет текст перед подтверждением результата. Core дописывает текст
с постоянным ключом операции. После сохранения в записи задания остаётся
статус для повторных запросов, а текст очищается. Если обработка прерывается
после внешнего вызова, следующий worker продолжает с последней сохранённой
стадии. Одновременно принимается одна загрузка на экземпляр мобильного
сервиса, в общей очереди допускается до 16 незавершённых заданий.
Готовые расшифровки из веба и мобильных приложений добавляются в каждую
заметку в порядке приёма записей сервером. Текст более поздней записи ждёт
сохранения или завершения с ошибкой каждой более ранней записи в эту заметку.

Для доставки мобильного API после штатного CI/CD используйте
`make mobile-up` с опубликованным digest образа web. Пользовательский сайт
сохраняет собственный маршрутизатор. `make test-voice-db` проверяет обе
очереди на изолированном PostgreSQL.

### Редактирование заметок

Кнопка «Редактировать заметку» открывает исходный Markdown из дневника,
хранилища или результатов поиска. Дневник оставляет структурированные задачи
и оценку на странице дня. Артефакты приложения, включая метаданные
автоматизаций и квитанции добавления, сохраняются на сервере.

В просмотре Markdown можно нажать на квадрат задачи: отметка добавляет
`[completion:: ГГГГ-ММ-ДД]`, повторное нажатие снимает отметку и дату.
Вложенность и исходные пробелы или табуляция сохраняются. При изменении
заметки одновременно с переключением страница предложит её обновить.

Web использует сессию сайта. Android и iPhone получают текст и непрозрачную
ревизию через авторизованный `GET /mobile/v1/note/edit` и отправляют
`{"content":"…","revision":"…"}` через `PUT` по тому же адресу.
Передайте `date` в формате `DD-Mon-YYYY` для дневника или `path` для
Markdown-файла. При совпадении ревизии Core записывает файл атомарно и
возвращает текст и новую ревизию. При конфликте сервер возвращает 409,
а клиент оставляет черновик для сверки. Лимит файла — 3 МиБ.
Новый дневник создаётся из шаблона при первом сохранении.

### Локации и блэклист GPS

В Notes для iPhone места открываются через «Заметки → Настройки → Локации».
В браузере «Локации» доступны в меню. Сохранённые места доступны в сценариях
входа и выхода. «Блэклист GPS» использует ту же карту и ручной ввод координат.
Для круговой зоны можно выбрать скрытие точек внутри или снаружи, изменить
параметры, выключить правило и подтвердить исключение на период поездки.
Время периода берётся в часовом поясе Notes. Location пересчитывает точки
периода по времени измерения, сохраняя остальные причины скрытия.

Спорные выходы из дома доступны в личном чате Notes-бота. Уведомление
показывает фрагмент маршрута и время первого спорного измерения. Ответ
подтверждает выход либо пребывание дома. Команда `/gps_review` открывает
историю эпизодов, где можно ответить позже, поменять ответ или время выхода.
Location пересчитывает точки по времени измерений. Пока ответа нет,
эпизод остаётся на проверке, а остальные правила фильтрации действуют.

Web использует существующую защищённую сессию Notes. Сервис Notifications
проверяет владельца и обращается к приватному gRPC Location с теми же
`GEO_LOCATION_ADDR` и `GEO_LOCATION_TOKEN`, что и для мест.

## Webhook (Opt-In)

По умолчанию `WEBHOOK_URL` пустой и бот использует polling. Для публичного Telegram Bot API webhook должен использовать HTTPS. HTTP разрешён только при явно заданном `TELEGRAM_LOCAL_API_URL`, указывающем на доверенный локальный Bot API server, работающий в local mode.

Пример конфигурации для отдельного, согласованного оператором включения (это не настройки по умолчанию):

```env
TELEGRAM_LOCAL_API_URL=http://telegram-bot-api:8081
WEBHOOK_URL=http://notes-bot-telegram:8080/webhook
WEBHOOK_LISTEN_ADDR=:8080
TELEGRAM_WEBHOOK_SECRET=<random_secret>
```

`TELEGRAM_LOCAL_API_URL` должен быть HTTP(S) origin без credentials, query, fragment и API path; завершающий `/` допустим и убирается при построении API endpoint. Оба webhook-протокола запрещают credentials и fragment. Секрет обязателен: 1–256 символов из `A-Z`, `a-z`, `0-9`, `_`, `-`; он проверяется в заголовке `X-Telegram-Bot-Api-Secret-Token`.

Local API получает токен бота. Доверенность адреса обеспечивает оператор, валидация URL её не доказывает. HTTP допустим только в доверенной приватной сети с контролем proxy и логов. Bot API server должен иметь сетевой доступ к `notes-bot-telegram:8080`; публикация порта наружу не требуется при общей Docker-сети.

Запуск с непустым `WEBHOOK_URL` регистрирует webhook, остановка удаляет его согласно существующему lifecycle. Не применяйте пример без отдельного согласования переключения polling/webhook и cloud/local API. Само изменение кода или документации ничего не активирует.

## Быстрый старт

### 1. Создайте бота

1. [@BotFather](https://t.me/botfather) → `/newbot` → получите токен
2. Узнайте свой Telegram ID через [@userinfobot](https://t.me/userinfobot)

### 2. Настройте окружение

```bash
cp .env.example .env
```

Обязательные параметры в `.env`:

```env
BOT_TOKEN=your_bot_token_here
ROOT_ID=your_telegram_id_here

DB_NAME=notifications
DB_USER=notif
DB_PASSWORD=change_this_password

NOTES_DIR=/path/to/your/obsidian/vault
```

Опциональные параметры для инструментирования:

```env
PGADMIN_EMAIL=admin@example.com
PGADMIN_PASSWORD=change_this_password
GRAFANA_PASSWORD=change_this_password
OLLAMA_MODEL=qwen2.5:1.5b   # Модель для разбора напоминаний на естественном языке
SEARCH_BACKFILL_BATCH_PER_PASS=50  # 0 = весь backlog за один проход
SEARCH_FEATURE_EMBEDDINGS=true
SEARCH_FEATURE_VECTOR_INDEX=true
SEARCH_FEATURE_PROFILES=false      # медленная фоновая суммаризация выключена
SEARCH_FEATURE_PROFILE_EMBEDDINGS=false
SEARCH_FEATURE_LLM_GENERATION=true
SEARCH_FIND_RETRIEVERS=name,lexical
SEARCH_ASK_RETRIEVERS=lexical,dense
SEARCH_PROFILE_MODEL=qwen3.5:2b
SEARCH_PROFILE_BACKFILL_BATCH_PER_PASS=10
SEARCH_AGENT_MAX_STEPS=3
```

Поиск разделён на три слоя. Feature-флаги задают материализации: chunks/FTS
создаются всегда, embeddings, vector index и profiles включаются независимо.
`SEARCH_FEATURE_PROFILES=false` безопасно отключает медленную фоновую
суммаризацию, не затрагивая обычный поиск, embeddings и ответы по исходным
чанкам. Product-настройки `SEARCH_FIND_RETRIEVERS` и
`SEARCH_ASK_RETRIEVERS` выбирают технологии для пользовательских операций;
Telegram и Web вызывают уже готовый продуктовый pipeline.

Старые `SEARCH_ENABLE_EMBEDDINGS` и `SEARCH_ENABLE_PROFILES` пока поддерживаются
как fallback. Новые `SEARCH_FEATURE_*` имеют приоритет.

### 3. Запустите через Docker

```bash
docker compose --project-directory . -f compose/docker-compose.yml up -d
```

## Структура проекта

```
notes-bot/
├── cmd/
│   ├── core/main.go              # Точка входа core-сервиса (gRPC :50051)
│   ├── notifications/main.go     # Точка входа notifications-сервиса (gRPC :50052)
│   └── telegram/main.go          # Точка входа Telegram-бота
│
├── core/                         # Core gRPC сервис (заметки) — Go
│   ├── server.go                 # NotesServer (10 RPC)
│   ├── stores.go                 # DI-интерфейсы: CalendarStore, NoteStore, RatingStore, TaskStore
│   ├── notes.go                  # Чтение/запись markdown-файлов
│   ├── utils.go                  # TodayDate() с TZ
│   └── features/
│       ├── rating.go             # Парсинг/обновление Оценка:
│       ├── tasks.go              # Парсинг/тоггл/добавление задач
│       └── calendar_ops.go       # Сканирование Daily/
│
├── notifications/                # Notifications gRPC сервис — Go
│   ├── server.go                 # NotificationsServer (4 RPC)
│   ├── db.go                     # PostgreSQL CRUD (pgx/v5)
│   ├── scheduler.go              # ComputeNextFire() + Scheduler.Run()
│   ├── config.go                 # LoadConfig()
│   ├── metrics.go                # Prometheus метрики
│   └── scheduler_test.go         # Unit tests
│
├── whisper/                      # Whisper gRPC сервис — Python
│   ├── main.py                   # Точка входа, порт 50053
│   └── server.py                 # TranscriptionServicer (1 RPC)
│
├── frontends/telegram/           # Telegram-бот — Go
│   ├── config/config.go          # Load() — конфигурация бота (включая LLM)
│   ├── clients/
│   │   ├── interfaces.go         # CoreService, NotificationsService, WhisperService, LLMService
│   │   ├── core.go               # CoreClient (10 методов)
│   │   ├── notifications.go      # NotificationsClient (4 метода)
│   │   ├── whisper.go            # WhisperClient (50MB max)
│   │   └── llm.go                # LLMClient → Ollama /api/chat (structured output)
│   ├── tgstates/
│   │   ├── context.go            # UserState + UserContext
│   │   ├── manager.go            # StateManager (Redis backend)
│   │   └── draft.go              # ReminderDraft struct + ToParamsJSON()
│   ├── tgkeyboards/              # Inline-клавиатуры
│   ├── tghandlers/               # Обработчики обновлений
│   │   ├── app.go                # App struct (все зависимости + LLM)
│   │   ├── commands.go           # /start
│   │   ├── messages.go           # Текст, роутинг по состоянию (stateTextHandlers map)
│   │   ├── callbacks.go          # Нажатия кнопок
│   │   ├── voice.go              # Голосовые/видео-сообщения
│   │   ├── reminders.go          # Создание напоминаний (multi-step + NL)
│   │   ├── kafka.go              # MakeReminderHandler()
│   │   └── middleware.go         # EscapeMarkdownV2(), sendText(), editText()
│   └── bot/
│       ├── kafka_consumer.go     # RunKafkaConsumer()
│       └── metrics.go            # Prometheus метрики telegram-сервиса
│
├── internal/
│   ├── applog/applog.go          # New() + With(ctx, logger) — zap + OTel
│   ├── telemetry/
│   │   ├── tracer.go             # InitTracer() — OTel + Jaeger
│   │   └── metrics.go            # InitMetrics() — Prometheus exporter
│   ├── kafkacarrier/carrier.go   # W3C trace context в Kafka headers
│   └── timeutil/timeutil.go      # FixedZone, LocalNow, TodayDate, FormatLocalTime
│
├── proto/                        # gRPC определения
│   ├── notes.proto               # 10 RPC
│   ├── notifications.proto       # 4 RPC
│   ├── whisper.proto             # 1 RPC
│   ├── notes/, notifications/, whisper/  # Сгенерированные Go stubs
│   └── whisper_pb2*.py           # Сгенерированные Python stubs (только для Whisper)
│
├── integration/                  # Integration tests (Go, 22 теста)
├── grafana/                      # Grafana provisioning и дашборды
├── prometheus.yml                # Prometheus конфиг (scrape targets)
├── jaeger.yaml                   # Jaeger конфиг
├── compose/docker-compose.yml
├── Makefile
├── go.mod / go.sum
├── pyproject.toml                # Poetry (только для Whisper)
└── CLAUDE.md                     # Документация для AI-агентов
```

## Формат заметок

Заметки совместимы с Obsidian. Файлы: `$NOTES_DIR/Daily/DD-Mmm-YYYY.md`.

```markdown
---
date: "[[09-Nov-2025]]"
title: "[[09-Nov-2025]]"
tags:
  - daily
Оценка: 8
---
- [ ] Доброго утра!
- [x] Заполнить дневник [completion:: 2025-03-07]
- [ ] Новая задача
---

Текстовое сообщение 1
Текстовое сообщение 2
```

Три секции, разделённые `---`:
1. **YAML frontmatter** — метаданные Obsidian + поле `Оценка:`
2. **Задачи** — `- [ ]` невыполненные, `- [x]` выполненные
3. **Контент** — тексты сообщений, добавляются в конец

Шаблон: `$NOTES_DIR/Templates/Daily.md`

## Команды разработки

Версия Go задаётся в `go.mod` (при включённом `GOTOOLCHAIN=auto` Go скачает
подходящий toolchain). Все пять Docker-сборок и GitHub Actions используют её.
Telegram-клиент — `github.com/mymmrac/telego` (версия в `go.mod`); поддерживаются polling,
webhook, локальный Bot API и HTML-форматирование.
Тесты используют fake HTTP transport и локальные HTTP-серверы без обращения
к Telegram. В `make test` включены проверки точки входа `cmd/telegram`.

```bash
make versions         # Показать версии инструментов и образов
make install          # Установить buf, protobuf-генераторы и templ
make install-linters  # Установить golangci-lint и govulncheck
make build            # Собрать все пять образов без запуска сервисов
make test-go          # Go unit тесты (core + notifications + telegram handlers)
make test-go-cover    # Unit тесты + coverage
make cover            # Суммарное покрытие (unit + integration)
make cover-html       # Coverage HTML отчёт (открывает браузер)
make test-integration # Integration тесты
make proto            # Регенерация gRPC stubs
make proto-generate   # Генерация из proto в репозитории, без синхронизации Whisper
make proto-breaking   # Проверка совместимости proto с main
make fmt              # применить gofmt ко всему Go-коду
make fmt-check        # проверить форматирование без изменений
make format           # алиас make fmt
make up               # docker compose --project-directory . -f compose/docker-compose.yml build + up
make down             # docker compose --project-directory . -f compose/docker-compose.yml down
make logs             # docker compose --project-directory . -f compose/docker-compose.yml logs -f
make restart          # Полный перезапуск с пересборкой
make build-core       # Пересборка core образа
make build-notifications # Пересборка notifications образа
make build-telegram   # Пересборка telegram образа
```

### Обновление версий

- **Go, templ и protobuf:** изменить соответствующую версию в `go.mod`;
  Makefile автоматически получает версию Go, templ CLI и protoc-gen-go оттуда.
- **Остальные инструменты и образы:** изменить `makefiles/versions.mk`.
  Версии записываются без префикса `v`; версии модулей из `go.mod` уже содержат его.
- **GitHub Actions:** ссылки `uses: …@…` остаются в workflow, поскольку GitHub
  требует статические ссылки на actions.

Сборку и управление контейнерами запускать через `make`: он экспортирует версии
в Compose, который передаёт их в Dockerfile через build args. Числовых fallback-версий
в Dockerfile и Compose нет. CI использует те же make-цели; ключ кеша инструментов
учитывает `go.mod`, `go.sum`, `Makefile` и `makefiles/versions.mk`.
После обновления версий переустановить локальные инструменты через `make install`
и, если менялись линтеры, `make install-linters`.

## Переменные окружения

| Переменная | Обязательно | По умолчанию | Описание |
|-----------|-------------|-------------|---------|
| `BOT_TOKEN` | ✅ | — | Токен Telegram-бота |
| `ROOT_ID` | ✅ | — | ID авторизованного пользователя |
| `NOTES_DIR` | ✅ | — | Путь к папке с заметками |
| `DB_NAME` | ✅ | — | Имя базы данных |
| `DB_USER` | ✅ | — | Пользователь БД |
| `DB_PASSWORD` | ✅ | — | Пароль БД |
| `PGADMIN_EMAIL` | — | — | Email для pgAdmin UI |
| `PGADMIN_PASSWORD` | — | — | Пароль для pgAdmin UI |
| `GRAFANA_PASSWORD` | — | — | Пароль для Grafana |
| `OLLAMA_MODEL` | — | `qwen2.5:1.5b` | LLM модель для разбора напоминаний |
| `TEMPLATE_SUBDIR` | — | `Templates` | Путь к шаблонам (от NOTES_DIR) |
| `TIMEZONE_OFFSET_HOURS` | — | `3` | UTC offset (Москва) |
| `DAY_START_HOUR` | — | `7` | Час начала нового дня |
| `WHISPER_MODEL` | — | `base` | Размер модели Whisper |
| `REDIS_HOST` | — | `redis` | Redis хост |
| `KAFKA_BOOTSTRAP_SERVERS` | — | `kafka:9092` | Kafka брокер |
| `LLM_HOST` | — | `ollama` | Ollama хост |
| `LLM_PORT` | — | `11434` | Ollama порт |
| `LLM_MODEL` | — | `qwen2.5:1.5b` | Ollama модель |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | — | — | Jaeger OTLP endpoint (не задан = трейсинг выключен) |

## Безопасность

- Бот принимает сообщения **только** от пользователя с `ROOT_ID`
- PostgreSQL доступна **только внутри Docker-сети** (порты не проброшены)
- Все UI-инструменты (Grafana, pgAdmin и др.) привязаны к `127.0.0.1`
- Файл `.env` в `.gitignore`
- **ОБЯЗАТЕЛЬНО** смените все пароли в production

## Технологии

- **Go** (версия в `go.mod`) — core, notifications, search, telegram, web
- **telego** (версия в `go.mod`) — Telegram Bot API
- **Python 3.11** — whisper (faster-whisper, нет Go-альтернативы)
- **gRPC** (grpcio / google.golang.org/grpc) — межсервисное взаимодействие
- **PostgreSQL** (образ в `makefiles/versions.mk`) + pgx/v5 — напоминания
- **faster-whisper** — транскрибация речи
- **Kafka 4.0** (confluentinc/cp-kafka, KRaft) + segmentio/kafka-go — очередь напоминаний
- **Redis 7** + go-redis/v9 — состояние пользователей
- **Ollama** + qwen2.5 — локальная LLM для разбора напоминаний
- **OpenTelemetry** + Jaeger — распределённый трейсинг
- **Prometheus** + Grafana — метрики и дашборды
- **Docker & Docker Compose** — контейнеризация

## Location: маршрут и блэклист в Grafana

`Location` (UID `4128eebc-4764-470e-9234-bba3ef454ef8`) объединяет маршрут
и проверку блэклиста. Порядок панелей: Route, Recorded points, Состояние
блэклиста, Блэклист · центры правил и заблокированные точки, Зоны блэклиста GPS, Скрытые точки вне действующего
блэклиста, Save rate. Отдельный `Location · блэклист` снят с доставки;
карты/таблицы кандидатов, таблицы правил и причин больше не показываются.
База и правила скрытия не меняются.

Recorded points показывает видимые измерения за выбранный период. В Route
«Отображать заблокированные» добавляет точки под действующими правилами координат
или зон, а «Отображать скрытые» — остальные скрытые точки. Карта скрытых точек
вне блэклиста показывает эту вторую группу за тот же период и масштабируется
по данным (Fit to data). В Grafana 12
`view.zoom` в этом режиме ограничивает приближение: для этой карты задан
предел 18 и отступ 10%, чтобы прежний предел 9 не оставлял точки в центре
слишком общей карты. Масштаб выбирается по данным, карты не делят общий вид.
На карте блэклиста оранжевые метки показывают точки, заблокированные правилами
координат и зон, по времени GPS-измерения. Красные метки показывают центры
правил по координатам по времени их создания. Оба слоя учитывают фильтр
источника. Подсказка к центру показывает
заметку, записанный ID и источник исходной точки, если она найдена, а также
источники покрытых скрытых точек за всю историю. Правило попадает на карту,
если исходная или покрытая точка относится к выбранному источнику. Выбор всех
источников показывает и правила без связанных точек. Блэклист применяется
ко всем устройствам. Для ручного правила можно сохранить ссылку на исходную
точку в заметке в формате `source_id=<ID точки>`. Исходная точка определяется
по этой ссылке, если она сохранена.

«Зоны блэклиста GPS» показывает границы и центры кругов, добавленных в
«Локации → Блэклист GPS». Подпись у центра указывает режим «внутри» или
«снаружи», подсказка показывает радиус, начало действия и текущее состояние,
включая исключение на период поездки. Карта включает выключенные зоны и
обновляется независимо от фильтров периода и источника. Datasource читает
`location_zone_blacklist` и `location_zone_blacklist_exceptions`.
Переключатель «Отображать зоны блэклиста GPS» добавляет те же зоны поверх
маршрута в Route. По умолчанию выбран вариант «Нет».

Фильтр «Источник» действует на маршруты, карты видимых и скрытых точек,
связанные правила и Save rate. Save rate считает сохранённые точки в минуту
по времени приёма сервером, отдельно по источнику и текущему статусу видимости.
Старые строки без времени приёма исключаются. Android показан зелёным, iPhone —
синим, Telegram — оранжевым, неизвестный источник — серым. При выборе
нескольких источников у каждого своя линия. В «Location · контекст»
фильтр источника можно сочетать с выбором слота авторизации.

Дашборд использует существующий PostgreSQL datasource Location и OpenStreetMap
без API-ключа. SQL находится в `monitoring/sql/location/`, исходный шаблон —
`monitoring/templates/location.json`. Для сборки выполните
`make monitoring-dashboard`, для проверки — `make monitoring-check`.
Сгенерированный JSON вручную не редактируется. `make monitoring-register`
устанавливает ресурсы в `MONITORING_DATA_DIR/grafana-dashboards/Location/`;
удаление прежнего файла блэклиста защищено проверкой SHA-256.

`Location · зоны и радиусы` (UID `location-zones`) показывает места, добавленные
через бота: все включённые зоны на одной карте без выбора места, реальную
границу радиуса, порог выхода, последнюю
пригодную Android GPS-точку, расстояние, погрешность и возраст измерения.
Список и геометрия читаются из `geo_places`, подтверждённое состояние — из
`geo_states`. У datasource нужны SELECT на эти таблицы и `locations`.
Синяя граница — радиус зоны, оранжевая — радиус плюс max(50 м, 25% радиуса).
Детектор дополнительно учитывает GPS accuracy и интервал подтверждения;
карта отдельно показывает устаревшие данные и неопределённую границу.
Окружности состоят из 360 геодезических сегментов по той же сферической модели,
что и детектор; их размер не зависит от масштаба карты. Автомасштаб охватывает
все включённые зоны; далёкую GPS-точку можно увидеть, отдалив карту.
Контуры показаны мелкими маркерами геодезических вершин: разные зоны не
соединяются линиями. Общая таблица показывает состояние и расстояние до каждой зоны.
Обновление — каждые 30 секунд, фильтр исторического времени не применяется.
Исходники: `monitoring/templates/location-zones.json` и
`monitoring/sql/location-zones/`; генерация — те же Make-цели.

Папку `Location` создаёт штатный `foldersFromFilesStructure` Grafana. Манифест
`monitoring/observability.json` сохраняет её и при пакетной доставке.
`monitoring-register` удаляет прежние файлы Location/блэклиста из `notes-bot/`
только при совпадении известных SHA-256; неизвестные правки требуют сверки.
Основной UID Location сохранён после объединения с блэклистом.
Ручной дашборд планирования маршрутов и его отдельный datasource удалены
24 ноября 2026; в ресурсах provisioning они не зарегистрированы.
Проверки рабочего экземпляра и ограничение истории редакций при переносе —
[docs/location-grafana.md](docs/location-grafana.md).

На текущем размещении Grafana работает на WSL, а приложение notes-bot — на
другой VM. Ресурсы Grafana нужно доставлять в каталог provisioning именно WSL;
обычный деплой приложения на другой VM этого не делает. Для изменения только
ресурсов используйте принятый маркер коммита `[resources-only]`: он исключает
активацию контейнеров приложения. Правила создаются отдельно в БД после
подтверждения владельцем; отключение правила не восстанавливает ранее скрытые
записи автоматически.

## Доставка образов из CI

CI выполняет существующие проверки, затем `make image-build` собирает все собственные
образы из build-секций Compose без runtime-секретов и соседних checkout.
Push main публикует **эти же** образы в GHCR через `make image-publish`.
Тег содержит SHA, run ID и attempt; artifact `image-release` содержит digest manifest.
Платформа — `linux/amd64` (текущая VM). На PR публикации и доставки нет.
Версии build args по-прежнему приходят из Make, определения сборки — из Compose.

SSH CD передаёт SHA, manifest и временный token в `make ci-deploy`.
Эта цель из `makefiles/ci-deploy.mk` под одной блокировкой проверяет чистый main,
отклоняет устаревший workflow, fast-forward обновляет checkout до проверенного SHA,
временно авторизует Docker в GHCR и вызывает `make image-deploy` из нового Makefile.
Сначала скачиваются все образы, затем `image-activate` сохраняет подготовку/миграции
этого проекта и запускает Compose с `--no-build --pull never --wait`.
Доступ к registry удаляется и при ошибке. `ci-deploy` требует переменные
`DEPLOY_SHA`, `IMAGE_MANIFEST_B64`, `GHCR_USER`, `GHCR_TOKEN` из окружения;
не передавайте token аргументом Make или команды.

Короткий SSH-шаг делает fetch и загружает только `makefiles/ci-deploy.mk` через
`git show` из SHA этого workflow. Поэтому первый деплой работает и со старым
checkout без новой цели. Загруженный файл сам проверяет актуальность SHA и повторно
делает fetch после захвата блокировки; параллельные доставки не обновляют checkout
во время активации. Обычные `make up` и существующие `make deploy` сохраняют
свои прежние контракты; для CI служит отдельная цель `ci-deploy`.

Для CI разрешите GitHub Actions запись Packages. Новые GHCR packages по умолчанию
private; настройте наследование доступа от этого репозитория. Автоматический CD
использует временный `GITHUB_TOKEN` с `packages: read` и временный Docker config,
который удаляется после SSH-шагa. Для ручной доставки нужен отдельный read-only
доступ (`read:packages`) или публичный package; приложение секреты получает только на VM.
VM нужны Python 3.9+, Make, Docker Compose с `--wait`, Git и flock для SSH CD.

`.images/current.json` хранит последний успешный manifest, `previous.json` — предыдущий.
Для отката сначала согласуйте совместимость БД и конфигурации, верните checkout
к `revision` выбранного manifest и выполните `make image-deploy IMAGE_MANIFEST=...`.
Автоматического отката БД/образов нет; не удаляйте нужные digests в GHCR.
`make up` остаётся локальной сборкой из исходников: на VM для релиза используйте
`image-deploy`; `logs`/`ps` читают те же контейнеры. Сторонние образы не пересобираются,
их версии остаются в конфигурации проекта. Внешний registry-кеш между CI runs пока
не настроен. Успешный build не подтверждает runtime: проверяйте readiness и сценарий
сервиса после доставки.

Для диагностики и явных CLI-операций из активного образа используйте
`make image-compose IMAGE_ARGS='ps'`, `IMAGE_ARGS='logs -f'` или
`IMAGE_ARGS='run --rm SERVICE COMMAND'`. Последняя команда автоматически
запрещает сборку и pull. Она подходит для явных миграций/CLI, которые раньше
запускались через локальный Compose-образ. После неуспешной активации
`.images/requested.json` сохраняет manifest попытки; `current.json` остаётся
последним успешным и не гарантирует, что частичный rollout откатился.

Ручной `image-deploy` использует тот же host lock, что SSH CD; не запускайте
обходные Compose-операции одновременно с доставкой. При первом переходе на GHCR
`previous.json` ещё отсутствует: сохраните прежние локальные образы и конфигурацию
для восстановления по runbook до первого релиза.

## Структура Compose

Файлы Docker Compose находятся в `compose/`; основной файл — `compose/docker-compose.yml`.
Команды запускайте из корня проекта через Makefile: он задаёт `--project-directory`
на корень checkout. Build contexts, bind mounts, `env_file` и секреты остаются
относительными к этому корню; имена Compose project, сервисов, сетей и томов сохранены.
При явном вызове Docker используйте `docker compose --project-directory . -f compose/docker-compose.yml ...`.
Если в приватной `.env` или окружении задан `COMPOSE_FILE`, добавьте `compose/`
к прежним именам файлов, сохранив прежний набор overlays и порядок. Для плавного
перехода Make также распознаёт прежние короткие имена, если файлы уже перенесены.
Не меняйте project name и не удаляйте прежние тома для переноса файлов.

## Внешняя инфраструктура с 2 ноября 2026

В Russia overlay задаются независимые `NOTES_KAFKA_HOST` (WSL), `NOTES_REDIS_HOST`
и `NOTES_LOCATION_HOST` (Finland), а также `NOTES_OTLP_ENDPOINT` (WSL).
`NOTES_LEGACY_HOST` больше не используется. Kafka сохраняет advertised hostname
`kafka:9092`; overlay сопоставляет его с WSL на обоих клиентах.
Старые forwards на `server` не нужны notes-bot.

## Исходные измерения Location

Telegram frontend передаёт исходный location и message_date/edit_date/update_id
через внутренний POST /telegram/measurements. Нормализация времени, логической
даты, оценка качества и blacklist принадлежат backend Location. Frontend передаёт
только контекст timezone/day-start из своей конфигурации и показывает дату из
ответа сервера. Повтор Telegram update получает тот же UUID на backend. Сначала
развернуть backend Location с миграцией 009 и новым маршрутом, затем notes-bot.
Старый POST /locations оставлен для совместимости с прежними клиентами.

## Настройки наблюдаемости

`monitoring/observability.json` описывает только компоненты и ресурсы этого
проекта: правила разбора логов, targets метрик и дашборды. Стандартные JSON/logfmt
логи и метрики контейнеров собираются общими средствами; пустой список ресурсов
не отключает общий сбор.

`make observability-check` проверяет пакет без сети, Docker и соседних checkout
(Python 3.9+). `make observability-export` создаёт `.observability/package.tar`;
CI публикует его как artifact. Экспорт содержит явно перечисленные файлы,
ревизию и SHA-256. Незакоммиченные ресурсы помечаются `source_state=worktree`.
Приватные `.env`, credentials и карта инфраструктуры в экспорт не входят.

В ресурсах задаётся логическое размещение `local` (сбор метрик рядом с сервисом)
или `central` (центральные провайдеры). Физическое размещение и набор других
пакетов задаются закрытой конфигурацией доставки. Сборщик строит итоговый файл
из закреплённых экспортов; обычная сборка этого проекта не зависит от них.
Копия Python-инструмента закреплена SHA-256 в `monitoring/tool.lock.json`.

### Предпросмотр команд iPhone

Защищённый мобильный API принимает POST `commands/preview` с полем `text`
или `audio` (M4A в Base64 до 768 КиБ до кодирования). Голос обрабатывает
Transcriber с ожиданием до 90 секунд вне очереди записей дневника.
Сервер сохраняет пример в PostgreSQL и возвращает UUID, исходную фразу,
часовой пояс и черновик. Задачи и напоминания на этом этапе не меняются.
В версии rules-v1 поддержаны создание задачи и разовое напоминание,
сегодня, завтра, время ЧЧ:ММ и относительные минуты для напоминаний.
Используются календарные даты в часовом поясе Notes. Нераспознанное
действие получает тип unknown для ручного выбора.

Опционально задайте NOTES_COMMAND_MODEL в .env мобильного сервиса
и настройте доступный адрес Ollama через NOTES_LLM_HOST и NOTES_LLM_PORT.
Только для unknown разрешается один вызов с JSON Schema и лимитом 4 секунды.
При ошибке остаётся ручной выбор. По умолчанию модель отключена.
Эксперимент с RuBERT описан в [лаборатории команд](scripts/command_lab/README.md).

POST `commands/{id}/decision` с `accept: false` сохраняет отказ.
При `accept: true` клиент передаёт проверенный пользователем draft с полями
kind, title, date (YYYY-MM-DD), time (пустая строка для задачи или HH:MM).
Сервер проверяет поля и атомарно переводит pending в applying. Только победитель
вызывает Core или Notifications. Повтор с изменёнными данными даёт конфликт.
При обрыве после вызова статус может остаться applying или failed. Перед ручным
повтором проверьте список, автоматической повторной отправки напоминания нет.

Штатный `make mobile-up` с опубликованным digest web вызывает миграции
Pomodoro и команд через существующий вход migrate-pomodoro. Таблица
mobile_command_examples в БД уведомлений хранит фразу, аудио при наличии,
версию распознавателя, предложенные и подтверждённые поля, вердикт и статус.
Закрытие без ответа оставляет pending. Автоматической очистки и обучения нет.
Доступ к БД и резервным копиям даёт доступ к личным записям. Проверка
миграции и конкуренции входит в `make test-voice-db` на изолированной БД.
