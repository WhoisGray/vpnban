package engine

import (
	"context"
	"encoding/binary"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// udpServer answers only the nth packet it gets, with reply.
func udpServer(t *testing.T, nth int, reply []byte) int {
	t.Helper()
	srv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	go func() {
		buf := make([]byte, 4096)
		for i := 1; ; i++ {
			_, addr, err := srv.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if i == nth {
				_, _ = srv.WriteToUDP(reply, addr)
			}
		}
	}()
	return srv.LocalAddr().(*net.UDPAddr).Port
}

func TestUDPCollectRetransmits(t *testing.T) {
	pool, err := newUDPPool(1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	port := udpServer(t, 2, []byte("second"))
	got, _ := pool.collect(context.Background(), "127.0.0.1", port, [][]byte{[]byte("hi")}, 600*time.Millisecond, func(p [][]byte) bool { return true })
	if len(got) != 1 || string(got[0]) != "second" {
		t.Fatalf("lost packet was not resent: %q", got)
	}
}

func TestIKERetransmitsAndFlagsDecoy(t *testing.T) {
	prime, _ := new(big.Int).SetString(modp2048, 16)
	port := udpServer(t, 2, make([]byte, 40)) // wrong SPI: a forged reply
	res, ok := probeIKEEndpoint("127.0.0.1", port, prime, "u", "id", 600*time.Millisecond)
	if ok || res.Phase1 != statusFakeSPI {
		t.Fatalf("got %+v ok=%v", res, ok)
	}
}

func TestOVPNRealReplyBeatsDecoy(t *testing.T) {
	sid := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	real := append([]byte{8 << 3, 9, 9, 9, 9, 9, 9, 9, 9}, sid...)
	if st, _ := judgeOVPNReplies([][]byte{[]byte("junk"), real}, sid, portOUDP); st != "real" {
		t.Fatalf("decoy won: %s", st)
	}
	if st, _ := judgeOVPNReplies([][]byte{[]byte("junk")}, sid, portOUDP); st != "fake" {
		t.Fatalf("junk alone: %s", st)
	}
}

func TestDoHResolver(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != "application/dns-message" || len(q) < 12 {
			http.Error(w, "bad", 400)
			return
		}
		// Echo the question, flag it as an answer, add one A record 203.0.113.7.
		q[2], q[3] = 0x81, 0x80
		binary.BigEndian.PutUint16(q[6:8], 1)
		binary.BigEndian.PutUint16(q[10:12], 0) // drop EDNS additional
		qEnd := 12
		for q[qEnd] != 0 {
			qEnd += int(q[qEnd]) + 1
		}
		msg := append(q[:qEnd+5:qEnd+5], 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 203, 0, 113, 7)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(msg)
	}))
	defer srv.Close()
	old := dohClient
	dohClient = srv.Client()
	defer func() { dohClient = old }()

	r := &net.Resolver{PreferGo: true, Dial: resolverDial(srv.URL)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ips, err := r.LookupNetIP(ctx, "ip4", "example.test")
	if err != nil || len(ips) != 1 || ips[0].String() != "203.0.113.7" {
		t.Fatalf("ips=%v err=%v", ips, err)
	}
}
