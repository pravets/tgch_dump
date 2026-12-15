package progress

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/schollz/progressbar/v3"
	"golang.org/x/term"
)

// Mode selects how progress is reported.
type Mode string

const (
	ModeAuto  Mode = "auto"
	ModeBar   Mode = "bar"
	ModePlain Mode = "plain"
	ModeOff   Mode = "off"
)

const (
	plainInterval  = 5 * time.Second
	fileBarMinSize = int64(1 << 20) // 1 MiB
)

// Options configures a Progress reporter.
type Options struct {
	Mode  string
	Out   io.Writer // stderr by default
	IsTTY bool      // auto-detect if false and Mode=="auto"
	Now   func() time.Time
}

// Progress reports dump progress to Out. All methods are nil-safe and safe for
// concurrent use (daemon update handlers and rescan loops share one reporter).
type Progress struct {
	mu sync.Mutex

	mode Mode
	out  io.Writer
	now  func() time.Time

	slug      string
	total     int64
	processed int64
	added     int64
	updated   int64
	media     int64
	bytes     int64

	started   time.Time
	lastPrint time.Time
	closed    bool

	bar     *progressbar.ProgressBar
	fileBar *progressbar.ProgressBar
}

// New creates a progress reporter. Nil Out defaults to os.Stderr and nil Now
// defaults to time.Now. TTY detection is only attempted for os.Stderr.
func New(o Options) *Progress {
	out := o.Out
	if out == nil {
		out = os.Stderr
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}

	raw := strings.ToLower(strings.TrimSpace(o.Mode))
	if raw == "" {
		raw = string(ModeAuto)
	}
	mode := Mode(raw)
	switch mode {
	case ModeAuto, ModeBar, ModePlain, ModeOff:
	default:
		mode = ModeAuto
	}

	if mode == ModeAuto || mode == ModeBar {
		tty := o.IsTTY
		if !tty && out == os.Stderr {
			tty = term.IsTerminal(int(os.Stderr.Fd()))
		}
		if mode == ModeAuto {
			if tty {
				mode = ModeBar
			} else {
				mode = ModePlain
			}
		} else if mode == ModeBar && !tty {
			mode = ModePlain
		}
	}

	return &Progress{mode: mode, out: out, now: now}
}

// StartChannel begins reporting for a channel. total <= 0 means unknown.
func (p *Progress) StartChannel(slug string, total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff {
		return
	}
	if p.bar != nil {
		_ = p.bar.Exit()
		p.bar = nil
	}
	if p.fileBar != nil {
		_ = p.fileBar.Exit()
		p.fileBar = nil
	}
	p.slug = slug
	p.total = total
	p.processed = 0
	p.added = 0
	p.updated = 0
	p.media = 0
	p.bytes = 0
	p.started = p.now()
	p.lastPrint = p.started

	switch p.mode {
	case ModePlain:
		fmt.Fprintf(p.out, "[%s] start: 0/%s\n", p.slug, totalLabel(p.total))
	case ModeBar:
		barTotal := p.total
		if barTotal <= 0 {
			barTotal = -1 // progressbar's unknown-length sentinel
		}
		p.bar = progressbar.NewOptions64(barTotal,
			progressbar.OptionSetWriter(p.out),
			progressbar.OptionSetDescription(p.barDescription()),
			progressbar.OptionShowCount(),
			progressbar.OptionShowIts(),
			progressbar.OptionSetItsString("msg"),
			progressbar.OptionSetElapsedTime(true),
			progressbar.OptionSetPredictTime(true),
			progressbar.OptionSpinnerType(14),
			progressbar.OptionClearOnFinish(),
		)
		_ = p.bar.RenderBlank()
	}
}

// AddMessages records n processed messages and updates the bar/status line.
func (p *Progress) AddMessages(n int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff {
		return
	}
	p.processed += n
	switch p.mode {
	case ModePlain:
		t := p.now()
		if t.Sub(p.lastPrint) >= plainInterval {
			p.writePlainStatus(t)
			p.lastPrint = t
		}
	case ModeBar:
		if p.bar != nil {
			if err := p.bar.Add64(n); err != nil {
				p.noteBarError(err)
			}
		}
	}
}

