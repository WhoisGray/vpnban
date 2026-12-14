package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/whoisGray/vpnban/internal/workers"

	"github.com/whoisGray/vpnban/pkg/engine"
)

// version is overwritten by the release build with -X main.version=v1.0.0.
var version = "dev"

type entry struct {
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

type resolved struct {
	entry
	IPs      []string `json:"ips"`
	Poisoned []string `json:"poisoned,omitempty"`
	Err      string   `json:"error,omitempty"`
}

type probe struct {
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

func runScanCLI(args []string) int {
	flags := flag.NewFlagSet("vpnban", flag.ContinueOnError)
	flags.Usage = func() {
		usage()
		flags.PrintDefaults()
	}
	file := flags.String("file", "", "servers.json, a text file of hosts (one per line), or vpnban-results.json")
	phase := flags.String("phase", "", "1 discover, 2 probe, all both. Empty: phase 2 when no file, both when the file is a catalog")
	conc := flags.Int("c", 0, "concurrent workers (0 adjusts automatically during the scan)")
	dnsAddr := flags.String("dns", "auto", "auto tries DNS-over-HTTPS servers, then plain DNS if they are blocked. Or a comma list tried in order, e.g. https://1.1.1.1/dns-query,8.8.8.8:53")
	ikeTimeout := flags.Duration("ike-timeout", 1000*time.Millisecond, "IKEv2 timeout")
	tcpTimeout := flags.Duration("tcp-timeout", 1200*time.Millisecond, "TCP connect timeout")
	ikeUser := flags.String("ike-user", "this is health check", "user identity for IKE_AUTH")
	ikeID := flags.String("ike-id", "ironnodes.com", "remote ID for IKE_AUTH")
	jsonOut := flags.String("json", "vpnban-results.json", "JSON output path")
	xlsxOut := flags.String("xlsx", "vpnban-results.xlsx", "Excel output path")
	csvOut := flags.String("csv", "vpnban-results.csv", "CSV output path")
	allowPoison := flags.Bool("allow-poisoned", false, "keep going even when DNS returns a private address such as 10.10")
	nordMode := flags.Bool("nord", false, "Fetch the NordVPN server list and probe the protocols in -proto")
	provider := flags.String("provider", "", "Fetch a gluetun-servers provider JSON and probe its servers")
	allProviders := flags.Bool("all-providers", false, "Check NordVPN and all supported gluetun providers in one report")
	proto := flags.String("proto", "ikev2", "ikev2 (default), wire, openvpn, a comma list such as ikev2,wire, or full")
	refresh := flags.Bool("refresh", false, "Ignore the NordVPN cache and download again")
	ttl := flags.Duration("ttl", 6*time.Hour, "NordVPN cache lifetime")
	limitN := flags.Int("limit", 0, "Probe at most this many NordVPN servers, lowest load first")
	country := flags.String("country", "", "NordVPN country code or name, comma-separated")
	maxLoad := flags.Int("load", 100, "Skip NordVPN servers above this load")
	offline := flags.Bool("offline", false, "Also probe NordVPN servers that are not online")
	nordUsername := flags.String("nord-username", "", "NordVPN service username for the Apple profile (or VPNBAN_NORD_USERNAME)")
	nordPassword := flags.String("nord-password", "", "NordVPN service password for the Apple profile (or VPNBAN_NORD_PASSWORD)")
	mobileconfig := flags.String("mobileconfig", "NordVPN-IKEv2.mobileconfig", "NordVPN Apple profile output path")
	maxServers := flags.Int("max-servers", 26, "Maximum servers in the NordVPN Apple profile (0 means unlimited)")
	prefixConfig := flags.String("prefix-config", "$I", "Prefix for NordVPN profile connection names")
	guiMode := flags.Bool("gui", false, "launch interactive graphical web/desktop UI")
	webMode := flags.Bool("web", false, "alias for -gui")
	guiPort := flags.Int("port", 8329, "port for GUI web dashboard")
	showVersion := flags.Bool("version", false, "print version and exit")
	doUpdate := flags.Bool("update", false, "replace this binary with the latest GitHub release")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "❌ unexpected arguments:", strings.Join(flags.Args(), " "))
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}
	if *guiMode || *webMode {
		if err := startGUIServer(*guiPort, true); err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			return 1
		}
		return 0
	}
	if *doUpdate {
		if err := selfUpdate(); err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			return 1
		}
		return 0
	}

	if *allProviders && (*nordMode || *provider != "" || *file != "" || *phase != "") {
		fmt.Fprintln(os.Stderr, "❌ -all-providers cannot be combined with -nord, -provider, -file, or -phase")
		return 2
	}
	if *nordMode || *provider != "" || *allProviders {
		nord := engine.NordOpts{
			Refresh: *refresh, TTL: *ttl, Limit: *limitN,
			Country: *country, MaxLoad: *maxLoad, Offline: *offline,
			Proto:      *proto,
			IKETimeout: *ikeTimeout, TCPTimeout: *tcpTimeout,
			IKEUser: *ikeUser, IKEID: *ikeID,
			JSONPath: *jsonOut, CSVPath: *csvOut, XLSXPath: *xlsxOut,
			InputPath: *file, Username: *nordUsername, Password: *nordPassword,
			MobileconfigPath: *mobileconfig, MaxServers: *maxServers, PrefixConfig: *prefixConfig,
		}
		gluetun := engine.GluetunOpts{Name: *provider, Refresh: *refresh, TTL: *ttl, Limit: *limitN, Country: *country,
			Proto: *proto, IKETimeout: *ikeTimeout, TCPTimeout: *tcpTimeout,
			IKEUser: *ikeUser, IKEID: *ikeID, JSONPath: *jsonOut, CSVPath: *csvOut, XLSXPath: *xlsxOut}
		flags.Visit(func(f *flag.Flag) {
			nord.Seen(f.Name)
			gluetun.Seen(f.Name)
		})
		nord.Conc = workers.Configure(*conc, workers.ProviderLimit)
		gluetun.Conc = nord.Conc

		var err error
		switch {
		case *allProviders:
			if !nord.Saw["proto"] {
				const allProtocols = "ikev2,wire,openvpn"
				nord.Proto, gluetun.Proto = allProtocols, allProtocols
			}
			err = engine.RunAllProviders(nord, gluetun)
		case *nordMode:
			err = runNord(nord)
		default:
			if *file != "" {
				fmt.Fprintln(os.Stderr, "❌ -provider and -file cannot be used together")
				return 2
			}
			err = engine.RunGluetun(gluetun)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			return 1
		}
		return 0
	}

	if *file == "" && *phase == "" {
		if _, err := os.Stat("vpnban-results.json"); err == nil {
			*file = "vpnban-results.json"
			*phase = "2"
		} else {
			usage()
			return 2
		}
	}
	if *file == "" {
		fmt.Fprintln(os.Stderr, "❌ input file is required")
		return 2
	}

	entries, saved, kind, err := engine.LoadInput(*file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	mode := *phase
	if mode == "" {
		if kind == "catalog" {
			mode = "all"
		} else {
			mode = "2"
		}
	}

	var found []engine.Resolved
	if mode == "1" || mode == "all" {
		if kind != "catalog" {
			fmt.Fprintln(os.Stderr, "❌ phase 1 only runs on a domain catalog (server JSON or a text file)")
			return 2
		}
		domains := engine.UniqueDomains(entries)
		fmt.Fprintf(os.Stderr, "🔍 phase 1: resolving %d domains via %s with %s workers\n", len(domains), *dnsAddr, workers.Configure(*conc, workers.FileLimit))
		found = engine.Discover(domains, *dnsAddr, *conc, *allowPoison)
		poisonOnly := 0
		public := 0
		for _, row := range found {
			public += len(row.IPs)
			if len(row.IPs) == 0 && len(row.Poisoned) > 0 {
				poisonOnly++
			}
		}
		if public == 0 && poisonOnly > 0 && !*allowPoison {
			fmt.Fprintf(os.Stderr, "🛑 VPN is on: %d domains returned only a private address (such as 10.10). Turn the VPN off and run again.\n", poisonOnly)
			return 3
		}
		if poisonOnly > 0 {
			fmt.Fprintf(os.Stderr, "⚠️ warning: %d domains had spoofed answers and were skipped.\n", poisonOnly)
		}
		fmt.Fprintf(os.Stderr, "✅ phase 1 done: %d public addresses\n", public)
		if mode == "1" {
			engine.WriteAll(*jsonOut, *xlsxOut, *csvOut, entries, nil, found)
			return 0
		}
		saved = engine.TargetsFrom(found)
	}

	if len(saved) == 0 {
		if kind == "catalog" {
			fmt.Fprintln(os.Stderr, "❌ this file is only a catalog and has no discovered addresses; run with -phase all (or -phase 1).")
		} else {
			fmt.Fprintln(os.Stderr, "❌ no addresses to probe")
		}
		return 1
	}
	fmt.Fprintf(os.Stderr, "📡 phase 2: probing %d addresses, concurrency %s\n", len(saved), workers.Configure(*conc, workers.FileLimit))
	probes := engine.Scan(saved, *conc, *ikeUser, *ikeID, *ikeTimeout, *tcpTimeout)
	engine.SortProbes(probes)
	engine.WriteAll(*jsonOut, *xlsxOut, *csvOut, entries, probes, found)
	engine.Summarize(probes)
	return 0
}

