# Сервисы и сетевая схема стенда `station-midi`

Документ описывает сервисы, которые работают на ноутбуке и на Яндекс Станции Миди,
их порты, переменные окружения, systemd-юниты, ALSA-конфигурацию и init-скрипты.
Реальные ключи и токены в репозиторий не входят: в примерах используются только
плейсхолдеры.

## 1. Общая схема

| Компонент | Где работает | Адрес / порт | Назначение |
| --- | --- | --- | --- |
| `agentrouter-ua-proxy` | ноутбук `192.168.1.237` | `0.0.0.0:18090` | HTTP-прокси к `agentrouter.org` с принудительным `User-Agent` |
| `spotify-search-helper` | ноутбук `192.168.1.237` | `0.0.0.0:18091` | Поиск Spotify URI через Parallel MCP (fallback для Soloist) |
| `station-proxy` (sing-box) | ноутбук `192.168.1.237` | `0.0.0.0:11085` | VLESS/HTTP-прокси для Parallel MCP; ufw только для Миди |
| SSH на Миди | Станция Миди `192.168.1.139` | `192.168.1.139:2222` | root-доступ к колонке |
| Quasar Bridge | Миди | `127.0.0.1:8443` | Голосовой мост Алиса ↔ LLM/Яндекс |
| Soloist | Миди | `127.0.0.1:9090` (ctl) | Spotify Connect + голосовой поиск/управление |

Потоки данных:

1. **Quasar Bridge на Миди → LLM.** В `/data/opt/quasar-bridge/config.json`
   и `runtime.env` указан `llm_base_url = https://api.deepseek.com/v1` (модель
   `deepseek-flash`, ключ в `runtime.env`). Домен в `NO_PROXY`, поэтому запрос
   идёт напрямую с Миди. `agentrouter-ua-proxy` (`:18090`) оставлен как резервный
   прокси к `agentrouter.org` с подменой `User-Agent`.
   `NO_PROXY` в `runtime.env` содержит `192.168.1.0/24` и адреса Миди/ноутбука,
   поэтому запрос к ноутбуку не уходит в VPN-прокси.
2. **Parallel MCP из Quasar Bridge.** MCP-сервер `parallel`
   (`https://mcp.parallel.ai/mcp`) не входит в `NO_PROXY`, поэтому запросы
   к нему с Миди идут через `HTTP_PROXY`/`HTTPS_PROXY = http://192.168.1.237:11085`.
   Яндекс-домены и `uniproxy*.alice.yandex.net` в `NO_PROXY` идут напрямую.
3. **Soloist fallback-поиск → helper.** Если в `/data/opt/soloist/spotify_api.conf`
   нет `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET`, пропатченный
   `scripts/search_and_play.sh` обращается к
   `http://192.168.1.237:18091/spotify?q=...&type=...&explicit=...`.
   Helper, в свою очередь, вызывает Parallel MCP через
   `PARALLEL_MCP_PROXY=http://192.168.1.237:11085`.
4. **Администрирование.** Ноутбук подключается к Миди по SSH на порт `2222`.

Схема:

```
                    Internet
                       │
          ┌────────────┴─────────────┐
          │                          │
  agentrouter.org             mcp.parallel.ai
          ▲                          ▲
          │ HTTPS                    │ HTTPS через HTTP-прокси
          │                          │
  ┌───────┴───────────┐      ┌───────┴──────────────┐
  │ 192.168.1.237     │      │ 192.168.1.237:11085  │
  │ agentrouter-ua-   │      │ station-proxy        │
  │ proxy :18090      │      └───────▲──────────────┘
  │ spotify-search-   │              │
  │ helper :18091 ────┼──────────────┘
  └───────▲───────────┘
          │ LAN 192.168.1.0/24
  ┌───────┴─────────────────────────┐
  │ Миди 192.168.1.139 (SSH :2222)  │
  │ quasar-bridge 127.0.0.1:8443    │
  │ soloist       127.0.0.1:9090    │
  └─────────────────────────────────┘
```

## 2. `spotify-search-helper`

