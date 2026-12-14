package engine

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whoisGray/vpnban/internal/workers"
)

type Entry struct {
	Source      string            `json:"source"`
	Domain      string            `json:"domain"`
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Region      string            `json:"region,omitempty"`
	Country     string            `json:"country_code,omitempty"`
	Flag        string            `json:"flag,omitempty"`
	Latitude    string            `json:"latitude,omitempty"`
	Longitude   string            `json:"longitude,omitempty"`
	Healthy     *bool             `json:"healthy,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
}

type Resolved struct {
	Entry
	IPs      []string `json:"ips"`
	Poisoned []string `json:"poisoned,omitempty"`
	Err      string   `json:"error,omitempty"`
}

type Probe struct {
	Name        string            `json:"name"`
	Domain      string            `json:"domain"`
	IP          string            `json:"ip"`
	Region      string            `json:"region,omitempty"`
	Description string            `json:"description,omitempty"`
	Country     string            `json:"country_code,omitempty"`
	Flag        string            `json:"flag,omitempty"`
	MinMS       *int              `json:"min_ms"`
	AvgMS       *int              `json:"avg_ms"`
	MaxMS       *int              `json:"max_ms"`
	Reachable   bool              `json:"reachable"`
	IKEv2       bool              `json:"ikev2"`
	IKEPort     *int              `json:"ike_port"`
	IKEMS       *int              `json:"ike_ms"`
	Phase1      string            `json:"phase1"`
	Phase2      string            `json:"phase2"`
	AuthStatus  string            `json:"auth_status"`
	Fields      map[string]string `json:"fields,omitempty"`
}

func LoadInput(path string) ([]Entry, []Probe, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, "", err
	}
	return ParseInputContent(string(raw))
}

// ParseInputContent parses the text of a host list, catalog, or results file.
func ParseInputContent(content string) ([]Entry, []Probe, string, error) {
	trim := strings.TrimSpace(strings.TrimPrefix(content, "\uFEFF"))
	if trim == "" {
		return nil, nil, "", fmt.Errorf("file is empty")
	}
	if !strings.HasPrefix(trim, "{") && !strings.HasPrefix(trim, "[") {
		entries := ReadHostList(trim)
		if len(entries) == 0 {
			return nil, nil, "", fmt.Errorf("no valid domain found in the text file")
		}
		return entries, nil, "catalog", nil
	}
	if strings.HasPrefix(trim, "[") {
		var list []map[string]any
		if err := json.Unmarshal([]byte(trim), &list); err != nil {
			return nil, nil, "", err
		}
		return nil, probesFromMaps(list), "list", nil
	}
	var bag map[string]any
	if err := json.Unmarshal([]byte(trim), &bag); err != nil {
		return nil, nil, "", err
	}
	if _, ok := bag["servers"]; ok || bag["stream_servers"] != nil {
		return ReadCatalog(bag), nil, "catalog", nil
	}
	if catalog, ok := bag["catalog"]; ok {
		if entries := ReadSavedCatalog(catalog); len(entries) > 0 {
			return entries, nil, "catalog", nil
		}
	}
	type stored struct {
		Probes    []Probe    `json:"probes"`
		Discovery []Resolved `json:"discovery"`
	}
	var doc stored
	if err := json.Unmarshal([]byte(trim), &doc); err != nil {
		return nil, nil, "", err
	}
	if len(doc.Probes) > 0 {
		return nil, doc.Probes, "results", nil
	}
	if len(doc.Discovery) > 0 {
		return nil, TargetsFrom(doc.Discovery), "results", nil
	}
	if rows, ok := bag["rows"].([]any); ok {
		return nil, probesFromAny(rows), "results", nil
	}
	return nil, nil, "", fmt.Errorf("unrecognized file format")
}

var hostSeparators = strings.NewReplacer(",", " ", ";", " ")

// readHostList reads a text file like server.txt: one domain or IPv4 per line.
// Blank lines and # comments are ignored. Several hosts on one line may be separated by spaces or commas.
func ReadHostList(text string) []Entry {
	var out []Entry
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		line = hostSeparators.Replace(line)
		for _, token := range strings.Fields(line) {
			host, ok := NormalizeHost(token)
			if !ok || seen[host] {
				continue
			}
			seen[host] = true
			out = append(out, Entry{
				Source: "txt",
				Domain: host,
				Name:   host,
				Fields: map[string]string{
					"source": "txt",
					"domain": host,
					"name":   host,
				},
			})
		}
	}
	return out
}

func NormalizeHost(raw string) (string, bool) {
	s := strings.Trim(strings.TrimSpace(raw), "\"'`")
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"https://", "http://"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			lower = lower[len(prefix):]
			break
		}
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(strings.ToLower(s), "[]")
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return "", false
	}
	if ip := net.ParseIP(s); ip != nil {
		v4 := ip.To4()
		if v4 == nil {
			return "", false
		}
		return v4.String(), true
	}
	if !ValidDomain(s) {
		return "", false
	}
	return s, true
}

