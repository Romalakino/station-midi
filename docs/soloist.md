# Soloist Station Lite v1.6.2 Standalone на Яндекс Станции Миди (`cucumber`)

Документация по локальной сборке и установке Soloist Station Lite в `/data/opt/soloist` на Яндекс Станции Миди (`cucumber`, `aarch64`), а также по локальным патчам, которые добавляют режимы управления, цветовую индикацию источников, авто-лечение ALSA dmix и fallback-поиск Spotify без ключей Web API.

Версия зафиксирована в `soloist/version`: `v1.6.2`. Установка Standalone, не YAM v2.

## Состав репозитория

| Путь | Назначение |
| --- | --- |
| `soloist/src/` | Пропатченные исходники C-моста (`soloist-bridge.c`), заголовок LED-подсистемы (`led-subsystem.h`), ALSA ducking-шим, rate-шим, shim `audio_metrics`, заголовки IPC/JSON/voice. |
| `soloist/scripts/` | Пропатченные `soloist-cli`, `control.sh`, `search_and_play.sh`, а также штатные скрипты установки/службы/сети/библиотеки/апдейтера. |
| `soloist/patches/` | Пять унифицированных патчей `0001`–`0005` относительно `soloist/upstream-original/`. |
| `soloist/upstream-original/` | Оригинальные файлы до патчей: `soloist-bridge.c`, `led-subsystem.h`, `soloist-cli`, `control.sh`, `search_and_play.sh`, `stop.sh`. |
| `soloist/Makefile` | Кросс-сборка `soloist-bridge`, `libsoloist_duck.so` и ALSA-шимов под `aarch64`. |
| `soloist/docs/` | Англоязычная техническая документация upstream: `VOICE_REQUESTS.md`, `ALICE_DIALOG_LIFECYCLE.md`. |
| `soloist/tests/` | Хостовые тесты C-парсеров, поиска, сети, LED/DSP, admission, TUI, YAM-режима и др. |
| `device/data/opt/soloist/` | Копии файлов, установленных на устройство: `start.sh`, `stop.sh`, `bin/soloist-cli`, `scripts/control.sh`, `scripts/search_and_play.sh`. |
| `device/etc/init.d/S99spotify-connect` | Init-скрипт автозапуска Standalone-службы. |
| `device/etc/asound.conf` | Конфигурация ALSA на Миди: `pcm.mixer` — `dmix` с `ipc_key 1024`, `pcm.speakers`, `pcm.!default`. |
| `services/spotify-search-helper/` | Python-сервис fallback-поиска Spotify URI через Parallel MCP и его systemd-юнит. |

На устройстве установка находится в `/data/opt/soloist`:

- бинарники: `/data/opt/soloist/bin/soloist`, `bin/soloist-bridge`, `bin/curl`, `bin/soloist-cli`;
- библиотеки: `/data/opt/soloist/lib64/` (включая `lib64/alsa-lib/` и `libsoloist_duck.so`);
- скрипты: `/data/opt/soloist/scripts/`;
- запуск/остановка: `/data/opt/soloist/start.sh`, `stop.sh`;
- конфигурация: `/data/opt/soloist/spotify_api.conf`, `spotify-network.conf`;
- данные и runtime-состояние: `/data/opt/soloist/data/`, запросы моста — `/data/opt/soloist/data/requests/`;
- автозапуск: `/etc/init.d/S99spotify-connect`;
- симлинки CLI: `/data/opt/bin/soloist` и `/data/opt/bin/soloistctl` на `bin/soloist-cli`.

`start.sh` содержит Soloist API Key и должен иметь права `700`. В репозитории реальный ключ не хранится: в `device/data/opt/soloist/start.sh` стоит placeholder `spak_your_api_key_here` с возможностью переопределения через `SPOTIFY_API_KEY`. Файл `spotify_api.conf` с ключами Web API/OAuth также не должен попадать в репозиторий (на устройстве — `chmod 600`).

## Что пропатчено

Подробная таблица патчей и инструкция по применению — в `soloist/PATCHES.md`.

### 1. Режимы `voice_mode`: `spotify` / `yandex` / `remote`

В `soloist-bridge.c` добавлено постоянное состояние режима:

- `VOICE_MODE_SPOTIFY = 0` — обычный режим: поиск и управление Spotify идут на самой колонке;
- `VOICE_MODE_YANDEX = 1` — голосовой перехват и кнопки отключены, команды уходят Алисе; ручной каст из приложения Spotify продолжает работать;
- `VOICE_MODE_REMOTE = 2` — «пульт»: команды `next`, `prev`, `pause`, `shuffle`, `repeat`, поиск (`search-remote`) управляют текущим активным устройством Spotify (ПК/телефон), не перехватывая сессию на колонку.

