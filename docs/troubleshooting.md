# Диагностика и решение проблем

Ниже — типичные сбои station-midi, причины и команды проверки. Команды на колонке выполняются через ADB/SSH (root); на хосте — под пользователем с доступом к systemd (`sudo` при необходимости).

## 1. Нет звука Spotify после Яндекс Музыки

**Симптом:** Spotify показывает «играет», позиция трека идёт, но из колонки тишина; обычно после прослушивания Яндекс Музыки/радио или после перезагрузки.

**Причина:** на Станции Миди системный `maind --mediad` (libasound 1.2.10) и Soloist (встроенная libasound 1.2.14) не могут одновременно открыть `dmix` с `ipc_key 1024` (`pcm.mixer` в `/etc/asound.conf`). Если `mediad` первым создал/удерживает SysV-сегмент `1024` (`SYSV00000400`), Soloist не подключается к dmix.

**Диагностика на колонке:**

```sh
# есть ли сегмент dmix 1024
awk '$1 == 1024 {print}' /proc/sysvipc/shm

# подключился ли Soloist к dmix (должен быть SYSV00000400)
for p in $(pidof soloist); do echo "== $p"; grep SYSV00000400 /proc/$p/maps; done

# кто держит mediad
ps | grep 'maind --mediad' | grep -v grep

# последние события Soloist
tail -n 50 /tmp/soloist-bridge.log
tail -n 50 /tmp/soloist.log
```

**Решение:**

1. Штатный путь — `heal-audio` (bridge вызывает его сам при переключении на Spotify/поиске, но можно вручную):
   ```sh
   sh /data/opt/soloist/scripts/control.sh heal-audio
   ```
   Логика: если Soloist ещё не в dmix и сегмент `1024` существует, скрипт отправляет `SIGTERM` процессам `maind --mediad`; `quasar_launcher2` перезапускает их, освобождая dmix.
2. Если нужно вручную:
   ```sh
   for mp in $(ps | awk '/maind --mediad/ && !/awk/ {print $1}'); do kill -TERM "$mp"; done
   ```
   Не используйте `kill -9` без необходимости: `mediad` должен корректно закрыть ALSA.
3. Перезапустите воспроизведение Spotify (или `soloist restart`, если плеер завис). Проверьте, что `soloist` появился в `/proc/<pid>/maps` с `SYSV00000400`, а звук вернулся.

**Если не помогло:** проверьте, что в `/etc/asound.conf` действительно `ipc_key 1024`, что `ALSA_PLUGIN_DIR=/data/opt/soloist/lib64/alsa-lib` задан в `start.sh`/`soloist-service.sh`, и что в `/tmp/soloist-bridge.log` нет сообщений `Alice TTS cancelled: ALSA SHM still present`. В крайнем случае `sh /etc/init.d/S99spotify-connect restart` и повторный `heal-audio`.

## 2. «Сейчас не получилось получить ответ локальной модели» на длинный вопрос

**Симптом:** на вопрос модель отвечает фразой «Сейчас не получилось получить ответ локальной модели.», хотя прокси вернул HTTP 200.

**Причина:** модель `deepseek-v4.1-flash` возвращает `reasoning_content`, который расходует лимит `max_tokens`. В коде Chat Completions по умолчанию стоит `max_tokens: 1024`; на некоторых вопросах reasoning занимает весь бюджет, приходит `finish_reason: "length"` с пустым `content`, и Quasar Bridge считает это ошибкой. Проверено запросом с тем же контекстом: один из 4 запросов вернул `finish_reason=length`, `content_len=0`, `reason_len=3172`.

**Что сделано:** в `device/data/opt/quasar-bridge/config.json` в `llm_chat_parameters` добавлено `"max_tokens": 4096` (рядом с `reasoning_effort: minimal`). После перезапуска 4 повторных запроса подряд завершились `finish_reason=stop` с нормальным ответом.

**Проверка:**

```sh
grep -A4 '"llm_chat_parameters"' /data/opt/quasar-bridge/config.json
# ожидается max_tokens: 4096
sh /data/opt/quasar-bridge/app/control.sh restart
```

