# Quasar Bridge на станции

Документ описывает локальную копию Quasar Bridge в `quasar-bridge/`, наши патчи,
установку и сборку, а также фактическую конфигурацию из
`device/data/opt/quasar-bridge/config.json` и `runtime.env.example`.

## Назначение

Quasar Bridge — локальный прокси между Яндекс Станцией и внешними обработчиками
запросов. Колонка по-прежнему распознаёт речь и озвучивает ответы через Яндекс,
но Bridge перехватывает запрос и решает, кому его отдать:

- **yandex** — штатной Алисе (музыка, таймеры, погода, громкость, часть
  служебных команд);
- **llm** — нашей нейросети (OpenAI-совместимый Chat Completions);
- **home** — Home Assistant через MCP (в текущей конфигурации отключён);
- **airplay**, **music**, **playback**, **diagnostics**, **recovery** —
  встроенные локальные обработчики Bridge.

Режим работы — `hybrid`: запросы идут через Bridge, а неперехваченные уходят
в Яндекс. Слушает `127.0.0.1:8443`, разрешены только `127.0.0.1` и `::1`
(TLS не настроен, `tls_cert`/`tls_key` пустые).

## Установка и сборка

### Штатная установка на колонку

Из upstream README:

```sh
curl -fsSL -o /tmp/install-quasar-bridge.sh \
  https://github.com/skrashevich/quasar-bridge/releases/latest/download/install.sh
sh /tmp/install-quasar-bridge.sh root@SPEAKER_IP -p 2222
```

На колонке программа и скрипты лежат в `/data/opt/quasar-bridge/app`,
настройки — в `/data/opt/quasar-bridge/config.json` и
`/data/opt/quasar-bridge/runtime.env`. Автозапуск — `/etc/init.d/S96quasar-bridge`
(копия есть в `device/etc/init.d/S96quasar-bridge`), который вызывает
`control.sh start`.

### Сборка из исходников с нашими патчами

Требуется Go из `go.mod` (1.27.3). Сборка без CGO:

```sh
cd quasar-bridge
CGO_ENABLED=0 go build -trimpath -o quasar-bridge ./cmd/quasar-bridge
```

Кросс-сборка под колонку:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath \
  -ldflags '-s -w -X quasarbridge/internal/update.Version=<версия>' \
  -o quasar-bridge-arm64 ./cmd/quasar-bridge
