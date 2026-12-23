# Архитектура station-midi

Документ описывает, как на Станции Миди (`cucumber`, aarch64) взаимодействуют Quasar Bridge, Soloist, штатный Quasar/Яндекс и хостовые сервисы. Компонентные детали вынесены в [quasar-bridge.md](quasar-bridge.md), [soloist.md](soloist.md), [services.md](services.md) и [installation.md](installation.md).

## 1. Общая картина

На колонке одновременно работают три «владельца» звука и подсветки:

1. **Штатный Quasar (`maind`, `aliced`, `quasar_launcher2`)** — принимает голос, делает ASR/TTS через Яндекс, играет Яндекс Музыку и рисует штатные анимации кольца (`ledfb-ring`).
2. **Quasar Bridge (`/data/opt/quasar-bridge`)** — локальный WebSocket-прокси между колонкой и `uniproxy.alice.yandex.net`. В режиме `hybrid` перехватывает текст после ASR, выбирает маршрут `yandex` или `llm`, для LLM сам формирует ответ и просит Яндекс синтезировать его через TTS. Также на короткое время забирает кольцо (`ledring`) на время работы LLM/веб-инструментов.
3. **Soloist (`/data/opt/soloist`)** — Spotify Connect-клиент (`bin/soloist`) + C-мост (`soloist-bridge`), который слушает IPC Quasar и команды Алисы, управляет Spotify через `control.sh`/`search_and_play.sh`, синхронизирует громкость и подсветку, а также уступает звук/подсветку Алисе.

Снаружи:

- **DeepSeek API** (`api.deepseek.com`) — основной LLM (`deepseek-flash`, V4.1 Flash 1214), идёт напрямую с Миди (исключён из VLESS через `NO_PROXY`); **AgentRouter** (`agentrouter.org`, `:18090`) оставлен как резервный вариант.
- **Parallel MCP** (`https://mcp.parallel.ai/mcp`) — инструменты `web_search` и `web_fetch` для LLM и для fallback-поиска Spotify; ходит через HTTP-прокси `192.168.1.237:11085`.
- **Spotify** — Connect-сессия Soloist и (опционально) Web API для поиска треков; при отсутствии ключей Web API поиск делает `spotify-search-helper` на `192.168.1.237:18091`.

## 2. Компоненты, порты и адреса

| Компонент | Где | Адрес/порт | Назначение |
| --- | --- | --- | --- |
| Quasar Bridge | колонка | `127.0.0.1:8443` | HTTP/WebSocket-прокси `/uni.ws`, `/healthz`, служебные endpoint'ы |
| Веб-панель QB | колонка | `127.0.0.1:2704` | диагностика/настройки; при `diagnostics.network_access=false` только loopback |
| Soloist control WS | колонка | `127.0.0.1:9090` | управление плеером (`soloist ctl`), команды/состояние |
| Quasar IPC `aliced` | колонка | `127.0.0.1:9875` | голосовые события/распознанный текст для `soloist-bridge` |
| Quasar IOHub | колонка | `127.0.0.1:9910` | `volume_set`, события `AppState`/медиа |
| Quasar StereoPair volume | колонка | `127.0.0.1:9921` | текущая громкость/состояние колонки |
| AgentRouter UA-прокси | хост `192.168.1.237` | `0.0.0.0:18090` | приём OpenAI-совместимых запросов, подмена `User-Agent`, проксирование на `agentrouter.org:443` |
| Spotify search helper | хост `192.168.1.237` | `0.0.0.0:18091` | `GET /spotify?q=...&type=...&explicit=...`, `GET /health`; fallback-поиск URI |
| `station-proxy` (sing-box) | ноутбук `192.168.1.237` | `0.0.0.0:11085` | выход в интернет для Parallel MCP (VLESS); ufw только для Миди |
| Яндекс UniProxy | интернет | `wss://uniproxy.alice.yandex.net/uni.ws:443` | ASR/TTS/облачные ответы Алисы |
| AgentRouter upstream | интернет | `agentrouter.org:443` | LLM-бэкенд |
| Parallel MCP | интернет | `https://mcp.parallel.ai/mcp` | `web_search`, `web_fetch` |

На колонке используются:

- `/data/opt/quasar-bridge/config.json` — основная конфигурация QB (без секретов);
- `/data/opt/quasar-bridge/runtime.env` — секреты и переопределения (`QUASAR_LLM_API_KEY`, прокси, `QUASAR_HOME_MCP_URL`); в репозитории только `runtime.env.example`;
- `/data/opt/soloist/` — бинарник Soloist, скрипты, `spotify_api.conf`/`config.env`, данные в `data/` и `data/requests/`;
- `/etc/asound.conf` — `dmix` с `ipc_key 1024`, `speakers`/`softvol`, `ultrasound`, `bluetooth`, `mics`, `loopback`, `!default`;
- `/etc/init.d/S96quasar-bridge` и `/etc/init.d/S99spotify-connect` — автозапуск через BusyBox init;
- `/system/vendor/quasar/quasar.cfg` — endpoint прошивки, который QB меняет на `ws://127.0.0.1:8443/uni.ws` (с резервной копией в `/data/opt/quasar-bridge/endpoint-backup.json`).

## 3. Голосовой поток: Алиса → Quasar → Bridge → маршрут → TTS

### 3.1. Вход и перехват

1. Пользователь говорит «Алиса, …». Штатный `maind`/`aliced` ловит wake-word, пишет микрофон и открывает WebSocket к endpoint'у из `quasar.cfg`.
2. После `control.sh apply` endpoint указывает на `ws://127.0.0.1:8443/uni.ws`, то есть на Quasar Bridge. QB принимает соединение (с проверкой `allowed_ips`), открывает upstream-соединение к `wss://uniproxy.alice.yandex.net/uni.ws` и работает как прозрачный прокси с локальной обработкой событий.
3. В режиме `hybrid` QB создаёт `bridge.Native`. Голосовой запрос (`VoiceInput`) отправляется в Яндекс с флагом `wait_client_approval`, чтобы облако сначала выполнило ASR и не начинало выполнение ответа до решения QB. Текст (`TextInput`) также проходит через Native (гейтинг текста выключен: `GateText=false`).
4. Пока идёт ASR/маршрутизация, QB может проигрывать локальный звук ожидания (`local_progress`: `enabled=true`, первый звук через 100 мс, повтор каждые 4000 мс). Для длинных ответов/ожиданий используется тот же TTS-канал Яндекса.
5. Если облако Алисы само начинает отвечать отказом, QB проверяет `routing.refusal` (`enabled=true`, списки `prefixes`/`contains_any`) и при отсутствии уже начавшегося аудио/директив может заменить отказ ответом LLM.

### 3.2. Маршрутизация

После получения распознанного текста `bridge.Engine.Decide` применяет правила из `config.json` в порядке следования; побеждает **первое совпавшее** правило. Текущая политика:

| # | Правило | Маршрут | Что ловит |
| --- | --- | --- | --- |
| 1 | `explicit_llm` | `llm` | «спроси у нейросети / свою модель / модель», «напиши код/программу», «реши задачу», «проанализируй», «сравни варианты», «объясни подробно» |
| 2 | `bridge_updates` | `llm` | «обнови квазар бридж», «обновление квазар бридж», «квазар бридж» |
| 3 | `speaker_playback` | `yandex` | стоп/пауза/продолжи/хватит/дальше/назад/следующий/предыдущий/возобнови/останови |
| 4 | `playback_commands` | `yandex` | включи/выключи/поставь/проиграй/запусти/сыграй/переключи |
| 5 | `spotify_control` | `yandex` | «спотифай/spotify», «что играет», «перемешай», «режим …», «без мата/с матом», «зажигай», «эквалайзер», «играй здесь», «дейлист», «любимые треки», «избранное», «волна», лайк, очередь, «зелёная/жёлтая подсветка» и т.п. |
| 6 | `news_search` | `llm` | «какие новости», «что случилось», «найди в интернете», «погугли» и т.п. |
| 7 | `volume_control` | `yandex` | громче/тише/громкость/прибавь/убавь звук |
| 8 | `yandex_services` | `yandex` | погода, таймер, будильник, напомни, время/дата, курсы валют, калькулятор/переводы, «что ты умеешь», «как тебя зовут» |
| — | `default_route` | `llm` | всё остальное |
| — | `classifier` | выключен | `enabled=false`, `on_error=yandex` |

