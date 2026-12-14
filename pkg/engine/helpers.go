package engine

import (
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
)

var progressMu sync.Mutex

func progress(label string, n, total int64) {
	// Limit terminal writes to roughly one per percentage point on large lists.
	if n != total && n%max(1, (total+99)/100) != 0 {
		return
	}
	progressMu.Lock()
	fmt.Fprintf(os.Stderr, "\r%s %d/%d", label, n, total)
	if n == total {
		fmt.Fprintln(os.Stderr)
	}
	progressMu.Unlock()
}

func literalIPv4(host string) (string, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.Is4() {
		return "", false
	}
	return ip.String(), true
}

func poisonedAddr(ip netip.Addr) bool {
	if !ip.Is4() {
		return true
	}
	b := ip.As4()
	return poisoned(net.IP(b[:]))
}

func poisoned(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return true
	}
	a, b := v4[0], v4[1]
	switch {
	case a == 10 || a == 127 || a == 0:
		return true
	case a == 192 && b == 168:
		return true
	case a == 172 && b >= 16 && b <= 31:
		return true
	case a == 100 && b >= 64 && b <= 127:
		return true
	case a == 169 && b == 254:
		return true
	default:
		return false
	}
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func num(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

func yes(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