Хранение и синхронизация:

- начальное значение читается из `spotify_api.conf` (`VOICE_MODE=...`);
- runtime-состояние хранится в `/data/opt/soloist/data/requests/mode_state` и имеет приоритет над конфигом при старте;
- CLI `soloist mode <spotify|yandex|remote>` пишет `mode_state` и файл-запрос `data/requests/mode`; мост опрашивает `mode` (`check_mode_request`), применяет режим (`apply_voice_mode`) и обновляет `mode_state`;
- `control.sh activate` после успешного `activate` также выставляет `mode_state=spotify` и `mode=spotify`;
- голосовые фразы обрабатываются в `parse_voice_mode_command`: «режим спотифай/яндекс/пульт», «переключись на …», «какой режим» (ответ через TTS Алисы: «Режим Спотифай», «Режим Яндекс», «Режим пульта» / «Сейчас режим …»);
- фраза «играй здесь» / «переключи на колонку» / «перенеси сюда» (`is_claim_speaker_command`) переводит активную сессию Spotify на колонку и при необходимости переключает режим на `spotify`.

Особенности режимов:

- в `yandex` мост не перехватывает голос и аппаратные кнопки (кроме громкости), а при активной локальной Spotify-сессии раз в 3 секунды отправляет `deactivate` (с защитой от частых вызовов `last_yandex_deactivate_ms`);
- при упоминании «спотифай»/«spotify» в фразе в Яндекс-режиме мост автоматически переключается в `spotify` и вырезает это слово из запроса;
- при возврате в `spotify` вызывается `heal_audio_for_spotify()`, а если предыдущий режим был не `spotify` и есть текущий трек — отправляется `activate`;
- в `remote` поиск уходит в `search-remote`, а команды воспроизведения — в `play-remote`/`toggle-remote`; перехват сессии на колонку не выполняется до явной команды «играй здесь» или переключения режима.

### 2. Подсветка LED

В `led-subsystem.h` и `soloist-bridge.c`:

- добавлен режим цвета `g_led_color_mode = 4` — зелёный Spotify, `7` — жёлтый Яндекс Музыка (`2` — бирюзовый для remote);
- добавлена функция `led_music_playing()`: подсветка считается активной, если играет Spotify на колонке (`voice_mode != yandex && playback_status == 1 && spotify_device_is_active`) или играет нативный медиапоток Quasar (`yandex_music_active || voice_mode == yandex`, и `quasar_media_state == 2`);
- в `set_led_mode_color_impl`/`set_led_mode_color` цвет переключается при смене режима и при переходах источник-аудио;
- в рендере эквалайзера цвет автоматически следует за фактическим источником: при нативном воспроизведении Яндекса выставляется `7` (жёлтый), при воспроизведении Spotify на колонке — `4` (зелёный); смена цвета логируется в `/tmp/soloist-bridge.log` (`LED color: yellow (Yandex Music)` / `LED color: green (Spotify)`);
- анализ аудио-буфера `g_audio_shm_ptr` для эквалайзера выполняется только когда играет Spotify на колонке; для нативного источника используется штатная анимация;
- в CLI добавлен цвет `soloist led yellow` (и короткий `y`): пишет `y` в `data/requests/led`, что выставляет `g_led_color_mode = 7`; парсер LED-запросов понимает `yellow`/`y` и в `led_state`;
- в CLI обновлены тексты `soloist mode spotify` и `soloist mode yandex` (упоминание зелёной/жёлтой подсветки) и справка `soloist led` (добавлен `yellow`).
- добавлена аренда кольца `/tmp/led.owner`: `led_foreign_owner()` в `led-subsystem.h` проверяет запись `quasar <unix_ms>` (CLOCK_REALTIME, TTL 1.5 с) и на это время Soloist не пишет в sysfs, сбрасывает кэш цветов и откладывает FX; после освобождения/истечения аренды эквалайзер возвращается;
- добавлен self-heal триггера: `led_heal_ring_tick()` раз в 2 с при отсутствии аренды, активного FX и музыки проверяет `trigger` и при `[none]` вызывает `led_all_off()`, возвращая `ledfb-ring` (актуально для cucumber/plum после `kill -9` или сбоя);
- `stop.sh` при остановке очищает кольцо и возвращает `ledfb-ring`, если нет активной аренды Quasar Bridge; `start.sh`/`soloist-ram-guard.sh` ограничивают размер `/tmp/soloist*.log` (256 КБ / 500 строк) и выставляют `umask 077`.

