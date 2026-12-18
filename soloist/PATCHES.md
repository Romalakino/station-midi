# Патчи Soloist Station Lite v1.6.2

Локальные патчи для Soloist Station Lite v1.6.2 (Standalone, Яндекс Станция Миди / `cucumber`). Оригинальные файлы до изменений сохранены в `soloist/upstream-original/`. Применённые (пропатченные) версии лежат в `soloist/src/` и `soloist/scripts/`, а копии установленных на устройство скриптов — в `device/data/opt/soloist/`.

## Таблица патчей

| Патч | Изменяемый файл | Что делает |
| --- | --- | --- |
| `0001-soloist-bridge-modes-led-audio-heal.patch` | `soloist/src/soloist-bridge.c` (оригинал: `soloist/upstream-original/soloist-bridge.c`) | Режимы `voice_mode` (`spotify`/`yandex`/`remote`): чтение `VOICE_MODE` и `mode_state`, применение запросов `mode`, TTS-ответы, переключение по фразам, `remote`-команды, деактивация Spotify в Яндекс-режиме (раз в 3 с), `quasar_media_state` (0 idle / 1 paused / 2 native playing) с логом переходов и уступкой Spotify, установка цвета LED по источнику (`4` зелёный Spotify, `7` жёлтый Яндекс, `2` бирюзовый remote), `heal_audio_for_spotify()` с cooldown 3 с и вызовом `control.sh heal-audio`, таймаут главного цикла 33 мс при активной подсветке/нативном воспроизведении, `remove_phrase()` для очистки слова «спотифай» из запроса. |
| `0002-led-subsystem-yellow-source-follow.patch` | `soloist/src/led-subsystem.h` (оригинал: `soloist/upstream-original/led-subsystem.h`) | `led_music_playing()` — единое условие активности подсветки для Spotify на колонке и нативного потока Quasar; `set_led_color_mode_impl()`; поддержка `yellow`/`y` и цвета `7` в парсере `led_state` и запросов LED; автоматическое следование цвета за источником (Spotify `4`, Яндекс Музыка `7`) с логом смены; анализ `g_audio_shm_ptr` только при воспроизведении Spotify на колонке. |
| `0003-soloist-cli-yellow-mode-text.patch` | `soloist/scripts/soloist-cli` (оригинал: `soloist/upstream-original/soloist-cli`) | Тексты `soloist mode spotify`/`yandex` с упоминанием зелёной/жёлтой подсветки; команда `soloist led yellow` (`y`) с записью `y` в `data/requests/led`; обновлённая справка `soloist led` с `yellow`. |
| `0004-control-heal-audio.patch` | `soloist/scripts/control.sh` (оригинал: `soloist/upstream-original/control.sh`) | Новое действие `heal-audio` (разрешено без admission-lock): проверяет `SYSV00000400` в `/proc/<pid>/maps` процессов `soloist`; если Soloist не прикреплён к dmix и в `/proc/sysvipc/shm` есть ключ `1024`, отправляет `SIGTERM` процессам `maind --mediad` (их перезапускает `quasar_launcher2`). |
| `0005-search-and-play-fallback-helper.patch` | `soloist/scripts/search_and_play.sh` (оригинал: `soloist/upstream-original/search_and_play.sh`) | Мягкая проверка ключей Web API (`API_READY`); при отсутствии `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET` или файла `spotify_api.conf` — fallback-запрос `fallback_catalog()` на `http://192.168.1.237:18091/spotify` (`q`, `type`, `explicit`); проверка допустимого URI; преобразование `spotify:track:` → `spotify:station:track:` для радио; воспроизведение через `dispatch_play_fx`; при неудаче — TTS `cfg` + LED `err`. |
| `0006-search-error-tts.patch` | `soloist/src/soloist-bridge.c`, `soloist/scripts/search_and_play.sh` | Различает ошибки fallback-поиска: `fallback_catalog()` читает HTTP-код helper (200/404/503/сеть), при 404 — TTS `notfound` («Не нашёл такую песню в Спотифай»), при 503/сети — `searchfail` («Не получилось найти песню, попробуй ещё раз») вместо общего `cfg` («Нет настроек Спотифай»); в `soloist-bridge.c` добавлены фразы для `notfound` и `searchfail`. |

