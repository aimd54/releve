// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gittest"
)

// backendLimit bounds the end of a backend whose client left, and the
// answer to the next request.
const backendLimit = 10 * time.Second

// backends lists the running processes of this gate's git http-backend,
// the ones it started included.
func (f *fixture) backends() []int {
	f.t.Helper()
	dirs, err := filepath.Glob("/proc/[0-9]*")
	if err != nil || len(dirs) == 0 {
		f.t.Fatalf("no process under /proc: %v", err)
	}
	var out []int
	for _, d := range dirs {
		env, err := os.ReadFile(filepath.Join(d, "environ"))
		if err != nil || !bytes.Contains(env, []byte("GIT_PROJECT_ROOT="+f.cfg.Root+"\x00")) {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(d))
		if err != nil {
			f.t.Fatal(err)
		}
		out = append(out, pid)
	}
	return out
}

// awaitBackends waits until a backend runs, or until none does.
func (f *fixture) awaitBackends(running bool) {
	f.t.Helper()
	for end := time.Now().Add(backendLimit); ; time.Sleep(10 * time.Millisecond) {
		pids := f.backends()
		if (len(pids) > 0) == running {
			return
		}
		if time.Now().After(end) {
			f.t.Fatalf("after %s the backend's processes are %v, want some: %t", backendLimit, pids, running)
		}
	}
}

