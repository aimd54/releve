// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/gittest"
)

const advertisement = "/alice/proj.git/info/refs?service=git-upload-pack"

// addHistory adds to main on the forge more objects than git unpacks
// into loose ones, so that a fetch writes them as a pack.
func (f *fixture) addHistory() string {
	f.t.Helper()
	work := filepath.Join(f.t.TempDir(), "w")
	gittest.Git(f.t, "", "clone", "--quiet", f.forge.Bare("alice/proj"), work)
	for i := range 200 {
		b := make([]byte, 8<<10)
		if _, err := rand.Read(b); err != nil {
			f.t.Fatal(err)
		}
		writeFile(f.t, filepath.Join(work, "data", fmt.Sprint(i)), string(b))
	}
	gittest.Git(f.t, work, "add", "--all")
	gittest.Git(f.t, work, "commit", "--quiet", "-m", "history")
	gittest.Git(f.t, work, "push", "--quiet", "origin", "main")
	return gittest.Git(f.t, work, "rev-parse", "HEAD")
}

// remains lists the temporary files, locks and kept packs under the
// mirrors' root.
func (f *fixture) remains() []string {
	f.t.Helper()
	var out []string
	err := filepath.WalkDir(f.cfg.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		if strings.HasPrefix(n, "tmp_") || strings.HasPrefix(n, ".tmp-") || strings.HasPrefix(n, ".creating-") ||
			strings.HasSuffix(n, ".lock") || strings.HasSuffix(n, ".keep") {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

// leaveDuring asks the gate for alice/proj's refs and leaves once
// reached is closed.
func (f *fixture) leaveDuring(reached <-chan struct{}) {
	f.t.Helper()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url+advertisement, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	await(f.t, reached, "the request at the forge")
	leave()
	await(f.t, gone, "the client's end")
}

// A fetch goes on when the client that caused it leaves: the mirror ends
// complete with no other request, and the next client uses it.
func TestAFetchOutlivesTheClientThatLeaves(t *testing.T) {
	f := newFixture(t)
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("advertisement: status %d", got)
	}
	head := f.addHistory()
	reached, release := make(chan struct{}), make(chan struct{})
	// A fetch asks for the refs with its first request and for the pack
	// with its second.
	var requests atomic.Int32
	f.forge.OnRequest(func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-upload-pack") && requests.Add(1) == 2 {
			close(reached)
			<-release
		}
	})
	f.leaveDuring(reached)
	// Longer than the gate takes to notice that the client left.
	time.Sleep(500 * time.Millisecond)
	close(release)
	for end := time.Now().Add(overlapLimit); f.mirrorRef("alice/proj", "refs/heads/main") != head; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the mirror never got main at %s", head)
		}
	}
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("next advertisement: status %d", got)
	}
}

// A client that leaves while it waits for the mirror starts no fetch.
func TestAClientThatLeavesTheQueueStartsNoFetch(t *testing.T) {
	f := newFixture(t)
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("advertisement: status %d", got)
	}
	reached, release := make(chan struct{}), make(chan struct{})
	var fetches atomic.Int32
	f.forge.OnRequest(func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info/refs") && fetches.Add(1) == 1 {
			close(reached)
			<-release
		}
	})
	first := make(chan int, 1)
	go func() {
		resp, err := http.Get(f.url + advertisement)
		if err != nil {
			first <- 0
			return
		}
		_ = resp.Body.Close()
		first <- resp.StatusCode
	}()
	await(t, reached, "the first fetch")
	waiting := make(chan struct{})
	go func() {
		for !waitsForAMirror() {
			time.Sleep(5 * time.Millisecond)
		}
		close(waiting)
	}()
	f.leaveDuring(waiting)
	time.Sleep(500 * time.Millisecond)
	close(release)
	if got := await(t, first, "the first advertisement"); got != http.StatusOK {
		t.Fatalf("first advertisement: status %d", got)
	}
	// The mirror's next holder comes after the client that left.
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("last advertisement: status %d", got)
	}
	if n := fetches.Load(); n != 2 {
		t.Errorf("%d fetches reached the forge, want 2", n)
	}
}

