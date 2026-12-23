# Патчи Quasar Bridge (поверх upstream v0.8.2)

Патч лежит в `patches/quasar-bridge.patch` и применяется к дереву исходников
upstream **v0.8.2** из корня репозитория Quasar Bridge. Он добавляет LED-кольцо
(белый/синий с возвратом триггера `ledfb-ring`), прослушивание после
LLM-ответа в потоковом режиме, сохранение контекста диалога на
playback-командах и между ответом Яндекса и следующим вопросом к LLM,
а также одобренные функции колонки (история/state, перемотка, sleep timer,
память, метрики токенов, приватность, веб-панель).

## Изменённые и новые файлы

| Файл | Тип | Суть изменений |
|------|-----|----------------|
| `internal/ledring/ledring.go` | новый | Пакет управления кольцом через sysfs `/sys/class/leds/cucumber:*:ring*`: `Set("white"\|"blue")` пишет аренду `/tmp/led.owner` (TTL 1.5 с, heartbeat 400 мс), переводит `trigger` в `none` и выставляет яркость (`white` = 255,255,255; `blue` = 0,80,255); `Release()` гасит кольцо, возвращает `trigger` = `ledfb-ring` и удаляет аренду (повторный вызов — no-op); `Heal()` удаляет устаревшую аренду и возвращает триггер, если найден `[none]`. Доступ защищён мьютексом. |
| `packaging/speaker/watchdog.sh` | новый | Супервизор Quasar Bridge: раз в 15 с проверяет `control.sh status`, после двух неудач перезапускает (не более 5 раз за 10 мин), подрезает `service.log`/`watchdog.log` на месте и раз в сутки запускает `backup.sh --if-due`. |
| `packaging/speaker/backup.sh` | новый | Ежедневный/ручной бэкап конфигов и секретов в `/data/opt/backups/YYYYMMDD-HHMMSS/` (права `700`/`600`, 5 последних копий). |
| `packaging/speaker/control.sh`, `packaging/speaker/install.sh` | изменён | `start` запускает watchdog и перезапускает живой, но нездоровый Bridge; `stop` останавливает watchdog; новые скрипты включены в установку. |
| `cmd/quasar-bridge/main.go` | изменён | Импорт `quasarbridge/internal/ledring`; вызов `ledring.Heal()` после стартового лога и до чтения конфигурации. |
| `internal/assistant/agent.go` | изменён | Импорт `ledring`; `ledring.Set("white")` в начале `complete()` (на время работы LLM); в `execute()` для инструментов с `web_search`/`web_fetch` в имени — `ledring.Set("blue")` и `defer ledring.Set("white")`. |
| `internal/bridge/engine.go` | изменён | В `ResolveDecision`: `preserveDialogue := route == "yandex" && playback.Command(text) != ""`; очистка диалога (`Clear`) выполняется только если `!preserveDialogue` и сработало старое условие смены маршрута. В `Fallback` история берётся из `dialogue.History`, если локальных реплик нет или они совпадают с хвостом полной ленты: уточнение после ответа Алисы (`yandex`→`llm`) сохраняет тему. |
| `internal/dialogue/replay.go`, `replay_test.go` | изменён | Добавлен `Store.History`: полная delivered-лента (включая облачные ответы `yandex`, которые намеренно не попадают в локальный `View`), с TTL и лимитами. Сброс/действия по-прежнему очищают replay. |
| `cmd/quasar-bridge/privacy.go`, `speaker_panel.go`, `internal/assistant/memory.go`, `internal/configvoice/privacy.go`, `internal/journal/journal.go`, `internal/llm/metrics.go` | новые/изменённые | Одобренные функции из commit 84a48ce: голосовые команды приватности, веб-панель/плеер, память и заметки, журнал диалогов, метрики токенов и state/history/перемотка/sleep timer. |
| `internal/bridge/native.go` | изменён | Импорт `ledring`; `ledring.Release()` при завершении воспроизведения (`RequestStat`: `OnSoundPlayerEndTime`/`OnPlayerEnd`), по таймауту запроса (90 с), при `CancelRequest`, при `p.ctx.Err()`, при ошибке резолва, при `p.canceled`, при ошибке `reply`, в `discardStale`; `p.listenOnStreamStart = decision.Source == "dialogue_retry" || decision.Route == "llm"` (в upstream только `dialogue_retry`) — чтобы после ответа LLM/повтора колонка продолжала слушать без слова активации. |
| `patches/quasar-bridge.patch` | новый (в нашем репозитории) | Единый unified diff всех изменений выше. |

Конфигурация (`device/data/opt/quasar-bridge/config.json`) и
`runtime.env.example` в патч не входят — это отдельные файлы развёртывания
станции.

## Как применить патч к upstream v0.8.2

1. Получить исходники upstream v0.8.2 (тег/архив `v0.8.2`) в чистый каталог.
2. Из корня дерева исходников применить патч:

```sh
patch -p1 < /path/to/station-midi/quasar-bridge/patches/quasar-bridge.patch
```

или через git:

```sh
git apply /path/to/station-midi/quasar-bridge/patches/quasar-bridge.patch
```

3. Проверить сборку и тесты:

```sh
CGO_ENABLED=0 go build -trimpath -o quasar-bridge ./cmd/quasar-bridge
go test ./...
```

4. Собрать пакет для колонки (при необходимости):

```sh
python3 scripts/build-speaker-package.py --arch arm64   # или armv7
```

Если патч уже применён к рабочей копии `quasar-bridge/` (как в этом
репозитории), повторно применять его не нужно. Откат — `patch -p1 -R < ...`
или `git apply -R ...`.

## Проверка отсутствия секретов

В `docs/quasar-bridge.md`, `quasar-bridge/PATCHES.md` и
`patches/quasar-bridge.patch` нет API-ключей, токенов и паролей. В
`runtime.env.example` ключ `QUASAR_LLM_API_KEY` — пустая заглушка;
реальный ключ хранится только на устройстве в `runtime.env` и в репозиторий
не попадает.