Дополнительные источники маршрута в `Engine.Decide` (до правил): команды восстановления/диагностики Bridge, голосовое управление настройками (если включено), AirPlay, команды управления воспроизведением локального плеера QB, повтор/сброс диалога.

**Умный дом:** `home`-маршрут существует только при настроенном Home Assistant (`QUASAR_HOME_MCP_URL`). В текущей конфигурации переменная пуста, правило `home_devices` отсутствует, поэтому `Engine.Decide` принудительно меняет `home → yandex` с источником `home_disabled`. Команды вида «выключи …» попадают в `playback_commands` → `yandex`; остальные фразы про умный дом, не попавшие в правила, уйдут в LLM.

**Приветствия:** правило `greetings_and_short_asr` удалено. Раньше «привет» отправлялся в Яндекс, но облако возвращало звук без речи (`alice-iot-sounds-scenario.opus`, текст «Окей, поехали.») из-за локального IoT-сценария (`/data/quasar/data/iot_scenarios.lmdb`). Теперь «привет», «свет», «чай» и подобные короткие фразы идут по `default_route: llm`, и модель отвечает текстом.

### 3.3. Маршрут `yandex`

QB передаёт исходный запрос/`ContinueRequest` в Яндекс и проксирует ответ облака (TTS-аудио, директивы, карточки) колонке без изменений. ASR и TTS остаются яндексовскими; локальные правила лишь решают, кому отдать текст.

### 3.4. Маршрут `llm`

1. `Engine.Fallback` собирает сообщения: системный промпт `llm_system_prompt` + инструкции TTS + история диалога (`dialogue_context`: TTL 600 с, до 8 реплик, до 12000 символов) + текст пользователя. Если локальная история пуста или является суффиксом полной ленты, используется replay-лента `dialogue.Store.History`, куда попадают и ответы облака (`yandex`): поэтому уточнение после ответа Алисы сохраняет тему при переходе `yandex`→`llm`. Префиксы-обращения из `llm_strip_prefixes` удаляются только из исходящего запроса.
2. Вызывается `assistant.Agent` (так как `assistant_tools.enabled=true`). Агент делает запрос к LLM через `internal/llm` в формате `chat_completions`:
   - URL: `llm_base_url = https://api.deepseek.com/v1`;
   - модель: `deepseek-flash`;
   - заголовок `Authorization: Bearer $QUASAR_LLM_API_KEY` (ключ берётся из окружения `runtime.env`);
   - параметры: `temperature: 0`, `max_tokens: 4096` (переопределён через `llm_chat_parameters`, иначе код ставит 1024), `llm_chat_parameters: {"reasoning_effort":"minimal","max_tokens":4096}`, `parallel_tool_calls: false`.
3. Запрос идёт напрямую на **api.deepseek.com** (TLS с проверкой сертификата); `api.deepseek.com`/`.deepseek.com` исключены из VLESS-прокси через `NO_PROXY`. Резервный путь — `agentrouter-ua-proxy` (`:18090`), подменяющий `User-Agent` для `agentrouter.org`.
4. **Инструменты:** в `assistant_tools` включён только MCP-сервер `parallel` (`streamable_http`, `https://mcp.parallel.ai/mcp`, `allowed_tools: ["web_search","web_fetch"]`, `timeout_ms: 20000`, `max_result_chars: 4000`). Встроенные `web`, `history`, `time`, `play_sound`, `updates`, `configuration` в конфиге выключены. MCP-сессия создаётся на один ответ, discovery ограничен коротким `discovery_timeout_ms: 3000` (вызов инструмента — `timeout_ms: 20000`), ошибка MCP убирает только его инструменты. HTTP-запросы к MCP идут через `HTTPS_PROXY=http://192.168.1.237:11085`; `NO_PROXY` исключает localhost, LAN и домены Яндекса.
5. Агент может выполнить до 3 раундов и до 4 вызовов инструментов; одинаковые не-read-only вызовы в рамках одного ответа дедуплицируются. Ответ проходит проверку на служебную разметку (`ValidateAnswer`), Markdown/теги не должны попасть в озвучку.
6. **TTS:** QB формирует `AliceResponse` с текстом и отправляет в Яндекс `TtsGenerate` (`Lang: ru-RU`, `Format: audio/opus`). Полученный Opus-поток возвращается колонке; при `listen_after_reply: true` после ответа микрофон снова открывается для следующего вопроса (Native выставляет `ShouldListen`). Если ответ содержит только звуковые директивы (например, `play_sound`), озвучка подавляется.
7. Ответ и вопрос сохраняются в `dialogue_context` и (при `conversation_log.enabled=true`) в `runtime/conversations.jsonl` с ротацией (1 МБ × 3 бэкапа).

