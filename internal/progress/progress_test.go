package progress

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

func stripANSI(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "\r", " ")
}

func TestOffWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "off", Out: &buf, IsTTY: true})
	p.StartChannel("ch", 10)
	p.AddMessages(5)
	p.SetCounters(1, 2, 3, 4000)
	p.FileStart("a.jpg", 100)
	p.FileProgress(50)
	p.FileDone()
	p.Event("new #1")
	p.FinishChannel("done")
	p.Close()
	if buf.Len() != 0 {
		t.Fatalf("expected no output, got %q", buf.String())
	}
}

func TestPlainNonTTYOutputsPercentAndETA(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "plain", Out: &buf, IsTTY: false, Now: func() time.Time { return now }})
	p.StartChannel("pravets_it", 10)
	p.AddMessages(5)
	p.AddMessages(5) // triggers periodic/finish line
	p.FinishChannel("summary")
	out := buf.String()
	want := "[pravets_it] start: 0/10\n" +
		"[pravets_it] 10/10 (100%), 0.0 msg/s, ETA 00:00, +0 ~0, media 0, 0 B\n" +
		"[pravets_it] done: summary\n"
	if out != want {
		t.Fatalf("output mismatch:\ngot:  %q\nwant: %q", out, want)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("plain output contains ANSI: %q", out)
	}
}

func TestAutoNonTTYFallsBackToPlain(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "auto", Out: &buf, IsTTY: false})
	p.StartChannel("ch", 3)
	p.AddMessages(3)
	p.FinishChannel("ok")
	out := buf.String()
	if !strings.Contains(out, "[ch] start: 0/3\n") {
		t.Fatalf("missing start line: %q", out)
	}
	if !strings.Contains(out, "3/3 (100%)") {
		t.Fatalf("missing percent line: %q", out)
	}
	if !strings.Contains(out, "[ch] done: ok\n") {
		t.Fatalf("missing finish line: %q", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("non-TTY output contains ANSI: %q", out)
	}
}

func TestFormatHelpers(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1536, "1.5 KB"},
		{4000, "3.9 KB"},
		{1024 * 1024, "1.0 MB"},
		{1536 * 1024, "1.5 MB"},
		{2 * 1024 * 1024 * 1024, "2.0 GB"},
	}
	for _, c := range cases {
		if got := FormatBytes(c.n); got != c.want {
			t.Errorf("FormatBytes(%d) = %q, want %q", c.n, got, c.want)
		}
	}

	etaCases := []struct {
		d    time.Duration
		ok   bool
		want string
	}{
		{0, false, "--:--"},
		{90 * time.Second, false, "--:--"},
		{0, true, "00:00"},
		{-5 * time.Second, true, "00:00"},
		{65 * time.Second, true, "01:05"},
		{90 * time.Second, true, "01:30"},
		{3661 * time.Second, true, "1:01:01"},
	}
	for _, c := range etaCases {
		if got := FormatETA(c.d, c.ok); got != c.want {
			t.Errorf("FormatETA(%v, %v) = %q, want %q", c.d, c.ok, got, c.want)
		}
	}

	if got := Rate(10, 2*time.Second); got != 5 {
		t.Errorf("Rate(10, 2s) = %v, want 5", got)
	}
	if got := Rate(0, 2*time.Second); got != 0 {
		t.Errorf("Rate(0, 2s) = %v, want 0", got)
	}
	if got := Rate(10, 0); got != 0 {
		t.Errorf("Rate(10, 0) = %v, want 0", got)
	}
	if got := Rate(-1, time.Second); got != 0 {
		t.Errorf("Rate(-1, 1s) = %v, want 0", got)
	}
}

