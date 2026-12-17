package progress

import (
	"fmt"
	"time"
)

// FormatBytes formats a byte count using binary units with one decimal for
// KB and above, e.g. 1536 -> "1.5 KB".
func FormatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = int64(1024)
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := unit, 0
	for n/div >= unit && exp < 4 {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTP"[exp])
}

// FormatETA formats a duration as mm:ss or h:mm:ss. When ok is false it
// returns "--:--".
func FormatETA(d time.Duration, ok bool) string {
	if !ok {
		return "--:--"
	}
	if d < 0 {
		d = 0
	}
	secs := int64(d / time.Second)
	h := secs / 3600
	m := (secs % 3600) / 60
	s := secs % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// Rate returns processed items per second. It returns 0 when elapsed or
// processed is non-positive.
func Rate(processed int64, elapsed time.Duration) float64 {
	if processed <= 0 || elapsed <= 0 {
		return 0
	}
	return float64(processed) / elapsed.Seconds()
}

func totalLabel(total int64) string {
	if total > 0 {
		return fmt.Sprintf("%d", total)
	}
	return "?"
}

func (p *Progress) barDescription() string {
	return fmt.Sprintf("%s | +%d ~%d media %d %s",
		p.slug, p.added, p.updated, p.media, FormatBytes(p.bytes))
}

// writePlainStatus prints one ANSI-free status line:
//
//	[slug] processed/total (NN%), X.X msg/s, ETA mm:ss, +added ~updated, media N, X MB
//
// Unknown totals use "?" and "--%".
func (p *Progress) writePlainStatus(t time.Time) {
	elapsed := t.Sub(p.started)
	rate := Rate(p.processed, elapsed)

	processedLabel := fmt.Sprintf("%d", p.processed)
	total := totalLabel(p.total)
	pct := "--%"
	eta := FormatETA(0, false)
	if p.total > 0 {
		pctVal := 100 * float64(p.processed) / float64(p.total)
		if pctVal > 100 {
			pctVal = 100
		}
		pct = fmt.Sprintf("%.0f%%", pctVal)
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

	line := fmt.Sprintf("[%s] %s/%s (%s), %.1f msg/s, ETA %s, +%d ~%d, media %d, %s",
		p.slug, processedLabel, total, pct, rate, eta,
		p.added, p.updated, p.media, FormatBytes(p.bytes))
	if p.fileActive {
		fileBytes := FormatBytes(p.fileDone)
		if p.fileTotal > 0 {
			fileBytes = fmt.Sprintf("%s/%s", FormatBytes(p.fileDone), FormatBytes(p.fileTotal))
		}
		line += fmt.Sprintf(", file %s %s %s", p.fileName, filePercentLabel(p.fileDone, p.fileTotal), fileBytes)
	}
	fmt.Fprintln(p.out, line)
}