### 3.5. LED во время голосового запроса

Патч Quasar Bridge (`internal/ledring`) на время работы LLM и веб-инструментов напрямую управляет кольцом через `/sys/class/leds/cucumber:*:ring*`:

- `Complete`/начало ответа LLM → `Set("white")` (белый);
- вызов `web_search`/`web_fetch` → `Set("blue")` (синий), по завершении — обратно `Set("white")`;
- на время аренды Quasar Bridge пишет `/tmp/led.owner` (`quasar <unix_ms>`, TTL 1.5 с, heartbeat 400 мс). Soloist проверяет аренду в `led_foreign_owner()` и, пока она активна, не пишет в sysfs и не вызывает `led_all_off()`; после истечения TTL (например, при падении QB) сам возвращает себе кольцо;
- завершение/отмена/ошибка/TTL запроса, `discardStale`, конец воспроизведения (`OnSoundPlayerEndTime`/`OnPlayerEnd`) → `Release()`: яркость 0, возврат trigger `ledfb-ring` и удаление аренды, чтобы `maind`/Soloist снова могли рисовать; повторный `Release()` без аренды — no-op;
- при старте `ledring.Heal()` удаляет устаревшую аренду и проверяет, не остался ли trigger в `[none]`, восстанавливая `ledfb-ring`;
- Soloist раз в 2 с проверяет `led_foreign_owner()`/`led_trigger_is_none()`: если никто не рисует, аренды нет, а триггер остался в `[none]` после сбоя, вызывает `led_all_off()` и возвращает `ledfb-ring`.

## 4. Музыкальный поток Spotify

### 4.1. Голосовая команда и классификация Soloist

1. `soloist-bridge` (`soloist/src/soloist-bridge.c`) подключается к Quasar `127.0.0.1:9875`, слушает `VoiceState`/`VoiceRequest` и события кнопок. В отличие от QB, он работает на уровне локального IPC Quasar и перехватывает команды, когда активен режим `spotify` (или `remote` для пульта).
2. Распознанный финальный текст классифицируется: поиск/воспроизведение, пауза, следующий/предыдущий, громкость, shuffle/repeat, лайк, цензура, LED, переключение режимов. Для перехваченной Spotify-команды мост взводит окно подавления Алисы (`trigger_alice_suppression`, 3–5 с) и отправляет в Quasar отмену диалога/TTS; при новом `alice_state=1` (пробуждение) окно сбрасывается, чтобы не глушить следующий вызов (см. `soloist/docs/ALICE_DIALOG_LIFECYCLE.md`).
3. Команда уходит в контроллер `scripts/control.sh` (через `run_controller`), который сериализует действия через `flock` и файл поколений `data/requests/generation`. Это защищает от гонок: новая команда/поиск инвалидирует старый поиск, быстрые `next` выполняются по порядку.
4. Для поиска `control.sh search` вызывает `search_and_play.sh`:
   - очищает фразу от «алиса/включи/поставь/…», определяет тип (`track`/`artist`/`album`/`playlist`) и особые команды («любимые треки», «дейлист», «волна/радио», «с первого трека», очередь);
   - **если есть `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET`** в `spotify_api.conf`: получает Client Credentials token на `accounts.spotify.com`, ищет на `api.spotify.com/v1/search` (с учётом `SPOTIFY_MARKET`, цензуры и `spotify-search.awk`), соблюдает cooldown при 429;
   - **если ключей нет**: вызывает `fallback_catalog()` — `GET http://192.168.1.237:18091/spotify?q=...&type=...&explicit=...`; helper через Parallel MCP (`web_search` с запросами `site:open.spotify.com ...`) находит ссылку `open.spotify.com/{track,artist,album,playlist}/<id>`, выбирает кандидата по совпадению токенов/`difflib` и возвращает `spotify:<type>:<id>` (кэш 600 с);
   - найденный URI передаётся в `request_play_context` → `soloist ctl play/activate`; при ошибке воспроизведение не меняется и зажигается LED-ошибка.