func usage() {
	fmt.Fprintf(os.Stderr, "📡 vpnban (%s)\n", version)
	fmt.Fprintln(os.Stderr, "  vpnban -gui                          launch interactive window / web UI")
	fmt.Fprintln(os.Stderr, "  vpnban -nord                         IKEv2 only")
	fmt.Fprintln(os.Stderr, "  vpnban -nord -proto wire")
	fmt.Fprintln(os.Stderr, "  vpnban -nord -proto ikev2,wire")
	fmt.Fprintln(os.Stderr, "  vpnban -nord -proto full")
	fmt.Fprintln(os.Stderr, "  vpnban -nord -refresh -c 256 -country se -limit 40")
	fmt.Fprintln(os.Stderr, "  vpnban -provider mullvad -proto wire -country se -limit 40")
	fmt.Fprintln(os.Stderr, "  vpnban -provider 'vpn unlimited' -proto ikev2")
	fmt.Fprintln(os.Stderr, "  vpnban -all-providers -limit 10   combined report, up to 10 endpoints per provider")
	fmt.Fprintln(os.Stderr, "  vpnban interactive               open the terminal menu")
	fmt.Fprintln(os.Stderr, "  vpnban help profile              Apple profile options and usage")
	fmt.Fprintln(os.Stderr, "  vpnban help accounts             manage saved VPN accounts")
	fmt.Fprintln(os.Stderr, "  vpnban help config               show or change the account directory")
	fmt.Fprintln(os.Stderr, "  vpnban -file servers.json")
	fmt.Fprintln(os.Stderr, "  vpnban -file server.txt          one domain or IPv4 per line")
	fmt.Fprintln(os.Stderr, "  vpnban -update                   install the latest release")
	fmt.Fprintln(os.Stderr, "  vpnban                         phase 2 on vpnban-results.json")
}