## 3. На «привет» Алиса издаёт звук, но не говорит / уходит не туда

**Симптом:** на «Алиса, привет» колонка играет звук («Окей, поехали.»), но не произносит ответ; раньше ASR также мог расслышать «свет» или «чай».

**Причина:** при отправке «привет» в Яндекс облако возвращало `speech: <speaker audio="alice-iot-sounds-scenario.opus">` с текстом «Окей, поехали.» — срабатывал локальный IoT-сценарий (`/data/quasar/data/iot_scenarios.lmdb`, кадр `alice.iot.scenario.activity`). Правило `greetings_and_short_asr` отправляло приветствия и короткие слова в Яндекс, поэтому они попадали в этот сценарий.

**Что сделано:** правило `greetings_and_short_asr` удалено из `device/data/opt/quasar-bridge/config.json`. Теперь «привет», «свет», «чай» идут по `default_route: llm`, и модель отвечает текстом.

**Проверка маршрута:**

```sh
sh /data/opt/quasar-bridge/app/start.sh -route "привет"
# ожидается route=llm, source=default
sh /data/opt/quasar-bridge/app/start.sh -query "Привет"
# ожидается Route=llm и текстовый ответ, например «Привет! Чем могу помочь?»
```

Если снова хочется отправлять приветствия в Яндекс — сначала уберите/отключите IoT-сценарий в Яндекс приложении (Умный дом → Сценарии), иначе звук без речи вернётся.

## 4. LLM отвечает про умный дом (умный дом отключён)

**Симптом:** на «Алиса, выключи свет в спальне» или «горит ли свет?» отвечает LLM текстом, а не Алиса/Home Assistant; устройства не переключаются.

**Причина:** Home Assistant в этой конфигурации **отключён**:
- в `runtime.env` `QUASAR_HOME_MCP_URL=""` (пусто);
- в `config.json` нет правила `home_devices`, маршрут `home` не используется;
- `default_route` — `llm`, поэтому фразы, не попавшие в `yandex`-правила, уходят в LLM. В коде QB при пустом `QUASAR_HOME_MCP_URL` маршрут `home` принудительно превращается в `yandex` (`home_disabled`), но только если правило вообще выбрало `home`.

**Что делать:**

- Если управление умным домом не нужно — это ожидаемое поведение; можно добавить фразы умного дома в `yandex`-правило (или отдельное правило с маршрутом `yandex`), чтобы на них отвечала Алиса, а не LLM.
- Если управление нужно — настроить Home Assistant MCP:
  1. прописать `QUASAR_HOME_MCP_URL=https://<ваш-ha>/mcp/...` в `/data/opt/quasar-bridge/runtime.env`;
  2. добавить в `config.json` правило `home_devices` с маршрутом `home` (по образцу `quasar-bridge/config.example.json`);
  3. перезапустить QB и проверить: `sh /data/opt/quasar-bridge/app/control.sh check-backends` (должно показать `Home Assistant: N entities`).
- Проверить текущий статус: `wget -qO- http://127.0.0.1:8443/healthz` — поле `home_assistant_enabled` должно быть `false` (сейчас так и есть).

## 5. 401 от AgentRouter

**Симптом:** в логах QB `LLM check failed` / `LLM returned ...` / HTTP 401; голосовой ответ не приходит или приходит ошибка.

**Причина:** AgentRouter отклоняет запросы с некоторыми `User-Agent` (в частности, стандартным Go-клиентом). Поэтому QB ходит не напрямую, а через `agentrouter-ua-proxy` на `192.168.1.237:18090`, который подменяет `User-Agent` на `opencode/2.3.2`.

**Диагностика:**

```sh
# на хосте
systemctl status agentrouter-ua-proxy --no-pager
journalctl -u agentrouter-ua-proxy -n 50 --no-pager
ss -ltnp | grep 18090

# проверка ключа/прокси с хоста (ключ подставьте из runtime.env, не светите в истории)
curl -sS -D- http://192.168.1.237:18090/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -H "Authorization: Bearer $QUASAR_LLM_API_KEY" \
  -d '{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"ping"}],"max_tokens":5}'
```

