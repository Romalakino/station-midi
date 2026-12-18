# Установка и воспроизведение стенда `station-midi`

Пошаговая инструкция по развёртыванию связки:

- **Миди** `192.168.1.139` (SSH `root@192.168.1.139 -p 2222`): Quasar Bridge +
  Soloist + `asound.conf` + init-скрипты.
- **Ноутбук** `192.168.1.237` (Linux с systemd, 24/7): `agentrouter-ua-proxy`
  (`:18090`), `spotify-search-helper` (`:18091`) и `station-proxy` (`:11085`,
  sing-box/VLESS) для выхода к Parallel MCP.

> Все ключи ниже — плейсхолдеры. Реальные значения вводите только на устройстве
> и ноутбуке, не коммитьте в Git и не вставляйте в документацию. Файлы
> `runtime.env`, `spotify_api.conf`, `start.sh` с ключом должны иметь права
> `600`/`700`.

## 0. Требования

- **Яндекс Станция Миди** (`cucumber`, `aarch64`, Linux) с root-доступом по SSH
  на порту `2222`. Root должен быть получен заранее.
- Свободное место в `/data` — минимум ~40 МБ для Soloist.
- **Ноутбук** с Linux и systemd, Python 3 (только стандартная библиотека),
  `curl`/`wget`, `ufw` (или другой файрвол), доступ по SSH к Миди.
- **Прокси** `station-proxy` (`192.168.1.237:11085`, sing-box/VLESS) на ноутбуке,
  доступный с ноутбука и Миди.
- Аккаунты и ключи (вводятся локально):
  - ключ Soloist API для Spotify Premium — плейсхолдер `spak_your_api_key_here`;
  - ключ AgentRouter API — плейсхолдер `sk-your-agentrouter-key`;
  - опционально ключи Spotify Web API (`SPOTIFY_CLIENT_ID`,
    `SPOTIFY_CLIENT_SECRET`) — если их нет, поиск идёт через
    `spotify-search-helper`;
  - опционально секретный URL Home Assistant MCP.
- Инструменты сборки (только если пересобираете из исходников):
  - Go `1.27.3` (см. `quasar-bridge/go.mod`);
  - для Soloist: `aarch64-linux-gnu-gcc`/`aarch64-linux-gnu-strip` либо
    `clang --target=aarch64-linux-gnu`, `lld`, `llvm-strip`;
  - `make`, `python3`, `git`/`patch`.

Структура репозитория:

```
station-midi/
├── services/
│   ├── agentrouter-ua-proxy/      # Python-прокси и systemd unit
│   └── spotify-search-helper/     # Python-helper и systemd unit
├── device/
│   ├── etc/asound.conf
│   ├── etc/init.d/S96quasar-bridge
│   ├── etc/init.d/S99spotify-connect
│   └── data/opt/
│       ├── quasar-bridge/{config.json,runtime.env.example}
│       └── soloist/{start.sh,stop.sh,scripts/...,bin/soloist-cli}
├── quasar-bridge/                 # исходники/патч/установщик Quasar Bridge
├── soloist/                       # исходники/патчи/скрипты Soloist v1.6.2
└── docs/
```

## 1. Резервные копии

Сначала сохраните текущее состояние, чтобы можно было откатиться.

На ноутбуке:

```sh
mkdir -p ~/station-midi-backup
cp -a ~/.local/bin/agentrouter-ua-proxy.py ~/.local/bin/spotify-search-helper.py \
  ~/station-midi-backup/ 2>/dev/null || true
sudo cp -a /etc/systemd/system/agentrouter-ua-proxy.service \
  /etc/systemd/system/spotify-search-helper.service ~/station-midi-backup/ 2>/dev/null || true
sudo ufw status numbered > ~/station-midi-backup/ufw-before.txt 2>/dev/null || true
```

На Миди (через SSH):