func TestPlainPeriodicThrottleAndStatus(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "plain", Out: &buf, Now: func() time.Time { return now }})
	p.StartChannel("ch", 10)
	p.AddMessages(3)
	now = now.Add(6 * time.Second)
	p.AddMessages(2) // 6s since start/last print -> line
	p.SetCounters(1, 2, 3, 4000)
	now = now.Add(1 * time.Second)
	p.AddMessages(1) // only 1s since last print -> suppressed
	now = now.Add(5 * time.Second)
	p.AddMessages(1) // 6s since last print -> line

	want := "[ch] start: 0/10\n" +
		"[ch] 5/10 (50%), 0.8 msg/s, ETA 00:06, +0 ~0, media 0, 0 B\n" +
		"[ch] 7/10 (70%), 0.6 msg/s, ETA 00:05, +1 ~2, media 3, 3.9 KB\n"
	if got := buf.String(); got != want {
		t.Fatalf("output mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestPlainUnknownTotal(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "plain", Out: &buf, Now: func() time.Time { return now }})
	p.StartChannel("ch", 0)
	now = now.Add(5 * time.Second)
	p.AddMessages(2)

	want := "[ch] start: 0/?\n" +
		"[ch] 2/? (--%), 0.4 msg/s, ETA --:--, +0 ~0, media 0, 0 B\n"
	if got := buf.String(); got != want {
		t.Fatalf("output mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestPlainEvent(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "plain", Out: &buf})
	p.Event("boot")
	p.StartChannel("ch", 1)
	p.Event("new #1")
	p.FinishChannel("")
	want := "boot\n" +
		"[ch] start: 0/1\n" +
		"[ch] new #1\n" +
		"[ch] 0/1 (0%), 0.0 msg/s, ETA --:--, +0 ~0, media 0, 0 B\n" +
		"[ch] done\n"
	if got := buf.String(); got != want {
		t.Fatalf("output mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestPlainSkipsPerFileBar(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "plain", Out: &buf})
	p.StartChannel("ch", 10)
	before := buf.String()
	p.FileStart("big.bin", 2<<20)
	p.FileProgress(1 << 20)
	p.FileDone()
	if got := buf.String(); got != before {
		t.Fatalf("plain mode wrote per-file output: %q", got[len(before):])
	}
}

func TestBarModeRendersProgressCountersAndEvents(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true})
	p.StartChannel("ch", 5)
	p.AddMessages(2)
	p.SetCounters(1, 2, 3, 4000)
	p.Event("new #1")
	p.FinishChannel("done")
	p.Close()
	out := buf.String()
	for _, want := range []string{"ch", "+1 ~2", "media 3", "3.9 KB", "new #1", "done"} {
		if !strings.Contains(out, want) {
			t.Errorf("bar output missing %q: %q", want, out)
		}
	}
}

func TestBarUnknownTotal(t *testing.T) {
	for _, total := range []int64{0, -5} {
		t.Run(map[int64]string{0: "zero", -5: "negative"}[total], func(t *testing.T) {
			var buf bytes.Buffer
			p := New(Options{Mode: "bar", Out: &buf, IsTTY: true})
			p.StartChannel("ch", total)
			p.AddMessages(1)
			p.AddMessages(1)
			p.SetCounters(1, 2, 3, 4000)
			p.FinishChannel("unknown")
			p.Close()

			out := stripANSI(buf.String())
			for _, bad := range []string{"NaN", "progress error", "%!"} {
				if strings.Contains(out, bad) {
					t.Fatalf("unknown-total bar output contains %q: %q", bad, out)
				}
			}
			// Indeterminate bar renders accumulated count as N/- and description.
			if !strings.Contains(out, "2/-") {
				t.Fatalf("message additions not reflected in bar: %q", out)
			}
			if !strings.Contains(out, "ch | +1 ~2 media 3 3.9 KB") {
				t.Fatalf("description/counters missing: %q", out)
			}
			// Final state/count line and summary are emitted on finish.
			if !strings.Contains(out, "[ch] 2/? (--%),") {
				t.Fatalf("missing final state/count line: %q", out)
			}
			if !strings.Contains(out, "+1 ~2, media 3, 3.9 KB") {
				t.Fatalf("missing final counters: %q", out)
			}
			if !strings.Contains(out, "[ch] done: unknown") {
				t.Fatalf("missing summary: %q", out)
			}
		})
	}
}

func TestBarPerFileOnlyOver1MiB(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true})
	p.StartChannel("ch", 10)
	before := buf.Len()
	p.FileStart("small.jpg", 100)
	p.FileProgress(50)
	p.FileDone()
	if buf.Len() != before {
		t.Fatalf("small file rendered per-file bar: %q", buf.String()[before:])
	}
	p.FileStart("big.bin", 2<<20)
	p.FileProgress(1 << 20)
	p.FileDone()
	out := buf.String()
	if !strings.Contains(out, "big.bin") {
		t.Fatalf("big file bar missing name: %q", out)
	}
	if strings.Contains(out, "small.jpg") {
		t.Fatalf("small file should not render bar: %q", out)
	}
	p.Close()
}

func TestAutoTTYChoosesBar(t *testing.T) {
	var barBuf bytes.Buffer
	p := New(Options{Mode: "auto", Out: &barBuf, IsTTY: true})
	p.StartChannel("ch", 10)
	p.FileStart("big.bin", 2<<20)
	p.FileProgress(1 << 20)
	p.FileDone()
	p.Close()
	if !strings.Contains(barBuf.String(), "big.bin") {
		t.Fatalf("auto+TTY did not use bar mode: %q", barBuf.String())
	}

	var plainBuf bytes.Buffer
	p2 := New(Options{Mode: "auto", Out: &plainBuf, IsTTY: false})
	p2.StartChannel("ch", 10)
	p2.FileStart("big.bin", 2<<20)
	p2.FileProgress(1 << 20)
	p2.FileDone()
	p2.Close()
	if strings.Contains(plainBuf.String(), "big.bin") {
		t.Fatalf("auto non-TTY should not render per-file bar: %q", plainBuf.String())
	}
}

func TestNilProgressIsSafe(t *testing.T) {
	var p *Progress
	p.StartChannel("ch", 10)
	p.AddMessages(1)
	p.SetCounters(1, 2, 3, 4)
	p.FileStart("a.jpg", 100)
	p.FileProgress(50)
	p.FileDone()
	p.Event("e")
	p.FinishChannel("done")
	p.Close()
}

func TestEventForUsesExplicitSlug(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "plain", Out: &buf})
	p.StartChannel("chan-a", 10)
	p.EventFor("chan-b", "new #7")
	p.Event("legacy")
	out := buf.String()
	if !strings.Contains(out, "[chan-b] new #7\n") {
		t.Fatalf("EventFor did not use explicit slug: %q", out)
	}
	if strings.Contains(out, "[chan-a] new #7") {
		t.Fatalf("EventFor picked up current channel: %q", out)
	}
	if !strings.Contains(out, "[chan-a] legacy\n") {
		t.Fatalf("Event changed behavior: %q", out)
	}
}