**Решение:**

1. Убедиться, что `agentrouter-ua-proxy` запущен и слушает `:18090`; при необходимости `sudo systemctl restart agentrouter-ua-proxy`.
2. Проверить, что в `/data/opt/quasar-bridge/runtime.env`:
   - `QUASAR_LLM_API_KEY` — действующий ключ (не плейсхолдер `sk-your-agentrouter-key`), файл `chmod 600`;
   - `QUASAR_LLM_BASE_URL="http://192.168.1.237:18090/v1"` (в `config.json` `llm_base_url` уже такой);
   - `NO_PROXY` содержит `192.168.1.237` и `192.168.1.0/24`, чтобы запрос к прокси не уходил во внешний прокси.
3. На колонке: `sh /data/opt/quasar-bridge/app/control.sh check-backends` (проверка LLM) и `tail -n 50 /data/opt/quasar-bridge/service.log`.
4. Если 401 остаётся при рабочем прокси — проверьте ключ/баланс в AgentRouter; прокси не подменяет `Authorization`.

## 6. MCP недоступен (прокси `192.168.1.237:11085`)

**Симптом:** LLM отвечает без веб-поиска; в логах QB `mcp_server ... ready=false`, `MCP check failed`, `MCP connection or initialization failed`; `web_search`/`web_fetch` отсутствуют.

**Причина:** Parallel MCP (`https://mcp.parallel.ai/mcp`) доступен только через HTTP-прокси `192.168.1.237:11085`. Прокси задаётся в `runtime.env` QB (`HTTPS_PROXY`/`HTTP_PROXY`) и в `PARALLEL_MCP_PROXY` для `spotify-search-helper`. Если прокси недоступен/не пускает `mcp.parallel.ai` или в `NO_PROXY` ошибочно попал `parallel.ai`, MCP не подключится.

**Диагностика:**

```sh
# на хосте
systemctl status spotify-search-helper --no-pager
curl -sS -x http://192.168.1.237:11085 -I https://mcp.parallel.ai/mcp | head
env | grep -i proxy

# на колонке
grep -E 'PROXY|NO_PROXY' /data/opt/quasar-bridge/runtime.env
tail -n 100 /data/opt/quasar-bridge/service.log | grep -i mcp
sh /data/opt/quasar-bridge/app/start.sh -check-mcp
```

**Решение:**

1. Проверить доступность прокси с хоста: `curl -x http://192.168.1.237:11085 -I https://mcp.parallel.ai/mcp` (ожидается HTTP-ответ, не таймаут).
2. Убедиться, что в `runtime.env`:
   ```sh
   HTTPS_PROXY="http://192.168.1.237:11085"
   HTTP_PROXY="http://192.168.1.237:11085"
   NO_PROXY="127.0.0.1,localhost,192.168.1.0/24,192.168.1.139,192.168.1.237,.yandex.net,.yandex.ru,.yandex.com,yandex.net,yandex.ru,yandex.com,uniproxy.alice.yandex.net,uniproxy-quic.alice.yandex.net"
   ```
   `mcp.parallel.ai` не должен быть в `NO_PROXY`.
3. Перезапустить QB (`sh /data/opt/quasar-bridge/app/control.sh restart`) и проверить `-check-mcp` / `/healthz` (`mcp_servers_configured`).
4. Если MCP недоступен временно, LLM всё равно отвечает без инструментов — это штатный degrade; при постоянной ошибке проверьте прокси/файрвол.

## 7. Soloist не ищет треки (fallback `spotify-search-helper :18091`)

**Симптом:** голосовая команда «включи песню …» не запускает трек; в `/tmp/soloist-search.log` есть `[search] Spotify API keys not set; trying fallback search helper`, затем `Missing Spotify API keys and fallback helper failed` или `not found`.

**Причина:** в `spotify_api.conf` нет `SPOTIFY_CLIENT_ID`/`SPOTIFY_CLIENT_SECRET`, поэтому `search_and_play.sh` использует fallback-помощник на `http://192.168.1.237:18091/spotify`. Помощник обращается к Parallel MCP через прокси `192.168.1.237:11085` и возвращает `spotify:` URI. Если сервис не запущен, недоступен с колонки, не проходит прокси или не находит ссылку — поиск не срабатывает.