Файлы:

- `services/spotify-search-helper/spotify-search-helper.py`
- `services/spotify-search-helper/spotify-search-helper.service`

### Назначение

Преобразует голосовой запрос («исполнитель + трек», «песня», «альбом», «плейлист»)
в Spotify URI (`spotify:track:...`, `spotify:artist:...`, `spotify:album:...`,
`spotify:playlist:...`) без Spotify Web API. Используется как fallback в Soloist,
когда ключи Spotify Web API не заданы. Слушает `0.0.0.0:18091`; по замыслу доступ
должен быть разрешён только с Миди через `ufw`.

Логика:

- Принимает `GET /spotify?q=<запрос>&type=<тип>&explicit=<0|1>`.
- Вызывает Parallel MCP (`tools/call`, инструмент `web_search`) JSON-RPC-запросом
  с `objective` и `search_queries`; читает SSE-строки `data:` и достаёт
  `result.content[0].text` как JSON.
- Извлекает ссылки `open.spotify.com/(track|artist|album|playlist|episode|show)/...`
  из результатов и фрагментов; `episode`/`show` отбрасываются.
- Нормализует кириллицу в латиницу, приводит к нижнему регистру, ищет совпадения
  по токенам с префиксным/нечётким сравнением (`difflib`).
- При `explicit=1` предпочитает запрошенный тип, затем любой воспроизводимый тип;
  для `playlist` без совпадения возвращает `404`.
- Без `explicit` выбирает лучшее совпадение по заголовку: для однословного запроса
  может выбрать исполнителя, иначе трек/исполнителя/альбом; если заголовок не
  совпал — первый воспроизводимый кандидат.
- Результаты и отрицательные ответы кэшируются в памяти процесса по ключу
  `(нормализованный запрос, type, explicit)`, **кроме сбоев MCP** (429/5xx/сеть):
  ошибка не кэшируется, чтобы повторный запрос сразу попробовал снова.
- При HTTP `429`/`5xx` от Parallel MCP helper делает до 3 попыток с паузами
  1.5 и 3 с; при неудаче возвращает `503 search unavailable`.

### HTTP API

| Метод и путь | Параметры | Ответ |
| --- | --- | --- |
| `GET /health` | — | `200 ok\n` |
| `GET /spotify` | `q` — строка запроса; `type` — `track` (по умолчанию), `artist`, `album`, `playlist` (неизвестное значение → `track`); `explicit` — `0` по умолчанию, истина: `1`, `true`, `yes` | `200` с URI и `\n`; `404 not found` (MCP ответил, совпадения нет); `503 search unavailable` (MCP недоступен/429 после ретраев); `500 error` при исключении |
| любой другой путь | — | `404 not found` |

Пример:

```sh
curl -sS -G \
  --data-urlencode 'q=Кино Группа крови' \
  --data-urlencode 'type=track' \
  --data-urlencode 'explicit=0' \
  http://192.168.1.237:18091/spotify
```

### Переменные окружения

| Переменная | По умолчанию | Назначение |
| --- | --- | --- |
| `SPOTIFY_HELPER_LISTEN` | `0.0.0.0:18091` | Адрес и порт прослушивания (`host:port`) |
| `PARALLEL_MCP_URL` | `https://mcp.parallel.ai/mcp` | URL MCP-сервера Parallel |
| `PARALLEL_MCP_PROXY` | `http://192.168.1.237:11085` | HTTP-прокси для запросов к MCP (в unit задан явно) |
| `PARALLEL_MCP_TIMEOUT` | `20` | Таймаут запроса к MCP, секунды |
| `SPOTIFY_HELPER_CACHE_TTL` | `600` | Время жизни записи кэша, секунды |

### Кэш и логи

- Кэш хранится только в памяти (`CACHE = {}`), сбрасывается при перезапуске.
- Кэшируются и `None` (не найдено), чтобы не повторять дорогие MCP-запросы.
- Логи пишутся в `stderr` с датой/временем: входящие HTTP-запросы, результат
  `query=... type=... explicit=... -> uri`, ошибки MCP/парсинга.