func ValidDomain(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i, r := range label {
			switch {
			case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			case r == '-' && i > 0 && i < len(label)-1:
			default:
				return false
			}
		}
	}
	return true
}

func ReadCatalog(bag map[string]any) []Entry {
	var out []Entry
	out = append(out, ReadList("servers", bag["servers"])...)
	out = append(out, ReadList("stream_servers", bag["stream_servers"])...)
	return out
}

func ReadList(source string, value any) []Entry {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	var out []Entry
	for _, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		domain := strings.ToLower(strings.TrimSpace(asString(obj["domain"])))
		if !strings.Contains(domain, ".") {
			continue
		}
		fields := map[string]string{"source": source}
		for k, v := range obj {
			fields[k] = asString(v)
		}
		var healthy *bool
		if b, ok := obj["is_healthy"].(bool); ok {
			healthy = &b
		}
		name := strings.TrimSpace(asString(obj["name"]))
		if name == "" {
			name = domain
		}
		out = append(out, Entry{
			Source:      source,
			Domain:      domain,
			Name:        name,
			Description: asString(obj["description"]),
			Region:      asString(obj["region"]),
			Country:     asString(obj["country_code"]),
			Flag:        firstNonEmpty(asString(obj["flag_https_1x"]), asString(obj["flag_http_1x"])),
			Latitude:    asString(obj["latitude"]),
			Longitude:   asString(obj["longitude"]),
			Healthy:     healthy,
			Fields:      fields,
		})
	}
	return out
}

// readSavedCatalog reads the catalog archive this tool stores in its own output
// (an array of entries with flat or nested fields). Like a raw catalog, this
// input can run phase 1 and phase 2.
func ReadSavedCatalog(value any) []Entry {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	var out []Entry
	seen := map[string]bool{}
	for _, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		domain := strings.ToLower(strings.TrimSpace(asString(obj["domain"])))
		if !strings.Contains(domain, ".") || seen[domain] {
			continue
		}
		seen[domain] = true
		fields := map[string]string{}
		if nested, ok := obj["fields"].(map[string]any); ok {
			for k, v := range nested {
				fields[k] = asString(v)
			}
		}
		for k, v := range obj {
			if k == "fields" {
				continue
			}
			if _, exists := fields[k]; !exists {
				fields[k] = asString(v)
			}
		}
		name := strings.TrimSpace(asString(obj["name"]))
		if name == "" {
			name = domain
		}
		var healthy *bool
		if b, ok := obj["healthy"].(bool); ok {
			healthy = &b
		} else if s := fields["is_healthy"]; s != "" {
			b := strings.EqualFold(s, "true")
			healthy = &b
		}
		out = append(out, Entry{
			Source:      firstNonEmpty(asString(obj["source"]), fields["source"]),
			Domain:      domain,
			Name:        name,
			Description: firstNonEmpty(asString(obj["description"]), fields["description"]),
			Region:      firstNonEmpty(asString(obj["region"]), fields["region"]),
			Country:     firstNonEmpty(asString(obj["country_code"]), asString(obj["countryCode"]), fields["country_code"]),
			Flag:        firstNonEmpty(asString(obj["flag"]), fields["flag_https_1x"], fields["flag_http_1x"]),
			Latitude:    firstNonEmpty(asString(obj["latitude"]), fields["latitude"]),
			Longitude:   firstNonEmpty(asString(obj["longitude"]), fields["longitude"]),
			Healthy:     healthy,
			Fields:      fields,
		})
	}
	return out
}

