# Config File and Progress Display Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Добавить YAML-конфиг (api_id/api_hash/phone, session_dir, out, channels, дефолты dump, progress) с приоритетом CLI > env > config > defaults и красивое отображение прогресса дампа (бар, %, ETA, скорость, счётчики, per-file media bar).

**Architecture:** Новый пакет `internal/config` грузит YAML из `--config`/дефолтного пути ОС и даёт структуру с дефолтами; `internal/cli` применяет конфиг как базу под флаги/ENV. Новый пакет `internal/progress` даёт `Reporter` (режимы `auto|bar|plain|off`, stderr, `progressbar/v3` + TTY-детект); `internal/fetch` и `internal/media` вызывают его опционально (nil-safe).

**Tech Stack:** Go 1.26.0, `gopkg.in/yaml.v3`, `github.com/schollz/progressbar/v3`, `golang.org/x/term` (TTY детект, тянется progressbar или явно).

**Spec:** `docs/superpowers/specs/2026-12-15-tgch-dump-design.md` (базовый дизайн; эта доработка описана в этом плане).

## Global Constraints

- Приоритет настроек: CLI-флаг > ENV (`TG_APP_ID`, `TG_APP_HASH`, `TG_PHONE`, `TG_PASSWORD`) > конфиг > дефолт.
- Конфиг YAML, неизвестное поле — ошибка парсинга. Дефолтный путь: `os.UserConfigDir()/tgch_dump/config.yaml`; отсутствие дефолтного файла — не ошибка; отсутствие файла при явном `--config` — ошибка.
- Поля: `telegram.{api_id,api_hash,phone}`, `session_dir`, `out`, `channels`, `dump.{media,limit,rescan,interval,progress}`; `progress`: `auto|bar|plain|off` (дефолт `auto`).
- `verify` остаётся офлайн (без ключей/сессии); `login` требует session_dir (флаг/конфиг/`--out`).
- Прогресс пишется в `stderr`; stdout — только финальная сводка.
- Формат архива/имена файлов не меняются.
- Тесты без сети и без реального TTY.

---

### Task 1: Пакет `internal/config`

**Files:**
- Create: `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Consumes: `gopkg.in/yaml.v3`.
- Produces:
  - `type Config struct { Telegram Telegram; SessionDir string; Out string; Channels []string; Dump Dump }`
  - `type Telegram struct { APIID int; APIHash, Phone string }`
  - `type Dump struct { Media *bool; Limit, Rescan, Interval int; Progress string }`
  - `func Default() Config` — media=true, rescan=100, interval=600, progress="auto".
  - `func Load(path string) (Config, error)` — error if path non-empty and missing/unreadable/invalid/unknown field.
  - `func DefaultPath() (string, error)` — `filepath.Join(os.UserConfigDir(), "tgch_dump", "config.yaml")`.
  - `func (c Config) MediaEnabled() bool` (nil → true).

- [ ] **Step 1: Тесты**

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefault(t *testing.T) {
	c := Default()
	if !c.MediaEnabled() || c.Dump.Rescan != 100 || c.Dump.Interval != 600 || c.Dump.Progress != "auto" {
		t.Fatalf("bad defaults: %+v", c)
	}
}

func TestLoadYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	os.WriteFile(p, []byte(`
telegram:
  api_id: 12345
  api_hash: "abc"
  phone: "+79990001122"
session_dir: /tmp/s
out: /tmp/o
channels: ["@a", "@b"]
dump:
  media: false
  limit: 5
  rescan: 20
  interval: 60
  progress: bar
`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Telegram.APIID != 12345 || c.Telegram.APIHash != "abc" || c.Telegram.Phone != "+79990001122" {
		t.Fatalf("telegram: %+v", c.Telegram)
	}
	if c.SessionDir != "/tmp/s" || c.Out != "/tmp/o" || len(c.Channels) != 2 {
		t.Fatalf("top: %+v", c)
	}
	if c.MediaEnabled() || c.Dump.Limit != 5 || c.Dump.Rescan != 20 || c.Dump.Interval != 60 || c.Dump.Progress != "bar" {
		t.Fatalf("dump: %+v", c.Dump)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("missing explicit config must error")
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("telegram:\n  api_id: notanint\n"), 0o600)
	if _, err := Load(bad); err == nil {
		t.Fatal("bad yaml must error")
	}
	unknown := filepath.Join(dir, "unknown.yaml")
	os.WriteFile(unknown, []byte("wat: 1\n"), 0o600)
	if _, err := Load(unknown); err == nil || !strings.Contains(err.Error(), "wat") {
		t.Fatalf("unknown field must error, got %v", err)
	}
}

func TestLoadEmptyPathUsesDefaultsWhenMissing(t *testing.T) {
	// default path missing is not an error
	c, err := Load("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Dump.Progress == "" {
		// Load("") may return Default() when no file found
		t.Fatal("expected defaults")
	}
}
```