- Потоковый HTTP-сервер (`ThreadingHTTPServer`), запросы обрабатываются
  параллельно; общий словарь кэша не блокируется отдельным локом.

### systemd-юнит

`services/spotify-search-helper/spotify-search-helper.service`:

```ini
[Unit]
Description=Spotify search helper (Parallel MCP fallback for Soloist)
After=network-online.target
Wants=network-online.target

[Service]
User=vladd
ExecStart=/usr/bin/python3 /home/vladd/.local/bin/spotify-search-helper.py
Restart=on-failure
RestartSec=3
Environment=PARALLEL_MCP_PROXY=http://192.168.1.237:11085

[Install]
WantedBy=multi-user.target
```

Особенности: запуск от пользователя `vladd`, путь к скрипту
`/home/vladd/.local/bin/spotify-search-helper.py` (при другом пользователе
нужно поправить unit), `Restart=on-failure`, прокси задан в `Environment`.
Зависимостей кроме стандартной библиотеки Python 3 нет.

## 3. `agentrouter-ua-proxy`

Файлы:

- `services/agentrouter-ua-proxy/agentrouter-ua-proxy.py`
- `services/agentrouter-ua-proxy/agentrouter-ua-proxy.service`

### Назначение и поведение

Локальный HTTP-прокси для API `agentrouter.org`, который принудительно заменяет
`User-Agent` на `opencode/2.3.2` (вероятно, AgentRouter требует этот заголовок).
Слушает `0.0.0.0:18090`, поддерживает методы `GET`, `POST`, `PUT`, `DELETE`.

Что делает с запросом:

- Читает тело по `Content-Length` (если заголовок есть).
- Удаляет заголовки `Host`, `Connection`, `Proxy-Connection`, `Accept-Encoding`,
  `Transfer-Encoding`, `Content-Length`.
- Ставит `User-Agent: opencode/2.3.2` и `Host: agentrouter.org`.
- Устанавливает HTTPS-соединение с `agentrouter.org:443` с проверкой TLS
  (`ssl.create_default_context()`), таймаут 120 секунд.
- Передаёт путь и метод как есть, возвращает статус и заголовки upstream (кроме
  `Transfer-Encoding`, `Connection`, `Content-Length`), подставляет свой
  `Content-Length`.
- Ответ буферизуется целиком; при ошибке upstream возвращает `502 upstream error`
  и пишет `upstream error: ...` в `stderr`.
- Заголовки авторизации (`Authorization` и т. п.) проходят насквозь; прокси не
  хранит ключи и не выполняет аутентификацию.
- Это не универсальный прокси: `CONNECT`/WebSocket и произвольные upstream-хосты
  не поддерживаются, всегда используется `agentrouter.org:443`.
- `ThreadingHTTPServer` с `allow_reuse_address = True`.

На ноутбуке прокси используется как `llm_base_url` для Quasar Bridge:
`http://192.168.1.237:18090/v1`. Путь `/v1/...` уходит на
`https://agentrouter.org/v1/...`.

### systemd-юнит

`services/agentrouter-ua-proxy/agentrouter-ua-proxy.service`:

```ini
[Unit]
Description=AgentRouter User-Agent header proxy
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/bin/python3 /home/vladd/.local/bin/agentrouter-ua-proxy.py
Restart=always
RestartSec=2
User=vladd
Group=vladd
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
```

`Restart=always`, перезапуск через 2 секунды, `NoNewPrivileges=true`, запуск от
`vladd:vladd`.

## 3a. `station-proxy` (sing-box, VLESS)

Файлы:

- `services/station-proxy/station-proxy.service` — systemd-юнит;
- `services/station-proxy/config.example.json` — пример конфигурации sing-box с плейсхолдерами (реальный конфиг с VLESS UUID/адресом в репозиторий не входит).

### Назначение

Локальный HTTP/SOCKS-прокси на ноутбуке `192.168.1.237:11085` для выхода к Parallel MCP (`https://mcp.parallel.ai/mcp`). Раньше прокси работал на компьютере `192.168.1.147`, но тот выключался; теперь весь стенд живёт на ноутбуке, который работает 24/7.

