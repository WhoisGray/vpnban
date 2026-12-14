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
	"strings"
	"time"
)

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