```sh
ssh -p 2222 root@192.168.1.139 '
  mkdir -p /data/opt/backup-$(date +%Y%m%d-%H%M%S) &&
  B=$(ls -dt /data/opt/backup-* | head -n1) &&
  cp -a /data/opt/quasar-bridge "$B/quasar-bridge" 2>/dev/null || true
  cp -a /data/opt/soloist "$B/soloist" 2>/dev/null || true
  cp -a /etc/asound.conf "$B/" 2>/dev/null || true
  cp -a /etc/init.d/S96quasar-bridge /etc/init.d/S99spotify-connect "$B/" 2>/dev/null || true
  cp -a /etc/hosts "$B/hosts" 2>/dev/null || true
  cp -a /system/vendor/quasar/quasar.cfg "$B/quasar.cfg" 2>/dev/null || true
  cp -a /system/vendor/quasar/ca-certificates.crt "$B/ca-certificates.crt" 2>/dev/null || true
  echo "Backup: $B"
'
```

Файлы с ключами (`runtime.env`, `spotify_api.conf`, `spotify_oauth.conf`)
храните только в бэкапе с ограниченными правами.

## 2. Подготовка ноутбука: сервисы и файрвол

### 2.1. Установка скриптов и systemd-юнитов

```sh
mkdir -p ~/.local/bin
install -m 755 services/agentrouter-ua-proxy/agentrouter-ua-proxy.py ~/.local/bin/
install -m 755 services/spotify-search-helper/spotify-search-helper.py ~/.local/bin/

# station-proxy: бинарник sing-box и конфиг с VLESS-параметрами
mkdir -p ~/.config/station-proxy
install -m 755 /path/to/sing-box ~/.local/bin/sing-box
install -m 600 /path/to/config.json ~/.config/station-proxy/config.json

sudo install -m 644 services/agentrouter-ua-proxy/agentrouter-ua-proxy.service /etc/systemd/system/
sudo install -m 644 services/spotify-search-helper/spotify-search-helper.service /etc/systemd/system/
sudo install -m 644 services/station-proxy/station-proxy.service /etc/systemd/system/

sudo systemctl daemon-reload
sudo systemctl enable --now agentrouter-ua-proxy spotify-search-helper station-proxy
```

Юниты рассчитаны на пользователя `vladd` и пути `/home/vladd/.local/bin/...`.
Если пользователь другой, поправьте `User=`/`Group=`/`ExecStart=` (или
используйте drop-in).

### 2.2. Переменные окружения helper

По умолчанию helper использует:

- `SPOTIFY_HELPER_LISTEN=0.0.0.0:18091`;
- `PARALLEL_MCP_URL=https://mcp.parallel.ai/mcp`;
- `PARALLEL_MCP_PROXY=http://192.168.1.237:11085` (задан в unit);
- `PARALLEL_MCP_TIMEOUT=20`;
- `SPOTIFY_HELPER_CACHE_TTL=600`.

Чтобы переопределить без правки unit:

```sh
sudo systemctl edit spotify-search-helper
# в открывшемся файле:
# [Service]
# Environment=PARALLEL_MCP_TIMEOUT=30
# Environment=SPOTIFY_HELPER_CACHE_TTL=900
sudo systemctl restart spotify-search-helper
```

`agentrouter-ua-proxy` работает без переменных: upstream и порт зашиты в коде
(`0.0.0.0:18090`, `agentrouter.org:443`, `User-Agent: opencode/2.3.2`).

### 2.3. Файрвол

Разрешите порты только для Миди (и проверьте доступ к прокси `11085`):

```sh
sudo ufw allow from 192.168.1.139 to any port 18090 proto tcp comment 'agentrouter proxy for Midi'
sudo ufw allow from 192.168.1.139 to any port 18091 proto tcp comment 'spotify helper for Midi'
sudo ufw allow from 192.168.1.139 to any port 11085 proto tcp comment 'station proxy for Midi'
sudo ufw status numbered
```

`station-proxy` (`sing-box`) слушает `0.0.0.0:11085`; `ufw` пускает к нему только
Миди `192.168.1.139` (и localhost ноутбука). Не открывайте `18090`/`18091`/`11085`
наружу. Образец конфига — `services/station-proxy/config.example.json`; реальный
конфиг с VLESS UUID/адресом храните только на ноутбуке (`chmod 600`).

## 3. Сборка и установка Quasar Bridge

Есть два пути: готовый релиз или сборка из исходников с патчем.

### 3.1. Вариант A — готовый релиз