### 4.2. Воспроизведение и звук

1. `bin/soloist` поддерживает Spotify Connect-сессию (проприетарный движок) и принимает URI через локальный CLI/WebSocket `127.0.0.1:9090`. Приложение Spotify на телефоне/ПК видит колонку как устройство `Yandex Station Midi`.
2. Звук Soloist выводится через `apulse` (эмуляция PulseAudio поверх ALSA) в `APULSE_PLAYBACK_DEVICE=plug:default` (для `cucumber`; для `plum` — отдельный `soloist48`). `ALSA_PLUGIN_DIR` указывает на встроенный `lib64/alsa-lib` (libasound 1.2.14), `LD_LIBRARY_PATH` — на `lib64`.
3. Цепочка `/etc/asound.conf`:

   ```text
   pcm.!default (asym)
     playback → pcm.speakers (softvol, Master Playback Volume)
       → plug (rate_converter speexrate_medium, route_policy duplicate)
         → pcm.mixer (dmix, ipc_key 1024, slave hw:0,0, 4 канала, 96000 Гц)
           → hw:0,0 → колонка
   ```

   Захват по умолчанию идёт с `pcm.loopback` (`hw:0,2`).
4. **Ducking:** в Soloist загружается `LD_PRELOAD=lib64/libsoloist_duck.so`. Он перехватывает `snd_pcm_writei`/`hw_params` у apulse и плавно приглушает PCM до 20% (attack 80 мс, release 300 мс), когда `soloist-bridge` выставляет флаг в разделяемой памяти `/tmp/soloist_duck` (`magic=SDUK`, `active`, `until_ms` с fail-safe 60 с) на время слушания/ответа Алисы. Дополнительно мост создаёт `/tmp/soloist.yield`, чтобы отпустить ALSA перед TTS Алисы; при завершении TTS/по таймауту (4 с hold, 30 с fail-safe) маркер снимается.
5. **Громкость:** `soloist-bridge` читает состояние громкости Quasar с `127.0.0.1:9921`, отправляет `volume_set` (без LED) в IOHub `9910`, синхронизирует значение с Soloist WebSocket (`set_volume`) и слушает изменения из Soloist. Если `volume_set` не подтверждён, используется fallback `amixer` (`control.sh volume`). Синхронизация в Spotify выполняется только когда колонка — активное Connect-устройство, чтобы пробуждение Алисы на другой колонке не меняло громкость чужой сессии.
6. **Auto-next/auto-repeat:** мост отслеживает позицию/длительность трека и при зависании в конце (особенность apulse/underflow) отправляет `control.sh auto-next`/`auto-repeat` с проверкой URI и поколения.

## 5. Яндекс Музыка и переключение режимов

### 5.1. Режимы Soloist

Состояние режима хранится в `data/requests/mode` (и `mode_state`), команды — `soloist mode [spotify|yandex|remote|status]` или голосом:

| Режим | Поведение | Подсветка |
| --- | --- | --- |
| `spotify` | Голосовой перехват и кнопки управляют Spotify на колонке; поиск идёт на колонке | зелёная (`g_led_color_mode=4`) |
| `yandex` | Перехват и кнопки отключены, всё уходит Алисе/Яндекс Музыке; активный Spotify деактивируется (`deactivate`) | жёлтая (`=7`) |
| `remote` («Пульт») | Команды `next/prev/pause/shuffle/repeat` и поиск управляют активным устройством Spotify (ПК/телефон) без захвата сессии на колонку | голубая (`=2`) |

При переключении на `yandex` мост ставит Spotify на паузу/deactivate и выставляет жёлтый цвет; при возврате в `spotify` вызывает `heal_audio_for_spotify()`, ставит зелёный и при наличии текущего трека активирует сессию. Явная фраза со словом «спотифай/spotify» в режиме `yandex` автоматически переключает режим на `spotify` и вырезает это слово из запроса.