```

Для ARMv7 используется `GOARCH=arm GOARM=7`. Штатный способ собрать пакет
для колонки (arm64/armv7) — `python3 scripts/build-speaker-package.py --arch arm64`
(или `armv7`); исходный архив — `scripts/build-source-package.py`.

Порядок применения патча к upstream v0.8.2 описан в
[`quasar-bridge/PATCHES.md`](../quasar-bridge/PATCHES.md).

## Наши патчи

Полный дифф — `quasar-bridge/patches/quasar-bridge.patch`. Изменены
`cmd/quasar-bridge/main.go`, `internal/assistant/agent.go`,
`internal/bridge/engine.go`, `internal/bridge/native.go`; добавлен пакет
`internal/ledring/ledring.go`.

### LED-кольцо: белый/синий и возврат `ledfb-ring`

Новый пакет `internal/ledring` управляет кольцом через sysfs
`/sys/class/leds/cucumber:*:ring*`:

- `Set(color)` пишет `none` в `trigger` (отсоединяя ядровой триггер
  `ledfb-ring`), затем выставляет яркость каналов `:red:`, `:green:`, `:blue:`:
  - `white` — `255,255,255`;
  - `blue` — `0,80,255`;
  - прочее — `0,0,0`.
- `Set()` дополнительно пишет аренду `/tmp/led.owner` (`quasar <unix_ms>`,
  TTL 1.5 с, heartbeat каждые 400 мс) и обновляет её, пока запрос активен.
  `Soloist` читает эту аренду и на время работы LLM/поиска не трогает sysfs;
  при падении Bridge аренда истекает сама через ~1.5 с.
- `Release()` гасит все каналы (`0,0,0`), возвращает `trigger` в `ledfb-ring`,
  удаляет аренду и только после этого Soloist снова может рисовать эквалайзер.
  Повторные вызовы `Release()` без активной аренды — no-op и не сбивают
  подсветку Soloist.
- `Heal()` при старте удаляет устаревшую аренду и проверяет `trigger`: если
  там `[none]`, восстанавливает `ledfb-ring` и гасит каналы.

Точки использования:

- `main.go`: `ledring.Heal()` сразу после старта логирования, до чтения
  конфигурации.
- `assistant/agent.go`: в `complete()` — `ledring.Set("white")` на время
  работы LLM; в `execute()` для инструментов, в имени которых есть
  `web_search` или `web_fetch` (включая MCP-инструменты Parallel), —
  `ledring.Set("blue")` и `defer ledring.Set("white")`.
- `bridge/native.go`: `ledring.Release()` при завершении воспроизведения
  (`RequestStat` с `OnSoundPlayerEndTime`/`OnPlayerEnd`), по таймауту запроса
  (90 с), при `CancelRequest`, при отмене/ошибке/отменённом `p.ctx`,
  при ошибке `reply` и в `discardStale`. Это гарантирует возврат триггера
  `ledfb-ring`, даже если запрос прерван.

### Watchdog, ротация логов и автобэкапы

- `packaging/speaker/watchdog.sh` запускается из `control.sh start` и пишет PID
  в `/tmp/quasar-bridge-watchdog.pid`. Раз в 15 с проверяет `control.sh status`;
  после двух подряд неудач (процесс упал или `/healthz` не отвечает) перезапускает
  Bridge через `control.sh start` (не более 5 попыток за 10 минут). Явный
  `control.sh stop` сначала останавливает watchdog, поэтому ручной стоп не
  отменяется.
- Watchdog также подрезает `service.log` (>2 МБ, оставляет 2000 строк) и свой
  `watchdog.log` (>256 КБ, оставляет 500 строк) на месте, не разрывая
  append-дескриптор, и раз в сутки запускает `backup.sh --if-due`.
- `packaging/speaker/backup.sh` копирует `config.json`, `runtime.env`,
  `endpoint-backup.json`, конфиги Soloist, `/etc/asound.conf`, init-скрипты,
  `/etc/hosts` и `quasar.cfg` в `/data/opt/backups/YYYYMMDD-HHMMSS/` с правами
  `700`/`600`, хранит 5 последних копий и отмечает время в `.last`.
- В `start.sh` Soloist добавлен `umask 077` и подрезка `/tmp/soloist*.log` при
  старте; `soloist-ram-guard.sh` раз в 30 с подрезает эти логи (>256 КБ,
  оставляет 500 строк). `stop.sh` при остановке возвращает `ledfb-ring`, если
  триггер остался в `[none]` и нет активной аренды Quasar Bridge.

### `listenOnStreamStart` для LLM

В `bridge/native.go`:

```go
p.listenOnStreamStart = decision.Source == "dialogue_retry" || decision.Route == "llm"
```

В upstream флаг выставлялся только для `dialogue_retry`. Теперь при
маршруте `llm` (и при повторе предыдущего вопроса) прогресс-ответ/поток
получает `ShouldListen = true` (см. `internal/bridge/progress.go`), и колонка
продолжает слушать следующий вопрос без повторного слова активации
(с учётом `listen_after_reply: true`).

### Сохранение контекста на playback-командах

В `bridge/engine.go` добавлено:

```go
preserveDialogue := route == "yandex" && playback.Command(text) != ""
if !preserveDialogue && ((route != "llm" && route != "home") || (snapshot.Route != "" && snapshot.Route != route)) {
    ... Clear(...)
}
```

Если фраза распознана `playback.Command` (стоп, пауза, продолжить, дальше,
назад, следующий/предыдущий трек, сначала и т. п.) и уходит в `yandex`,
история диалога не сбрасывается. Раньше любая команда не-`llm`/`home`
очищала контекст, и после музыкальной команды разговор с LLM терялся.

## Маршрутизация из `config.json`

Классификатор отключён (`classifier.enabled: false`, `on_error: yandex`),
`default_route: "llm"`. Правила проверяются по порядку, срабатывает первое
совпадение. До правил в `Engine.Decide` проверяются встроенные обработчики:
recovery, diagnostics, голосовые настройки, AirPlay, повтор вопроса
(`dialogue_retry`), сброс контекста (`dialogue_reset`), активный локальный
playback (`e.Playback`), затем правила; если правила не совпали и это
продолжение диалога (`dialogue.IsFollowup` или ожидается ответ Home) —
остаётся маршрут предыдущей реплики; иначе используется `default_route`.

Правила в порядке приоритета:

| № | Правило | Маршрут | Что ловит |
|---|---------|---------|-----------|
| 1 | `explicit_llm` | `llm` | «спроси у нейросети / спроси нейросеть / спроси у своей модели / спроси свою модель / спроси модель», «напиши код», «напиши программу», «реши задачу», «проанализируй», «сравни варианты», «объясни подробно» |
| 2 | `bridge_updates` | `llm` | «обнови квазар бридж», «обновление квазар бридж», «квазар бридж» |
| 3 | `speaker_playback` | `yandex` | regex: «стоп», «пауза», «продолжи(ть)», «хватит», «дальше», «назад», «останови(ть)», «возобнови(ть)», «следующий/следующую», «предыдущий/предыдущую», «поставь(те) на паузу» (с опциональными «алиса», «пожалуйста») |
| 4 | `playback_commands` | `yandex` | regex: «включи(те)/выключи(те)/включить/поставь(те)/поставить/проиграй(те)/запусти(те)/сыграй(те)/переключи(те) …» |
| 5 | `spotify_control` | `yandex` | «спотифай», «spotify», «что играет», «перемешай», «по порядку», «повторяй», «убери лайк», «режим спотифай/яндекс/пульта», «без мата», «с матом», «зажигай», «эквалайзер», «играй здесь», «дейлист», «любимые треки», «избранное», «моя/мою волну», «лайкни трек», «поставь лайк», «какой сейчас режим», «какой режим», «добавь в очередь», «поставь следующим», «верни/переключи на колонку», «перенеси музыку», «дневной плейлист», «начни сначала», «перемотай в начало», «погаси подсветку», «режим яндекс музыки», «переключись/переключи на спотифай/яндекс/яндекс музыку», «на яндекс музыку», «яндекс музыку», «зелёная/жёлтая подсветка» |
| 6 | `news_search` | `llm` | «какие новости», «что нового», «что случилось», «последние/свежие новости», «найди/поищи/посмотри в интернете», «погугли», «найди информацию», «найди в сети» |
| 7 | `volume_control` | `yandex` | «громче», «тише», «погромче», «потише», «громкость», «прибавь/убавь звук», «звук громче/тише» |
| 8 | `yandex_services` | `yandex` | погода, таймер, будильник, напомни, который час / сколько времени, день недели, дата, курсы валют/доллара/евро/юаня/биткоина, «посчитай», «сколько будет», проценты, конвертации, «чаевые», «время в …», «что ты умеешь», «как тебя зовут» |

Почему `playback`/`spotify`/режимы идут в `yandex`: это управление музыкой,
очередью, Spotify-подключением и режимами колонки — его должен выполнять
яндексовый стек, а не LLM. Кроме того, локальный playback-контроллер
(`e.Playback`, `internal/playback`) перехватывается ещё до правил, когда
активна очередь Bridge. Правила нужны, чтобы музыкальные фразы не попали
под `default_route: llm` и не были «объяснены» моделью. Исключение — голосовые
команды настройки самого Bridge (`bridge_updates`), они идут в `llm`/
инструменты.

Правило для приветствий и коротких слов (`greetings_and_short_asr`)
удалено: при отправке «привет» в Яндекс облако возвращало звук без речи
(`<speaker audio="alice-iot-sounds-scenario.opus">`, текст «Окей, поехали.»)
из-за локального IoT-сценария (`/data/quasar/data/iot_scenarios.lmdb`).
Теперь «привет», «свет», «чай» и подобные короткие фразы идут по
`default_route: llm`, и модель отвечает текстом. Умный дом отключён,
маршрута `home` фактически нет.

### Умный дом отключён

- В `runtime.env` `QUASAR_HOME_MCP_URL` пуст, поэтому `home.Controller`
  не создаётся; если правило всё же выбрало бы `home`, `Engine.Decide`
  заменяет маршрут на `yandex` с `source: "home_disabled"`.
- Фразы умного дома («выключи свет в кабинете», «горит ли свет» и т. п.)
  убраны из правил. Команды вроде «включи …» всё равно уходят в `yandex`
  через `playback_commands`.
- В `status`/`/healthz` `home_assistant_enabled` будет `false`,
  `check-backends` печатает `Home Assistant: disabled`.

### LLM

- `llm_base_url`: `https://api.deepseek.com/v1` — официальный DeepSeek API
  (OpenAI-совместимый Chat Completions). Домены `api.deepseek.com` и
  `.deepseek.com` добавлены в `NO_PROXY`, поэтому запросы идут напрямую с
  колонки, а не через VLESS-прокси.