func TestConcurrentAccessIsSafe(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "plain", Out: &buf})
	p.StartChannel("a", 10)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			slug := []string{"a", "b", "c", "d"}[i]
			for j := 0; j < 50; j++ {
				p.EventFor(slug, "event")
				p.AddMessages(1)
				p.SetCounters(int64(j), 0, 0, 0)
			}
		}(i)
	}
	wg.Wait()
	p.Close()
	out := buf.String()
	for _, slug := range []string{"a", "b", "c", "d"} {
		if !strings.Contains(out, "["+slug+"] event\n") {
			t.Fatalf("missing events for %s in output", slug)
		}
	}
}

func TestCloseIdempotent(t *testing.T) {
	var buf bytes.Buffer
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true})
	p.StartChannel("ch", 2)
	p.AddMessages(1)
	p.Close()
	first := buf.String()
	p.Close()
	p.AddMessages(1)
	p.FileDone()
	if buf.String() != first {
		t.Fatalf("output changed after Close: %q", buf.String())
	}
}

// renderScreen applies the small ANSI subset emitted by bar mode (\r, \n,
// CSI nA and CSI 2K) to a virtual terminal so tests can inspect the currently
// visible frame instead of historical bytes.
func renderScreen(raw string) []string {
	rows := [][]rune{{}}
	row, col := 0, 0
	ensure := func(r int) {
		for len(rows) <= r {
			rows = append(rows, []rune{})
		}
	}
	put := func(ch rune) {
		ensure(row)
		for len(rows[row]) < col {
			rows[row] = append(rows[row], ' ')
		}
		if col < len(rows[row]) {
			rows[row][col] = ch
		} else {
			rows[row] = append(rows[row], ch)
		}
		col++
	}
	for i := 0; i < len(raw); {
		c := raw[i]
		if c == '\x1b' && i+1 < len(raw) && raw[i+1] == '[' {
			j := i + 2
			for j < len(raw) && ((raw[j] >= '0' && raw[j] <= '9') || raw[j] == ';' || raw[j] == '?') {
				j++
			}
			if j < len(raw) {
				params := raw[i+2 : j]
				cmd := raw[j]
				n := 0
				if params != "" {
					n, _ = strconv.Atoi(params)
				}
				switch cmd {
				case 'A':
					row -= n
					if row < 0 {
						row = 0
					}
				case 'K':
					ensure(row)
					rows[row] = []rune{}
				}
				i = j + 1
				continue
			}
		}
		if c == '\r' {
			col = 0
			i++
			continue
		}
		if c == '\n' {
			row++
			col = 0
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		put(r)
		i += size
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = string(r)
	}
	return out
}

func screenLines(raw string) []string {
	var out []string
	for _, line := range renderScreen(raw) {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func lineContaining(lines []string, sub string) string {
	for _, line := range lines {
		if strings.Contains(line, sub) {
			return line
		}
	}
	return ""
}

func TestBarShowsOverallAndFileSimultaneously(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true, Now: func() time.Time { return now }})
	p.StartChannel("ch", 10)
	p.AddMessages(5)
	p.SetCounters(1, 2, 3, 4<<20)
	p.FileStart("video.mp4", 100<<20)
	now = now.Add(2 * time.Second)
	p.FileProgress(50 << 20)

	lines := screenLines(buf.String())
	if len(lines) != 2 {
		t.Fatalf("expected exactly two visible frame lines, got %q", lines)
	}
	overall := lineContaining(lines, "ch |")
	file := lineContaining(lines, "video.mp4")
	if overall == "" || file == "" {
		t.Fatalf("missing overall or file line in frame: %q", lines)
	}
	for _, want := range []string{"5/10", "50%", "+1 ~2", "media 3", "4.0 MB", "ETA"} {
		if !strings.Contains(overall, want) {
			t.Errorf("overall line missing %q: %q", want, overall)
		}
	}
	for _, want := range []string{"video.mp4", "50%", "50.0 MB/100.0 MB", "25.0 MB/s", "ETA"} {
		if !strings.Contains(file, want) {
			t.Errorf("file line missing %q: %q", want, file)
		}
	}
	for _, line := range lines {
		if strings.Contains(line, "ch |") && strings.Contains(line, "video.mp4") {
			t.Fatalf("overall and file text interleaved on one line: %q", line)
		}
	}

	// Event line must not corrupt the two-line frame.
	p.Event("new #9")
	lines = screenLines(buf.String())
	if len(lines) != 3 {
		t.Fatalf("expected event plus two frame lines, got %q", lines)
	}
	if !strings.Contains(lines[0], "new #9") ||
		!strings.Contains(lines[1], "ch |") ||
		!strings.Contains(lines[2], "video.mp4") {
		t.Fatalf("event/frame lines corrupted: %q", lines)
	}

	// FileDone removes only the file line and leaves the overall frame intact.
	p.FileDone()
	lines = screenLines(buf.String())
	if len(lines) != 2 {
		t.Fatalf("expected event plus overall line after FileDone, got %q", lines)
	}
	if strings.Contains(strings.Join(lines, "\n"), "video.mp4") {
		t.Fatalf("file line survived FileDone: %q", lines)
	}
	if !strings.Contains(lines[1], "ch |") || !strings.Contains(lines[1], "5/10") {
		t.Fatalf("overall line missing after FileDone: %q", lines)
	}
	p.Close()
	if remaining := screenLines(buf.String()); len(remaining) != 0 {
		// Close cleared the frame below the historical event line; only the
		// event line printed earlier may remain on screen.
		if len(remaining) != 1 || !strings.Contains(remaining[0], "new #9") {
			t.Fatalf("frame not cleared on Close: %q", remaining)
		}
	}
}

func TestBarUnknownTotalWithActiveFile(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true, Now: func() time.Time { return now }})
	p.StartChannel("ch", 0)
	p.AddMessages(2)
	p.FileStart("stream.bin", 100<<20)
	now = now.Add(time.Second)
	p.FileProgress(50 << 20)

	lines := screenLines(buf.String())
	if len(lines) != 2 {
		t.Fatalf("expected two lines, got %q", lines)
	}
	overall := lineContaining(lines, "ch |")
	file := lineContaining(lines, "stream.bin")
	if !strings.Contains(overall, "2/-") || !strings.Contains(overall, "--%") {
		t.Fatalf("unknown overall state missing: %q", overall)
	}
	if !strings.Contains(file, "50%") {
		t.Fatalf("file progress missing: %q", file)
	}
	joined := strings.Join(lines, "\n")
	for _, bad := range []string{"NaN", "%!", "progress error"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("unknown-total output contains %q: %q", bad, joined)
		}
	}
	p.Close()
}

