# station-midi

Набор конфигурации, патчей и вспомогательных сервисов для **Яндекс Станции Миди (`cucumber`, aarch64)**, превращающий колонку в связку:

- **Quasar Bridge** — перехват голосовых запросов Алисы и маршрутизация между Яндексом и собственной LLM;
- **LLM через DeepSeek API** — OpenAI-совместимый Chat Completions (`deepseek-flash`, V4.1 Flash 1214) с веб-поиском и чтением страниц через **Parallel MCP** (`web_search`, `web_fetch`);
- **Soloist Spotify Connect** — воспроизведение Spotify прямо на колонке с голосовым управлением через Алису и подсветкой кольца;
- **Яндекс Музыка** — штатное воспроизведение колонки с переключением режимов и отдельной подсветкой;
- **Spotify без Web API ключей** — резервный поиск треков через локальный helper на базе Parallel MCP.

Проект не содержит секретов: реальные ключи, токены и OAuth-файлы создаются только на устройстве/хосте и в репозиторий не входят.

## Возможности

- **Голосовые режимы Soloist:** `spotify` (поиск и управление на колонке), `yandex` (всё уходит Алисе и Яндекс Музыке), `remote` / «Пульт» (управление активным устройством Spotify — ПК/телефоном). Переключение голосом («режим спотифай», «режим яндекс», «режим пульта») или командой `soloist mode`.
- **Подсветка по источнику:** зелёная — Spotify, жёлтая — Яндекс Музыка, голубая — режим пульта; при работе LLM кольцо белое, при вызове веб-инструментов — синее.
- **Авто-лечение звука (`heal-audio`):** обход конфликта dmix между системным `libasound 1.2.10` (`maind --mediad`) и встроенным `libasound 1.2.14` Soloist на Станции Миди. При переключении на Spotify/поиске bridge сам освобождает dmix key `1024`.
- **Fallback-поиск Spotify:** если `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET` не заданы, `search_and_play.sh` обращается к `spotify-search-helper` (`:18091`), который ищет ссылку Spotify через Parallel MCP и возвращает `spotify:` URI.
- **LLM с инструментами:** системный промпт, контекст диалога (до 8 реплик, TTL 600 с), журнал диалогов, локальный звук ожидания ответа, MCP-сервер `parallel` с `web_search` и `web_fetch`.
- **Умный дом отключён:** `QUASAR_HOME_MCP_URL` пуст, правило `home_devices` не подключено; маршрут `home` без Home Assistant принудительно уходит в Яндекс.
- **Резервный AgentRouter-прокси:** локальный `agentrouter-ua-proxy` (`:18090`) оставлен как запасной вариант; основной LLM сейчас идёт напрямую в `api.deepseek.com` (домены исключены из VLESS-прокси через `NO_PROXY`).
- **Сеть и прокси:** всё на ноутбуке `192.168.1.237` (24/7): `agentrouter-ua-proxy :18090` (резерв), `spotify-search-helper :18091`, `station-proxy :11085` (VLESS/sing-box для Parallel MCP); комп `192.168.1.147` не используется. Локальные, яндексовские адреса и `api.deepseek.com` исключены через `NO_PROXY`.
- **Приветствия и короткие фразы:** «привет», «свет», «чай» и т.п. идут в LLM (правило `greetings_and_short_asr` удалено: при отправке «привет» в Яндекс облако возвращало звук без речи из-за локального IoT-сценария).
- **Безопасные обновления и откат:** Quasar Bridge умеет сохранять/восстанавливать endpoint прошивки (`control.sh apply|rollback`), Soloist — отключаться и откатываться к `upstream-original` + патчам.

## Схема работы