func UniqueDomains(entries []Entry) []Entry {
	seen := map[string]bool{}
	var out []Entry
	for _, item := range entries {
		if item.Healthy != nil && !*item.Healthy {
			continue
		}
		if seen[item.Domain] {
			continue
		}
		seen[item.Domain] = true
		out = append(out, item)
	}
	return out
}

func Discover(domains []Entry, dnsAddr string, conc int, allowPoison bool) []Resolved {
	resolver := &net.Resolver{
		PreferGo: true,
		Dial:     resolverDial(dnsAddr),
	}
	var done atomic.Int64
	var t tally
	total := len(domains)
	note := func(row Resolved) {
		switch {
		case len(row.IPs) > 0:
			t.add(kindOK)
		case len(row.Poisoned) > 0:
			t.add(kindBad)
		default:
			t.add(kindQuiet)
		}
		progress("🔍 DNS", done.Add(1), int64(total), &t, row.Domain)
	}
	return workers.Map(domains, workers.Configure(conc, workers.FileLimit), func(item Entry) Resolved {
		row := Resolved{Entry: item}
		if ip, ok := literalIPv4(item.Domain); ok {
			addr := netip.MustParseAddr(ip)
			if poisonedAddr(addr) {
				row.Poisoned = append(row.Poisoned, ip)
				if allowPoison {
					row.IPs = append(row.IPs, ip)
				}
			} else {
				row.IPs = append(row.IPs, ip)
			}
			note(row)
			return row
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		ips, err := resolver.LookupNetIP(ctx, "ip4", item.Domain)
		cancel()
		if err != nil {
			row.Err = err.Error()
		} else {
			seen := map[string]bool{}
			for _, ip := range ips {
				s := ip.String()
				if seen[s] {
					continue
				}
				seen[s] = true
				if poisonedAddr(ip) {
					row.Poisoned = append(row.Poisoned, s)
					if allowPoison {
						row.IPs = append(row.IPs, s)
					}
				} else {
					row.IPs = append(row.IPs, s)
				}
			}
		}
		note(row)
		return row
	})
}

func TargetsFrom(rows []Resolved) []Probe {
	var out []Probe
	seen := map[string]bool{}
	for _, row := range rows {
		for _, ip := range row.IPs {
			key := row.Domain + "|" + ip
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Probe{
				Name:        row.Name,
				Domain:      row.Domain,
				IP:          ip,
				Region:      row.Region,
				Description: row.Description,
				Country:     row.Country,
				Flag:        row.Flag,
				Fields:      row.Fields,
			})
		}
	}
	return out
}

func IKEPhaseRank(phase1, phase2 string) int {
	if phase1 != statusOK {
		return 2
	}
	if phase2 != statusOK {
		return 1
	}
	return 0
}

func probeRTT(p Probe) *int {
	if p.AvgMS != nil {
		return p.AvgMS
	}
	return p.IKEMS
}

func SortProbes(probes []Probe) {
	sort.SliceStable(probes, func(i, j int) bool {
		a, b := probes[i], probes[j]
		if ar, br := IKEPhaseRank(a.Phase1, a.Phase2), IKEPhaseRank(b.Phase1, b.Phase2); ar != br {
			return ar < br
		}
		ar, br := probeRTT(a), probeRTT(b)
		return ar != nil && (br == nil || *ar < *br)
	})
}