На ноутбуке (установщик сам скачает архив, проверит sha256 и передаст на Миди):

```sh
curl -fsSL -o /tmp/install-quasar-bridge.sh \
  https://github.com/skrashevich/quasar-bridge/releases/latest/download/install.sh
sh /tmp/install-quasar-bridge.sh root@192.168.1.139 -p 2222
```

В мастере:

1. Адрес API нейросети: `http://192.168.1.237:18090/v1` (или `chatgpt`, если
   нужна подписка ChatGPT). Для этого адреса сервисы ноутбука уже должны быть
   запущены (раздел 2), иначе проверка модели не пройдёт.
2. Ключ API: вставьте реальный ключ AgentRouter (плейсхолдер
   `sk-your-agentrouter-key` — только пример формата). Ввод скрыт.
3. Тип API: `1` — Chat Completions.
4. Модель: выберите из списка (для стенда `deepseek-v4.1-flash`).
5. Home Assistant MCP: Enter, если умный дом не нужен.

После установки программа окажется в `/data/opt/quasar-bridge/app`, настройки —
в `/data/opt/quasar-bridge/config.json` и `runtime.env`, автозапуск — в
`/etc/init.d/S96quasar-bridge`. Позже конфигурацию можно заменить файлами из
`device/data/opt/quasar-bridge/` (раздел 5.2).

### 3.2. Вариант B — сборка из исходников

Патч `quasar-bridge/patches/quasar-bridge.patch` добавляет:

- LED-кольцо: `internal/ledring` (управление через sysfs, восстановление
  триггера `ledfb-ring`), подсветка белым/синим при работе LLM и web-инструментов;
- сохранение диалога при командах воспроизведения, уходящих в `yandex`;
- автопродолжение прослушивания после ответа LLM (`listenOnStreamStart` для
  маршрута `llm`).

В этом репозитории патч уже применён к исходникам. Для чистой копии upstream:

```sh
cd quasar-bridge
# если исходники upstream без патча:
git apply patches/quasar-bridge.patch
```

Сборка и упаковка для ARM64:

```sh
cd quasar-bridge
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath \
  -ldflags "-s -w -X quasarbridge/internal/update.Version=v0.0.0" \
  -o /tmp/quasar-bridge ./cmd/quasar-bridge

python3 scripts/build-speaker-package.py \
  --arch arm64 --binary /tmp/quasar-bridge --tag v0.0.0
```

Скрипт создаёт `dist/quasar-bridge-linux-arm64.tar.gz` и `.sha256`. Для встраивания
PCM-модулей нужен Go-модуль `station-airplay` (скачается через `go run` или
задайте `STATION_PCM_PACKAGE_TOOL`).

Установка собранного архива на Миди:

```sh
scp -P 2222 dist/quasar-bridge-linux-arm64.tar.gz* root@192.168.1.139:/tmp/
ssh -p 2222 root@192.168.1.139 '
  cd /tmp && sha256sum -c quasar-bridge-linux-arm64.tar.gz.sha256 &&
  mkdir -p /tmp/qb && tar -xzf quasar-bridge-linux-arm64.tar.gz -C /tmp/qb &&
  sh /tmp/qb/setup.sh
'
```

`setup.sh` интерактивно спросит те же параметры, что и установщик, и вызовет
`install.sh` (копирование в `/data/opt/quasar-bridge/app`, запуск, создание
`S96quasar-bridge`). Если нужна неинтерактивная установка уже подготовленного
пакета, можно выполнить `sh /tmp/qb/install.sh` (каталог `app` и `S96` будут
созданы; `config.json` — из `config.device.example.json`, затем замените его
своим).

### 3.3. Проверка Quasar Bridge

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/control.sh status
  sh /data/opt/quasar-bridge/app/control.sh check
  sh /data/opt/quasar-bridge/app/control.sh check-backends
