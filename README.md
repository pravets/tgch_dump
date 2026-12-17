# tgch_dump

Архиватор Telegram-каналов: выгружает посты канала (текст, entities, rich-контент, медиа, просмотры, реакции) в локальный архив из markdown-файлов с frontmatter и сырых TL-JSON, поддерживает инкрементальную докачку, правки/удаления и live-режим через `daemon`.

## Сборка

```bash
go build -o bin/tgch_dump ./cmd/tgch_dump
```

Требуется Go 1.26+.

## API-ключи и сессия

Нужны `api_id`/`api_hash` приложения Telegram (получить на https://my.telegram.org) — через окружение или флаги:

```bash
export TG_APP_ID=...
export TG_APP_HASH=...
```

Также поддерживаются `TG_PHONE` и `TG_PASSWORD` (2FA), но телефон и код можно ввести интерактивно.

Сессия хранится в отдельной директории: по умолчанию `<out>/.session`, либо явно через `--session DIR`. Директория сессии создаётся с правами `0700`, файл сессии — `0600`. `login` требует `--session` или `--out`.

## Конфигурация

Параметры можно задать в YAML-файле. По умолчанию читается
`$XDG_CONFIG_HOME/tgch_dump/config.yaml` (обычно `~/.config/tgch_dump/config.yaml`),
путь можно указать явно через `--config FILE`. Если файл по умолчанию отсутствует,
используются встроенные значения; явно указанный несуществующий файл — ошибка.
Неизвестные поля в конфиге отклоняются.

Пример:

```yaml
telegram:
  api_id: 12345
  api_hash: "xxxx"
  phone: "+79990001122"
session_dir: /path/archive/.session
out: /path/archive
channels: ["@pravets_it"]
dump:
  media: true
  limit: 0
  rescan: 100
  interval: 600
  progress: auto
proxy:
  addr: proxy.example.com:443
  secret: "dd0123456789abcdef0123456789abcdef"
```

### MTProto-прокси

Доступ к Telegram можно пустить через MTProto-прокси (поддерживаются обычные,
`dd...` secure и `ee...` fake-TLS секреты). Параметры задаются в секции `proxy`
конфига либо флагами `--proxy HOST:PORT` и `--proxy-secret HEX`; флаги
переопределяют конфиг. Адрес и секрет нужно задавать вместе, секрет — валидный
hex (как в ссылке `tg://proxy?server=...&port=...&secret=...`).

```bash
./bin/tgch_dump login --out /path/archive \
  --proxy proxy.example.com:443 --proxy-secret dd0123456789abcdef0123456789abcdef
./bin/tgch_dump dump --out /path/archive --proxy proxy.example.com:443 \
  --proxy-secret dd0123456789abcdef0123456789abcdef @pravets_it
```

Прокси используется командами `login`, `dump` и `daemon`; `verify` работает
офлайн и прокси не требует.

Приоритет источников: **CLI-флаг > переменная окружения > конфиг > значения по умолчанию**.
Переменные окружения: `TG_APP_ID`, `TG_APP_HASH`, `TG_PHONE`, `TG_PASSWORD`.
Позиционные каналы в командной строке переопределяют `channels` из конфига.
Команда `verify` работает полностью офлайн: сеть, сессия и `api_id`/`api_hash` ей не нужны.

## Прогресс

Ход синхронизации (и события `daemon`: новые/изменённые/удалённые посты, rescan)
выводится в **stderr**, чтобы не смешиваться со stdout-итогами команд.
Режим задаётся флагом `--progress` или полем `dump.progress` в конфиге:

- `auto` (по умолчанию) — `bar`, если stderr является TTY, иначе `plain`;
- `bar` — прогресс-бар с процентом, счётчиком сообщений, ETA и скоростью; для
  файлов медиа больше 1 MiB показывается отдельный бар по байтам (на не-TTY
  автоматически понижается до `plain`);
- `plain` — периодические строки статуса без управляющих последовательностей
  (удобно для логов и cron), плюс строки событий;
- `off` — прогресс и события не выводятся.

Допустимые значения: `auto|bar|plain|off`; любое другое значение — ошибка разбора
аргументов.

## Команды

Флаги указываются **до** списка каналов (после каналов флаги не принимаются). Для `dump` и `daemon` каналы можно задавать как `@username`, `t.me/...`, приватную ссылку `t.me/c/<id>/...` или инвайт-ссылку (резолв идёт через сеть). Для `verify` — только `@username`, `t.me/<username>`, slug архива или `id<ID>`: команда работает офлайн и инвайт/приватные ссылки не разрешает.

Во всех примерах ниже архив лежит в `/path/archive`, а сессия — в директории по умолчанию `/path/archive/.session`.

### login

```bash
./bin/tgch_dump login --out /path/archive
```

Создаёт/обновляет сессию в `<out>/.session` (или в `--session DIR`, если он задан). Интерактивно запросит телефон, код и пароль 2FA, если они не заданы флагами/окружением.

### dump

```bash
./bin/tgch_dump dump --out /path/archive @pravets_it
```

Синхронизирует канал: докачивает новые сообщения, обновляет изменённые, помечает удалённые (`deleted: true` и `#deleted` в markdown). Повторный запуск без изменений даёт `added=0 updated=0 deleted=0`.

Полезные флаги:

- `--media` (по умолчанию `true`) — скачивать медиа; `--media=false` полностью пропускает загрузку файлов.
- `--limit N` — ограничить число сообщений за проход (0 = все).
- `--rescan N` — размер хвостового окна для поиска правок/удалений (по умолчанию 100).
- `--progress MODE` — режим отображения прогресса: `auto|bar|plain|off` (см. «Прогресс»).

### daemon

```bash
./bin/tgch_dump daemon --out /path/archive @pravets_it
```

Сначала делает начальную синхронизацию, затем слушает live-обновления канала и периодически пересканирует хвост (`--interval`, секунды, по умолчанию 600; `--rescan` — окно). Запускается до сигнала отмены.

### verify

```bash
./bin/tgch_dump verify --out /path/archive @pravets_it
```

Проверяет целостность архива **полностью офлайн**: Telegram-клиент, сессия и `TG_APP_ID`/`TG_APP_HASH` не нужны. Принимает `@username`, `t.me/<username>`, slug архива или `id<ID>`; инвайт-ссылки и приватные `t.me/c/...` отклоняются с понятной ошибкой, так как офлайн-резолва нет. Проверяются frontmatter `id`, соответствие `.json` хешу из `state.json` (правки/удаления не считаются ошибкой, если хеш обновлён) и наличие файлов медиа. Выводит `ok` по каналу или список проблем и завершается с ненулевым кодом при ошибках.

## Структура архива

```
<out>/
├── .session/               # сессия Telegram (по умолчанию, 0700)
└── <slug>/
    ├── state.json          # schema_version, channel_id, last_message_id, messages, hashes, last_scan_unix
    ├── posts/
    │   ├── <id>.md         # frontmatter (id, date, source, views, reactions, media...) + текст
    │   └── <id>.json       # сырой TL-JSON поста (массив сообщений альбома)
    └── media/
        └── <id>/           # медиафайлы поста
```

`<slug>` — username канала (без `@`) или `id<channel_id>`, если username нет.
