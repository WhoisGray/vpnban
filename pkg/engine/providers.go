package engine

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/signal"
	"sort"
	"time"

	"github.com/whoisGray/vpnban/internal/workers"
)

var errNordLoad = errors.New("-load must be between 0 and 100")

type ProviderScan struct {
	hits    []nordHit
	source  string
	fetched time.Time
}

func (s ProviderScan) Write(jsonPath, csvPath, xlsxPath string, includeProvider bool) ([]map[string]string, error) {
	sortNordHits(s.hits)
	rows, cols := flattenNord(s.hits, includeProvider)
	if err := writeNord(jsonPath, csvPath, xlsxPath, s.source, s.fetched, rows, cols); err != nil {
		return nil, err
	}
	summarizeNord(s.hits)
	return rows, nil
}

func sortNordHits(hits []nordHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		aVerified, bVerified := a.IKE == "real", b.IKE == "real"
		if aVerified != bVerified {
			return aVerified
		}
		// Re-tested servers come first: their ping is a median of several tries,
		// the others have one noisy sample that can look faster by luck.
		if ac, bc := a.confirmed(), b.confirmed(); ac != bc {
			return ac
		}
		if !aVerified {
			ar, br := freshRank(a.Fresh, a.Firewall), freshRank(b.Fresh, b.Firewall)
			if ar != br {
				return ar < br
			}
		}
		if ar, br := a.rtt(), b.rtt(); ar != br {
			return ar < br
		}
		if a.Server.Load != b.Server.Load {
			return a.Server.Load < b.Server.Load
		}
		return a.Server.Hostname < b.Server.Hostname
	})
}

func RunAllProviders(nord NordOpts, gluetun GluetunOpts) error {
	protocols, err := parseScanProtos(nord.Proto)
	if err != nil {
		return err
	}
	if nord.MaxLoad < 0 || nord.MaxLoad > 100 {
		return errNordLoad
	}
	if !nord.Saw["json"] {
		nord.JSONPath = "all-providers-results.json"
	}
	if !nord.Saw["csv"] {
		nord.CSVPath = "all-providers-results.csv"
	}
	if !nord.Saw["xlsx"] {
		nord.XLSXPath = "all-providers-results.xlsx"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if protocols.onIKE() {
		// Initialize the shared IKE materials before concurrent provider scans.
		prime, _ := new(big.Int).SetString(modp2048, 16)
		warmIKE(prime, 32)
	}
	names := append([]string{"nordvpn"}, GluetunProviders...)
	// Share the endpoint worker budget across active providers.
	providerCount := min(4, nord.Conc.Limit)
	nord.Conc.Limit /= providerCount
	gluetun.Conc = nord.Conc

	type outcome struct {
		scan ProviderScan
		err  error
	}
	results := workers.Map(names, workers.Policy{Limit: providerCount}, func(name string) outcome {
		if err := ctx.Err(); err != nil {
			return outcome{err: err}
		}
		if name == "nordvpn" {
			scan, err := ScanNord(ctx, nord)
			return outcome{scan, err}
		}
		opts := gluetun
		opts.Name = name
		scan, err := scanGluetun(ctx, opts)
		return outcome{scan, err}
	})

	combined := ProviderScan{source: "NordVPN and gluetun-servers"}
	var failures []error
	for i, result := range results {
		name := names[i]
		if result.err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, result.err))
			continue
		}
		if combined.fetched.IsZero() || result.scan.fetched.Before(combined.fetched) {
			combined.fetched = result.scan.fetched
		}
		for _, hit := range result.scan.hits {
			hit.Provider = name
			combined.hits = append(combined.hits, hit)
		}
	}
	if len(failures) == len(names) {
		return errors.Join(failures...)
	}
	if _, err := combined.Write(nord.JSONPath, nord.CSVPath, nord.XLSXPath, true); err != nil {
		failures = append(failures, err)
	}
	if ctx.Err() != nil {
		failures = append(failures, ctx.Err())
	}
	return errors.Join(failures...)
}

// confirmed is true when the re-test answered most pings.
func (h nordHit) confirmed() bool {
	return h.IKEStable != "" && h.IKEStable[0] >= '0'+refinePings/2+1
}