- [ ] **Step 2: FAIL** — `go test ./internal/config/ -v`

- [ ] **Step 3: Реализовать `internal/config/config.go`**

```go
package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Telegram struct {
	APIID   int    `yaml:"api_id"`
	APIHash string `yaml:"api_hash"`
	Phone   string `yaml:"phone"`
}

type Dump struct {
	Media    *bool  `yaml:"media"`
	Limit    int    `yaml:"limit"`
	Rescan   int    `yaml:"rescan"`
	Interval int    `yaml:"interval"`
	Progress string `yaml:"progress"`
}

type Config struct {
	Telegram   Telegram `yaml:"telegram"`
	SessionDir string   `yaml:"session_dir"`
	Out        string   `yaml:"out"`
	Channels   []string `yaml:"channels"`
	Dump       Dump     `yaml:"dump"`
}

func Default() Config {
	t := true
	c := Config{Dump: Dump{Media: &t, Rescan: 100, Interval: 600, Progress: "auto"}}
	return c
}

func (c Config) MediaEnabled() bool {
	if c.Dump.Media == nil {
		return true
	}
	return *c.Dump.Media
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tgch_dump", "config.yaml"), nil
}

// Load reads the YAML config at path. Empty path means the OS default path;
// a missing default file is not an error. Fields missing from the file keep
// Default() values.
func Load(path string) (Config, error) {
	c := Default()
	explicit := path != ""
	if !explicit {
		p, err := DefaultPath()
		if err != nil {
			return c, nil
		}
		path = p
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) && !explicit {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("read config %s: %w", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("parse config %s: %w", path, err)
	}
	return c, nil
}
```

Note: `yaml.NewDecoder` may return `io.EOF` for an empty file — treat EOF as no-op (return defaults). Add that check.

- [ ] **Step 4: PASS** — `go test ./internal/config/ -v`

- [ ] **Step 5: Commit** — `git add internal/config && git commit -m "feat: YAML config package with defaults and strict parsing"`

---

### Task 2: CLI: `--config`, приоритеты, каналы из конфига

**Files:**
- Modify: `internal/cli/cli.go`, `internal/cli/cli_test.go`
- Modify: `cmd/tgch_dump/main.go` (при необходимости — `Parse` уже возвращает Config)

**Interfaces:**
- Consumes: `internal/config.Config`, `config.Load`, `config.Default`.
- Produces: `Config` получает поле `ConfigPath string` (или используется только для загрузки); `Parse(args []string) (Config, error)` теперь: находит `--config` до основного парса (pre-scan), грузит конфиг, строит дефолты: config → env (только для незаданных флагов) → флаги поверх; `channels` = позиционные аргументы, иначе `config.Channels`; `out`/`session_dir` могут прийти из конфига; `verify` не требует api creds; `login` требует SessionDir.

- [ ] **Step 1: Тесты приоритетов** (в `internal/cli/cli_test.go`)