Примечание: при активном воспроизведении авто-выбор цвета по источнику имеет приоритет над ручным выбором цвета, поэтому `soloist led white|green|yellow` действует как выбор до/вне автоподсветки.

### 3. `quasar_media_state`

В `soloist-bridge.c` добавлено состояние `quasar_media_state`:

- `0` — idle, `1` — paused, `2` — нативное медиа играет (Яндекс Музыка / Радио / Bluetooth);
- значение приходит из Quasar IPC (`parse_quasar_io_media_state`), переходы логируются: `Quasar media state -> playing|paused|idle`;
- при переходе в `2`, если ещё не был активен `yandex_music_active`, мост уступает Spotify: ставит `yandex_music_active = 1`, `spotify_is_active = 0`, цвет `7`, чистит LED-анимации и при локальной сессии отправляет `deactivate`;
- `quasar_media_state` используется в `led_music_playing()` и в выборе таймаута главного цикла: при активной подсветке/игре таймаут 16 мс для анимаций или 33 мс для эквалайзера, иначе 50 мс.

### 4. Деактивация Spotify в Яндекс-режиме

- При входе в `yandex` (`apply_voice_mode`) мост помечает `yandex_music_active = 1`, сбрасывает `spotify_is_active = 0`, очищает LED-анимации и при локальной сессии вызывает `control.sh deactivate` (пауза + `ctl deactivate`).
- В основном цикле при `voice_mode == yandex` и `spotify_device_is_active` периодически (не чаще раза в 3 с) повторяется `deactivate`, чтобы Spotify не оставался активным устройством после ручных действий или переподключений.
- При `quasar_media_state == 2` и не-Yandex-режиме Spotify также уступает нативному потоку.

### 5. Авто-лечение конфликта dmix `ipc_key 1024` (`heal-audio`)

Причина: на Миди системный `libasound 1.2.10` (процесс `maind --mediad`) и встроенный в Soloist `libasound 1.2.14` не могут корректно разделить один и тот же dmix-сегмент System V с ключом `1024` из `/etc/asound.conf`. Soloist не прикрепляется к dmix и звук не выходит, хотя сессия считается играющей.

Решение:

- в `control.sh` добавлено действие `heal-audio` (без admission-lock, в списке разрешённых команд);
- проверяется, прикреплён ли Soloist к dmix: для каждого PID из `pidof soloist` ищется строка `SYSV00000400` (ключ `0x400 = 1024`) в `/proc/<pid>/maps`; если прикреплён — выход `0`;
- если не прикреплён и в `/proc/sysvipc/shm` есть сегмент с ключом `1024`, всем процессам `maind --mediad` отправляется `SIGTERM` (`kill -TERM`); `quasar_launcher2` перезапускает `mediad` автоматически;
- в `soloist-bridge.c` добавлена `heal_audio_for_spotify()` с cooldown 3000 мс (`last_audio_heal_ms`): она вызывает `control.sh heal-audio` при возврате/переходе в Spotify, при `activate`, поиске/воспроизведении и при подтверждении активности устройства Spotify;
- вызов безопасен и идемпотентен: при уже подключённом Soloist или отсутствии сегмента `1024` ничего не делает.

Проверка вручную:

```sh
# есть ли сегмент dmix 1024
awk '$1 == 1024' /proc/sysvipc/shm

# прикреплён ли Soloist к dmix (SYSV00000400)
for p in $(pidof soloist); do grep -H SYSV00000400 /proc/$p/maps; done

# диагностика в CLI
soloist doctor
```

В `soloist doctor` выводятся `ALSA SHM 1024 bytes` и состояние `ALSA ducking hook`/`Audio rate shim`/`ALSA yield marker`.

### 6. Fallback-поиск Spotify через `spotify-search-helper`

В `search_and_play.sh`:

- наличие ключей проверяется мягко: если `spotify_api.conf` отсутствует или `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET` пусты, `API_READY=0`;
- вместо немедленной ошибки вызывается `fallback_catalog()`: HTTP GET на `http://192.168.1.237:18091/spotify` с параметрами `q` (поисковый запрос), `type` (`track|artist|album|playlist`), `explicit` (`0|1`), `curl --connect-timeout 3 --max-time 30`; скрипт различает HTTP-код helper: `404` → TTS `notfound` («Не нашёл такую песню в Спотифай»), `503`/сеть → `searchfail` («Не получилось найти песню, попробуй ещё раз»);
- принимается только ответ, начинающийся с `spotify:track:`, `spotify:artist:`, `spotify:album:` или `spotify:playlist:`;
- для радио (`RADIO=1`) `spotify:track:<id>` преобразуется в `spotify:station:track:<id>`, иначе ошибка «No usable radio seed track»;
- найденный URI передаётся в `dispatch_play_fx` (обычное воспроизведение/очередь/remote), при неудаче — TTS-ошибка `cfg`, LED-анимация `err`, код выхода `1`.

**Свой плейлист / любимое:** фразы «мой плейлист», «моя музыка», «мои треки», «мои песни», «любимое», «моё любимое», «мои любимые», «любимая музыка» (а также «любимые треки», «мне нравится», «избранное») ведут в ветку favorites: `search_and_play.sh` читает `/data/opt/soloist/data/favorites.uri` и играет указанный плейлист через `dispatch_play_fx`. Сейчас там прописан публичный плейлист пользователя `spotify:playlist:10bkfLzRxeU3CwDHsVAaXt` («музыка»); файл лежит в `device/data/opt/soloist/data/favorites.uri`.

Сервис `services/spotify-search-helper/spotify-search-helper.py`:

- Python HTTP-сервер (ThreadingHTTPServer), по умолчанию слушает `0.0.0.0:18091` (`SPOTIFY_HELPER_LISTEN`);
- эндпоинты: `GET /health` → `ok`, `GET /spotify?q=...&type=...&explicit=...` → `spotify:<type>:<id>` или `404`;
- ищет через Parallel MCP `web_search` (`PARALLEL_MCP_URL`, по умолчанию `https://mcp.parallel.ai/mcp`) через прокси `PARALLEL_MCP_PROXY` (по умолчанию `http://192.168.1.237:11085`), таймаут `PARALLEL_MCP_TIMEOUT=20`;
- нормализует запрос (нижний регистр, `ё→е`, транслитерация кириллицы), сравнивает токены/заголовки (префиксы и `difflib` ≥ 0.65), извлекает ссылки `open.spotify.com/{track,artist,album,playlist}/<id>` из результатов и описаний, выбирает URI с учётом `type` и `explicit`;
- кэширует результаты на `SPOTIFY_HELPER_CACHE_TTL=600` секунд;
- не содержит ключей Spotify и токенов; systemd-юнит `spotify-search-helper.service` запускает его на хосте от пользователя `vladd` с `Restart=on-failure`.

### 7. Сборка `soloist-bridge` и шимов

`Makefile` собирает:

- `bin/soloist-bridge` — статический freestanding-бинарник из `src/soloist-bridge.c` (`-O2 -nostdlib -static -fno-stack-protector -fno-builtin`), затем `strip -s`;
- `lib64/libsoloist_duck.so` — `LD_PRELOAD`-шим ducking для apulse (`soloist_duck.c`, version script `soloist_duck.map`);
- `lib64/alsa-lib/libasound_module_rate_speexrate_medium.so` и симлинки `speexrate*`/`samplerate*` на него (`rate_samplerate.c`, freestanding);
- `lib64/alsa-lib/libasound_module_pcm_audio_metrics.so` — pass-through шим для 64-битного `audio_metrics` (`audio_metrics_passthrough.c`, freestanding).

Компилятор выбирается в Makefile:

- если в `PATH` нет `aarch64-linux-gnu-gcc`, используется `CC = clang --target=aarch64-linux-gnu -fuse-ld=lld`, `STRIP = llvm-strip`;
- иначе `CC = aarch64-linux-gnu-gcc`, `STRIP = aarch64-linux-gnu-strip`.

Команды:

```sh
cd soloist
make            # собрать все цели
make clean      # удалить артефакты
make pack-yam YAM_TARGET=cucumber   # .yampkg (требуется yam-publish)
```

### 8. Установка и файлы на устройстве

Standalone-установщик `soloist/install.sh` (запускается от root на колонке, только `aarch64`):

- копирует `bin/soloist`, `bin/soloist-bridge`, `bin/curl`, `lib64/*`, `scripts/*`, `stop.sh`, `status.sh`, `uninstall.sh`, `soloist-cli` (в `bin/`), создаёт симлинки `/data/opt/bin/soloist` и `soloistctl`;
- генерирует `/data/opt/soloist/start.sh` с правами `700` (в нём API Key), копирует `spotify_api.conf(.example)`, `spotify-network.conf.example`;
- устанавливает `/etc/init.d/S99spotify-connect`;
- запускает службу и проверяет ответ плеера на `127.0.0.1:9090`.

