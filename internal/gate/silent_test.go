// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gittest"
)

const (
	// silence is how long these tests let a client send nothing.
	silence     = time.Second
	receivePack = "/alice/proj.git/git-receive-pack"
)

// silentFixture is newFixture with a gate that waits for silence.
func silentFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.gate.SetBodySilence(silence)
	f.killBackendsAtEnd()
	return f
}

// sendChunk sends b as one chunk of a body.
func sendChunk(t *testing.T, conn net.Conn, b []byte) {
	t.Helper()
	if _, err := fmt.Fprintf(conn, "%x\r\n%s\r\n", len(b), b); err != nil {
		t.Fatal(err)
	}
}

// openChunked opens a push whose body comes in chunks.
func (f *fixture) openChunked() net.Conn {
	f.t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(f.url, "http://"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: gate\r\n"+
		"Content-Type: application/x-git-receive-pack-request\r\nTransfer-Encoding: chunked\r\n\r\n", receivePack); err != nil {
		f.t.Fatal(err)
	}
	return conn
}

// A client that stops sending and stays connected gives the mirror back:
// the next clients read its refs and push.
func TestASilentClientGivesTheMirrorBack(t *testing.T) {
	half := func(b []byte) int { return (bytes.Index(b, []byte("0000PACK")) + len(b)) / 2 }
	for _, c := range []struct {
		name, encoding string
		chunked, taken bool
		sent           func(body []byte) int
	}{
		{name: "no body", sent: func([]byte) int { return 0 }},
		{name: "in the command", sent: func([]byte) int { return 60 }},
		{name: "in the pack", sent: half},
		{name: "in the pack, chunked", chunked: true, sent: half},
		{name: "in the pack, gzip", encoding: "gzip", sent: func(b []byte) int { return len(b) / 2 }},
		{name: "after the pack", taken: true, sent: func(b []byte) int { return len(b) }},
		{name: "after the pack, chunked", chunked: true, taken: true, sent: func(b []byte) int { return len(b) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := silentFixture(t)
			dir := f.sessionClone()
			want := f.forge.Ref("alice/proj", "refs/heads/agent/t")
			head := f.commitFile(dir, "src/b.txt", "b\n")
			body := f.pushBody(dir)
			if c.taken {
				want = head
			}
			if c.encoding != "" {
				body = gzipped(t, body)
			}
			f.awaitBackends(false)
			if c.chunked {
				sendChunk(t, f.openChunked(), body[:c.sent(body)])
			} else {
				f.send(http.MethodPost, receivePack, c.encoding, len(body)+1000, body[:c.sent(body)])
			}
			f.awaitBackends(true)
			f.advertises("refs/heads/agent/t", want)
			f.awaitBackends(false)
			f.holds(want)
			if left := f.remains(); len(left) > 0 {
				t.Errorf("the mirror holds %q", left)
			}
			next := f.commitFile(dir, "src/c.txt", "c\n")
			f.pushed(dir, "alice/proj", "refs/heads/agent/t", next, "origin", "HEAD:refs/heads/agent/t")
			f.holds(next)
		})
	}
}

// A push that takes longer than the silence allowed, with no silence as
// long, is accepted.
func TestASlowPushIsAccepted(t *testing.T) {
	const pieces = 12
	for _, chunked := range []bool{false, true} {
		t.Run(fmt.Sprintf("chunked %t", chunked), func(t *testing.T) {
			f := silentFixture(t)
			dir := f.sessionClone()
			head := f.commitFile(dir, "src/b.txt", "b\n")
			body := f.pushBody(dir)
			var conn net.Conn
			if chunked {
				conn = f.openChunked()
			} else {
				conn = f.send(http.MethodPost, receivePack, "", len(body), nil)
			}
			start := time.Now()
			for i := range pieces {
				time.Sleep(silence / 4)
				piece := body[i*len(body)/pieces : (i+1)*len(body)/pieces]
				if chunked {
					sendChunk(t, conn, piece)
				} else if _, err := conn.Write(piece); err != nil {
					t.Fatal(err)
				}
			}
			if took := time.Since(start); took < 2*silence {
				t.Fatalf("the body took %s, want more than twice %s", took, silence)
			}
			if chunked {
				if _, err := conn.Write([]byte("0\r\n\r\n")); err != nil {
					t.Fatal(err)
				}
			}
			if status, out := f.response(conn); status != http.StatusOK || !strings.Contains(out, "ok refs/heads/agent/t") {
				t.Errorf("status %d, want the push accepted in\n%s", status, out)
			}
			f.holds(head)
		})
	}
}

// A push being forwarded goes on past the silence allowed to its client,
// which gets the answer, whether or not it still owes some of its body.
func TestAPushBeingForwardedOutlastsTheSilence(t *testing.T) {
	for _, c := range []struct {
		name, encoding string
		missing        int
	}{
		{"whole body", "", 0},
		{"1000 bytes owed", "", 1000},
		{"gzip, 1000 bytes owed", "gzip", 1000},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := silentFixture(t)
			dir := f.sessionClone()
			head := f.commitFile(dir, "src/b.txt", "b\n")
			body := f.pushBody(dir)
			if c.encoding != "" {
				body = gzipped(t, body)
			}
			held, release := f.holdFirstPush()
			conn := f.send(http.MethodPost, receivePack, c.encoding, len(body)+c.missing, body)
			await(t, held, "the push at the forge")
			time.Sleep(3 * silence)
			if len(f.backends()) == 0 {
				t.Error("the push ended before the forge answered")
			}
			release()
			if status, out := f.response(conn); status != http.StatusOK || !strings.Contains(out, "ok refs/heads/agent/t") {
				t.Errorf("status %d, want the push accepted in\n%s", status, out)
			}
			f.holds(head)
			f.advertises("refs/heads/agent/t", head)
		})
	}
}

// A connection serves its next request after a pause longer than the
// silence allowed in a body.
func TestAConnectionIsKeptAfterAPush(t *testing.T) {
	f := silentFixture(t)
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	body := f.pushBody(dir)
	conn := f.send(http.MethodPost, receivePack, "", len(body), body)
	if status, out := f.response(conn); status != http.StatusOK {
		t.Fatalf("push: status %d\n%s", status, out)
	}
	time.Sleep(2 * silence)
	if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: gate\r\n\r\n", advertisement); err != nil {
		t.Fatal(err)
	}
	if status, out := f.response(conn); status != http.StatusOK || !strings.Contains(out, head+" refs/heads/agent/t") {
		t.Errorf("status %d, want agent/t at %s in\n%s", status, head, out)
	}
	gittest.Git(t, dir, "fetch", "--quiet", "origin")
}