- `llm_model`: `deepseek-flash` (V4.1 Flash 1214).
- `llm_chat_parameters`: `{"reasoning_effort":"low","max_tokens":4096}`.
- Резервный вариант — `agentrouter-ua-proxy` (`:18090`,
  `http://192.168.1.237:18090/v1`), оставлен как запасной.
- `llm_api`: `chat_completions`.
- `llm_reasoning_effort` пуст, но задан `llm_chat_parameters`:
  `{"reasoning_effort": "minimal", "max_tokens": 4096}` — передаётся в теле
  Chat Completions. `max_tokens` здесь важен: модель возвращает
  `reasoning_content`, который расходует бюджет токенов, и при дефолтных
  1024 токенах иногда приходит `finish_reason: "length"` с пустым `content`
  (Quasar Bridge считает это ошибкой и озвучивает «Сейчас не получилось
  получить ответ локальной модели.»).
- `llm_max_output_tokens`: `4096`, `llm_tts_markup`: `false`.
- `llm_strip_prefixes`: «спроси у нейросети», «спроси нейросеть»,
  «спроси у своей модели», «спроси свою модель», «спроси модель» — снимаются
  с исходящего запроса к модели.
- `llm_system_prompt`: голосовой помощник, отвечает по-русски живо и
  естественно, без лишних слов (простой вопрос — 1–2 предложения,
  «почему/как/расскажи» — обычно 2–4 предложения), без Markdown/списков и
  служебных тегов; отвечает именно на заданный вопрос и не добавляет
  посторонние факты (на «откуда?» — страна/город рождения или происхождения,
  без даты рождения и текущего места жительства; на «когда родился?» — дата;
  на «где живёт?» — место жительства); не выдумывает факты, даты, числа и
  события, честно говорит, если не знает; текущие дату и время берёт из
  динамического блока «Сейчас: …» (добавляется в system prompt при каждом
  запросе в часовом поясе `assistant_tools.timezone`, для Миди —
  `Europe/Moscow`), поэтому корректно отвечает на «сколько дней до Нового
  года» и подобные вопросы; в промпте указано местоположение пользователя
  (село Усады, Лаишевский район Татарстана, пригород Казани) и официальные
  праздничные дни РФ (1–8 января, 23 февраля, 8 марта, 1 мая, 9 мая, 12 июня,
  4 ноября; переносы выходных могут меняться); в каждый запрос также
  добавляется динамический блок «Состояние колонки» (режим музыки из
  `/data/opt/soloist/data/requests/mode_state`, при режиме `spotify` — последнее
  состояние воспроизведения из `/tmp/soloist.log`), при этом модели запрещено
  выдумывать состояние колонки; по умолчанию отвечает по знаниям и не
  вызывает инструменты; `web_search` только для явной просьбы поискать,
  свежих данных (новости, погода, курсы, цены, события) или недавних
  расследований/судов/смертей; при расследованиях упоминает
  родственников/жену/соратников; не отказывается от политических тем; если
  поиск недоступен — отвечает по знаниям.