```text
                         Голос: «Алиса, ...»
                                  │
                                  ▼
                    ┌──────────────────────────┐
                    │  Колонка (Quasar/maind)  │
                    │  ASR и TTS — в Яндексе   │
                    └────────────┬─────────────┘
                                 │ ws://127.0.0.1:8443/uni.ws
                                 ▼
                    ┌──────────────────────────┐
                    │      Quasar Bridge       │
                    │  (Go, hybrid, :8443)     │
                    └───────┬──────────┬───────┘
             route=yandex   │          │   route=llm
                 ┌──────────┘          └─────────────┐
                 ▼                                   ▼
     ┌──────────────────────┐            ┌────────────────────────┐
     │ Яндекс (uniproxy)    │            │ LLM (chat_completions) │
     │ ответ и TTS как есть │            │ https://api.deepseek.  │
     └──────────────────────┘            │        .com/v1         │
                                         └───────────┬────────────┘
                                                     │ HTTPS напрямую
                                                     ▼
                                         ┌────────────────────────┐
                                         │ DeepSeek API           │
                                         │ deepseek-flash (1214)  │
                                         └───────────┬────────────┘
                                                     │ tool calls
                                                     ▼
                                         ┌────────────────────────┐
                                         │ Parallel MCP           │
                                         │ web_search / web_fetch │
                                         │ через 192.168.1.237:   │
                                         │        11085           │
                                         └────────────────────────┘
                                                     │
                     ответ LLM → TtsGenerate в Яндекс → Opus → колонка

Музыка Spotify:
  Алиса/кнопки → soloist-bridge → control.sh/search_and_play.sh
     ├─ есть Spotify Web API ключи → api.spotify.com
     └─ ключей нет → spotify-search-helper :18091 → Parallel MCP
  → Soloist (Spotify Connect, apulse) → ALSA default → dmix (ipc_key 1024)
  → hw:0,0 → колонка

Музыка Яндекс:
  Алиса → штатный плеер Quasar → dmix → колонка
  (Soloist ставится на паузу / deactivate, подсветка жёлтая)
```

Подробные потоки данных, порты, переключение режимов, LED lease и конфликт dmix — в [docs/architecture.md](docs/architecture.md).

## Структура репозитория

```text
station-midi/
├── README.md                    # этот файл
├── docs/
│   ├── architecture.md          # архитектура и потоки данных
│   ├── troubleshooting.md       # типичные проблемы и решения
│   ├── quasar-bridge.md         # компонентная документация QB (ведётся отдельно)
│   ├── soloist.md               # компонентная документация Soloist (ведётся отдельно)
│   ├── services.md              # хостовые сервисы (ведётся отдельно)
│   └── installation.md          # установка и развёртывание (ведётся отдельно)
├── quasar-bridge/               # исходники и патчи Quasar Bridge
│   ├── cmd/, internal/          # Go-код (Native-прокси, маршрутизация, LLM, MCP)
│   ├── patches/quasar-bridge.patch  # локальный патч: ledring, LED-подсветка, диалог
│   ├── packaging/speaker/       # упаковка и control.sh/start.sh для колонки
│   ├── scripts/                 # сборка пакетов, systemd-юниты, утилиты
│   └── docs/                    # upstream-документация и validation.md
├── soloist/                     # Soloist Station Lite 1.6.2 + локальные патчи
│   ├── patches/                 # 0001..0005: режимы, LED, heal-audio, fallback
│   ├── src/                     # soloist-bridge.c, led-subsystem.h, quasar-ipc.h и др.
│   ├── scripts/                 # control.sh, search_and_play.sh, soloist-cli, ...
│   ├── upstream-original/       # исходные версии файлов до патчей
│   ├── tests/                   # host-тесты shell/Python
│   └── docs/                    # VOICE_REQUESTS.md, ALICE_DIALOG_LIFECYCLE.md
├── device/                      # файлы, раскладываемые на колонку
│   ├── data/opt/quasar-bridge/  # config.json, runtime.env.example
│   ├── data/opt/soloist/        # start.sh, stop.sh, bin/soloist-cli, scripts/
│   └── etc/                     # asound.conf, init.d/S96quasar-bridge, S99spotify-connect
├── services/                    # сервисы на хосте 192.168.1.237
│   ├── agentrouter-ua-proxy/    # Python-прокси :18090 + systemd unit
│   ├── spotify-search-helper/   # Python-helper :18091 + systemd unit
│   └── station-proxy/           # sing-box VLESS/HTTP-прокси :11085 + systemd unit
├── configs/                     # зарезервировано (пусто)
└── scripts/                     # зарезервировано (пусто)
```

## Быстрый старт

Подробная пошаговая установка — в [docs/installation.md](docs/installation.md); ниже — минимальный порядок.

### 1. Хостовые сервисы (192.168.1.237)

Нужны Python 3, systemd, sing-box и VLESS-конфиг для `station-proxy` на ноутбуке `192.168.1.237:11085`.

