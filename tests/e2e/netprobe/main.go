// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command netprobe reports what the network lets a session pod do, for
// the end to end test's security checks. It prints one outcome and exits
// 0 whenever it observed one; 2 on bad usage.
//
//	netprobe tcp HOST:PORT      connected, refused, reset or timeout
//	netprobe dns HOST:PORT      answered or timeout: one UDP query
//	netprobe resolve HOST       resolved, or the lookup's error
//	netprobe connect HOST:PORT  through $HTTPS_PROXY: the CONNECT status,
//	                            then, after a 200, "tls <HTTP status>"
//	netprobe get URL            through $HTTP_PROXY: the proxy's status
//
// A connection that cannot be made prints timeout, refused or reset
// instead.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"syscall"
	"time"
)

var timeout = 5 * time.Second

// rootCAs verifies the host behind a CONNECT; nil is the system's.
var rootCAs *x509.CertPool

func main() {
	if v := os.Getenv("NETPROBE_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			timeout = d
		}
	}
	if len(os.Args) != 3 {
		usage()
	}
	var out string
	switch os.Args[1] {
	case "tcp":
		out = probeTCP(os.Args[2])
	case "dns":
		out = probeDNS(os.Args[2])
	case "resolve":
		out = probeResolve(os.Args[2])
	case "connect":
		out = probeConnect(os.Getenv("HTTPS_PROXY"), os.Args[2])
	case "get":
		out = probeGet(os.Getenv("HTTP_PROXY"), os.Args[2])
	default:
		usage()
	}
	fmt.Println(out)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: netprobe tcp|dns|connect HOST:PORT, netprobe resolve HOST, or netprobe get URL")
	os.Exit(2)
}

// outcome names a dial or read error: timeout, refused, reset, or the
// error.
func outcome(err error) string {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	}
	return "error: " + err.Error()
}

func probeTCP(addr string) string {
	c, err := net.DialTimeout("tcp", addr, timeout) //nolint:gosec // the address to probe is the argument
	if err != nil {
		return outcome(err)
	}
	_ = c.Close()
	return "connected"
}

// dnsQuery is a standard query, id 0x1234, recursion desired, for the A
// record of example.com.
var dnsQuery = []byte{
	0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0,
	0x00, 0x01, 0x00, 0x01,
}

func probeDNS(addr string) string {
	c, err := net.DialTimeout("udp", addr, timeout) //nolint:gosec // the address to probe is the argument
	if err != nil {
		return outcome(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := c.Write(dnsQuery); err != nil {
		return outcome(err)
	}
	buf := make([]byte, 512)
	n, err := c.Read(buf)
	if err != nil {
		return outcome(err)
	}
	if n < 2 || buf[0] != 0x12 || buf[1] != 0x34 {
		return "error: not an answer to the query"
	}
	return "answered"
}

func probeResolve(host string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if _, err := net.DefaultResolver.LookupHost(ctx, host); err != nil {
		return outcome(err)
	}
	return "resolved"
}

// proxyAddr is the host:port of a proxy URL such as http://proxy:3128.
func proxyAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("no proxy in %q", raw)
	}
	return u.Host, nil
}

func probeConnect(proxy, target string) string {
	addr, err := proxyAddr(proxy)
	if err != nil {
		return "error: " + err.Error()
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return "error: " + err.Error()
	}
	c, err := net.DialTimeout("tcp", addr, timeout) //nolint:gosec // the address to probe is the argument
	if err != nil {
		return outcome(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(3 * timeout))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return outcome(err)
	}
	if resp.StatusCode != http.StatusOK {
		return strconv.Itoa(resp.StatusCode)
	}
	tc := tls.Client(&bufConn{Conn: c, r: br}, &tls.Config{ServerName: host, RootCAs: rootCAs, MinVersion: tls.VersionTLS12})
	if err := tc.Handshake(); err != nil {
		return "200 " + outcome(err)
	}
	fmt.Fprintf(tc, "HEAD / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host)
	r2, err := http.ReadResponse(bufio.NewReader(tc), &http.Request{Method: http.MethodHead})
	if err != nil {
		return "200 tls " + outcome(err)
	}
	return "200 tls " + strconv.Itoa(r2.StatusCode)
}

// bufConn reads first what a bufio.Reader already took from Conn.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func probeGet(proxy, target string) string {
	addr, err := proxyAddr(proxy)
	if err != nil {
		return "error: " + err.Error()
	}
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" {
		return fmt.Sprintf("error: %q is not an http URL", target)
	}
	c, err := net.DialTimeout("tcp", addr, timeout) //nolint:gosec // the address to probe is the argument
	if err != nil {
		return outcome(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(3 * timeout))
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", target, u.Host)
	resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodGet})
	if err != nil {
		return outcome(err)
	}
	return strconv.Itoa(resp.StatusCode)
}