`S99spotify-connect` поддерживает `start|stop|restart`: `start` запускает `/data/opt/soloist/start.sh` в фоне, `stop` вызывает `stop.sh`.

`start.sh` на Миди:

- чистит `PATH`, сбрасывает `LD_LIBRARY_PATH`/`LD_PRELOAD`, чтобы Entware `/opt` не конфликтовал со встроенной glibc;
- создаёт каталоги кэша и симлинк `data/cache/Storage -> /tmp/soloist_cache/Storage` (кэш в tmpfs);
- при необходимости включает zram swap 64 МБ;
- ждёт сеть (`wlan0`, ping `1.1.1.1`/`8.8.8.8`) и корректное время (≥2025);
- определяет `CARD_NAME` из `/proc/asound/cards`; для Миди (`cucumber`, `amlogic,a5`) выставляет `APULSE_PLAYBACK_DEVICE=plug:default`, `APULSE_EXTERNAL_VOLUME=1` (для `plum` — отдельный `soloist48`/`sysdefault` и `APULSE_EXTERNAL_VOLUME=0`);
- синхронизирует начальную громкость с `amixer get Master`;
- запускает `bin/soloist` с `-n "Yandex Station Midi" -k "$API_KEY" -D /data/opt/soloist/data -C /tmp/soloist_cache -w 127.0.0.1:9090 --initial-volume "$INIT_VOL"`, пишет PID в `data/soloist.pid`, лог — `/tmp/soloist.log`;
- запускает `bin/soloist-bridge` (лог `/tmp/soloist-bridge.log`, PID в `data/bridge.pid`);
- запускает `scripts/soloist-ram-guard.sh` (активация после логина, периодический `spotify-network.sh check` и `clean-cache`, PID в `data/ram_guard.pid`).

`stop.sh` аккуратно завершает `soloist-bridge`, `soloist`, `ram_guard` по PID-файлам с проверкой `comm`/`cmdline` (защита от переиспользования PID), добивает только реальные `bin/soloist`, удаляет `/tmp/soloist.yield` и запускает миграторы `migrate-standalone-guard.sh`/`migrate-standalone-start.sh`.

### 9. Переменные окружения

| Переменная | Значение / назначение |
| --- | --- |
| `APULSE_PLAYBACK_DEVICE` | `plug:default` на Миди (через `pcm.!default` из `/etc/asound.conf`); для `plum` — `soloist48`/`sysdefault:CARD=...`. |
| `APULSE_EXTERNAL_VOLUME` | `1` на Миди (громкость управляется ALSA Master/`amixer`); `0` на `plum`. |
| `ALSA_PLUGIN_DIR` | `/data/opt/soloist/lib64/alsa-lib` — подключает 64-битные шимы `rate_speexrate` и `audio_metrics` для bundled libasound. |
| `APULSE_YIELD_PATH` | `/tmp/soloist.yield` — маркер уступки аудио-устройства (Алиса/кнопки громкости). |
| `DUCK_PRELOAD` / `LD_PRELOAD` | `/data/opt/soloist/lib64/libsoloist_duck.so` — плавное приглушение Spotify при работе Алисы; подключается только если файл существует. |
| `LD_LIBRARY_PATH` | `/data/opt/soloist/lib64` — bundled glibc/libasound 1.2.14 для процесса `soloist`. |
| `APULSE_DIAG` | `0` — отключение диагностики apulse. |
| `CURL_CA_BUNDLE`, `SSL_CERT_FILE` | `/etc/ssl/certs/ca-certificates.crt`. |
| `MALLOC_ARENA_MAX`, `MALLOC_TRIM_THRESHOLD_`, `MALLOC_MMAP_THRESHOLD_` | `1`, `131072`, `131072` — снижение потребления памяти на колонке. |
| `SPOTIFY_API_KEY` | Необязательное переопределение ключа Soloist для `start.sh`; в репозитории используется placeholder. |
| `SOLOIST_DUCK_PATH` | Путь к shared memory ducking (по умолчанию задаётся `duck_shm.h`). |
| `SPOTIFY_HELPER_LISTEN` | Адрес/порт fallback-хелпера, по умолчанию `0.0.0.0:18091`. |
| `PARALLEL_MCP_URL`, `PARALLEL_MCP_PROXY`, `PARALLEL_MCP_TIMEOUT` | Параметры Parallel MCP для `spotify-search-helper.py`. |
| `SPOTIFY_HELPER_CACHE_TTL` | TTL кэша хелпера, по умолчанию `600` с. |