**Диагностика:**

```sh
# на хосте
systemctl status spotify-search-helper --no-pager
journalctl -u spotify-search-helper -n 50 --no-pager
curl -fsS http://127.0.0.1:18091/health
curl -sS 'http://127.0.0.1:18091/spotify?q=Кино%20Группа%20крови&type=track'

# на колонке
curl -sS -m 25 'http://192.168.1.237:18091/spotify?q=Кино%20Группа%20крови&type=track'
tail -n 80 /tmp/soloist-search.log
```

**Решение:**

1. Убедиться, что `spotify-search-helper` запущен (`sudo systemctl enable --now spotify-search-helper`) и слушает `0.0.0.0:18091` (`ss -ltnp | grep 18091`).
2. Проверить, что колонка видит хост `192.168.1.237:18091`: firewall/ufw на хосте должен разрешать этот порт только со Станции; адрес в `search_and_play.sh` (`fallback_catalog`) жёстко указывает на `192.168.1.237:18091`.
3. Проверить прокси для helper: в unit-файле `Environment=PARALLEL_MCP_PROXY=http://192.168.1.237:11085`; прокси должен пускать `mcp.parallel.ai` (см. раздел 5).
4. Помощник ищет через `web_search` (`site:open.spotify.com ...`) и выбирает кандидата по названию; для редких/неоднозначных запросов возможен `404 not found` — сформулируйте точнее или добавьте ключи Spotify Web API в `spotify_api.conf` (тогда fallback не используется).
5. Перезапустите сервис после правок: `sudo systemctl restart spotify-search-helper`.

## 8. Предупреждение `wrong ELF class`

**Симптом:** в логах/консоли встречается `wrong ELF class: ELFCLASS32/ELFCLASS64` при запуске `soloist`, `soloist-cli` или системных утилит.

**Причина:** запуск 32-битного бинарника 64-битным загрузчиком (или наоборот), либо унаследованный `LD_LIBRARY_PATH`/`LD_PRELOAD` с чужими/неподходящими библиотеками (например, `/opt` Entware или 32-битный `libasound`). Soloist на Станции Миди — `aarch64` (64 бит), а его встроенные библиотеки лежат в `/data/opt/soloist/lib64`; их нельзя подсовывать системным `sh`/`curl`/`amixer`.

**Проверка и исправление:**

```sh
uname -m                                    # ожидается aarch64
file /data/opt/soloist/bin/soloist          # ELF 64-bit LSB ... ARM aarch64
file /data/opt/soloist/bin/curl
echo "$LD_LIBRARY_PATH | $LD_PRELOAD"       # не должно быть глобально задано
```

- Не экспортируйте `LD_LIBRARY_PATH`/`LD_PRELOAD` глобально в профиле/init-скриптах. Скрипты Soloist сами делают `unset LD_LIBRARY_PATH LD_PRELOAD` для shell/HTTP-утилит и передают `lib64` только процессу `bin/soloist` (при необходимости — через встроенный `ld-linux-aarch64.so.1`).
- Запускайте `soloist`/`soloist-cli` штатно (`/data/opt/soloist/bin/soloist-cli`), а не вручную с чужим `LD_LIBRARY_PATH`.
- Если предупреждение идёт от системной утилиты — проверьте, что вы не запускаете её через 32-битный загрузчик/Entware-окружение; для `soloist` используйте только его `bin/` и `lib64/`.
- Само по себе предупреждение от неиспользуемого пути обычно не ломает звук, но лучше устранить причину: смешение библиотек часто приводит к `snd_pcm_open` ошибкам и конфликту dmix.

## 9. Логи и статусы

### Колонка