### Установка

```sh
# официальный бинарник sing-box (linux-amd64)
mkdir -p ~/.local/bin ~/.config/station-proxy
install -m 755 /path/to/sing-box ~/.local/bin/sing-box
install -m 600 /path/to/config.json ~/.config/station-proxy/config.json
sudo install -m 644 services/station-proxy/station-proxy.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now station-proxy
```

В `config.json` нужны:

- `inbounds`: `mixed` на `0.0.0.0:11085`;
- `outbounds`: `vless` с параметрами вашего сервера (`server`, `server_port`, `uuid`, `flow`, `tls`) и `direct`;
- `route.final`: `proxy`.

Юнит ждёт появления default route в `ExecStartPre` (до 60 с), чтобы не падать с `missing default interface` при старте раньше DHCP, и перезапускается при сбоях (`Restart=always`).

### Проверка

```sh
systemctl is-active station-proxy
curl -sS -m 15 -x http://127.0.0.1:11085 -o /dev/null -w '%{http_code} %{time_total}\n' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}' \
  https://mcp.parallel.ai/mcp
# ожидается 200 и ~1 с
```

С Миди:

```sh
curl -sS -m 15 -x http://192.168.1.237:11085 -o /dev/null -w '%{http_code}\n' https://mcp.parallel.ai/mcp
```

## 4. Сеть, порты и `ufw`

Адреса стенда:

- ноутбук: `192.168.1.237` — здесь работают `agentrouter-ua-proxy`, `spotify-search-helper` и `station-proxy`;
- ноутбук `192.168.1.237`: `agentrouter-ua-proxy :18090`, `spotify-search-helper :18091`, `station-proxy :11085` (VLESS/sing-box);
- Миди: `192.168.1.139`, SSH на порту `2222`;
- локальная сеть: `192.168.1.0/24`.

Порты на ноутбуке:

| Порт | Сервис | Кому нужен доступ |
| --- | --- | --- |
| `18090/tcp` | `agentrouter-ua-proxy` | Миди (`192.168.1.139`), при необходимости локальный localhost |
| `18091/tcp` | `spotify-search-helper` | только Миди (`192.168.1.139`) |
| `11085/tcp` на `192.168.1.237` | `station-proxy` (sing-box) | Миди `192.168.1.139` и localhost ноутбука |

Сервисы слушают `0.0.0.0`, поэтому доступ должен ограничиваться файрволом.
Пример правил `ufw` на ноутбуке (не открывать порты в интернет):

```sh
sudo ufw allow from 192.168.1.139 to any port 18090 proto tcp comment 'agentrouter proxy for Midi'
sudo ufw allow from 192.168.1.139 to any port 18091 proto tcp comment 'spotify helper for Midi'
sudo ufw allow from 192.168.1.139 to any port 11085 proto tcp comment 'station proxy for Midi'
sudo ufw status numbered
```

На ноутбуке `192.168.1.237` прокси `station-proxy` (`sing-box`) слушает `0.0.0.0:11085`;
`ufw` пускает только Миди `192.168.1.139` (и localhost). Комп `192.168.1.147`
для работы стенда больше не используется. SSH на Миди `2222` также стоит ограничить локальной сетью.

## 5. systemd-юниты ноутбука

| Файл в репозитории | Установочный путь | Сервис |
| --- | --- | --- |
| `services/spotify-search-helper/spotify-search-helper.service` | `/etc/systemd/system/spotify-search-helper.service` | `spotify-search-helper` |
| `services/agentrouter-ua-proxy/agentrouter-ua-proxy.service` | `/etc/systemd/system/agentrouter-ua-proxy.service` | `agentrouter-ua-proxy` |
| `services/station-proxy/station-proxy.service` | `/etc/systemd/system/station-proxy.service` | `station-proxy` |

