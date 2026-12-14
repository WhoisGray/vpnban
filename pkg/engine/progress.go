package engine

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"
)

// tally counts live outcomes for the progress line.
type tally struct{ ok, warn, bad, quiet atomic.Int64 }

const (
	kindOK = iota
	kindWarn
	kindBad
	kindQuiet
)

func (t *tally) add(kind int) {
	switch kind {
	case kindOK:
		t.ok.Add(1)
	case kindWarn:
		t.warn.Add(1)
	case kindBad:
		t.bad.Add(1)
	default:
		t.quiet.Add(1)
	}
}

var (
	progressMu    sync.Mutex
	progressStart = map[string]time.Time{}
	progressDrawn time.Time
	stderrTTY     = term.IsTerminal(int(os.Stderr.Fd()))
	useColor      = stderrTTY && os.Getenv("NO_COLOR") == ""
)

// progress draws a live bar with rate, ETA, outcome counts and the last item on a
// terminal. Logs (CI, pipes) get a plain line every 10%.
func progress(label string, n, total int64, t *tally, last string) {
	progressMu.Lock()
	defer progressMu.Unlock()
	now := time.Now()
	start, ok := progressStart[label]
	if !ok {
		start = now
		progressStart[label] = now
	}
	final, step := n >= total, n%max(1, total/10) == 0
	var c *[4]int64
	if t != nil {
		// One snapshot, so the counts and n/total agree; other workers may have
		// finished while this one waited for the lock.
		c = &[4]int64{t.ok.Load(), t.warn.Load(), t.bad.Load(), t.quiet.Load()}
		n = min(total, max(n, c[0]+c[1]+c[2]+c[3]))
	}
	if !stderrTTY {
		if final || step {
			fmt.Fprintln(os.Stderr, renderBar(label, n, total, now.Sub(start), c, "", 200, false))
		}
	} else if final || now.Sub(progressDrawn) >= 80*time.Millisecond {
		progressDrawn = now
		w, _, err := term.GetSize(int(os.Stderr.Fd()))
		if err != nil || w < 40 {
			w = 100
		}
		fmt.Fprint(os.Stderr, "\r\033[K"+renderBar(label, n, total, now.Sub(start), c, last, w-1, useColor))
		if final {
			fmt.Fprintln(os.Stderr)
		}
	}
	if final {
		delete(progressStart, label)
	}
}

func renderBar(label string, n, total int64, el time.Duration, c *[4]int64, last string, width int, color bool) string {
	const cells = 24
	frac := 1.0
	if total > 0 {
		frac = float64(n) / float64(total)
	}
	fill := int(frac * cells)
	bar := strings.Repeat("█", fill) + strings.Repeat("░", cells-fill)
	if color {
		bar = "\033[36m" + strings.Repeat("█", fill) + "\033[90m" + strings.Repeat("░", cells-fill) + "\033[0m"
	}
	parts := []string{fmt.Sprintf("%s ▕%s▏ %3.0f%% %d/%d", label, bar, frac*100, n, total)}
	if secs := el.Seconds(); secs > 0.2 && n > 0 {
		rate := float64(n) / secs
		eta := "done " + el.Round(100*time.Millisecond).String()
		if n < total {
			eta = "ETA " + time.Duration(float64(total-n)/rate*float64(time.Second)).Round(time.Second).String()
		}
		parts = append(parts, fmt.Sprintf("⚡ %.0f/s · %s", rate, eta))
	}
	if c != nil {
		parts = append(parts, fmt.Sprintf("✅ %d 🟡 %d 🚫 %d ⏳ %d", c[0], c[1], c[2], c[3]))
	}
	if last != "" {
		parts = append(parts, "↳ "+last)
	}
	out := parts[0]
	for _, p := range parts[1:] {
		if dispWidth(out)+3+dispWidth(p) > width {
			break
		}
		out += " │ " + p
	}
	return out
}

// dispWidth is the terminal width of s: emoji take two cells, ANSI codes and
// the emoji variation selector none.
func dispWidth(s string) int {
	w, esc := 0, false
	for _, r := range s {
		switch {
		case esc:
			esc = r != 'm'
		case r == '\033':
			esc = true
		case r == 0xFE0F:
		case r >= 0x1F000 || strings.ContainsRune("✅⏳➖❔⚡", r):
			w += 2
		default:
			w++
		}
	}
	return w
}

func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-dispWidth(s)))
}

// renderTable draws a box table sized to its widest cells.
func renderTable(head []string, rows [][]string) string {
	width := make([]int, len(head))
	for i, h := range head {
		width[i] = dispWidth(h)
	}
	for _, r := range rows {
		for i, c := range r {
			width[i] = max(width[i], dispWidth(c))
		}
	}
	line := func(l, m, r string) string {
		segs := make([]string, len(width))
		for i, w := range width {
			segs[i] = strings.Repeat("─", w+2)
		}
		return l + strings.Join(segs, m) + r + "\n"
	}
	row := func(cells []string) string {
		var b strings.Builder
		for i, c := range cells {
			b.WriteString("│ " + pad(c, width[i]) + " ")
		}
		return b.String() + "│\n"
	}
	var b strings.Builder
	b.WriteString(line("┌", "┬", "┐"))
	b.WriteString(row(head))
	b.WriteString(line("├", "┼", "┤"))
	for _, r := range rows {
		b.WriteString(row(r))
	}
	b.WriteString(line("└", "┴", "┘"))
	return b.String()
}

// statusEmoji maps a probe verdict to one two-cell emoji.
func statusEmoji(st string) string {
	switch st {
	case "real":
		return "✅"
	case "p1":
		return "🟡"
	case "fake":
		return "🚫"
	case "silent":
		return "⏳"
	case "closed":
		return "🔒"
	case "other":
		return "👀"
	case "unproven":
		return "❔"
	default:
		return "➖"
	}
}

// hitKind sorts a finished server into the live tally.
func hitKind(h nordHit) int {
	switch {
	case h.Fresh == "yes" && h.Firewall == "clean":
		return kindOK
	case h.Fresh == "yes":
		return kindWarn
	case h.Fresh == "no":
		return kindBad
	default:
		return kindQuiet
	}
}

func hitLabel(h nordHit) string {
	if ms := h.rtt(); ms < 1<<30 {
		return fmt.Sprintf("%s %dms", h.Server.Hostname, ms)
	}
	return h.Server.Hostname
}

func bold(s string) string {
	if useColor {
		return "\033[1m" + s + "\033[0m"
	}
	return s
}
