package progress

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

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
	barMinInterval = 80 * time.Millisecond
	barWidth       = 20
)

// Options configures a Progress reporter.
type Options struct {
	Mode  string
	Out   io.Writer // stderr by default
	IsTTY bool      // auto-detect if false and Mode=="auto"
	Now   func() time.Time
	Width int // terminal width; 0 detects or falls back to 80
}

// Progress reports dump progress to Out. All methods are nil-safe and safe for
// concurrent use (daemon update handlers and rescan loops share one reporter).
type Progress struct {
	mu sync.Mutex

	mode  Mode
	out   io.Writer
	now   func() time.Time
	width int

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

	// renderedLines is the number of lines currently occupied by the bar-mode
	// frame above the cursor. Rendering a frame never emits a trailing newline,
	// so the next frame can move back up and overwrite it without flicker.
	renderedLines int
	lastRender    time.Time

	fileActive  bool
	fileName    string
	fileTotal   int64
	fileDone    int64
	fileStarted time.Time
	fileRenders int64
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
	// Bar mode needs working ANSI cursor control. On Windows this enables
	// virtual terminal processing for conhost/PowerShell; if that is not
	// possible (or on a non-TTY), degrade to plain periodic lines instead of
	// corrupting the terminal with escape codes.
	if mode == ModeBar && !enableANSIConsole(out) {
		mode = ModePlain
	}

	return &Progress{mode: mode, out: out, now: now, width: o.Width}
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
	if p.renderedLines > 0 {
		p.clearFrameLocked()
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
	p.lastRender = p.started
	p.resetFileLocked()

	switch p.mode {
	case ModePlain:
		fmt.Fprintf(p.out, "[%s] start: 0/%s\n", p.slug, totalLabel(p.total))
	case ModeBar:
		p.renderFrameLocked()
	}
}

func (p *Progress) resetFileLocked() {
	p.fileActive = false
	p.fileName = ""
	p.fileTotal = 0
	p.fileDone = 0
	p.fileStarted = time.Time{}
	p.fileRenders = 0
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
		p.renderFrameLocked()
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
	if p.mode == ModeBar {
		p.renderFrameLocked()
	}
}

// FileStart starts tracking the current file. In bar mode files larger than
// 1 MiB get their own line in the frame; smaller files are ignored.
func (p *Progress) FileStart(name string, total int64) {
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
		p.fileActive = true
		p.fileName = name
		p.fileTotal = total
		p.fileDone = 0
		p.fileStarted = p.now()
		p.fileRenders = 0
	case ModeBar:
		if total <= fileBarMinSize {
			return
		}
		p.fileActive = true
		p.fileName = name
		p.fileTotal = total
		p.fileDone = 0
		p.fileStarted = p.now()
		p.fileRenders = 0
		p.renderFrameLocked()
	}
}

// FileProgress updates the current file's downloaded byte count.
func (p *Progress) FileProgress(done int64) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff || !p.fileActive {
		return
	}
	p.fileDone = done
	switch p.mode {
	case ModePlain:
		t := p.now()
		if t.Sub(p.lastPrint) >= plainInterval {
			p.writePlainStatus(t)
			p.lastPrint = t
		}
	case ModeBar:
		t := p.now()
		p.fileRenders++
		if p.fileRenders == 1 || t.Sub(p.lastRender) >= barMinInterval ||
			(p.fileTotal > 0 && p.fileDone >= p.fileTotal) {
			p.renderFrameLocked()
		}
	}
}