- API-ключ в репозитории не хранится: он задаётся в `runtime.env` как
  `QUASAR_LLM_API_KEY` (в `runtime.env.example` только заглушка).
- В `runtime.env.example` также заданы исходящие прокси
  `HTTPS_PROXY`/`HTTP_PROXY=http://192.168.1.237:11085` и `NO_PROXY` для
  localhost, LAN `192.168.1.0/24`, `192.168.1.139`, `192.168.1.237` и
  яндексовых доменов.

### Инструменты и Parallel MCP

`assistant_tools.enabled: true`, при этом встроенные флаги `web`, `history`,
`time`, `play_sound`, `updates`, `configuration` — `false`; лимиты
`max_rounds: 3`, `max_calls: 4`, таймзона `Europe/Moscow`.

Подключён MCP-сервер:

- `name`: `parallel`;
- `transport`: `streamable_http`;
- `url`: `https://mcp.parallel.ai/mcp`;
- `allowed_tools`: `web_search` (`web_fetch` отключён для экономии токенов);
- `timeout_ms`: `20000` (таймаут вызова инструмента), `discovery_timeout_ms`:
  `3000` (таймаут `initialize` + `tools/list`), `max_result_chars`: `4000`;
- `protocol_version`: `2025-06-18` — явная версия MCP, чтобы SDK не делал лишний
  `server/discover` перед `initialize`;
