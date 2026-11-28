package engine

import (
	"context"
	"strconv"
	"testing"
	"time"
)

func TestEngineProbeRealServer(t *testing.T) {
	eng := NewEngine()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	servers, err := eng.FetchServers(ctx, "nordvpn", "se", 100, false)
	if err != nil {
		t.Fatalf("FetchServers failed: %v", err)
	}
	if len(servers) == 0 {
		t.Fatalf("No servers found for Sweden")
	}

	targets := servers
	if len(targets) > 2 {
		targets = targets[:2]
	}

	results, err := eng.ProbeServers(ctx, targets, []string{"wireguard", "ikev2", "openvpn"}, func(ev ProbeEvent) {
		t.Logf("Event: type=%s msg=%s", ev.Type, ev.Message)
	})
	if err != nil {
		t.Fatalf("ProbeServers failed: %v", err)
	}
	for i, r := range results {
		t.Logf("Result %d: [%s] %s (%s) ping=%dms ike=%s wg=%s ovpn=%s",
			i, r.Verdict, r.Server.Hostname, r.Server.IP, r.PingMS, r.IKE, r.WG, r.OVPN)
	}
}

func TestEngineCustomInputParseAndProbe(t *testing.T) {
	eng := NewEngine()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	input := "186.247.168.146\n185.236.203.91\n"
	staged, err := eng.ParseCustomInput(input, false)
	if err != nil {
		t.Fatalf("ParseCustomInput failed: %v", err)
	}
	if len(staged) != 2 {
		t.Fatalf("expected 2 staged nodes, got %d", len(staged))
	}

	var targets []UnifiedServer
	for _, n := range staged {
		targets = append(targets, UnifiedServer{
			ID:        n.ID,
			Name:      n.Hostname,
			Hostname:  n.Hostname,
			IP:        n.ResolvedIP,
			Protocols: []string{"WireGuard", "IKEv2", "OpenVPN"},
		})
		break
	}

	results, err := eng.ProbeServers(ctx, targets, []string{"ikev2"}, func(ev ProbeEvent) {
		t.Logf("Custom probe event: type=%s msg=%s", ev.Type, ev.Message)
	})
	if err != nil {
		t.Fatalf("Custom probe failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
}

func TestStopProbeReturnsOnlyStartedTargets(t *testing.T) {
	eng := NewEngine()
	targets := make([]UnifiedServer, 100)
	for i := range targets {
		targets[i].ID = strconv.Itoa(i)
	}
	completed := 0
	rows, err := eng.ProbeServers(context.Background(), targets, []string{"openvpn-tcp"}, func(ev ProbeEvent) {
		if ev.Type == "result" {
			completed++
			if completed == 1 {
				eng.StopProbe()
			}
			if ev.Progress != completed {
				t.Errorf("progress %d, expected %d", ev.Progress, completed)
			}
		}
	})
	if err != nil || completed == 0 || completed >= len(targets) || len(rows) != completed {
		t.Fatalf("returned %d rows, %d events, error %v", len(rows), completed, err)
	}
	for i, r := range rows {
		if r.ID != targets[i].ID {
			t.Fatalf("row %d has ID %q", i, r.ID)
		}
	}
}

func TestCompletingOlderProbeLeavesCurrentProbeRunning(t *testing.T) {
	eng := NewEngine()
	newerStarted := make(chan struct{})
	releaseNewer := make(chan struct{})
	finished := make(chan int, 1)
	_, err := eng.ProbeServers(context.Background(), nil, nil, func(ev ProbeEvent) {
		if ev.Type != "log" {
			return
		}
		go func() {
			rows, err := eng.ProbeServers(context.Background(), []UnifiedServer{{ID: "newer"}}, []string{"ikev2"}, func(ev ProbeEvent) {
				if ev.Type == "log" {
					close(newerStarted)
					<-releaseNewer
				}
			})
			if err != nil {
				t.Error(err)
			}
			finished <- len(rows)
		}()
		<-newerStarted
	})
	close(releaseNewer)
	if n := <-finished; n != 1 || err != nil {
		t.Fatalf("newer probe returned %d rows, older error %v", n, err)
	}
}
