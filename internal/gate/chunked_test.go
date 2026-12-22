// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aimd54/releve/internal/gittest"
)

// chunkedFront serves the gate behind a proxy that counts the requests
// whose path ends in suffix and whose body comes in chunks.
func (f *fixture) chunkedFront(suffix string) (front string, chunked *atomic.Int32) {
	f.t.Helper()
	target, err := url.Parse(f.url)
	if err != nil {
		f.t.Fatal(err)
	}
	chunked = new(atomic.Int32)
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, suffix) && slices.Contains(r.TransferEncoding, "chunked") {
			chunked.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	f.t.Cleanup(srv.Close)
	return srv.URL, chunked
}

// git sends a body above http.postBuffer, 1 MiB by default, in chunks.
func TestPushLargerThanGitsPostBuffer(t *testing.T) {
	f := newFixture(t)
	front, chunked := f.chunkedFront("/git-receive-pack")
	dir := f.sessionClone()
	content := make([]byte, 2<<20)
	rand.New(rand.NewSource(1)).Read(content) //nolint:gosec // incompressible bytes, not a secret
	head := f.commitFile(dir, "src/large.bin", string(content))

	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, front+"/alice/proj.git", "HEAD:refs/heads/agent/t")
	if chunked.Load() == 0 {
		t.Error("git sent no chunked push: the test does not reach the case it is for")
	}
	if got := f.mirrorRef("alice/proj", "refs/heads/agent/t"); got != head {
		t.Errorf("mirror agent/t = %q, want %q", got, head)
	}
}

// A checkout in a partial clone asks for its missing blobs by name, so
// its request grows with the number of files.
func TestCheckoutRequestLargerThanGitsPostBuffer(t *testing.T) {
	const files = 2000
	f := newFixture(t)
	front, chunked := f.chunkedFront("/git-upload-pack")
	dir := f.sessionClone()
	if err := os.MkdirAll(filepath.Join(dir, "src", "many"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range files {
		writeFile(t, filepath.Join(dir, "src", "many", fmt.Sprintf("%d.txt", i)), fmt.Sprintf("file %d\n", i))
	}
	head := f.commitFile(dir, "src/one.txt", "one\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, f.url+"/alice/proj.git", "HEAD:refs/heads/agent/t")

	partial := filepath.Join(t.TempDir(), "partial")
	gittest.Git(t, "", "clone", "--quiet", "--no-checkout", "--filter=blob:none", "--branch", "agent/t",
		"-c", "http.postBuffer=65536", front+"/alice/proj.git", partial)
	if out, code := gittest.Run(t, partial, "checkout", "agent/t"); code != 0 {
		t.Fatalf("checkout: exit %d\n%s", code, out)
	}
	if chunked.Load() == 0 {
		t.Error("git sent no chunked request: the test does not reach the case it is for")
	}
	got, err := filepath.Glob(filepath.Join(partial, "src", "many", "*.txt"))
	if err != nil || len(got) != files {
		t.Fatalf("checked out %d files, want %d (%v)", len(got), files, err)
	}
	if b, err := os.ReadFile(filepath.Join(partial, "src", "many", "1999.txt")); err != nil || string(b) != "file 1999\n" {
		t.Errorf("1999.txt = %q, %v", b, err)
	}
}