```sh
# разместить скрипты в путях из unit-файлов (или поправить пути в unit)
install -Dm755 services/agentrouter-ua-proxy/agentrouter-ua-proxy.py /home/vladd/.local/bin/agentrouter-ua-proxy.py
install -Dm755 services/spotify-search-helper/spotify-search-helper.py /home/vladd/.local/bin/spotify-search-helper.py
# station-proxy: положить бинарник sing-box в ~/.local/bin/sing-box, а config.json
# (по образцу services/station-proxy/config.example.json) — в ~/.config/station-proxy/

sudo cp services/agentrouter-ua-proxy/agentrouter-ua-proxy.service /etc/systemd/system/
sudo cp services/spotify-search-helper/spotify-search-helper.service /etc/systemd/system/
sudo cp services/station-proxy/station-proxy.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now agentrouter-ua-proxy spotify-search-helper station-proxy

curl -fsS http://192.168.1.237:18091/health   # ожидается: ok
```

`agentrouter-ua-proxy` слушает `0.0.0.0:18090` и ходит на `agentrouter.org:443`. `spotify-search-helper` слушает `0.0.0.0:18091`, наружу его стоит закрыть firewall/ufw (доступ только со Станции).

### 2. Файлы на колонке

```sh
# пример; точные команды и проверки — в docs/installation.md
adb push device/data/opt/quasar-bridge /data/opt/
adb push device/data/opt/soloist /data/opt/
adb push device/etc/asound.conf /etc/asound.conf
adb push device/etc/init.d/S96quasar-bridge /etc/init.d/
adb push device/etc/init.d/S99spotify-connect /etc/init.d/
adb shell "chmod +x /etc/init.d/S96quasar-bridge /etc/init.d/S99spotify-connect /data/opt/soloist/start.sh /data/opt/soloist/stop.sh"
```

Секреты создаются на устройстве:

```sh
# /data/opt/quasar-bridge/runtime.env — по образцу runtime.env.example
#   QUASAR_LLM_API_KEY="<ваш ключ DeepSeek>"
#   QUASAR_HOME_MCP_URL=""
#   HTTPS_PROXY="http://192.168.1.237:11085"
#   HTTP_PROXY="http://192.168.1.237:11085"
#   NO_PROXY="127.0.0.1,localhost,192.168.1.0/24,192.168.1.139,192.168.1.237,.yandex.net,.yandex.ru,.yandex.com,yandex.net,yandex.ru,yandex.com,uniproxy.alice.yandex.net,uniproxy-quic.alice.yandex.net"
chmod 600 /data/opt/quasar-bridge/runtime.env

# Ключ Soloist: в /data/opt/soloist/start.sh заменить spak_your_api_key_here
# либо настроить через soloist setup / config.env (см. docs/soloist.md)
```

Перезапуск служб на колонке:

```sh
sh /etc/init.d/S96quasar-bridge restart
sh /etc/init.d/S99spotify-connect restart
```

Проверка:

```sh
wget -qO- http://127.0.0.1:8443/healthz        # Quasar Bridge
soloist status                                  # Soloist + bridge
curl -fsS http://192.168.1.237:18091/health     # fallback-поиск (с колонки)
```

Endpoint прошивки колонки на `ws://127.0.0.1:8443/uni.ws` применяется через `control.sh apply` (с резервной копией и последующим `rollback`), подробности — в [docs/quasar-bridge.md](docs/quasar-bridge.md).

## Безопасность

- **В репозитории нет реальных секретов.** Проверено поиском по `sk-`, `spak_`, `Bearer`, `SPOTIFY_CLIENT_SECRET`, `API_KEY`:
  - `device/data/opt/quasar-bridge/runtime.env.example` — плейсхолдер `QUASAR_LLM_API_KEY="sk-your-deepseek-key"`;
  - `device/data/opt/soloist/start.sh` — плейсхолдер `API_KEY="${SPOTIFY_API_KEY:-spak_your_api_key_here}"`;
  - `soloist/config.env.example` — `API_KEY=""`;
  - `soloist/spotify_api.conf.example` — пустые `SPOTIFY_CLIENT_ID=""`, `SPOTIFY_CLIENT_SECRET=""`;
  - значения вида `spak_test...`, `spak_oldkey` встречаются только в `soloist/tests/` как тестовые фикстуры.