// killBackendsAtEnd ends the backends that a failed test leaves: the
// test server's Close waits for them.
func (f *fixture) killBackendsAtEnd() {
	f.t.Cleanup(func() {
		for end := time.Now().Add(backendLimit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			pids := f.backends()
			if len(pids) == 0 {
				return
			}
			for _, pid := range pids {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		f.t.Errorf("backends still run: %v", f.backends())
	})
}

// pushBody returns the request body git sends to push dir's HEAD to the
// session's branch. The push does not reach the gate.
func (f *fixture) pushBody(dir string) []byte {
	f.t.Helper()
	target, err := url.Parse(f.url)
	if err != nil {
		f.t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	bodies := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			proxy.ServeHTTP(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		bodies <- b
		http.Error(w, "kept", http.StatusForbidden)
	}))
	defer srv.Close()
	push := startPush(f.t, dir, srv.URL, "agent/t")
	body := await(f.t, bodies, "the push's body")
	await(f.t, push, "the push's end")
	if !bytes.Contains(body, []byte("0000PACK")) {
		f.t.Fatalf("the push's body holds no pack: %q", body)
	}
	return body
}

// send opens a connection to the gate and sends a request that announces
// length bytes of body, then body.
func (f *fixture) send(method, target, encoding string, length int, body []byte) *net.TCPConn {
	f.t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(f.url, "http://"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	service := target[strings.LastIndex(target, "/")+1:]
	head := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: gate\r\nContent-Type: application/x-%s-request\r\nContent-Length: %d\r\n",
		method, target, service, length)
	if encoding != "" {
		head += "Content-Encoding: " + encoding + "\r\n"
	}
	if _, err := conn.Write(append([]byte(head+"\r\n"), body...)); err != nil {
		f.t.Fatal(err)
	}
	return conn.(*net.TCPConn)
}

// advertises asserts that the gate answers with ref at oid in time.
func (f *fixture) advertises(ref, oid string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), backendLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url+"/alice/proj.git/info/refs?service=git-receive-pack", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatalf("advertisement: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(b), oid+" "+ref) {
		f.t.Fatalf("advertisement: status %d, %v, want %s at %s in\n%s", resp.StatusCode, err, ref, oid, b)
	}
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A client that leaves in the middle of its request's body ends the
// backend, moves no ref and leaves the repository usable.
func TestABodyCutShortEndsTheBackend(t *testing.T) {
	const branch = "refs/heads/agent/t"
	const push, fetch = "/alice/proj.git/git-receive-pack", "/alice/proj.git/git-upload-pack"
	pack := func(b []byte) int { return bytes.Index(b, []byte("0000PACK")) + 4 }
	for _, c := range []struct {
		name, target, encoding string
		cut                    func(body []byte) int
	}{
		{"push, no body", push, "", func([]byte) int { return 0 }},
		{"push, in the command", push, "", func([]byte) int { return 60 }},
		{"push, before the flush", push, "", func(b []byte) int { return pack(b) - 4 }},
		{"push, before the pack", push, "", pack},
		{"push, in the pack", push, "", func(b []byte) int { return (pack(b) + len(b)) / 2 }},
		{"push, before the last byte", push, "", func(b []byte) int { return len(b) - 1 }},
		{"push, gzip, in the header", push, "gzip", func([]byte) int { return 5 }},
		{"push, gzip", push, "gzip", func(b []byte) int { return len(b) / 2 }},
		{"push, x-gzip", push, "x-gzip", func(b []byte) int { return len(b) / 2 }},
		{"fetch", fetch, "", func(b []byte) int { return len(b) / 2 }},
		{"fetch, gzip", fetch, "gzip", func(b []byte) int { return len(b) / 2 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.killBackendsAtEnd()
			dir := f.sessionClone()
			before := f.forge.Ref("alice/proj", branch)
			head := f.commitFile(dir, "src/b.txt", "b\n")
			body := []byte("0032want " + before + "\n00000009done\n")
			if c.target == push {
				body = f.pushBody(dir)
			}
			if c.encoding != "" {
				body = gzipped(t, body)
			}
			f.awaitBackends(false)
			conn := f.send(http.MethodPost, c.target, c.encoding, len(body), body[:c.cut(body)])
			f.awaitBackends(true)
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			f.awaitBackends(false)
			if got := f.mirrorRef("alice/proj", branch); got != before {
				t.Errorf("mirror agent/t = %q, want it unmoved at %q", got, before)
			}
			if got := f.forge.Ref("alice/proj", branch); got != before {
				t.Errorf("forge agent/t = %q, want it unmoved at %q", got, before)
			}
			if left := f.remains(); len(left) > 0 {
				t.Errorf("the mirror holds %q", left)
			}
			f.advertises(branch, before)
			f.pushed(dir, "alice/proj", branch, head, "origin", "HEAD:"+branch)
			if got := f.mirrorRef("alice/proj", branch); got != head {
				t.Errorf("mirror agent/t = %q, want %q", got, head)
			}
		})
	}
}

// response reads the gate's answer on conn, whole.
func (f *fixture) response(conn net.Conn) (status int, body string) {
	f.t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(backendLimit)); err != nil {
		f.t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

// holds asserts that the mirror and the forge both have the session's
// branch at oid.
func (f *fixture) holds(oid string) {
	f.t.Helper()
	const branch = "refs/heads/agent/t"
	if got := f.mirrorRef("alice/proj", branch); got != oid {
		f.t.Errorf("mirror agent/t = %q, want %q", got, oid)
	}
	if got := f.forge.Ref("alice/proj", branch); got != oid {
		f.t.Errorf("forge agent/t = %q, want %q", got, oid)
	}
}

func TestAGzipPushIsAccepted(t *testing.T) {
	f := newFixture(t)
	f.killBackendsAtEnd()
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	body := gzipped(t, f.pushBody(dir))
	conn := f.send(http.MethodPost, "/alice/proj.git/git-receive-pack", "gzip", len(body), body)
	if status, out := f.response(conn); status != http.StatusOK || !strings.Contains(out, "ok refs/heads/agent/t") {
		t.Errorf("status %d, want the push accepted in\n%s", status, out)
	}
	f.holds(head)
	f.advertises("refs/heads/agent/t", head)
}

// git http-backend reads the body of a ref advertisement too.
func TestAnAdvertisementWhoseBodyIsCutShortIsAnswered(t *testing.T) {
	f := newFixture(t)
	f.killBackendsAtEnd()
	conn := f.send(http.MethodGet, advertisement, "", 1000, []byte("part"))
	if err := conn.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(backendLimit)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	want := f.forge.Ref("alice/proj", "refs/heads/main") + " refs/heads/main"
	if b, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(b), want) {
		t.Fatalf("status %d, %v, want %q in\n%s", resp.StatusCode, err, want, b)
	}
	f.awaitBackends(false)
}

// A client that leaves once the gate has its whole push does not stop
// it: the forge and the mirror both take it, also when the client had
// announced a longer body.
func TestAPushOutlivesTheClientThatLeaves(t *testing.T) {
	for _, missing := range []int{0, 1000} {
		t.Run(fmt.Sprintf("%d bytes missing", missing), func(t *testing.T) {
			f := newFixture(t)
			f.killBackendsAtEnd()
			dir := f.sessionClone()
			head := f.commitFile(dir, "src/b.txt", "b\n")
			body := f.pushBody(dir)
			held, release := f.holdFirstPush()
			conn := f.send(http.MethodPost, "/alice/proj.git/git-receive-pack", "", len(body)+missing, body)
			await(t, held, "the push at the forge")
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			// Longer than the gate takes to notice that the client left.
			time.Sleep(500 * time.Millisecond)
			release()
			f.awaitBackends(false)
			for name, got := range map[string]string{
				"forge":  f.forge.Ref("alice/proj", "refs/heads/agent/t"),
				"mirror": f.mirrorRef("alice/proj", "refs/heads/agent/t"),
			} {
				if got != head {
					t.Errorf("%s agent/t = %q, want %q", name, got, head)
				}
			}
			f.advertises("refs/heads/agent/t", head)
			next := f.commitFile(dir, "src/c.txt", "c\n")
			gittest.Git(t, dir, "fetch", "--quiet", "origin")
			f.pushed(dir, "alice/proj", "refs/heads/agent/t", next, "origin", "HEAD:refs/heads/agent/t")
		})
	}
}