func Scan(items []Probe, conc int, ikeUser, remoteID string, ikeTimeout, tcpTimeout time.Duration) []Probe {
	var done atomic.Int64
	var t tally
	total := len(items)
	prime, _ := new(big.Int).SetString(modp2048, 16)
	warmIKE(prime, 32)
	return workers.Map(items, workers.Configure(conc, workers.FileLimit), func(item Probe) Probe {
		type sample struct {
			ms int
			ok bool
		}
		var tcp443, tcp80 sample
		var ikeRes ikeResult
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			if d, ok := tcpRTT(item.IP, 443, tcpTimeout); ok {
				tcp443 = sample{ms: int(d.Milliseconds()), ok: true}
			}
		}()
		go func() {
			defer wg.Done()
			if d, ok := tcpRTT(item.IP, 80, tcpTimeout); ok {
				tcp80 = sample{ms: int(d.Milliseconds()), ok: true}
			}
		}()
		go func() {
			defer wg.Done()
			ikeRes = probeIKE(item.IP, prime, ikeUser, remoteID, ikeTimeout)
		}()
		wg.Wait()
		item.MinMS, item.AvgMS, item.MaxMS = nil, nil, nil
		item.Reachable = false
		item.IKEv2, item.IKEPort, item.IKEMS = false, nil, nil
		var samples []int
		if tcp443.ok {
			samples = append(samples, tcp443.ms)
		}
		if tcp80.ok {
			samples = append(samples, tcp80.ms)
		}
		if len(samples) > 0 {
			minV, maxV, sum := samples[0], samples[0], 0
			for _, n := range samples {
				if n < minV {
					minV = n
				}
				if n > maxV {
					maxV = n
				}
				sum += n
			}
			avg := sum / len(samples)
			item.MinMS = &minV
			item.MaxMS = &maxV
			item.AvgMS = &avg
			item.Reachable = true
		}
		item.Phase1 = ikeRes.Phase1
		item.Phase2 = ikeRes.Phase2
		item.AuthStatus = ikeRes.AuthStatus
		if ikeRes.OK {
			item.IKEv2 = true
			port := ikeRes.Port
			item.IKEPort = &port
			ms := int(ikeRes.RTT.Milliseconds())
			item.IKEMS = &ms
		}
		kind := []int{kindOK, kindWarn}
		switch rank := IKEPhaseRank(item.Phase1, item.Phase2); {
		case rank < 2:
			t.add(kind[rank])
		case item.Phase1 == statusNoReply || item.Phase1 == "":
			t.add(kindQuiet)
		default:
			t.add(kindBad)
		}
		last := item.IP
		if item.IKEMS != nil {
			last = fmt.Sprintf("%s %dms", item.IP, *item.IKEMS)
		}
		progress("📡 IKEv2", done.Add(1), int64(total), &t, last)
		return item
	})
}

func probesFromMaps(list []map[string]any) []Probe {
	var out []Probe
	for _, obj := range list {
		out = append(out, probeFromMap(obj)...)
	}
	return out
}

func probesFromAny(list []any) []Probe {
	var out []Probe
	for _, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, probeFromMap(obj)...)
	}
	return out
}