### 10. Команды CLI/ctl и проверки

Основные команды (`soloist` = `bin/soloist-cli`):

```sh
soloist mode status
soloist mode spotify|yandex|remote
soloist led on|off|white|rainbow|cyan|green|yellow|fx on|fx off|status
soloist status
soloist doctor [--offline]
soloist logs [bridge|search|library]
soloist start|stop|restart
soloist network [status|auto|off|check]
soloist auth [status|off]
soloist setup [--linear]
```

Низкоуровневые команды и проверки:

```sh
# состояние режима и запросы моста
cat /data/opt/soloist/data/requests/mode_state
cat /data/opt/soloist/data/requests/led_state

# ручной запуск лечения аудио
sh /data/opt/soloist/scripts/control.sh heal-audio

# поиск в режиме пульта (на активном устройстве Spotify)
sh /data/opt/soloist/scripts/control.sh search-remote "запрос"

# прямой ctl к плееру
LD_LIBRARY_PATH=/data/opt/soloist/lib64 \
  /data/opt/soloist/bin/soloist ctl -w 127.0.0.1:9090 status
LD_LIBRARY_PATH=/data/opt/soloist/lib64 \
  /data/opt/soloist/bin/soloist ctl -w 127.0.0.1:9090 now

# логи патчей
grep -E 'Voice mode|LED color|Quasar media state|deactivating Spotify|heal' /tmp/soloist-bridge.log

# fallback-хелпер
curl -s http://127.0.0.1:18091/health
curl -s -G --data-urlencode 'q=Кино' --data-urlencode 'type=artist' http://127.0.0.1:18091/spotify
```

Хостовые тесты (из `soloist/`):

```sh
sh tests/test_requests.sh
python3 tests/test_voice.py
python3 tests/test_led_and_cache.py
python3 tests/test_yam_mode.py
python3 tests/test_network.py
```

### 11. Известные особенности

- **Конфликт `libasound 1.2.10` / `1.2.14` и dmix `ipc_key 1024`.** Системный `mediad` использует 32-битный/системный `libasound 1.2.10`, Soloist — bundled 64-битный `libasound 1.2.14`. Оба пытаются открыть dmix с ключом `1024`; Soloist может не подключиться к сегменту, и звук пропадает при формально играющей сессии. Лечится автоматически через `heal-audio` (см. выше) и вручную командой `control.sh heal-audio`; `quasar_launcher2` перезапускает `maind --mediad` после `SIGTERM`.
- **Предупреждение `wrong ELF class`.** Может появляться при попытке запустить/прочитать бинарник или библиотеку другой разрядности: например, 32-битные системные ALSA-плагины на 64-битном rootfs, либо ARM64-бинарники Soloist хостовыми утилитами/несовместимым динамическим загрузчиком. На работу на самой колонке это не влияет: Soloist запускается с bundled `lib64` (`LD_LIBRARY_PATH=/data/opt/soloist/lib64`) и 64-битными шимами из `lib64/alsa-lib`. Для проверки архитектуры используйте `file`/`readelf` на устройстве, а не запуск ARM64-бинарника на x86_64-хосте.
- **Автоподсветка следует источнику.** В активном воспроизведении цвет принудительно выставляется по источнику (Spotify — зелёный `4`, Яндекс Музыка — жёлтый `7`), поэтому ручной `soloist led ...` может быть перекрыт при старте/смене источника; это ожидаемое поведение патча `0002`.
- **Fallback-поиск требует доступности хоста с `spotify-search-helper`.** В `search_and_play.sh` адрес зашит как `http://192.168.1.237:18091/spotify`; при недоступности хелпера и отсутствии ключей Web API голосовой поиск завершается ошибкой `cfg`, а обычный Spotify Connect продолжает работать.
- **Кэш и PID-файлы в `/data`.** `data/cache/Storage` — симлинк в tmpfs `/tmp/soloist_cache/Storage`; `stop.sh` проверяет принадлежность PID перед завершением, так как PID-файлы переживают перезагрузку.
- **Оригиналы и патчи.** Изменения хранятся в виде пяти патчей и уже применены к файлам в `soloist/src/` и `soloist/scripts/`; копии установленных скриптов лежат в `device/data/opt/soloist/`. Оригиналы для сравнения — в `soloist/upstream-original/`.