### 5.2. Автоматический handoff на Яндекс Музыку

`quasar-ipc.h` разбирает `AppState`/`VoiceState` Quasar. Если штатный медиаплеер Quasar начинает воспроизведение (`quasar_media_state == 2` — Яндекс Музыка, радио, Bluetooth), мост помечает `yandex_music_active=1`, ставит Spotify на паузу/deactivate, снимает LED-анимацию Spotify и переключает цвет на жёлтый. В течение 5 секунд после явного handoff события Spotify не перебивают Яндекс; затем при возврате активности Spotify (в режимах `spotify`/`remote`) мост снова включает Spotify, вызывает `heal-audio` и зелёный цвет. В режиме `yandex` активный Spotify периодически деактивируется (не чаще раза в 3 с), чтобы колонка оставалась в Яндекс Музыке.

### 5.3. Диалог и команды

Патч QB сохраняет контекст диалога для команд воспроизведения, уходящих в `yandex` (`playback.Command(text) != ""`), чтобы голосовые «дальше/пауза» не сбрасывали историю LLM. Soloist при перехвате команд сам подавляет облачный ответ Алисы; при бытовых вопросах (погода, таймер) мост не вмешивается и Алиса отвечает штатно.

## 6. LED lease: Quasar Bridge, Soloist и `maind`

Кольцо Станции Миди — 24 RGB-зоны `cucumber:{red,green,blue}:ring0..23` в `/sys/class/leds`. Запись яркости напрямую **отсоединяет kernel-trigger** `ledfb-ring`, через который `maind` рисует штатные анимации Алисы. Поэтому все участники обязаны возвращать trigger, когда перестают владеть кольцом.

### 6.1. Quasar Bridge (`internal/ledring`)

- `Set(color)` переводит trigger в `none` и пишет RGB (white/blue/…).
- `Release()` гасит все каналы и пишет `ledfb-ring` во все trigger-файлы.
- Вызывается на завершение/отмену/ошибку запроса LLM, конец воспроизведения, истечение 90-секундного TTL, `discardStale`; `Heal()` на старте восстанавливает trigger, если он остался `[none]`.
- Это короткий «lease» только на время работы LLM/инструментов; при обычном ответе Яндекса QB кольцо не трогает.

### 6.2. Soloist (`led-subsystem.h` + `quasar-ipc.h`)

- Soloist рисует эквалайзер/цветомузыку и анимации событий (play/next/prev/search/error) через sysfs.
- **Yield Алисе:** `alice_owns_leds(now)` истинно, когда `VoiceState` в состоянии `1/2/3/5` (слушание/обработка/речь/…), идёт ducking, активен TTS-hold (до 4 с) или окно после изменения громкости (3 с). В это время Soloist не пишет в LED, а на `cucumber`/`plum` вызывает `led_all_off()`, который гасит кольцо и возвращает trigger `ledfb-ring`, чтобы `maind` мог показать анимацию Алисы.
- Когда Алиса отпускает кольцо и играет музыка, Soloist снова забирает его (trigger снимается первой записью яркости) и рисует эквалайзер.
- **Цвет по источнику:** если активен Яндекс Музыка (`yandex_music_active || voice_mode == yandex`) и `quasar_media_state == 2` — жёлтый (`7`); если играет Spotify на этой колонке — зелёный (`4`); в режиме пульта — голубой (`2`). При неактивном воспроизведении или выключенном визуализаторе кольцо гасится и trigger возвращается.
- `soloist led yellow` / `LED_VISUALIZER=yellow` добавлены патчем 0002/0003; `led_state`, `led`, `led_fx_state` хранятся в `data/requests/`.

### 6.3. Потенциальные конфликты

- Если процесс упадёт между `Set` и `Release`, trigger останется `none` — `ledring.Heal()` (QB) и логика `led_all_off()` при yield/выключении (Soloist) возвращают `ledfb-ring`; помогает и `soloist led off`/перезапуск.
- Одновременная запись в sysfs из QB и Soloist возможна только в коротком окне; приоритет у Алисы (Soloist уступает по `alice_owns_leds`, QB освобождает по завершении запроса). После любого из них trigger должен вернуться в `ledfb-ring`.