```go
func TestParseConfigDefaultsAndOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(`
telegram: {api_id: 111, api_hash: "cfg"}
out: /cfg/out
channels: ["@fromcfg"]
dump: {limit: 7, rescan: 33, interval: 77, progress: bar, media: false}
`), 0o600)
	t.Setenv("TG_APP_HASH", "")
	t.Setenv("TG_APP_ID", "")
	cfg, err := Parse([]string{"dump", "--config", cfgPath, "--limit", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppID != 111 || cfg.AppHash != "cfg" || cfg.Out != "/cfg/out" {
		t.Fatalf("config not applied: %+v", cfg)
	}
	if cfg.Limit != 2 || cfg.Rescan != 33 || cfg.Interval != 77 || cfg.Progress != "bar" || cfg.Media {
		t.Fatalf("precedence wrong: %+v", cfg)
	}
	if len(cfg.Channels) != 1 || cfg.Channels[0] != "@fromcfg" {
		t.Fatalf("channels: %+v", cfg.Channels)
	}
	// CLI positional channels override config channels
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--out", "/x", "@cli"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Channels) != 1 || cfg.Channels[0] != "@cli" {
		t.Fatalf("channels override: %+v", cfg.Channels)
	}
	// ENV beats config, flag beats ENV
	t.Setenv("TG_APP_ID", "222")
	cfg, err = Parse([]string{"dump", "--config", cfgPath})
	if err != nil || cfg.AppID != 222 {
		t.Fatalf("env precedence: %+v err=%v", cfg, err)
	}
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--app-id", "333"})
	if err != nil || cfg.AppID != 333 {
		t.Fatalf("flag precedence: %+v err=%v", cfg, err)
	}
}

func TestParseVerifyOfflineWithConfig(t *testing.T) {
	cfg, err := Parse([]string{"verify", "--out", "/tmp/a", "@pravets_it"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command != "verify" {
		t.Fatalf("cfg: %+v", cfg)
	}
}

func TestParseExplicitMissingConfigErrors(t *testing.T) {
	if _, err := Parse([]string{"dump", "--config", filepath.Join(t.TempDir(), "nope.yaml"), "--out", "/o", "@a"}); err == nil {
		t.Fatal("expected error")
	}
}
```

(тест на login без session_dir/out сохраняется; проверь, что TTY-зависимых тестов нет)

- [ ] **Step 2: FAIL**

- [ ] **Step 3: Реализовать**

- `Config` (cli) расширить полями `Progress string`, `Channels` уже есть; в `Parse`:
  - pre-scan `args[1:]` на `--config`/`--config=...`;
  - `scfg, err := config.Load(cfgPath)`;
  - дефолты из `scfg`: Out, SessionDir (если пусто и Out != "" → Out+"/.session"; в конфиге `session_dir` может отсутствовать), AppID/AppHash/Phone, Channels, Media (MediaEnabled), Limit (0 допускается), Rescan, Interval, Progress;
  - ENV (`TG_APP_ID`, `TG_APP_HASH`, `TG_PHONE`, `TG_PASSWORD`) применяются если флаг не передан: парси флаги с дефолтами из конфига/env? Правильная схема: задать в `flag.IntVar` значения из config, затем после `fs.Parse` применить env только для флагов, не заданных (используй `fs.Visit` чтобы собрать set-флаги), затем валидация.
  - Флаги зарегистрировать: `--config`, `--progress` (строка, default из config), остальные как раньше.
  - Проверка «flags must precede channels» остаётся.
  - `verify`: не требовать api_id/api_hash; `login`: требовать непустой SessionDir (из флага/конфига/out); `dump`/`daemon`: требовать api creds.
- `cmd/tgch_dump/main.go` менять не нужно, если `Parse` возвращает всё.

- [ ] **Step 4: PASS** — `go test ./internal/cli/ -v` + существующие тесты.

- [ ] **Step 5: Commit** — `git add internal/cli && git commit -m "feat: config file support with CLI>env>config precedence"`

---

### Task 3: Пакет `internal/progress`

**Files:**
- Create: `internal/progress/progress.go`, `internal/progress/render.go`
- Test: `internal/progress/progress_test.go`

**Interfaces:**
- Consumes: `github.com/schollz/progressbar/v3`, `golang.org/x/term`.
- Produces (все методы nil-safe на `*Progress`):

```go
type Mode string // "auto", "bar", "plain", "off"

type Options struct {
    Mode   string
    Out    io.Writer // stderr by default
    IsTTY  bool      // auto-detect if false and Mode=="auto"
    Now    func() time.Time
}

type Progress struct{ ... }

func New(o Options) *Progress
func (p *Progress) StartChannel(slug string, total int64)   // total <= 0 => unknown (indeterminate bar / plain prefix)
func (p *Progress) AddMessages(n int64)                      // +n обработанных сообщений; обновляет бар/ETA
func (p *Progress) SetCounters(added, updated, media int64, bytes int64)
func (p *Progress) FileStart(name string, total int64)       // per-file bar (только >1MiB и только bar-режим)
func (p *Progress) FileProgress(done int64)
func (p *Progress) FileDone()
func (p *Progress) Event(msg string)                         // daemon: строка события (plain/bar)
func (p *Progress) FinishChannel(summary string)
func (p *Progress) Close()
```