```sh
# Quasar Bridge
sh /data/opt/quasar-bridge/app/control.sh status        # healthy + PID
sh /data/opt/quasar-bridge/app/control.sh logs          # tail -n 100 service.log
sh /data/opt/quasar-bridge/app/control.sh check         # проверка config.json/runtime.env
sh /data/opt/quasar-bridge/app/control.sh check-backends # LLM (+ Home Assistant)
wget -qO- http://127.0.0.1:8443/healthz                 # JSON статус
tail -n 100 /data/opt/quasar-bridge/service.log         # сырой лог (JSON)
ls -l /data/opt/quasar-bridge/runtime/conversations.jsonl  # журнал диалогов, если включён

# Soloist
soloist status                                          # плеер, мост, режим, трек, память
soloist doctor --offline                                # сводка без секретов
soloist mode status
soloist network status
soloist logs bridge                                     # live-лог моста
soloist logs                                            # live-лог Soloist
tail -n 100 /tmp/soloist.log
tail -n 100 /tmp/soloist-bridge.log
tail -n 100 /tmp/soloist-search.log
tail -n 100 /tmp/soloist-network.log
cat /data/opt/soloist/data/requests/control.log         # ошибки контроллера
cat /proc/sysvipc/shm | awk '$1 == 1024'                # dmix 1024
```

Веб-панель QB (`127.0.0.1:2704`) по умолчанию доступна только с loopback — откройте SSH-туннель:

```sh
ssh -N -L 2704:127.0.0.1:2704 root@<IP_КОЛОНКИ> -p 2222
# затем http://127.0.0.1:2704/diagnostics/
```

### Хост

```sh
systemctl status agentrouter-ua-proxy spotify-search-helper --no-pager
journalctl -u agentrouter-ua-proxy -n 100 --no-pager
journalctl -u spotify-search-helper -n 100 --no-pager
ss -ltnp | grep -E '18090|18091'
curl -fsS http://127.0.0.1:18091/health
```

## 10. Откат изменений

Перед откатом сохраните текущие рабочие файлы/конфиги (особенно `runtime.env`, `spotify_api.conf`, `config.env`, `start.sh` с ключом).

### 9.1. Endpoint колонки и Quasar Bridge

- **Штатный откат endpoint'а:**
  ```sh
  sh /data/opt/quasar-bridge/app/control.sh rollback
  reboot
  ```
  Команда использует `/data/opt/quasar-bridge/endpoint-backup.json` и восстанавливает `/system/vendor/quasar/quasar.cfg`; после перезагрузки колонка снова ходит в штатный Яндекс (или в предыдущий endpoint).
- **Если использовался pilot-скрипт** (`quasar-bridge/scripts/apply-pilot.sh`): на колонке выполнить `quasar-bridge/scripts/rollback-pilot.sh` — он вернёт `/system/vendor/quasar/quasar.cfg` и `ca-certificates.crt` из `/data/opt/quasar-bridge-backup` и перезагрузит колонку.
- **Откат только конфигурации/службы QB:** верните сохранённые `config.json` и `runtime.env`, затем `sh /data/opt/quasar-bridge/app/control.sh restart`. Если нужен полный откат к режиму наблюдения без LLM, можно временно переключить `mode` на `observe` (или использовать голосовую команду аварийного восстановления QB, если она доступна) и перезапустить службу.
- **Откат локального патча QB:** исходники до патча — в upstream-истории/чистом `quasar-bridge` без `patches/quasar-bridge.patch`; удаление патча убирает `internal/ledring` и правки Native/Engine/Agent, после чего бинарник нужно пересобрать и переустановить.

### 9.2. Soloist и его патчи

- **Остановить службу:** `soloist stop` или `sh /etc/init.d/S99spotify-connect stop`.
- **Вернуть исходные скрипты/мост:** в `soloist/upstream-original/` лежат версии до патчей (`control.sh`, `search_and_play.sh`, `stop.sh`, `soloist-cli`, `soloist-bridge.c`, `led-subsystem.h`). Замените ими соответствующие файлы в `/data/opt/soloist` (сохранив `start.sh` с ключом и `data/`), пересоберите `soloist-bridge` из исходника под aarch64 и перезапустите `sh /etc/init.d/S99spotify-connect start`.
- **Удалить Soloist полностью:** `sh /data/opt/soloist/stop.sh`, затем `soloist/uninstall.sh` (или удалить `/data/opt/soloist`, `/etc/init.d/S99spotify-connect`); перед этим сохраните `spotify_api.conf`, `config.env`, `favorites.uri` и OAuth-файлы, если планируете вернуться.
- **Точечный откат патчей:** патчи лежат в `soloist/patches/0001..0005`; при сборке из исходников применяйте их в обратном порядке (`patch -R -p0` от `upstream-original` к `src`/`scripts`), либо просто соберите из `upstream-original`. После замены проверьте `soloist doctor --offline` и наличие звука.