## 7. Конфликт dmix и `heal-audio`

### 7.1. Причина

На Станции Миди системный `maind --mediad` использует системную `libasound 1.2.10`, а Soloist несёт встроенную `libasound 1.2.14` в `lib64/`. Обе открывают `pcm.mixer` (`dmix`, `ipc_key 1024`) — общую SysV-память с ключом `1024` (`SYSV00000400` в `/proc/<pid>/maps`, строка `1024` в `/proc/sysvipc/shm`). После воспроизведения Яндекс Музыки `mediad` может удерживать сегмент dmix; Soloist не может к нему подключиться, при этом Spotify-сессия формально «играет», но звука нет.

### 7.2. Механизм `heal-audio`

Патчи 0001 и 0004:

- `soloist-bridge` вызывает `heal_audio_for_spotify()` (не чаще раза в 3 с) при переключении в Spotify, старте поиска/воспроизведения, возврате с Яндекс Музыки и т.п. Это `control.sh heal-audio`.
- `control.sh heal-audio`:
  1. проверяет, подключён ли уже какой-либо процесс `soloist` к dmix: ищет `SYSV00000400` в `/proc/<pid>/maps`; если да — выходит;
  2. иначе проверяет наличие сегмента `1024` в `/proc/sysvipc/shm`;
  3. если сегмент занят, находит процессы `maind --mediad` и отправляет им `SIGTERM` (не `-9`);
  4. `quasar_launcher2` автоматически перезапускает `maind`, освобождая dmix для Soloist.
- Ручной вариант: `sh /data/opt/soloist/scripts/control.sh heal-audio` или `kill -TERM <pid maind --mediad>` (см. troubleshooting).

### 7.3. Почему это безопасно

- Убивается только `maind --mediad`, только если Soloist ещё не подключён к dmix и сегмент `1024` реально существует; `quasar_launcher2` поднимает процесс обратно.
- `heal-audio` не вызывается в цикле (rate-limit 3 с в мосте) и не трогает `maind` при работающем Spotify.
- Для TTS Алисы Soloist, наоборот, уступает ALSA: `send_alice_tts` ждёт исчезновения shm `1024` (до 400 мс), чтобы Алиса могла открыть dmix.

## 8. Сеть, прокси и внешние зависимости

### 8.1. Quasar Bridge и LLM

- `runtime.env` (на устройстве) задаёт:
  - `QUASAR_LLM_API_KEY` — ключ DeepSeek API (в репозитории плейсхолдер);
  - `HTTPS_PROXY`/`HTTP_PROXY = http://192.168.1.237:11085` — для исходящих запросов QB (включая MCP);
  - `NO_PROXY` — `127.0.0.1`, `localhost`, `192.168.1.0/24`, `192.168.1.139`, `192.168.1.237`, домены Яндекса и `uniproxy*.alice.yandex.net`, чтобы ASR/TTS и LAN-сервисы шли напрямую.
- `llm_base_url` указывает на `https://api.deepseek.com/v1`; домен в `NO_PROXY`, поэтому запрос к LLM идёт напрямую, а не через VLESS.
- MCP-клиент QB использует стандартный `http.Transport` (учитывает `HTTPS_PROXY`) и запрещает cross-origin редиректы; MCP-эндпоинт `mcp.parallel.ai` доступен только через прокси.
- Если прокси недоступен: MCP discovery падает, инструменты `web_search`/`web_fetch` исчезают, LLM отвечает без веб-поиска; прямые запросы к DeepSeek при этом не зависят от VLESS-прокси.

### 8.2. Spotify и fallback-поиск