- Поведение:
  - `off`: все методы no-op (финальная сводка печатается вызывающим кодом как раньше в stdout).
  - `plain` или не-TTY: без ANSI, периодические строки (не чаще раза в 5 сек: `processed/total (NN%), скорость msg/s, ETA mm:ss, +added ~updated, media N, X MB`) + событие завершения.
  - `bar`/TTY: `progressbar/v3` с OptionSet: `OptionShowCount`, `OptionShowPercent`, `OptionShowTotal`, `OptionShowElapsedTime`, `OptionShowTimeLeft`, `OptionSetItsString`, `OptionSetPredictTime(true)`, `OptionSpinnerType`, `OptionClearOnFinish`; строка counters под/в описании (`OptionSetDescription`), per-file бар с bytes.
  - ETA считается progressbar'ом; в plain — свою функцию `FormatETA(d, ok)` и `Rate(processed, elapsed)` с тестами.

- [ ] **Step 1: Тесты**

```go
package progress

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestOffWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "off", Out: &buf})
	p.StartChannel("ch", 10)
	p.AddMessages(5)
	p.SetCounters(1, 2, 3, 4000)
	p.FileStart("a.jpg", 100)
	p.FileProgress(50)
	p.FileDone()
	p.Event("new #1")
	p.FinishChannel("done")
	if buf.Len() != 0 {
		t.Fatalf("expected no output, got %q", buf.String())
	}
}

func TestPlainNonTTYOutputsPercentAndETA(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "plain", Out: &buf, IsTTY: false})
	p.StartChannel("pravets_it", 10)
	p.AddMessages(5)
	p.AddMessages(5) // triggers periodic/finish line
	p.FinishChannel("summary")
	out := buf.String()
	if !strings.Contains(out, "pravets_it") || !strings.Contains(out, "100%") && !strings.Contains(out, "10/10") {
		t.Fatalf("output: %q", out)
	}
}

func TestAutoNonTTYFallsBackToPlain(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "auto", Out: &buf, IsTTY: false})
	p.StartChannel("ch", 3)
	p.AddMessages(3)
	p.FinishChannel("ok")
	if !strings.Contains(buf.String(), "ch") {
		t.Fatalf("output: %q", buf.String())
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := FormatBytes(1536); got != "1.5 KB" && got != "1.5 KiB" && got != "1.5KB" {
		t.Fatalf("bytes: %q", got)
	}
	if got := FormatETA(90*time.Second, true); !strings.Contains(got, "1:30") && !strings.Contains(got, "01:30") {
		t.Fatalf("eta: %q", got)
	}
	if got := FormatETA(0, false); got != "?" && got != "--:--" && got != "eta n/a" {
		t.Fatalf("unknown eta: %q", got)
	}
}
```

(точные строки форматирования выбери и зафиксируй в тестах сам — тест должен проверять реальный вывод твоей реализации)

- [ ] **Step 2: FAIL**

- [ ] **Step 3: Реализовать** пакет; `go get github.com/schollz/progressbar/v3` + `go mod tidy`. TTY: `term.IsTerminal(int(os.Stderr.Fd()))` (передавай через `IsTTY: true` только когда Mode != plain; если Options.IsTTY false — detect только для Out==os.Stderr).

- [ ] **Step 4: PASS** — `go test ./internal/progress/ -v`, убедиться что plain-вывод в тестах без ANSI (`\x1b` отсутствует).

- [ ] **Step 5: Commit** — `git add internal/progress go.mod go.sum && git commit -m "feat: progress reporter with bar, percent, ETA and plain mode"`

---

### Task 4: Интеграция прогресса в fetch/media/daemon

**Files:**
- Modify: `internal/fetch/fetch.go`, `internal/fetch/daemon.go`
- Modify: `internal/media/media.go`
- Tests: `internal/fetch/fetch_test.go`, `internal/media/media_test.go`