Типовые команды:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now agentrouter-ua-proxy spotify-search-helper station-proxy
systemctl status agentrouter-ua-proxy spotify-search-helper station-proxy
journalctl -u agentrouter-ua-proxy -u spotify-search-helper -u station-proxy -f
```

Скрипты должны лежать в `/home/vladd/.local/bin/` с правом на запуск
(`chmod +x`), если unit-файлы не адаптированы под другого пользователя/пути.

## 6. `device/etc/asound.conf`

Файл описывает ALSA-устройства для Миди:

- `pcm.mixer` — `dmix` поверх `hw:0,0`:
  - `ipc_key 1024` — общий ключ разделяемой памяти dmix (важно: системный
    `libasound` 1.2.10 у `maind --mediad` и встроенный 1.2.14 у Soloist не всегда
    могут разделить этот ключ; см. `heal-audio` ниже);
  - `channels 4`, `rate 96000` — аппаратный режим 4 канала / 96 кГц;
  - `buffer_size 15360`, `period_size 1920`.
- `pcm.speakers` — `softvol` с `min_dB -60.0`, регулятор
  `"Master Playback Volume"`, поверх `plug → mixer` с `rate_converter
  "speexrate_medium"` и `route_policy duplicate`. Это основное устройство вывода
  для динамиков; `plug` преобразует частоту/каналы, `duplicate` дублирует стерео
  на 4 канала.
- `pcm.ultrasound` — отдельный `softvol` (`"Ultrasound Playback Volume"`) поверх
  `plug → mixer`.
- `pcm.bluetooth` — `softvol` (`"Bluetooth Master Playback Volume"`, `card 0`)
  поверх `speakers`.
- `pcm.mics` — `plug` на `hw:0,1`, 4 канала (микрофонный массив).
- `pcm.loopback` — `hw:0,2` (loopback-устройство для захвата/эха).
- `pcm.!default` — `asym`: воспроизведение через `speakers`, захват через
  `loopback`. Именно `default` используют Soloist (`APULSE_PLAYBACK_DEVICE=plug:default`),
  Quasar Bridge и другие приложения.

Связь с `heal-audio`: в пропатченном `soloist/scripts/control.sh` команда
`heal-audio` проверяет, подключился ли `soloist` к dmix (`SYSV00000400` в
`/proc/<pid>/maps`). Если нет и в `/proc/sysvipc/shm` есть сегмент с ключом
`1024`, скрипт завершает `maind --mediad`, чтобы освободить dmix; менеджер
`quasar_launcher2` перезапускает `mediad`. Это лечит ситуацию, когда Soloist не
может открыть звук после старта.

## 7. Init-скрипты Миди

### `device/etc/init.d/S96quasar-bridge`

```sh
#!/bin/sh
# quasar-bridge standalone init hook
export QUASAR_DATA_DIR=/data/opt/quasar-bridge
exec sh "$QUASAR_DATA_DIR/app/control.sh" "${1:-start}"
```

Вызывает `/data/opt/quasar-bridge/app/control.sh` с аргументом (`start` по
умолчанию, также `stop`, `restart`, `status`, `check`, `check-backends`,
`logs`, `apply`, `rollback`). `control.sh`:

- читает PID из `/data/opt/quasar-bridge/bridge.pid`;
- проверяет, что процесс действительно `app/bin/quasar-bridge`, и здоровье
  `http://127.0.0.1:8443/healthz`;
- `start` проверяет конфиг (`start.sh -check-config`), запускает `start.sh` в
  фоне, пишет `service.log` (с ротацией при > 1 МБ), ждёт готовности до 15 с;
- `stop` останавливает процесс и удаляет PID-файл;
- `apply`/`rollback` меняют endpoint Алисы в `/system/vendor/quasar/quasar.cfg`
  с бэкапом в `/data/opt/quasar-bridge/endpoint-backup.json` (нужен writable
  firmware и перезагрузка).

### `device/etc/init.d/S99spotify-connect`

```sh
#!/bin/sh
set -eu
case "${1:-}" in
    start)
        [ ! -x "/data/opt/soloist/start.sh" ] || /data/opt/soloist/start.sh &
        ;;
    stop)
        [ ! -x "/data/opt/soloist/stop.sh" ] || /data/opt/soloist/stop.sh
        ;;
    restart)
        "$0" stop
        "$0" start
        ;;
    *)
        echo "Usage: $0 {start|stop|restart}" >&2
        exit 1
        ;;
esac
```