### 9.3. Хостовые сервисы

```sh
sudo systemctl disable --now agentrouter-ua-proxy spotify-search-helper
sudo rm -f /etc/systemd/system/agentrouter-ua-proxy.service /etc/systemd/system/spotify-search-helper.service
sudo systemctl daemon-reload
```

Если раньше использовался другой прокси/маршрут для LLM, верните `llm_base_url` в `config.json` (или `QUASAR_LLM_BASE_URL` в `runtime.env`) и перезапустите QB.

### 9.4. Порядок безопасного отката

1. Остановить Soloist (`soloist stop`) и при необходимости вернуть исходные файлы/сборку.
2. Откатить endpoint QB (`control.sh rollback`) и перезагрузить колонку — после этого голосовые запросы снова идут штатно в Яндекс, даже если LLM/сервисы на хосте недоступны.
3. Остановить/удалить хостовые сервисы, если они больше не нужны.
4. Проверить: `soloist status`, `wget -qO- http://127.0.0.1:8443/healthz` (если QB оставлен), голосовой запрос «какая погода» должен отвечать Алисой.

## 11. Spotify показывает `playing`, но звука нет (пустой контекст плейлиста)

**Симптом:** Soloist `ctl now` показывает `"status":"playing"`, позиция идёт, но ALSA закрыт (`/proc/<pid>/maps` без `SYSV00000400`, `/proc/asound/.../status` = `closed`), в `/tmp/soloist.log` нет строк `playing ...` каждые 10 секунд.

**Причина:** в `ctl now --json` у такого воспроизведения `item.uri` пустой, а `context.uri` — `spotify:playlist:...`. Это бывает, когда fallback-поиск `spotify-search-helper` для запроса вроде «включи мой плейлист» возвращает случайный/пустой публичный плейлист. Soloist принимает контекст, но не выбирает трек, аудиопоток не создаётся и ALSA не открывается. Проверено: `soloist ctl play spotify:playlist:6lla4RxbBm6kSXxW66x2iJ` воспроизводит проблему, а `soloist ctl play spotify:track:...` и нормальный плейлист (`37i9dQZF1DXcBWIGoYBM5M`) открывают ALSA (`state: RUNNING`).

**Что сделано:**
- `spotify-search-helper` больше не возвращает `spotify:playlist:*` для обычных запросов типа `track` и не отдаёт случайные кандидаты без совпадения названия; для `type=playlist` плейлист возвращается только при совпадении названия.
- Если звук пропал на уже играющем контексте, достаточно переключить трек: `soloist ctl -w 127.0.0.1:9090 play spotify:track:<id>` (или голосом «включи <трек>»).

**Проверка:**

```sh
LD_LIBRARY_PATH=/data/opt/soloist/lib64 /data/opt/soloist/bin/soloist ctl -w 127.0.0.1:9090 now --json | grep -o '"uri":"[^"]*"' | head
# item.uri должен быть spotify:track:...
for p in $(pidof soloist); do grep -E 'SYSV|/dev/snd' /proc/$p/maps; done
cat /proc/asound/card0/pcm0p/sub0/status | head -3
# ожидается state: RUNNING и /SYSV00000400 в maps
```

## 12. Простой вопрос отвечает 30–40 секунд (MCP discovery timeout)

**Симптом:** простой вопрос без поиска обрабатывается ~30–40 с. В `service.log`:
`native_route_decision route=llm` → через ~20 с `mcp_server name=parallel tools=0 ready=false` → ещё ~8 с до `native_route`.