- `parallel_tool_calls: true` в Chat Completions: модель может запускать несколько
  `web_search` за один раунд (по промпту — только для сводки новостей/обзора темы
  за последнее время или крайних случаев, обычно один запрос); чтение MCP-инструментов
  выполняется конкурентно, после параллельного раунда модели даётся финальный ответ
  без новых инструментов;
  Короткий `discovery_timeout_ms` не даёт недоступному MCP-серверу задерживать
  каждый ответ LLM на полные 20 с; ошибка discovery логируется как
  `mcp_server ... ready=false error=... elapsed_ms=...`, после неё LLM всё
  равно отвечает без MCP-инструментов (fail-open). Каталог инструментов
  кэшируется в `Tools` на 10 минут, прогревается при старте Bridge и при
  получении голосового запроса (`Engine.Prepare`), а после ошибки discovery
  действует cooldown 60 с; MCP-сессия открывается лениво только при реальном
  вызове `web_search`/`web_fetch`.

Во время вызова `web_search`/`web_fetch` кольцо светится синим, затем
возвращается белый; после завершения ответа/отмены — `Release()` с возвратом
`ledfb-ring`.

### Контекст диалога

`dialogue_context`:

- `enabled: true`;
- `ttl_seconds: 600` (10 минут);
- `max_turns: 8` (до 8 пар вопрос–ответ);
- `max_chars: 12000` (общий лимит символов истории).

Сброс фразой (нормализуются регистр, `ё`→`е`, пробелы и пунктуация):
«начни новый разговор», «начнём новый разговор», «забудь этот разговор»,
«сбрось контекст», «новый разговор». Ответ — «Начинаем новый разговор.»
Дополнительно контекст очищается при смене маршрута, кроме `llm`/`home` и
playback-команд в `yandex` (наш патч). При этом доставленные ответы облака
(`yandex`, без действий/директив) остаются в replay-ленте
(`dialogue.Store.History`, отдельно от локального `View`). `Engine.Fallback`
берёт эту ленту, если локальная история пуста или совпадает с её хвостом,
поэтому вопрос по той же теме после ответа Алисы (`yandex`→`llm`) больше не
теряет контекст; сброс разговора и действия по-прежнему очищают replay.
Повтор предыдущего вопроса — фраза-триггер `dialogue_retry` (например,
«спроси нейросеть» сразу после ответа Алисы).

`conversation_log`: включён, `runtime/conversations.jsonl`, ротация 1 МБ,
3 бэкапа, до 16000 символов текста. `local_progress`: `after_ms: 100`,
`interval_ms: 4000`. `listen_after_reply: true`. `airplay.disabled: false`.

## Команды управления и проверки

На колонке (по SSH):

```sh
pkg=/data/opt/quasar-bridge/app
sh "$pkg/control.sh" status          # жив ли Bridge (PID и /healthz)
sh "$pkg/control.sh" logs            # последние 100 строк service.log
sh "$pkg/control.sh" check           # проверка config.json
sh "$pkg/control.sh" check-backends  # LLM и Home Assistant (тут disabled)
sh "$pkg/control.sh" restart         # перезапуск с проверкой конфига
sh "$pkg/control.sh" start|stop
sh "$pkg/control.sh" apply|rollback  # переключение endpoint колонки
```

Диагностические флаги бинарника (`quasar-bridge`):

```sh
./quasar-bridge -v
./quasar-bridge -config config.json -check-config
./quasar-bridge -config config.json -route "включи музыку"
./quasar-bridge -config config.json -query "почему небо голубое"
./quasar-bridge -config config.json -check-backends
./quasar-bridge -config config.json -check-mcp
./quasar-bridge -config config.json -list-models
./quasar-bridge -config config.json -probe-llm-compat
```

HTTP-проверка: `http://127.0.0.1:8443/healthz` возвращает JSON со статусом,
режимом, числом кадров, ревизией и числом правил маршрутизации,
`home_assistant_enabled`, `mcp_servers_configured` и др. Веб-панель
диагностики доступна локально (порт из `diagnostics.port`, по умолчанию
локальный доступ).