// SetCounters updates added/updated/media/bytes counters.
func (p *Progress) SetCounters(added, updated, media int64, bytes int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff {
		return
	}
	p.added = added
	p.updated = updated
	p.media = media
	p.bytes = bytes
	if p.mode == ModeBar && p.bar != nil {
		p.bar.Describe(p.barDescription())
	}
}

// FileStart starts a per-file bar for files larger than 1 MiB in bar mode.
func (p *Progress) FileStart(name string, total int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode != ModeBar || total <= fileBarMinSize {
		return
	}
	if p.fileBar != nil {
		_ = p.fileBar.Exit()
		p.fileBar = nil
	}
	p.fileBar = progressbar.NewOptions64(total,
		progressbar.OptionSetWriter(p.out),
		progressbar.OptionSetDescription(name),
		progressbar.OptionShowBytes(true),
		progressbar.OptionShowTotalBytes(true),
		progressbar.OptionSetElapsedTime(true),
		progressbar.OptionSetPredictTime(true),
		progressbar.OptionClearOnFinish(),
	)
	_ = p.fileBar.RenderBlank()
}

// noteBarError reports a progressbar error without interrupting the dump.
func (p *Progress) noteBarError(err error) {
	if err == nil {
		return
	}
	fmt.Fprintf(p.out, "[%s] progress error: %v\n", p.slug, err)
}

// FileProgress updates the current per-file bar.
func (p *Progress) FileProgress(done int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode != ModeBar || p.fileBar == nil {
		return
	}
	_ = p.fileBar.Set64(done)
}

// FileDone finishes the current per-file bar.
func (p *Progress) FileDone() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode != ModeBar || p.fileBar == nil {
		return
	}
	_ = p.fileBar.Finish()
	_ = p.fileBar.Exit()
	p.fileBar = nil
}

// Event prints a single event line (plain and bar modes), prefixed with the
// channel started most recently via StartChannel.
func (p *Progress) Event(msg string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eventLocked(p.slug, msg)
}

// EventFor prints an event line attributed to an explicit channel without
// touching the current channel state. It is safe to call concurrently with
// another channel's StartChannel/AddMessages.
func (p *Progress) EventFor(slug, msg string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eventLocked(slug, msg)
}

func (p *Progress) eventLocked(slug, msg string) {
	if p.closed || p.mode == ModeOff {
		return
	}
	line := msg
	if slug != "" {
		line = fmt.Sprintf("[%s] %s", slug, msg)
	}
	if p.mode == ModeBar && p.bar != nil {
		_ = p.bar.Clear()
		fmt.Fprintln(p.out, line)
		_ = p.bar.Add(0)
		return
	}
	fmt.Fprintln(p.out, line)
}

// FinishChannel prints the final status line and optional summary.
func (p *Progress) FinishChannel(summary string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff {
		return
	}
	switch p.mode {
	case ModePlain:
		p.writePlainStatus(p.now())
	case ModeBar:
		if p.fileBar != nil {
			if err := p.fileBar.Finish(); err != nil {
				p.noteBarError(err)
			}
			_ = p.fileBar.Exit()
			p.fileBar = nil
		}
		if p.bar != nil {
			// Finish works for both known and unknown totals: it marks the
			// bar finished so the unknown-length spinner goroutine exits.
			if err := p.bar.Finish(); err != nil {
				p.noteBarError(err)
			}
			_ = p.bar.Exit()
			p.bar = nil
		}
		// Unknown totals have no completed progress frame; emit an explicit
		// state/count line before the summary.
		if p.total <= 0 {
			p.writePlainStatus(p.now())
		}
	}
	if summary != "" {
		fmt.Fprintf(p.out, "[%s] done: %s\n", p.slug, summary)
	} else {
		fmt.Fprintf(p.out, "[%s] done\n", p.slug)
	}
}

// Close releases any active bars. It is idempotent.
func (p *Progress) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	if p.fileBar != nil {
		_ = p.fileBar.Exit()
		p.fileBar = nil
	}
	if p.bar != nil {
		_ = p.bar.Exit()
		p.bar = nil
	}
}
