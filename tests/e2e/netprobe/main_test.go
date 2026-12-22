// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOutcomeNamesTimeouts(t *testing.T) {
	err := &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
	if got := outcome(err); got != "timeout" {
		t.Fatalf("outcome(%v) = %q, want timeout", err, got)
	}
}

func TestTCPConnectedAndRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if got := probeTCP(addr); got != "connected" {
		t.Fatalf("probeTCP(listening) = %q, want connected", got)
	}
	_ = l.Close()
	if got := probeTCP(addr); got != "refused" {
		t.Fatalf("probeTCP(closed) = %q, want refused", got)
	}
}

// udpServer answers each datagram with reply(query), or not at all
// when reply returns nil.
func udpServer(t *testing.T, reply func([]byte) []byte) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if r := reply(buf[:n]); r != nil {
				_, _ = pc.WriteTo(r, from)
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestResolve(t *testing.T) {
	setTimeout(t, 2*time.Second)
	if got := probeResolve("127.0.0.1"); got != "resolved" {
		t.Errorf("probeResolve(127.0.0.1) = %q, want resolved", got)
	}
	if got := probeResolve("name.invalid"); got == "resolved" {
		t.Errorf("probeResolve(name.invalid) = %q, want an error", got)
	}
}

func TestDNSAnsweredAndTimeout(t *testing.T) {
	setTimeout(t, 300*time.Millisecond)
	echo := udpServer(t, func(q []byte) []byte { return append([]byte(nil), q...) })
	if got := probeDNS(echo); got != "answered" {
		t.Fatalf("probeDNS(answering) = %q, want answered", got)
	}
	silent := udpServer(t, func([]byte) []byte { return nil })
	if got := probeDNS(silent); got != "timeout" {
		t.Fatalf("probeDNS(silent) = %q, want timeout", got)
	}
}

// fakeProxy reads one request and answers it with status; after a 200
// to a CONNECT it relays the connection to upstream.
func fakeProxy(t *testing.T, status int, upstream string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		req, err := http.ReadRequest(bufio.NewReader(c))
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(c, "HTTP/1.1 %d %s\r\n\r\n", status, http.StatusText(status))
		if status != http.StatusOK || req.Method != http.MethodConnect {
			return
		}
		u, err := net.Dial("tcp", upstream)
		if err != nil {
			return
		}
		defer func() { _ = u.Close() }()
		go func() { _, _ = io.Copy(u, c) }()
		_, _ = io.Copy(c, u)
	}()
	return "http://" + l.Addr().String()
}

func TestConnect(t *testing.T) {
	setTimeout(t, 2*time.Second)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	pool := ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	rootCAs = pool
	defer func() { rootCAs = nil }()
	upstream := strings.TrimPrefix(ts.URL, "https://")

	if got := probeConnect(fakeProxy(t, http.StatusProxyAuthRequired, ""), "example.com:443"); got != "407" {
		t.Errorf("refused CONNECT = %q, want 407", got)
	}
	// httptest's certificate is valid for example.com.
	if got := probeConnect(fakeProxy(t, http.StatusOK, upstream), "example.com:443"); got != "200 tls 204" {
		t.Errorf("tunnelled CONNECT = %q, want 200 tls 204", got)
	}
	rootCAs = nil
	if got := probeConnect(fakeProxy(t, http.StatusOK, upstream), "example.com:443"); !strings.HasPrefix(got, "200 error: ") {
		t.Errorf("CONNECT to an untrusted host = %q, want 200 error: ...", got)
	}
}

func TestGetReturnsTheProxysStatus(t *testing.T) {
	setTimeout(t, 2*time.Second)
	if got := probeGet(fakeProxy(t, http.StatusGatewayTimeout, ""), "http://example.com/"); got != "504" {
		t.Fatalf("probeGet = %q, want 504", got)
	}
	if got := probeGet("http://127.0.0.1:1", "https://example.com/"); !strings.HasPrefix(got, "error: ") {
		t.Fatalf("probeGet(https URL) = %q, want an error", got)
	}
}

// setTimeout sets the probes' timeout for one test and restores it after.
func setTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := timeout
	timeout = d
	t.Cleanup(func() { timeout = old })
}