'
```

`check-backends` обращается к LLM по `llm_base_url` и проверяет Home Assistant,
если он настроен.

## 4. Сборка и установка Soloist

Soloist состоит из проприетарного бинарника `bin/soloist` (берётся из релиза
`Horohi/soloist-station-lite` v1.6.2) и открытых скриптов/моста из этого
репозитория.

### 4.1. Патчи Soloist

Патчи лежат в `soloist/patches/` (диффы `upstream-original → src/scripts`):

- `0001-soloist-bridge-modes-led-audio-heal.patch` — режимы
  Spotify/Яндекс/Пульт, LED-цвета, `heal-audio`, явное переключение на Spotify,
  поведение при native media;
- `0002-led-subsystem-yellow-source-follow.patch` — жёлтый цвет для Яндекс
  Музыки, следование источнику воспроизведения, LED-эквалайзер;
- `0003-soloist-cli-yellow-mode-text.patch` — текст режимов и `soloist led yellow`;
- `0004-control-heal-audio.patch` — действие `heal-audio` в `control.sh`;
- `0005-search-and-play-fallback-helper.patch` — fallback-поиск через
  `http://192.168.1.237:18091/spotify`, если нет ключей Spotify Web API.

В репозитории изменённые файлы уже находятся в `soloist/src/` и
`soloist/scripts/`. Для чистой копии upstream v1.6.2 примените патчи
(`patch` с путями `upstream-original` → `src`/`scripts` или просто скопируйте
итоговые файлы из репозитория поверх upstream-дерева).

### 4.2. Сборка моста и модулей

```sh
cd soloist
make
```

Цели `make`:

- `bin/soloist-bridge` — статический мост (C, `-nostdlib -static`);
- `lib64/libsoloist_duck.so` — preload-модуль ducking/громкости;
- `lib64/alsa-lib/libasound_module_rate_speexrate_medium.so` и симлинки
  ресемплеров;
- `lib64/alsa-lib/libasound_module_pcm_audio_metrics.so`.

Для кросс-сборки нужен `aarch64-linux-gnu-gcc` (или `clang --target=aarch64-linux-gnu
-fuse-ld=lld` + `llvm-strip`). `make clean` удаляет артефакты. `make pack-yam`
создаёт `.yampkg` (для стенда не обязательно, используется standalone-установка).

### 4.3. Установка на Миди

1. Скачайте релиз `soloist-station-lite.tar.gz` (v1.6.2) с GitHub Releases
   `Horohi/soloist-station-lite` и распакуйте его в `/tmp` на Миди.
2. Замените собранные файлы из репозитория:
   - `bin/soloist-bridge` — из `soloist/bin/soloist-bridge`;
   - `lib64/libsoloist_duck.so` — из `soloist/lib64/`;
   - `lib64/alsa-lib/` — из `soloist/lib64/alsa-lib/`;
   - скрипты/CLI — из `soloist/scripts/` (в частности `control.sh`,
     `search_and_play.sh`, `soloist-cli`).
3. Запустите установщик Soloist на Миди (нужен root, `aarch64`):

```sh
ssh -p 2222 root@192.168.1.139 '
  cd /tmp/soloist-station-lite && sh ./install.sh --linear
'
```

Мастер спросит ключ Soloist API (плейсхолдер `spak_your_api_key_here`), при
желании ключи Spotify Web API (можно пропустить — тогда будет работать
fallback через helper) и создаст `/data/opt/soloist`, `/etc/init.d/S99spotify-connect`,
симлинки `/data/opt/bin/soloist` и `/data/opt/bin/soloistctl`.

4. Наложите файлы устройства из репозитория (это важно, т. к. в
   `device/data/opt/soloist/` лежат именно стендовые версии, но нет бинарников):

```sh
scp -P 2222 device/data/opt/soloist/start.sh root@192.168.1.139:/data/opt/soloist/start.sh
scp -P 2222 device/data/opt/soloist/stop.sh root@192.168.1.139:/data/opt/soloist/stop.sh
scp -P 2222 device/data/opt/soloist/scripts/control.sh \
  device/data/opt/soloist/scripts/search_and_play.sh \
  root@192.168.1.139:/data/opt/soloist/scripts/
scp -P 2222 device/data/opt/soloist/bin/soloist-cli \
  root@192.168.1.139:/data/opt/soloist/bin/soloist-cli
```

5. На Миди задайте ключ Soloist. В стендовом `start.sh` ключ берётся из
   `SPOTIFY_API_KEY` с плейсхолдером по умолчанию:

```sh
ssh -p 2222 root@192.168.1.139 '
  chmod 700 /data/opt/soloist/start.sh /data/opt/soloist/stop.sh
  chmod 755 /data/opt/soloist/scripts/control.sh \
    /data/opt/soloist/scripts/search_and_play.sh /data/opt/soloist/bin/soloist-cli
  # отредактируйте start.sh: замените spak_your_api_key_here на реальный ключ
  # либо экспортируйте SPOTIFY_API_KEY в окружении запуска
'
```

Не оставляйте реальный ключ в Git. Файл `start.sh` должен быть `chmod 700`.

6. Опционально настройте `/data/opt/soloist/spotify_api.conf` (шаблон —
   `soloist/spotify_api.conf.example`, `chmod 600`):
   `SPOTIFY_CLIENT_ID="..."`, `SPOTIFY_CLIENT_SECRET="..."`, при необходимости
   `SPOTIFY_MARKET`, `SPOTIFY_API_PROXY`, `LED_VISUALIZER`, `LED_ANIMATIONS`,
   `VOICE_MODE`. Если ключей нет — оставьте файл без них: пропатченный
   `search_and_play.sh` пойдёт в helper на `192.168.1.237:18091`.

## 5. Установка конфигурации и init-скриптов на Миди

### 5.1. `asound.conf`

```sh
scp -P 2222 device/etc/asound.conf root@192.168.1.139:/tmp/asound.conf
ssh -p 2222 root@192.168.1.139 '
  mount -o remount,rw / &&
  cp -a /etc/asound.conf /etc/asound.conf.bak 2>/dev/null || true
  cp /tmp/asound.conf /etc/asound.conf &&
  sync && mount -o remount,ro /
'
```

### 5.2. Quasar Bridge: `config.json` и `runtime.env`

Файл `config.json` из `device/data/opt/quasar-bridge/config.json` уже настроен
под стенд: `listen 127.0.0.1:8443`, `mode hybrid`, LLM
`http://192.168.1.237:18090/v1` / `deepseek-v4.1-flash` / `chat_completions`,
MCP `parallel`, правила маршрутизации, `airplay.disabled: false`. Ключей в нём
нет. `runtime.env` соберите из `device/data/opt/quasar-bridge/runtime.env.example`:

```sh
scp -P 2222 device/data/opt/quasar-bridge/config.json root@192.168.1.139:/data/opt/quasar-bridge/config.json
scp -P 2222 device/data/opt/quasar-bridge/runtime.env.example root@192.168.1.139:/data/opt/quasar-bridge/runtime.env
ssh -p 2222 root@192.168.1.139 '
  chmod 600 /data/opt/quasar-bridge/config.json /data/opt/quasar-bridge/runtime.env
  # отредактируйте runtime.env:
  #   QUASAR_LLM_API_KEY="sk-your-agentrouter-key"  -> реальный ключ
  #   QUASAR_HOME_MCP_URL=""                        -> URL ha-mcp или пусто
  #   при необходимости поправьте QUASAR_LLM_BASE_URL/MODEL/API
  #   HTTPS_PROXY/HTTP_PROXY="http://192.168.1.237:11085"
  #   NO_PROXY — локальная сеть и домены Яндекса
'
```

Важно: `runtime.env` подключается через shell (`set -a; . runtime.env`),
поэтому значения с `$`, `"`, `` ` `` экранируйте обратной косой чертой.
Адрес `192.168.1.237` и порт `18090` должны совпадать с ноутбуком.

После правки конфигурации:

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/control.sh check &&
  sh /data/opt/quasar-bridge/app/control.sh restart
'
```

### 5.3. Init-скрипты

```sh
scp -P 2222 device/etc/init.d/S96quasar-bridge \
  device/etc/init.d/S99spotify-connect root@192.168.1.139:/tmp/
ssh -p 2222 root@192.168.1.139 '
  mount -o remount,rw / &&
  cp /tmp/S96quasar-bridge /tmp/S99spotify-connect /etc/init.d/ &&
  chmod 755 /etc/init.d/S96quasar-bridge /etc/init.d/S99spotify-connect &&
  sync && mount -o remount,ro /
'
```