func TestPlainStatusIncludesActiveFile(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "plain", Out: &buf, Now: func() time.Time { return now }})
	p.StartChannel("ch", 10)
	p.AddMessages(2)
	p.FileStart("video.mp4", 100<<20)
	now = now.Add(5 * time.Second)
	p.FileProgress(25 << 20)
	p.FileDone()
	now = now.Add(5 * time.Second)
	p.AddMessages(1)
	p.FinishChannel("ok")

	out := buf.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected start, periodic file status, final status, done; got %q", out)
	}
	if !strings.Contains(lines[1], "[ch] 2/10 (20%)") ||
		!strings.Contains(lines[1], "file video.mp4 25% 25.0 MB/100.0 MB") {
		t.Fatalf("plain periodic line missing file info: %q", lines[1])
	}
	if strings.Contains(lines[2], "video.mp4") {
		t.Fatalf("file info survived FileDone: %q", lines[2])
	}
	if !strings.Contains(lines[2], "[ch] 3/10 (30%)") {
		t.Fatalf("overall progress missing after FileDone: %q", lines[2])
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("plain output contains ANSI: %q", out)
	}
}

func TestBarNarrowWidthTruncatesSafely(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1000, 0)
	p := New(Options{Mode: "bar", Out: &buf, IsTTY: true, Width: 40, Now: func() time.Time { return now }})
	p.StartChannel("very-long-channel-name-for-narrow", 10)
	p.AddMessages(5)
	p.SetCounters(1, 2, 3, 4<<20)
	p.FileStart("Презентация к докладу (очень длинная).pdf", 100<<20)
	now = now.Add(2 * time.Second)
	p.FileProgress(50 << 20)

	lines := screenLines(buf.String())
	if len(lines) != 2 {
		t.Fatalf("expected two visible lines, got %q", lines)
	}
	for _, line := range lines {
		if len([]rune(line)) > 40 {
			t.Errorf("line exceeds width 40 (%d): %q", len([]rune(line)), line)
		}
	}
	overall := lineContaining(lines, "5/10")
	file := lineContaining(lines, "50.0 MB/100.0 MB")
	if overall == "" || file == "" {
		t.Fatalf("narrow frame lost key progress info: %q", lines)
	}
	if !strings.Contains(overall, "50%") {
		t.Errorf("overall percent missing: %q", overall)
	}
	if !strings.Contains(file, "...") || !strings.Contains(file, "50%") {
		t.Errorf("long file name not truncated cleanly: %q", file)
	}
	p.Close()
}

func TestBarFallsBackToPlainWhenANSIConsoleUnavailable(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "progress-*")
	if err != nil {
		t.Fatal(err)
	}
	path := f.Name()
	p := New(Options{Mode: "bar", Out: f, IsTTY: true})
	p.StartChannel("ch", 10)
	p.AddMessages(5)
	p.FileStart("video.mp4", 100<<20)
	p.FileProgress(50 << 20)
	p.FinishChannel("ok")
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	if strings.Contains(out, "\x1b") {
		t.Fatalf("fallback output contains ANSI: %q", out)
	}
	for _, want := range []string{"[ch] start: 0/10", "[ch] done: ok"} {
		if !strings.Contains(out, want) {
			t.Fatalf("fallback plain output missing %q: %q", want, out)
		}
	}
}