**Interfaces:**
- Consumes: `progress.Progress` (или локальный интерфейс `Reporter` в fetch, чтобы не тащить зависимость в тесты: используй `Progress *progress.Progress` nil-safe).
- Produces:
  - `Fetcher.Progress *progress.Progress` (nil-safe);
  - `media.GotdDownloader.OnProgress func(done, total int64)`; в `GotdDownloader.Download` используй `g.DL.Download(g.API, loc).WithProgress(...)` (сигнатура: `func(done, total int64)`); при nil — без callback. `media.Save` принимает `d Downloader`; per-file бар делает вызывающий через `Fetcher.Progress.FileStart(name, size)/FileProgress/ FileDone` — либо добавь в `Save` опциональный интерфейс `ProgressDownloader` с методом `Progress()`.
  - `Sync`: после первого ответа взять `Count` из `MessagesChannelMessages`/`MessagesMessages`/`MessagesMessagesSlice` (у *ChannelMessages есть `Count`, у остальных — `Count int` тоже) → `Progress.StartChannel(slug, effectiveTotal)`; на каждое сырое сообщение `AddMessages(1)`; в конце `FinishChannel(summary)`. Для инкремента: `total = count − len(existing posts)` (если <=0 → 0/unknown). Для `limit > 0` — total = limit.
  - `Rescan`: `Progress.Event(fmt.Sprintf("rescan %s: updated=%d deleted=%d", ...))` или Start/Finish без бара.
  - `Daemon`: `Event("new #id")`, `Event("edit #id")`, `Event("delete #id")`.
  - `media.GotdDownloader`: per-file progress через OnProgress + индикатор; в `Fetcher.processUnit` перед `media.Save` бросать `FileStart(info.Name, size?)` (size из документа/фото? если недоступно — 0) и по завершении `FileDone()`; bytes в `SetCounters`.

- [ ] **Step 1: Тесты** — для Sync с фейковым API: подставить Progress в plain-режиме с bytes.Buffer и проверить, что в выводе есть `slug`, `%` (или `N/M`), `ETA`/скорость, и что в `off`-режиме вывода нет. Для `Rescan` — event-строка. Для `Daemon` — event-строки. Для media — проверить, что `GotdDownloader.OnProgress` вызывается (fake-тест на `media` не качает сеть: подменить downloader нельзя — оставь проверку структуры/интерфейса, либо прогоняй только API через переменный `Download` func в GotdDownloader).

- [ ] **Step 2: FAIL**

- [ ] **Step 3: Реализовать** интеграцию; nil-check везде; `go test ./...`.

- [ ] **Step 4: PASS** + `go vet ./...`.

- [ ] **Step 5: Commit** — `git add internal/fetch internal/media && git commit -m "feat: report fetch/media progress, ETA and daemon events"`

---

### Task 5: CLI wiring прогресса, README, финальная проверка

**Files:**
- Modify: `internal/cli/run.go`
- Modify: `README.md`
- Tests: `internal/cli/cli_test.go` (parse `--progress`), maybe `verify` unchanged.

**Interfaces:**
- Consumes: `internal/progress.New`, `progress.Options{Mode: cfg.Progress}`.
- Produces: `Run` создаёт `prog := progress.New(progress.Options{Mode: cfg.Progress})`, ставит `fetcher.Progress = prog`; для `daemon` — те же события в прогресс. `--progress` флаг парсится (override конфига), валидируется (`auto|bar|plain|off`, иначе ошибка Parse или Run).

- [ ] **Step 1: Тест** — `Parse` с `--progress bar` из конфига и флагом; невалидное значение → ошибка.
- [ ] **Step 2: FAIL**
- [ ] **Step 3: Реализовать** + README: раздел «Конфигурация» (путь, пример YAML, приоритеты CLI>env>config>defaults, `verify` офлайн), раздел «Прогресс» (`--progress`, режимы, bar/%/ETA/скорость, stderr).
- [ ] **Step 4: PASS** — `go test ./... && go vet ./... && go build -o bin/tgch_dump ./cmd/tgch_dump`.
- [ ] **Step 5: Commit** — `git add internal/cli README.md && git commit -m "feat: wire progress display and config docs"`

---

## Self-review

- Покрытие: конфиг (Task 1–2), приоритеты (Task 2), прогресс с баром/%/ETA/скоростью (Task 3), интеграция fetch/media/daemon (Task 4), CLI/README (Task 5). Всё — новые тесты без сети/TTY.
- Не сделано намеренно: live-прогон (нужны ключи), config для verify-сети, изменения формата архива.