- `S96quasar-bridge` вызывает `/data/opt/quasar-bridge/app/control.sh` (по
  умолчанию `start`).
- `S99spotify-connect` запускает `/data/opt/soloist/start.sh` в фоне и
  останавливает через `stop.sh`.

### 5.4. Подключение Алисы к Quasar Bridge

После того как Quasar Bridge запущен и `check-backends` проходит:

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/control.sh apply
  reboot
'
```

`apply` сохраняет бэкап исходного endpoint в
`/data/opt/quasar-bridge/endpoint-backup.json` и требует перезагрузки. Если
`apply` уже выполнялся ранее (есть `endpoint-backup.json`), повторно его
запускать не нужно.

## 6. Проверка

### 6.1. Ноутбук

```sh
systemctl status agentrouter-ua-proxy spotify-search-helper
journalctl -u agentrouter-ua-proxy -u spotify-search-helper -n 100 --no-pager

curl -sS http://127.0.0.1:18091/health
# ожидается: ok

curl -sS -G \
  --data-urlencode 'q=Кино Группа крови' \
  --data-urlencode 'type=track' \
  --data-urlencode 'explicit=0' \
  http://127.0.0.1:18091/spotify
# ожидается строка spotify:track:... либо 404, если MCP ничего не нашёл

# Проверка прокси AgentRouter (ключ держите в переменной, не в истории команд)
export AGENTROUTER_API_KEY='sk-your-agentrouter-key'
curl -sS -i \
  -H "Authorization: Bearer $AGENTROUTER_API_KEY" \
  http://127.0.0.1:18090/v1/models | head
```

Если `:18091/spotify` возвращает `404`/`500`, проверьте доступность
`http://192.168.1.237:11085` и `https://mcp.parallel.ai/mcp` с ноутбука.
Если прокси отвечает `502`, проверьте доступ к `https://agentrouter.org:443`.

### 6.2. Миди: Quasar Bridge

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/control.sh status
  sh /data/opt/quasar-bridge/app/control.sh check
  sh /data/opt/quasar-bridge/app/control.sh check-backends
  sh /data/opt/quasar-bridge/app/control.sh logs
'
```

Проверка маршрутов без выполнения действий и без вызова модели:

```sh
ssh -p 2222 root@192.168.1.139 '
  cd /data/opt/quasar-bridge/app &&
  sh ./start.sh -route "спроси нейросеть: почему небо голубое"
  sh ./start.sh -route "включи песню Группа крови"
  sh ./start.sh -route "какая завтра погода"
  sh ./start.sh -route "обнови квазар бридж"
'
```

Ожидаемо: явный запрос к нейросети/обновление → `llm`, команда воспроизведения
и погода → `yandex`. В веб-панели (если включён доступ) те же проверки есть в
блоке «Проверка фразы» и кнопке «Определить маршрут». Дополнительно можно
проверить MCP: `sh ./start.sh -check-mcp`.

Голосовая проверка: «Алиса, какая завтра погода?» — отвечает Яндекс;
«Алиса, спроси нейросеть: почему небо голубое?» — отвечает LLM; после ответа
колонка сама слушает следующий вопрос.

### 6.3. Миди: Soloist

```sh
ssh -p 2222 root@192.168.1.139 '
  /data/opt/soloist/bin/soloist-cli status
  /data/opt/soloist/bin/soloist-cli doctor --offline
  /data/opt/soloist/scripts/control.sh what-is-playing
  /data/opt/soloist/scripts/control.sh heal-audio
  tail -n 50 /tmp/soloist.log
  tail -n 50 /tmp/soloist-bridge.log
  tail -n 50 /tmp/soloist-search.log
'
```

Проверьте, что в `soloist doctor --offline`:

- `Soloist process: running`, `Bridge process: running`;
- `Soloist key: configured` (ключ не плейсхолдер);
- `ALSA cards` содержит карту Миди, `ALSA SHM 1024 bytes` присутствует;
- `ALSA ducking hook: loaded` (если установлен `libsoloist_duck.so`);
- `Audio rate shim: present`.

Тест fallback-поиска без ключей Spotify Web API: убедитесь, что в
`/data/opt/soloist/spotify_api.conf` нет `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET`,
затем произнесите «Алиса, включи песню ...». В `/tmp/soloist-search.log` должно
быть `Spotify API keys not set; trying fallback search helper` и
`Fallback helper returned: spotify:...`. Если helper недоступен с Миди, проверьте
`wget -qO- http://192.168.1.237:18091/health` и правила `ufw`.