**Причина:** `Agent.complete` синхронно вызывает `Tools.ForRequest` → `discoverMCP` (initialize + `tools/list`) **до первого запроса к LLM**. Раньше discovery использовал общий `timeout_ms: 20000`, поэтому при недоступном MCP каждый ответ ждал 20 с. В инциденте 18.12.2026 прокси тогда ещё был на компе `192.168.1.147`, и комп был выключен (загрузился в 11:52:44 UTC, запрос был в 11:51:07 UTC), TCP-коннект к прокси висел до таймаута. После этого прокси перенесён на ноутбук `192.168.1.237:11085` (`station-proxy`), который работает 24/7. Промпт на это не влияет: discovery идёт до вызова модели.

**Что сделано:**
- В Quasar Bridge добавлен `discovery_timeout_ms` (в `MCPServerConfig`), в конфиге `parallel` стоит `3000`; `timeout_ms: 20000` остался для самого вызова `web_search`/`web_fetch`.
- В лог `mcp_server` добавлены `elapsed_ms` и `error` (константы, без URL/секретов), таймаут discovery отличается от ошибки соединения.
- Промпт `llm_system_prompt` переписан: по умолчанию отвечать по знаниям, `web_search` — только для явной просьбы, свежих данных или недавних расследований/судов/смертей; один поисковый запрос; при недоступном поиске отвечать по знаниям.
- Проверено тестами `internal/assistant`: `TestMCPDiscoveryTimeoutDoesNotBlockLLM`, `TestMCPDiscoveryTimeoutDoesNotLimitToolCall`, валидация `discovery_timeout_ms`.

**Проверка:**

```sh
grep -A6 '"mcp_servers"' /data/opt/quasar-bridge/config.json
# ожидается discovery_timeout_ms: 3000 и timeout_ms: 20000
sh /data/opt/quasar-bridge/app/control.sh check-backends
```

Прокси теперь на ноутбуке `192.168.1.237:11085` (`station-proxy`, 24/7); комп `192.168.1.147` для работы стенда не нужен. Даже при недоступном прокси простой ответ ждёт максимум ~3 с discovery, а не 20 с.


## 13. «Нет настроек Спотифай» при просьбе включить песню

**Симптом:** на «включи песню …» Алиса отвечает «Нет настроек Спотифай», хотя режим `spotify` и Soloist работает.

**Причина:** это общий TTS-код `cfg` из `search_and_play.sh`. Он означает не только отсутствие ключей Spotify Web API (их в этой конфигурации нет намеренно — используется fallback), но и любую неудачу fallback-поиска. В логе `/tmp/soloist-search.log` при этом было `Missing Spotify API keys and fallback helper failed`, а в `journalctl -u spotify-search-helper` — `mcp request failed: <HTTPError 429: 'Too Many Requests'>`. Helper кэшировал `None` на 10 минут даже после временной ошибки MCP, поэтому повторный запрос продолжал получать 404.

**Что сделано:**
- `spotify-search-helper` повторяет запрос к Parallel MCP при `429`/`5xx` (до 3 попыток с паузами 1.5 и 3 с), не кэширует сбойные ответы и отдаёт `503 search unavailable` вместо `404`, если MCP не ответил.
- `search_and_play.sh` читает HTTP-код helper и выбирает понятную фразу: `404` → `notfound` («Не нашёл такую песню в Спотифай»), `503`/сеть → `searchfail` («Не получилось найти песню, попробуй ещё раз»). Код `cfg` остался только для реально отсутствующей конфигурации.
- В `soloist-bridge` добавлены фразы для `notfound` и `searchfail` (патч `0006-search-error-tts.patch`).

**Проверка:**

```sh
journalctl -u spotify-search-helper -n 20 --no-pager
curl -sS -m 35 -G --data-urlencode 'q=Кино Группа крови' \
  --data-urlencode 'type=track' --data-urlencode 'explicit=0' \
  -w ' [HTTP %{http_code}]\n' http://192.168.1.237:18091/spotify
tail -15 /tmp/soloist-search.log
```

Ожидается `HTTP 200` и `spotify:track:...`; при временном 429 helper сам повторит запрос.

## 14. Кольцо осталось белым/тёмным или конфликтует с эквалайзером

