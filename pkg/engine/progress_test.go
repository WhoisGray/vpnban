package engine

import (
	"strings"
	"testing"
	"time"
)

func TestRenderBarFitsWidth(t *testing.T) {
	tl := &[4]int64{1, 0, 1, 0}
	full := renderBar("🌐 NordVPN", 50, 200, 2*time.Second, tl, "se123.nordvpn.com 45ms", 300, true)
	for _, want := range []string{"25%", "50/200", "ETA", "✅ 1", "🚫 1", "↳ se123"} {
		if !strings.Contains(full, want) {
			t.Fatalf("missing %q in %q", want, full)
		}
	}
	if narrow := renderBar("🌐 NordVPN", 50, 200, 2*time.Second, tl, "se123.nordvpn.com 45ms", 60, false); dispWidth(narrow) > 60 && strings.Contains(narrow, "│") {
		t.Fatalf("too wide (%d): %q", dispWidth(narrow), narrow)
	}
}

func TestRenderTableAligns(t *testing.T) {
	out := renderTable([]string{"#", "WG", "Verdict"}, [][]string{{"1", "✅", "✅ clean"}, {"10", "➖", "🟡 phase1"}})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, l := range lines {
		if dispWidth(l) != dispWidth(lines[0]) {
			t.Fatalf("misaligned table:\n%s", out)
		}
	}
}
