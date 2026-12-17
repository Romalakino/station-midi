# Патчи Quasar Bridge (поверх upstream v0.8.2)

Патч лежит в `patches/quasar-bridge.patch` и применяется к дереву исходников
upstream **v0.8.2** из корня репозитория Quasar Bridge. Он добавляет LED-кольцо
(белый/синий с возвратом триггера `ledfb-ring`), прослушивание после
LLM-ответа в потоковом режиме и сохранение контекста диалога на
playback-командах, уходящих в Яндекс.

## Изменённые и новые файлы

| Файл | Тип | Суть изменений |
|------|-----|----------------|
| `internal/ledring/ledring.go` | новый | Пакет управления кольцом через sysfs `/sys/class/leds/cucumber:*:ring*`: `Set("white"\|"blue")` переводит `trigger` в `none` и выставляет яркость каналов `:red:`/`:green:`/`:blue:` (`white` = 255,255,255; `blue` = 0,80,255); `Release()` гасит кольцо и возвращает `trigger` = `ledfb-ring`; `Heal()` при старте возвращает триггер, если найден `[none]`. Доступ защищён мьютексом. |
| `cmd/quasar-bridge/main.go` | изменён | Импорт `quasarbridge/internal/ledring`; вызов `ledring.Heal()` после стартового лога и до чтения конфигурации. |
| `internal/assistant/agent.go` | изменён | Импорт `ledring`; `ledring.Set("white")` в начале `complete()` (на время работы LLM); в `execute()` для инструментов с `web_search`/`web_fetch` в имени — `ledring.Set("blue")` и `defer ledring.Set("white")`. |
| `internal/bridge/engine.go` | изменён | В `ResolveDecision`: `preserveDialogue := route == "yandex" && playback.Command(text) != ""`; очистка диалога (`Clear`) выполняется только если `!preserveDialogue` и сработало старое условие смены маршрута. Контекст сохраняется после «стоп/пауза/дальше/назад/следующий…» в Яндекс. |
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