**Симптом:** после запроса к LLM кольцо горит белым/синим и не возвращается к эквалайзеру; либо после сбоя `soloist-bridge`/Quasar Bridge кольцо тёмное и Алиса не показывает анимации.

**Причина:** в sysfs кольца пишут три стороны — `maind` через триггер `ledfb-ring`, Quasar Bridge (`ledring`) и Soloist (`led-subsystem.h`). Без арбитража они перекрывают друг друга, а при аварийном завершении триггер может остаться в `[none]`.

**Что сделано:**
- Quasar Bridge на время показа белого/синего пишет аренду `/tmp/led.owner` (`quasar <unix_ms>`, TTL 1.5 с, heartbeat 400 мс); `Release()` гасит кольцо, возвращает `ledfb-ring` и удаляет аренду. При падении Bridge аренда истекает сама.
- Soloist проверяет аренду и, пока она активна, не пишет в sysfs; без аренды раз в 2 с проверяет триггер и при `[none]` восстанавливает `ledfb-ring`. `stop.sh` делает то же при остановке.
- `control.sh start` поднимает `watchdog.sh` (перезапуск упавшего/зависшего Bridge), `stop` его останавливает; логи в `/tmp` и `service.log` подрезаются.

**Проверка:**

```sh
cat /sys/class/leds/cucumber:red:ring0/trigger   # ожидается [ledfb-ring] в покое
cat /tmp/led.owner 2>/dev/null || echo 'lease removed'
ps | grep -E 'quasar-bridge|watchdog.sh' | grep -v grep
tail -10 /data/opt/quasar-bridge/watchdog.log
ls -ld /data/opt/backups && ls -l /data/opt/backups | tail -5
```

Если кольцо зависло в белом при живом Bridge — проверить, не остался ли процесс `-query` или запрос с большим таймаутом; при необходимости `sh /data/opt/quasar-bridge/app/control.sh restart`. Зависший триггер `[none]` без аренды Soloist вернёт сам в течение ~2 с.


## 15. Длинная фраза обрывается примерно на 20 секунде

**Симптом:** если говорить без пауз дольше ~20 секунд, Алиса перестаёт слушать, отвечает на обрезанную фразу (или переспрашивает), хотя пользователь ещё говорит.

**Причина:** это не Quasar Bridge и не endpointing облака Яндекса. В `maind` работает локальный recognizer (`local_request`/`local_recognizer.cpp`), у которого стоит таймер записи 20 000 мс; в `/data/quasar/daemons_logs/maind.log` видно:

```text
[local_recognizer.cpp:209] onTimeout recordingTimer = 20000 ms.
[hybrid_request.cpp:653] onRequestEvent RECOGNITION_DONE_LOCAL -> []
```

После этого `maind` сам завершает запись и отправляет `RECOGNITION_DONE_LOCAL`; в ту же миллисекунду В Bridge приходит финальный `AsrResult` (`native_asr_final`), и облачный ASR возвращает только успевший распознаться кусок. В `quasar.cfg` при этом `aliced.vadEnabled=false`, то есть локальный VAD не используется; ограничение задаёт именно `recordingTimer` локального recognizer'а в `maind`.

**Что не помогает:** настройки Quasar Bridge (`listen_after_reply`, `local_progress`, `dialogue_context`) на это не влияют — Bridge прозрачно проксирует аудио и видит уже готовый `AsrResult`. После ответа `ShouldListen=true` снова открывает микрофон, но текущая длинная фраза уже обрезана.

**Workaround:** делать короткую паузу до ~15–18 секунд или разбивать длинную мысль на две фразы. Для снятия лимита нужно менять таймер в прошивке (`maind`/`aliced`: `recordingTimeout`, по умолчанию 20 с); это изменение системного конфига/бинарника прошивки, а не Bridge, и без проверки на живом голосе его лучше не применять.

**Диагностика на колонке:**

```sh
grep -h 'recordingTimer\|RECOGNITION_DONE_LOCAL' /data/quasar/daemons_logs/maind.log*
grep -h 'native_asr_final\|native_route_decision' /data/opt/quasar-bridge/service.log | tail -20
```