func probeFromMap(obj map[string]any) []Probe {
	name := asString(obj["name"])
	domain := asString(obj["domain"])
	if domain == "" {
		domain = name
	}
	fields := map[string]string{}
	if raw, ok := obj["fields"].(map[string]any); ok {
		for k, v := range raw {
			fields[k] = asString(v)
		}
	}
	base := Probe{
		Name:        name,
		Domain:      domain,
		Region:      asString(obj["region"]),
		Description: asString(obj["description"]),
		Country:     asString(obj["country_code"]),
		Flag:        asString(obj["flag"]),
		Phase1:      asString(obj["phase1"]),
		Phase2:      asString(obj["phase2"]),
		AuthStatus:  asString(obj["auth_status"]),
		Fields:      fields,
	}
	if ips, ok := obj["ips"].([]any); ok {
		var out []Probe
		for _, ip := range ips {
			s := asString(ip)
			if net.ParseIP(s) == nil || poisoned(net.ParseIP(s)) {
				continue
			}
			row := base
			row.IP = s
			out = append(out, row)
		}
		return out
	}
	ip := asString(obj["ip"])
	if net.ParseIP(ip) == nil || poisoned(net.ParseIP(ip)) {
		return nil
	}
	base.IP = ip
	return []Probe{base}
}

func WriteAll(jsonPath, xlsxPath, csvPath string, entries []Entry, probes []Probe, found []Resolved) {
	rows := ExportRows(entries, probes, found)
	payload := map[string]any{
		"discovery": found,
		"probes":    probes,
		"rows":      rows,
	}
	blob, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "❌ could not build JSON: %v\n", err)
	} else if err := os.WriteFile(jsonPath, blob, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "❌ could not write JSON (%s): %v\n", jsonPath, err)
	} else {
		fmt.Fprintf(os.Stderr, "📄 JSON: %s\n", jsonPath)
	}
	if err := writeCSV(csvPath, columns(rows), rows); err != nil {
		fmt.Fprintf(os.Stderr, "❌ could not write CSV (%s): %v\n", csvPath, err)
	} else {
		fmt.Fprintf(os.Stderr, "📄 CSV: %s\n", csvPath)
	}
	if err := writeXLSX(xlsxPath, columns(rows), rows); err != nil {
		fmt.Fprintf(os.Stderr, "❌ could not write Excel (%s): %v\n", xlsxPath, err)
	} else {
		fmt.Fprintf(os.Stderr, "📊 Excel: %s\n", xlsxPath)
	}
}

func ExportRows(entries []Entry, probes []Probe, found []Resolved) []map[string]string {
	byDomain := map[string][]Entry{}
	for _, item := range entries {
		byDomain[item.Domain] = append(byDomain[item.Domain], item)
	}
	ipsByDomain := map[string]Resolved{}
	for _, row := range found {
		ipsByDomain[row.Domain] = row
	}
	var rows []map[string]string
	seen := map[string]bool{}
	push := func(fields map[string]string, item *Probe, ips []string, poisonedIPs []string, errText string) {
		row := map[string]string{}
		for k, v := range fields {
			row[k] = v
		}
		if len(ips) > 0 {
			row["ips"] = strings.Join(ips, " ")
		}
		if len(poisonedIPs) > 0 {
			row["poisoned_ips"] = strings.Join(poisonedIPs, " ")
		}
		if errText != "" {
			row["dns_error"] = errText
		}
		if item != nil {
			row["ip"] = item.IP
			row["min_ms"] = num(item.MinMS)
			row["avg_ms"] = num(item.AvgMS)
			row["max_ms"] = num(item.MaxMS)
			row["reachable"] = yes(item.Reachable)
			row["ikev2"] = yes(item.IKEv2)
			row["phase1"] = item.Phase1
			row["phase2"] = item.Phase2
			row["auth_status"] = item.AuthStatus
			row["ike_port"] = num(item.IKEPort)
			row["ike_ms"] = num(item.IKEMS)
		}
		rows = append(rows, row)
	}
	for i := range probes {
		item := &probes[i]
		seen[item.Domain] = true
		list := byDomain[item.Domain]
		if len(list) == 0 {
			push(ProbeMeta(item), item, nil, nil, "")
			continue
		}
		for _, original := range list {
			push(original.Fields, item, nil, nil, "")
		}
	}
	for _, item := range entries {
		if !seen[item.Domain] {
			disc := ipsByDomain[item.Domain]
			push(item.Fields, nil, disc.IPs, disc.Poisoned, disc.Err)
		}
	}
	return rows
}