### 6.4. Проверка звука

- `amixer get 'Master Playback Volume'` — уровень динамиков;
- `soloist-cli mode status`, `soloist-cli led status` — режим и подсветка;
- при проблемах со звуком после старта Soloist: `control.sh heal-audio` (см.
  `docs/services.md`, раздел про `asound.conf`).

## 7. Откат и восстановление

### 7.1. Quasar Bridge

Порядок важен: сначала вернуть Алисе прямое подключение к Яндексу, потом
удалять программу.

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/control.sh rollback
  reboot
'
```

После перезагрузки убедитесь, что Алиса отвечает как раньше. Затем:

```sh
ssh -p 2222 root@192.168.1.139 '
  sh /data/opt/quasar-bridge/app/uninstall.sh
'
```

`uninstall.sh` остановит службу, удалит `S96quasar-bridge` и каталог `app`,
но сохранит настройки/логи/бэкапы в `/data/opt/quasar-bridge`. Если
использовались pilot-скрипты `scripts/apply-pilot.sh` (подмена `quasar.cfg` и
добавление CA), откат — `scripts/rollback-pilot.sh`; бэкапы лежат в
`/data/opt/quasar-bridge-backup`.

### 7.2. Soloist

```sh
ssh -p 2222 root@192.168.1.139 '
  /data/opt/soloist/stop.sh
  sh /data/opt/soloist/scripts/control.sh clean-cache
'
```

Затем:

- верните `/etc/init.d/S99spotify-connect` из бэкапа или удалите его, если
  Soloist не нужен;
- верните `/etc/asound.conf` из `/etc/asound.conf.bak`;
- уберите записи Spotify SNI-прокси из `/etc/hosts` (или выполните
  `/data/opt/soloist/scripts/spotify-network.sh off` с нужными переменными
  окружения);
- для полного удаления используйте `/data/opt/soloist/uninstall.sh` (он
  останавливает процессы, удаляет `/etc/init.d/S99*`, записи hosts и
  `/data/opt/soloist`, `/tmp/soloist*`, симлинки CLI).

Верните также бэкап `/data/opt/soloist` и `/system/vendor/quasar/quasar.cfg`,
если меняли их.

### 7.3. Ноутбук

```sh
sudo systemctl disable --now agentrouter-ua-proxy spotify-search-helper
sudo rm -f /etc/systemd/system/agentrouter-ua-proxy.service \
  /etc/systemd/system/spotify-search-helper.service
sudo systemctl daemon-reload
# верните скрипты/юниты из ~/station-midi-backup при необходимости
sudo ufw delete allow from 192.168.1.139 to any port 18090 proto tcp
sudo ufw delete allow from 192.168.1.139 to any port 18091 proto tcp
sudo ufw status numbered
```

### 7.4. Восстановление из бэкапа Миди

```sh
ssh -p 2222 root@192.168.1.139 '
  B=/data/opt/backup-YYYYMMDD-HHMMSS   # подставьте свой каталог
  mount -o remount,rw / &&
  cp -a "$B/asound.conf" /etc/asound.conf 2>/dev/null || true
  cp -a "$B/S96quasar-bridge" "$B/S99spotify-connect" /etc/init.d/ 2>/dev/null || true
  cp -a "$B/hosts" /etc/hosts 2>/dev/null || true
  cp -a "$B/quasar.cfg" /system/vendor/quasar/quasar.cfg 2>/dev/null || true
  cp -a "$B/ca-certificates.crt" /system/vendor/quasar/ca-certificates.crt 2>/dev/null || true
  sync && mount -o remount,ro / &&
  reboot
'
```

После восстановления проверьте, что на устройстве нет файлов с реальными
ключами в Git-рабочей копии: `runtime.env`, `spotify_api.conf`,
`spotify_oauth.conf`, `start.sh` с ключом должны оставаться только на
устройстве/ноутбуке и в защищённом бэкапе.