// FileDone finishes the current file line/state.
func (p *Progress) FileDone() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.mode == ModeOff || !p.fileActive {
		return
	}
	p.resetFileLocked()
	if p.mode == ModeBar {
		p.renderFrameLocked()
	}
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
	if p.mode == ModeBar && p.renderedLines > 0 {
		p.clearFrameLocked()
		fmt.Fprintln(p.out, line)
		p.renderFrameLocked()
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
	unknown := p.total <= 0
	switch p.mode {
	case ModePlain:
		p.writePlainStatus(p.now())
		p.resetFileLocked()
	case ModeBar:
		if p.renderedLines > 0 {
			p.clearFrameLocked()
		}
		p.resetFileLocked()
		// Unknown totals have no completed progress frame; emit an explicit
		// state/count line before the summary.
		if unknown {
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
	if p.mode == ModeBar && p.renderedLines > 0 {
		p.clearFrameLocked()
	}
	p.resetFileLocked()
}

// renderFrameLocked redraws the whole multi-line bar-mode frame: the overall
// channel progress line and, when active, the current file line below it.
func (p *Progress) renderFrameLocked() {
	if p.mode != ModeBar {
		return
	}
	lines := make([]string, 0, 2)
	lines = append(lines, p.overallBarLine())
	if p.fileActive {
		lines = append(lines, p.fileLine())
	}
	p.writeFrameLocked(lines)
	p.lastRender = p.now()
}

func (p *Progress) writeFrameLocked(lines []string) {
	old := p.renderedLines
	var b strings.Builder

	// Move back to the first line of the previous frame.
	if old > 0 {
		b.WriteByte('\r')
		if old > 1 {
			fmt.Fprintf(&b, "\x1b[%dA", old-1)
		}
	} else {
		b.WriteByte('\r')
	}

	for i, line := range lines {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString("\x1b[2K")
		b.WriteString(line)
	}

	// Erase leftover lines if the new frame is shorter (e.g. file finished).
	if old > len(lines) {
		extra := old - len(lines)
		for i := 0; i < extra; i++ {
			b.WriteString("\r\n\x1b[2K")
		}
		fmt.Fprintf(&b, "\x1b[%dA", extra)
	}

	io.WriteString(p.out, b.String())
	p.renderedLines = len(lines)
}

// clearFrameLocked erases the current frame and leaves the cursor at column 0
// of its first line, ready for an event/final line or a fresh frame.
func (p *Progress) clearFrameLocked() {
	if p.renderedLines == 0 {
		return
	}
	old := p.renderedLines
	var b strings.Builder
	b.WriteByte('\r')
	if old > 1 {
		fmt.Fprintf(&b, "\x1b[%dA", old-1)
	}
	for i := 0; i < old; i++ {
		b.WriteString("\x1b[2K")
		if i < old-1 {
			b.WriteString("\r\n")
		}
	}
	if old > 1 {
		fmt.Fprintf(&b, "\x1b[%dA\r", old-1)
	}
	io.WriteString(p.out, b.String())
	p.renderedLines = 0
}

func (p *Progress) terminalWidth() int {
	if p.width > 0 {
		return p.width
	}
	if f, ok := p.out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}
	return 80
}

func runeLen(s string) int { return len([]rune(s)) }

func truncateText(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 3 {
		return string(r[:max])
	}
	return string(r[:max-3]) + "..."
}

func makeBar(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	fill := int(pct / 100 * float64(width))
	if fill < 0 {
		fill = 0
	}
	if fill > width {
		fill = width
	}
	return strings.Repeat("#", fill) + strings.Repeat("-", width-fill)
}

// fitLine joins desc and info into at most width columns, shrinking the bar
// width and truncating desc/name when necessary. infoFor renders the suffix
// with a given bar width.
func fitLine(width int, lead string, infoFor func(barWidth int) string) string {
	if width <= 0 {
		return ""
	}
	bw := barWidth
	for ; bw > 0; bw-- {
		info := infoFor(bw)
		if runeLen(lead)+1+runeLen(info) <= width {
			return lead + " " + info
		}
	}
	info := infoFor(0)
	if runeLen(info) >= width {
		return truncateText(info, width)
	}
	avail := width - runeLen(info) - 1
	if avail >= 8 {
		return truncateText(lead, avail) + " " + info
	}
	// Extreme narrow terminal: compact to whatever fits.
	return truncateText(info, width)
}

func (p *Progress) overallBarLine() string {
	now := p.now()
	elapsed := now.Sub(p.started)
	if elapsed < 0 {
		elapsed = 0
	}
	rate := Rate(p.processed, elapsed)
	rateText := fmt.Sprintf("%.1f msg/s", rate)
	desc := p.barDescription()
	count := fmt.Sprintf("%d/-", p.processed)
	pct := "--%"
	eta := FormatETA(0, false)
	pctVal := -1.0

	if p.total > 0 {
		pctVal = 100 * float64(p.processed) / float64(p.total)
		if pctVal < 0 {
			pctVal = 0
		}
		if pctVal > 100 {
			pctVal = 100
		}
		pct = fmt.Sprintf("%.0f%%", pctVal)
		count = fmt.Sprintf("%d/%d", p.processed, p.total)

		remaining := p.total - p.processed
		if remaining < 0 {
			remaining = 0
		}
		switch {
		case remaining == 0:
			eta = FormatETA(0, true)
		case rate > 0:
			eta = FormatETA(time.Duration(float64(remaining)/rate*float64(time.Second)), true)
		}
	}

	width := p.terminalWidth()
	lead := desc
	infoFor := func(bw int) string {
		bar := ""
		if bw > 0 {
			bar = makeBar(pctVal, bw)
			return fmt.Sprintf("%s [%s] %s (%s), ETA %s", count, bar, pct, rateText, eta)
		}
		if runeLen(lead)+1+runeLen(count)+runeLen(pct)+runeLen(rateText)+runeLen(eta)+16 <= width {
			return fmt.Sprintf("%s %s (%s), ETA %s", count, pct, rateText, eta)
		}
		return fmt.Sprintf("%s %s, ETA %s", count, pct, eta)
	}
	return fitLine(width, lead, infoFor)
}

func (p *Progress) fileLine() string {
	now := p.now()
	elapsed := now.Sub(p.fileStarted)
	if elapsed < 0 {
		elapsed = 0
	}
	rate := Rate(p.fileDone, elapsed)
	pct := filePercentLabel(p.fileDone, p.fileTotal)
	pctVal := -1.0
	if p.fileTotal > 0 {
		pctVal = 100 * float64(p.fileDone) / float64(p.fileTotal)
		if pctVal < 0 {
			pctVal = 0
		}
		if pctVal > 100 {
			pctVal = 100
		}
	}
	bytesText := FormatBytes(p.fileDone)
	if p.fileTotal > 0 {
		bytesText = fmt.Sprintf("%s/%s", FormatBytes(p.fileDone), FormatBytes(p.fileTotal))
	}
	speed := fmt.Sprintf("%s/s", FormatBytes(int64(rate)))
	eta := FormatETA(0, false)
	if p.fileTotal > 0 {
		remaining := p.fileTotal - p.fileDone
		if remaining < 0 {
			remaining = 0
		}
		switch {
		case remaining == 0:
			eta = FormatETA(0, true)
		case rate > 0:
			eta = FormatETA(time.Duration(float64(remaining)/rate*float64(time.Second)), true)
		}
	}

	width := p.terminalWidth()
	fullNoBar := fmt.Sprintf("%s %s, %s, ETA %s", pct, bytesText, speed, eta)
	compact := fmt.Sprintf("%s %s", pct, bytesText)
	// Try with a full/shrinking bar first.
	for bw := barWidth; bw > 0; bw-- {
		info := fmt.Sprintf("[%s] %s %s, %s, ETA %s", makeBar(pctVal, bw), pct, bytesText, speed, eta)
		if runeLen(p.fileName)+1+runeLen(info) <= width {
			return p.fileName + " " + info
		}
	}
	// No bar: keep full file stats if possible, otherwise compact to pct/bytes
	// so at least a truncated file name still fits.
	info := fullNoBar
	if runeLen(p.fileName)+1+runeLen(info) > width {
		info = compact
	}
	if runeLen(info) >= width {
		return truncateText(info, width)
	}
	avail := width - runeLen(info) - 1
	if avail >= 4 {
		return truncateText(p.fileName, avail) + " " + info
	}
	return truncateText(info, width)
}

func filePercentLabel(done, total int64) string {
	if total <= 0 {
		return "--%"
	}
	pctVal := 100 * float64(done) / float64(total)
	if pctVal < 0 {
		pctVal = 0
	}
	if pctVal > 100 {
		pctVal = 100
	}
	return fmt.Sprintf("%.0f%%", pctVal)
}