// probeMeta copies the main catalog fields off the probe so name, country, and
// region columns stay filled when the input file is only probe results.
func ProbeMeta(item *Probe) map[string]string {
	fields := map[string]string{}
	for k, v := range item.Fields {
		fields[k] = v
	}
	if fields["name"] == "" {
		fields["name"] = item.Name
	}
	if fields["domain"] == "" {
		fields["domain"] = item.Domain
	}
	if fields["country_code"] == "" && item.Country != "" {
		fields["country_code"] = item.Country
	}
	if fields["region"] == "" && item.Region != "" {
		fields["region"] = item.Region
	}
	return fields
}

func writeCSV(path string, cols []string, rows []map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	w := csv.NewWriter(f)
	if err := w.Write(cols); err != nil {
		return err
	}
	for _, row := range rows {
		rec := make([]string, len(cols))
		for i, col := range cols {
			rec[i] = row[col]
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func columns(rows []map[string]string) []string {
	preferred := []string{
		"source", "name", "description", "region", "country_code", "domain", "ip", "ips",
		"min_ms", "avg_ms", "max_ms", "reachable", "ikev2", "phase1", "phase2", "auth_status",
		"ike_port", "ike_ms", "poisoned_ips", "dns_error",
	}
	seen := map[string]bool{}
	var cols []string
	for _, col := range preferred {
		for _, row := range rows {
			if _, ok := row[col]; ok {
				cols = append(cols, col)
				seen[col] = true
				break
			}
		}
	}
	extra := map[string]bool{}
	for _, row := range rows {
		for key := range row {
			if !seen[key] {
				extra[key] = true
			}
		}
	}
	var rest []string
	for key := range extra {
		rest = append(rest, key)
	}
	sort.Strings(rest)
	return append(cols, rest...)
}

func Summarize(probes []Probe) {
	p2Good, p1Only, dead := 0, 0, 0
	var rows [][]string
	for i := range probes {
		item := &probes[i]
		rank := IKEPhaseRank(item.Phase1, item.Phase2)
		switch rank {
		case 0:
			p2Good++
		case 1:
			p1Only++
		default:
			dead++
			continue
		}
		if len(rows) == 15 {
			continue
		}
		ping, port := "–", "–"
		if ms := probeRTT(*item); ms != nil {
			ping = fmt.Sprintf("%d ms", *ms)
		}
		if item.IKEPort != nil {
			port = strconv.Itoa(*item.IKEPort)
		}
		result := "✅ phase 1 + 2"
		if rank == 1 {
			result = "🟡 phase 1 only"
		}
		rows = append(rows, []string{strconv.Itoa(len(rows) + 1), cmp.Or(item.Name, item.Domain), item.IP, ping, port, result, plainStatus(item.AuthStatus)})
	}
	fmt.Fprintf(os.Stderr, "\n📊 %s  ✅ %d verified · 🟡 %d phase 1 only · ❌ %d failed\n", bold(fmt.Sprintf("%d addresses checked", len(probes))), p2Good, p1Only, dead)
	if len(rows) == 0 {
		fmt.Fprintln(os.Stderr, "😶 No IKEv2 server answered. On filtered networks try a longer -ike-timeout.")
		return
	}
	fmt.Fprintf(os.Stderr, "\n🏆 %s\n", bold("Best servers"))
	fmt.Fprint(os.Stderr, renderTable([]string{"#", "Name", "IP", "Ping", "Port", "IKEv2", "Detail"}, rows))
}

// plainStatus drops the leading emoji of a status string so table columns line up.
func plainStatus(s string) string {
	if f := strings.SplitN(s, " ", 2); len(f) == 2 && f[0] != "" && f[0][0] >= 0x80 {
		return f[1]
	}
	return s
}