// A forge connection lost in the middle of a pack leaves no part of the
// pack in the mirror, however often it happens.
func TestAFetchTheForgeCutsLeavesNoPartialPack(t *testing.T) {
	forge := gittest.NewForge(t, botUser, botToken)
	target, err := url.Parse(forge.URL())
	if err != nil {
		t.Fatal(err)
	}
	var cutting atomic.Bool
	var cuts atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(r *http.Response) error {
		if cutting.Load() && strings.HasSuffix(r.Request.URL.Path, "/git-upload-pack") {
			r.Body = &cutBody{ReadCloser: r.Body, left: 500 << 10, cuts: &cuts}
		}
		return nil
	}
	front := httptest.NewServer(proxy)
	t.Cleanup(front.Close)
	f := newFixtureOn(t, forge, func(c *gate.Config) { c.ForgeURL = front.URL })
	head := f.addHistory()
	cutting.Store(true)
	for i := range 2 {
		if got := status(t, f.url+advertisement); got != http.StatusBadGateway {
			t.Fatalf("advertisement %d over a cut connection: status %d", i, got)
		}
		if left := f.remains(); len(left) > 0 {
			t.Errorf("after cut fetch %d the mirror holds %q", i, left)
		}
	}
	if n := cuts.Load(); n < 2 {
		t.Fatalf("%d packs were cut, want 2", n)
	}
	cutting.Store(false)
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("advertisement once the forge is back: status %d", got)
	}
	if got := f.mirrorRef("alice/proj", "refs/heads/main"); got != head {
		t.Errorf("mirror main = %q, want %q", got, head)
	}
}

// cutBody ends with an error after left bytes.
type cutBody struct {
	io.ReadCloser
	left int
	cuts *atomic.Int32
}

func (b *cutBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		b.cuts.Add(1)
		return 0, io.ErrUnexpectedEOF
	}
	n, err := b.ReadCloser.Read(p[:min(len(p), b.left)])
	b.left -= n
	return n, err
}

// A gate that starts on the mirrors of one that was killed removes what
// its git commands left, and its first fetch goes through.
func TestAStartingGateClearsWhatAKilledOneLeft(t *testing.T) {
	f := newFixture(t)
	if got := status(t, f.url+advertisement); got != http.StatusOK {
		t.Fatalf("advertisement: status %d", got)
	}
	mirror := f.cfg.MirrorDir("alice/proj")
	// A branch may carry the name of a temporary file.
	gittest.Git(t, f.forge.Bare("alice/proj"), "branch", "tmp_branch", "main")
	gittest.Git(t, mirror, "update-ref", "refs/heads/tmp_branch", "refs/heads/main")
	for _, p := range []string{
		"objects/pack/tmp_pack_a", "objects/pack/.tmp-1-pack-a.pack", "objects/pack/pack-a.keep",
		"objects/ab/tmp_obj_a", "objects/tmp_objdir-incoming-a/pack/tmp_pack_b", "objects/maintenance.lock",
		"refs/heads/main.lock", "packed-refs.lock", "config.lock", "../.creating-1/HEAD",
	} {
		writeFile(t, filepath.Join(mirror, p), "")
	}
	head := f.forge.Advance("alice/proj", "main")
	h, err := gate.NewHandler(f.cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if left := f.remains(); len(left) != 1 || filepath.Base(left[0]) != "tmp_branch" {
		t.Errorf("a starting gate left %q, want the branch alone", left)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	if got := status(t, srv.URL+advertisement); got != http.StatusOK {
		t.Fatalf("advertisement of the new gate: status %d", got)
	}
	if got := f.mirrorRef("alice/proj", "refs/heads/main"); got != head {
		t.Errorf("mirror main = %q, want %q", got, head)
	}
	if _, err := os.Stat(filepath.Join(mirror, "refs/heads/tmp_branch")); err != nil {
		t.Errorf("the branch named like a temporary file: %v", err)
	}
}