Запускает/останавливает Soloist. `start.sh`:

- чистит `PATH` и `LD_LIBRARY_PATH`/`LD_PRELOAD`, чтобы не конфликтовать с
  Entware;
- создаёт каталоги и симлинк кэша `Storage` в `/tmp` (tmpfs);
- останавливает старый процесс через `stop.sh`;
- при необходимости включает zram swap 64 МБ;
- ждёт сеть на `wlan0` и корректное время (до 180 с);
- выбирает ALSA-устройство (`plug:default` для Миди, отдельная ветка для `plum`);
- синхронизирует начальную громкость с `Master`/`Master Playback Volume`;
- запускает `/data/opt/soloist/bin/soloist` на `127.0.0.1:9090` с ключом
  `SPOTIFY_API_KEY` (в репозитории — плейсхолдер `spak_your_api_key_here`) и
  `LD_PRELOAD` ducking-модуля, если он есть;
- запускает `soloist-bridge`, затем `scripts/soloist-ram-guard.sh`;
- пишет PID-файлы в `/data/opt/soloist/data/`, логи в `/tmp/soloist*.log`.

`stop.sh` аккуратно убивает процессы по PID-файлам с проверкой `comm`/`cmdline`
(защита от переиспользования PID после перезагрузки), чистит `bridge.pid`,
`ram_guard.pid`, `soloist.pid`, удаляет `/tmp/soloist.yield`, применяет
миграции guard/start при наличии.

Порядок загрузки: `S96quasar-bridge` стартует раньше `S99spotify-connect`;
Quasar Bridge поднимает WebSocket-мост, Soloist — плеер и мост управления.
`control.sh` Soloist дополнительно поддерживает действия `search`,
`search-remote`, `enqueue`, `like-current`, `unlike-current`, `play`, `pause`,
`next`, `prev`, `toggle`, `activate`, `deactivate`, `seek`, `shuffle`,
`repeat`, `auto-next`, `auto-repeat`, `clean-cache`, `clean-cache-full`,
`volume`, `what-is-playing`, `heal-audio`.

## 8. Конфигурация устройства (кратко)

- `/data/opt/quasar-bridge/config.json` — `listen: 127.0.0.1:8443`,
  `mode: hybrid`, `llm_base_url: http://192.168.1.237:18090/v1`,
  `llm_model: deepseek-v4.1-flash`, `llm_api: chat_completions`,
  `assistant_tools.enabled: true`, MCP-сервер `parallel` (`web_search`,
  `web_fetch`), правила маршрутизации: явные запросы к нейросети/новости/обновления
  → `llm`, воспроизведение/Spotify/громкость/Яндекс-сервисы → `yandex`,
  `default_route: llm`, классификатор выключен. Ключей в `config.json` нет.
- `/data/opt/quasar-bridge/runtime.env` — ключ LLM (`QUASAR_LLM_API_KEY`),
  опциональный `QUASAR_HOME_MCP_URL`, адрес LLM и модель, `HTTP_PROXY`/
  `HTTPS_PROXY` на `192.168.1.237:11085`, `NO_PROXY` для локальной сети и Яндекса.
  В репозитории лежит только `runtime.env.example` с плейсхолдером
  `sk-your-agentrouter-key`.
- `/data/opt/soloist/spotify_api.conf` — опциональные ключи Spotify Web API.
  Если файла/ключей нет, `search_and_play.sh` использует helper
  `http://192.168.1.237:18091/spotify`.
- `/data/opt/soloist/bin/soloist-cli` (симлинки `/data/opt/bin/soloist`,
  `/data/opt/bin/soloistctl`) — управление Soloist: `status`, `doctor`,
  `mode`, `led`, `start`, `stop`, `restart`, `logs`, `clean`, `setup`, `auth`,
  `network`, `update`, `version`.
