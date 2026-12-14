package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// AutoDNS is the default resolver chain: DNS-over-HTTPS first because its answers
// cannot be forged, then plain DNS for networks where every DoH server is blocked.
const AutoDNS = "https://1.1.1.1/dns-query,https://8.8.8.8/dns-query,https://9.9.9.9/dns-query,https://1.0.0.1/dns-query,1.1.1.1:53,8.8.8.8:53"

// dnsChain resolves on the first resolver that works.
type dnsChain struct {
	addrs []string
	once  sync.Once
	live  []*net.Resolver
}

func newDNSChain(spec string) *dnsChain {
	if spec = strings.TrimSpace(spec); spec == "" || spec == "auto" {
		spec = AutoDNS
	}
	c := &dnsChain{}
	for _, a := range strings.Split(spec, ",") {
		if a = strings.TrimSpace(a); a != "" {
			c.addrs = append(c.addrs, a)
		}
	}
	return c
}

func dnsNotFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

// check tests every resolver once, in parallel, so a blocked one costs a single
// timeout for the whole run instead of one per lookup.
func (c *dnsChain) check() {
	all := make([]*net.Resolver, len(c.addrs))
	ok := make([]bool, len(c.addrs))
	var wg sync.WaitGroup
	for i, a := range c.addrs {
		all[i] = &net.Resolver{PreferGo: true, Dial: resolverDial(a)}
		if len(c.addrs) == 1 {
			ok[i] = true
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
			defer cancel()
			_, err := all[i].LookupNetIP(ctx, "ip4", "example.com")
			ok[i] = err == nil || dnsNotFound(err)
		}(i)
	}
	wg.Wait()
	first, sawDoH := "", false
	for i, a := range c.addrs {
		sawDoH = sawDoH || strings.HasPrefix(a, "https://")
		if ok[i] {
			c.live = append(c.live, all[i])
			if first == "" {
				first = a
			}
		}
	}
	switch {
	case first == "":
		c.live = all // nothing answered the test; let real lookups report the error
		fmt.Fprintln(os.Stderr, "⚠️  no DNS resolver answered; lookups will likely fail. Pass your own with -dns.")
	case strings.HasPrefix(first, "https://"):
		fmt.Fprintf(os.Stderr, "🔐 DNS over HTTPS via %s (%d of %d resolvers reachable)\n", first, len(c.live), len(c.addrs))
	case sawDoH:
		fmt.Fprintf(os.Stderr, "⚠️  DNS over HTTPS is blocked here; using plain DNS %s. Its answers can be forged, so trust only servers that pass the IKEv2 check.\n", first)
	}
}

func (c *dnsChain) lookup(host string) ([]netip.Addr, error) {
	c.once.Do(c.check)
	var err error
	for _, r := range c.live {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		ips, e := r.LookupNetIP(ctx, "ip4", host)
		cancel()
		if e == nil {
			return ips, nil
		}
		if err = e; dnsNotFound(e) {
			break
		}
	}
	return nil, err
}

var dohClient = &http.Client{Timeout: 5 * time.Second}

// resolverDial returns a net.Resolver Dial hook. An https:// address uses
// DNS-over-HTTPS (RFC 8484): plain UDP DNS is the easiest answer for a filtering
// firewall to forge, an HTTPS answer is not.
func resolverDial(dnsAddr string) func(ctx context.Context, network, address string) (net.Conn, error) {
	if strings.HasPrefix(dnsAddr, "https://") {
		return func(ctx context.Context, _, _ string) (net.Conn, error) {
			return &dohConn{url: dnsAddr, ctx: ctx}, nil
		}
	}
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: 4 * time.Second}
		return d.DialContext(ctx, "udp", dnsAddr)
	}
}

// dohConn is not a PacketConn, so the Go resolver frames queries the TCP way:
// a 2-byte length then the message. Write posts it; Read returns the answer framed the same way.
type dohConn struct {
	url  string
	ctx  context.Context
	resp bytes.Buffer
}

func (c *dohConn) Write(b []byte) (int, error) {
	if len(b) < 2 {
		return 0, errors.New("short dns query")
	}
	req, err := http.NewRequestWithContext(c.ctx, http.MethodPost, c.url, bytes.NewReader(b[2:]))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	res, err := dohClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("doh: %s", res.Status)
	}
	msg, err := io.ReadAll(io.LimitReader(res.Body, 65535))
	if err != nil {
		return 0, err
	}
	var n [2]byte
	binary.BigEndian.PutUint16(n[:], uint16(len(msg)))
	c.resp.Reset()
	c.resp.Write(n[:])
	c.resp.Write(msg)
	return len(b), nil
}

func (c *dohConn) Read(b []byte) (int, error)       { return c.resp.Read(b) }
func (c *dohConn) Close() error                     { return nil }
func (c *dohConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *dohConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *dohConn) SetDeadline(time.Time) error      { return nil }
func (c *dohConn) SetReadDeadline(time.Time) error  { return nil }
func (c *dohConn) SetWriteDeadline(time.Time) error { return nil }