- `device/data/opt/quasar-bridge/config.json` не содержит ключей и токенов; файл хранится с правами `600`.
- **Реальные секреты должны жить только на устройстве/хосте:** `runtime.env`, `spotify_api.conf`, `config.env`, `chatgpt-auth.json`, `endpoint-backup.json`, OAuth-токены и журналы диалогов. Не коммитьте их; права `600`/`umask 077` уже выставляются скриптами.
- **Quasar Bridge** слушает `127.0.0.1:8443` с `allowed_ips: ["127.0.0.1", "::1"]`. Веб-панель диагностики — `127.0.0.1:2704` (`network_access: false`); открывайте её через SSH-туннель, а не наружу.
- **Хостовые сервисы** слушают `0.0.0.0:18090` и `0.0.0.0:18091`; ограничьте доступ firewall/ufw (особенно `spotify-search-helper` — только со Станции).
- **Прокси** `192.168.1.237:11085` используется для Parallel MCP и LLM; локальные адреса и Яндекс исключены через `NO_PROXY`, чтобы не ломать ASR/TTS и обращения к LAN.
- **Логи** Quasar Bridge не пишут payload'ы и ключи; `soloist doctor` маскирует секреты. Всё равно не публикуйте сырые логи без просмотра.

## Требования

- **Колонка:** Яндекс Станция Миди (`cucumber`), Linux aarch64, root/ADB, BusyBox sh, `curl`, `flock`, `amixer`; для Soloist — Spotify Premium и ключ Soloist API.
- **Хост сервисов:** Linux с systemd и Python 3 (пути в unit-файлах сейчас указывают на пользователя `vladd` и `/home/vladd/.local/bin`).
- **LLM:** ключ DeepSeek API для `deepseek-flash` (OpenAI-совместимый Chat Completions, `https://api.deepseek.com/v1`).
- **Сеть:** доступ хоста к `api.deepseek.com:443`, `agentrouter.org:443` (резерв) и `mcp.parallel.ai:443` (через прокси `192.168.1.237:11085`), доступ колонки к хосту `192.168.1.237:18090` и `:18091`, к Яндексу и Spotify.
- **Spotify:** для голосового поиска — либо `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET` в `spotify_api.conf`, либо работающий `spotify-search-helper` на `:18091`.
- **Опционально:** Home Assistant MCP (`QUASAR_HOME_MCP_URL`) — сейчас отключён.

## Статус и проверки

- Конфигурация Quasar Bridge: `hybrid`, маршруты `yandex`/`llm`, классификатор выключен, `default_route: llm`, MCP `parallel` с `web_search`/`web_fetch`, Home Assistant отключён, AirPlay включён (`"disabled": false`).
- Патчи Soloist применены в `soloist/src/` и `soloist/scripts/` (5 патчей, исходники для сравнения — в `soloist/upstream-original/`); копии ключевых скриптов для устройства — в `device/data/opt/soloist/`.
- Патч Quasar Bridge — `quasar-bridge/patches/quasar-bridge.patch` (пакет `internal/ledring`, белая/синяя подсветка LLM/веб-инструментов, сохранение диалога для команд воспроизведения, прослушивание после ответа LLM).
- Проверки на хосте (без устройства):
  ```sh
  # Quasar Bridge
  cd quasar-bridge && go test ./... && go vet ./...
  # Soloist
  cd soloist && sh tests/test_requests.sh && python3 tests/test_voice.py && python3 tests/test_review.py
  ```
  Часть тестов Soloist требует `python3` и компилятор C/zig для host-сборки парсеров; на самой колонке доступны `soloist doctor --offline` и `soloist status`.
- В `quasar-bridge/docs/validation.md` зафиксированы результаты upstream-проверок v0.8.0 (включая микрофонные прогоны на Станции 2); для текущей сборки Станции Миди физическую приёмку звука, подсветки и голосовых команд стоит повторять после изменений.
- Репозиторий не содержит собранных бинарников Quasar Bridge и Soloist — они собираются/берутся из релизов и раскладываются на устройство отдельно.

## Документация

- [docs/architecture.md](docs/architecture.md) — подробная архитектура, потоки голоса и музыки, режимы, LED lease, dmix/heal-audio, порты и прокси.
- [docs/troubleshooting.md](docs/troubleshooting.md) — типичные проблемы: нет звука Spotify, ошибки ASR, умный дом, 401 AgentRouter, MCP, fallback-поиск, ELF warning, логи/статусы/откат.
- [docs/quasar-bridge.md](docs/quasar-bridge.md), [docs/soloist.md](docs/soloist.md), [docs/services.md](docs/services.md), [docs/installation.md](docs/installation.md) — компонентная документация (поддерживается параллельно).