- `spotify-search-helper` (`192.168.1.237:18091`) — HTTP-сервер на Python; `PARALLEL_MCP_PROXY` по умолчанию `http://192.168.1.237:11085`, `PARALLEL_MCP_URL=https://mcp.parallel.ai/mcp`, таймаут 20 с. Он вызывает MCP `web_search` JSON-RPC-запросом, разбирает SSE-ответ, извлекает ссылки `open.spotify.com/...`, кэширует результат на 600 с. Слушает `0.0.0.0:18091`, доступ должен быть ограничен firewall'ом (только Станция).
- `search_and_play.sh` при отсутствии ключей Web API обращается к `http://192.168.1.237:18091/spotify` жёстко зашитым адресом; при наличии ключей использует `api.spotify.com`/`accounts.spotify.com` напрямую или через `SPOTIFY_API_PROXY`/`spotify-network.sh`.
- **SNI-прокси Spotify (`soloist network`):** `spotify-network.sh` в режиме `auto` проверяет доступность `api.spotify.com`, `accounts.spotify.com`, `spclient.wg.spotify.com`, при необходимости обновляет только свой блок из 4 доменов в `/etc/hosts` (кандидаты IP) и откатывается, если прокси/кандидаты недоступны. Это не меняет системный DNS.

### 8.3. AgentRouter UA-прокси

`agentrouter-ua-proxy.py` слушает `0.0.0.0:18090`, поддерживает GET/POST/PUT/DELETE, удаляет `Host`/`Connection`/`Accept-Encoding`/`Transfer-Encoding`/`Content-Length`, принудительно ставит `User-Agent: opencode/2.3.2`, ходит HTTPS на `agentrouter.org:443` с проверкой сертификата, таймаут 120 с. При ошибке upstream возвращает `502`.

## 9. Состояние, надёжность и наблюдаемость

- **Quasar Bridge:** `service.log` (stdout/stderr, JSON-логи), `watchdog.log` (супервизор), `runtime/conversations.jsonl` (если включён), health `GET /healthz` (режим, счётчики кадров, revision правил, статус MCP/Home Assistant, подписки), веб-панель `:2704`. Перезагрузка только маршрутизации по `SIGHUP` без перезапуска; смена остальных настроек требует рестарта. `control.sh` проверяет PID по `readlink /proc/<pid>/exe`, health и блокировку `/tmp/quasar-bridge-service.lock`; `start` запускает `watchdog.sh`, `stop` останавливает его, `start` при живом, но нездоровом процессе перезапускает Bridge. Watchdog подрезает `service.log`/`watchdog.log` на месте и раз в сутки запускает `backup.sh --if-due` (`/data/opt/backups/`, 5 копий, права `700`/`600`).
- **Soloist:** `soloist` (PID `data/soloist.pid`), `soloist-bridge` (`data/bridge.pid`), `soloist-ram-guard.sh` (активация, zram, чистка кэша, подрезка `/tmp/soloist*.log` раз в 30 с, сетевой чек раз в час), `data/requests/` (generation, locks, token, cooldown, mode, led, tts, track, selection, control.log). `start.sh` выставляет `umask 077`, `stop.sh` аккуратно проверяет PID/`comm`/`exe` и возвращает `ledfb-ring` при остановке, чтобы не убить чужой процесс и не оставить кольцо отключённым.
- **Fallback-helper:** `/health` → `ok`, логи в stderr (systemd journal), кэш в памяти процесса.
- **Мониторинг:** на колонке `wget http://127.0.0.1:8443/healthz`, `soloist status`, `soloist doctor --offline`, `tail /tmp/soloist*.log`, `sh /data/opt/quasar-bridge/app/control.sh logs`; на хосте `systemctl status agentrouter-ua-proxy spotify-search-helper`, `journalctl -u ...`.

## 10. Границы доверия

- Quasar Bridge слушает loopback и проверяет `allowed_ips`; панель диагностики по умолчанию только loopback.
- Секреты не попадают в `config.json` и репозиторий: ключ LLM — в `runtime.env` (`chmod 600`), ключи Spotify — в `spotify_api.conf`, ключ Soloist — в `config.env`/`start.sh`, OAuth ChatGPT — в `chatgpt-auth.json`.
- MCP-инструменты получают только разрешённые `allowed_tools`; MCP-сессии изолированы на ответ, результаты инструментов считаются недоверенными данными; после `search_history` сетевые инструменты блокируются.
- `spotify-search-helper` и `agentrouter-ua-proxy` слушают `0.0.0.0` — их сетевую доступность нужно ограничивать на уровне firewall/маршрутизации.