Оригинальные `soloist/upstream-original/stop.sh` также сохранён для справки (патчами не изменяется). Файлы `start.sh`, `stop.sh`, `S99spotify-connect`, `spotify-search-helper.py` в патчи не входят — это штатные/локальные файлы установки и сервиса.

## Как применить патчи

Патчи — обычные unified diff с путями `soloist/upstream-original/<файл>` → `soloist/src/<файл>` или `soloist/scripts/<файл>`. Применять из корня репозитория после восстановления целевых файлов из `soloist/upstream-original/`:

```sh
cd /home/vlad/station-midi

cp soloist/upstream-original/soloist-bridge.c   soloist/src/soloist-bridge.c
cp soloist/upstream-original/led-subsystem.h    soloist/src/led-subsystem.h
cp soloist/upstream-original/soloist-cli        soloist/scripts/soloist-cli
cp soloist/upstream-original/control.sh         soloist/scripts/control.sh
cp soloist/upstream-original/search_and_play.sh soloist/scripts/search_and_play.sh

for p in soloist/patches/*.patch; do
    patch -p0 --batch --forward < "$p"
done
```

Проверка, что патчи применились без ошибок и дают ожидаемые файлы:

```sh
sha256sum soloist/src/soloist-bridge.c soloist/src/led-subsystem.h \
          soloist/scripts/soloist-cli soloist/scripts/control.sh soloist/scripts/search_and_play.sh
```

Ожидаемые хеши (совпадают с текущими файлами репозитория):

```text
315f293217bea39c7420aeb967c38987c6ba66b4c79d092fcd9f5a1d1da5de4b  soloist/src/soloist-bridge.c
2277a7a0f0f146eae1ffc73eeb8d3dd6aaeed945ef30f54a98eee4b8b0d9b90d  soloist/src/led-subsystem.h
f7f27049b8bfad23b91d3d4610be4b7222887f6d46aaf1b3f26098a008a244ff  soloist/scripts/soloist-cli
c1addb2d7e6cbeef44741a673739591833c0b585ea73dce9fab2b0ef828d5149  soloist/scripts/control.sh
b87b3e76fa92f2f674f865d3c3342181888205e8bcb092233fec6dadc5e710b4  soloist/scripts/search_and_play.sh
```

## Как собрать

Требуется кросс-компилятор под `aarch64`: либо `clang` + `lld` + `llvm-strip` (Makefile сам выберет `clang --target=aarch64-linux-gnu -fuse-ld=lld`, если нет `aarch64-linux-gnu-gcc`), либо `aarch64-linux-gnu-gcc`/`aarch64-linux-gnu-strip`.

```sh
cd /home/vlad/station-midi/soloist
make            # bin/soloist-bridge, lib64/libsoloist_duck.so, lib64/alsa-lib/*шимы*
make clean      # очистка артефактов
make pack-yam YAM_TARGET=cucumber   # пакет .yampkg (если нужен yam-publish)
```

Патчи `0001`, `0002` и `0006` влияют на сборку `bin/soloist-bridge`; `0003`–`0005` — это shell-скрипты, они не компилируются (в `0006` меняются и `soloist-bridge.c`, и `search_and_play.sh`). После сборки и обновления скриптов на устройстве (вне рамок этого репозитория) обновите `/data/opt/soloist/bin/soloist-bridge`, `/data/opt/soloist/bin/soloist-cli`, `/data/opt/soloist/scripts/control.sh`, `/data/opt/soloist/scripts/search_and_play.sh` и перезапустите службу `soloist restart` (или `/etc/init.d/S99spotify-connect restart`). Копии установленных версий скриптов в репозитории находятся в `device/data/opt/soloist/`.
