// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/session"
)

const overlapLimit = 30 * time.Second

// await returns the next value of c, or fails the test when none comes.
func await[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(overlapLimit):
		t.Fatalf("%s: nothing after %s", what, overlapLimit)
		panic("unreachable")
	}
}

type pushResult struct {
	out  string
	code int
}

// startPush pushes dir's HEAD to branch at url in the background.
func startPush(t *testing.T, dir, url, branch string) <-chan pushResult {
	t.Helper()
	done := make(chan pushResult, 1)
	go func() {
		out, code := gittest.Run(t, dir, "push", url+"/alice/proj.git", "HEAD:refs/heads/"+branch)
		done <- pushResult{out, code}
	}()
	return done
}

// holdFirstPush makes the forge keep the first push to the session's
// repository open once its refs have moved. held receives a value at that
// point, and release lets the push end.
func (f *fixture) holdFirstPush() (held <-chan struct{}, release func()) {
	f.t.Helper()
	dir := f.t.TempDir()
	fifo := func(name string) (string, *os.File) {
		p := filepath.Join(dir, name)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			f.t.Fatal(err)
		}
		// Open for both directions, so neither side waits for the other to open.
		file, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			f.t.Fatal(err)
		}
		f.t.Cleanup(func() { _ = file.Close() })
		return p, file
	}
	heldPath, heldFile := fifo("held")
	releasePath, releaseFile := fifo("release")
	hook := "#!/bin/sh\nmkdir '" + filepath.Join(dir, "first") + "' 2>/dev/null || exit 0\n" +
		"echo held > '" + heldPath + "'\nread -r _ < '" + releasePath + "'\n"
	if err := os.WriteFile(filepath.Join(f.forge.Bare("alice/proj"), "hooks", "post-receive"), []byte(hook), 0o700); err != nil {
		f.t.Fatal(err)
	}
	c := make(chan struct{}, 1)
	go func() {
		if n, _ := heldFile.Read(make([]byte, 16)); n > 0 {
			c <- struct{}{}
		}
	}()
	release = func() { _, _ = releaseFile.WriteString("go\n") }
	f.t.Cleanup(release)
	return c, release
}

// frontOf serves the gate behind a front that keeps every push's pack
// request, whose client has read the refs, until the test closes the
// channel it receives for it.
func (f *fixture) frontOf() (front string, packs <-chan chan struct{}) {
	f.t.Helper()
	target, err := url.Parse(f.url)
	if err != nil {
		f.t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	c, ended := make(chan chan struct{}, 2), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
			forward := make(chan struct{})
			c <- forward
			select {
			case <-forward:
			case <-ended:
				return
			}
		}
		proxy.ServeHTTP(w, r)
	}))
	f.t.Cleanup(srv.Close)
	f.t.Cleanup(func() { close(ended) })
	return srv.URL, c
}

// waitsForAMirror reports whether a request is blocked on a mirror's lock.
func waitsForAMirror() bool {
	buf := make([]byte, 4<<20)
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		header, frames, _ := strings.Cut(g, "\n")
		if strings.Contains(header, "[sync.Mutex.Lock") && strings.Contains(frames, "gate.(*Mirrors).lock(") {
			return true
		}
	}
	return false
}

// secondWaits returns true once the second push is blocked on the mirror
// the first one holds. If the push reaches the forge instead, secondWaits
// reports an error and returns false.
func secondWaits(t *testing.T, atForge <-chan string) bool {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	limit := time.After(overlapLimit)
	for {
		select {
		case req := <-atForge:
			t.Errorf("the second push reached the forge while the first held the mirror: %s", req)
			return false
		case <-tick.C:
			if waitsForAMirror() {
				return true
			}
		case <-limit:
			t.Fatalf("the second push neither waited for the mirror nor reached the forge in %s", overlapLimit)
		}
	}
}

// branches lists every branch of the bare repository at dir with its commit.
func branches(t *testing.T, dir string) string {
	t.Helper()
	return gittest.Git(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
}

// Two clones push to one repository while the forge holds the first push,
// which it has accepted. The second push waits for the mirror, either with
// its first request or, having read the refs before the first push, with
// its pack.
func TestTwoPushesAtOnceRunOneAfterTheOther(t *testing.T) {
	for _, tc := range []struct {
		name     string
		branch   string
		readRefs bool
		refusal  string
	}{
		{name: "two branches, second starts late", branch: "agent/u"},
		{name: "two branches, both have read the refs", branch: "agent/u", readRefs: true},
		{name: "one branch, second starts late", branch: "agent/t", refusal: "fetch first"},
		{name: "one branch, both have read the refs", branch: "agent/t", readRefs: true, refusal: "fetch before pushing again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			one, two := f.sessionClone(), f.sessionClone()
			first := f.commitFile(one, "src/one.txt", "one\n")
			second := f.commitFile(two, "src/two.txt", "two\n")
			held, release := f.holdFirstPush()

			var firstDone, secondDone <-chan pushResult
			startSecond := func() { secondDone = startPush(t, two, f.url, tc.branch) }
			if tc.readRefs {
				front, packs := f.frontOf()
				firstDone = startPush(t, one, front, "agent/t")
				firstPack := await(t, packs, "the first push's pack")
				secondDone = startPush(t, two, front, tc.branch)
				secondPack := await(t, packs, "the second push's pack")
				startSecond = func() { close(secondPack) }
				close(firstPack)
			} else {
				firstDone = startPush(t, one, f.url, "agent/t")
			}
			await(t, held, "the first push at the forge")

			// The gate accepts one branch per session: the second push runs
			// under a session on its own branch.
			a := sessionAnnotations()
			a[session.KeyBranch] = tc.branch
			writeAnnotations(t, f.cfg.AnnotationsFile, a)
			atForge := make(chan string, 1)
			f.forge.OnRequest(func(r *http.Request) {
				select {
				case atForge <- r.Method + " " + r.URL.String():
				default:
				}
			})
			startSecond()
			var r pushResult
			waited := secondWaits(t, atForge)
			if !waited {
				// The whole second push runs inside the first: the checks
				// below then show what that does to the refs.
				r = await(t, secondDone, "the second push's end")
			}
			release()

			if r := await(t, firstDone, "the first push's end"); r.code != 0 {
				t.Errorf("first push: exit %d\n%s", r.code, r.out)
			}
			want := map[string]string{"agent/t": first}
			if waited {
				r = await(t, secondDone, "the second push's end")
			}
			if tc.refusal == "" {
				want[tc.branch] = second
				if r.code != 0 {
					t.Errorf("second push: exit %d\n%s", r.code, r.out)
				}
			} else if r.code == 0 || !strings.Contains(r.out, tc.refusal) {
				t.Errorf("second push: exit %d, want a refusal with %q\n%s", r.code, tc.refusal, r.out)
			}
			for branch, head := range want {
				ref := "refs/heads/" + branch
				if got := f.forge.Ref("alice/proj", ref); got != head {
					t.Errorf("forge %s = %q, want %q", branch, got, head)
				}
				if got := f.mirrorRef("alice/proj", ref); got != head {
					t.Errorf("mirror %s = %q, want %q", branch, got, head)
				}
			}
			forge, mirror := branches(t, f.forge.Bare("alice/proj")), branches(t, f.cfg.MirrorDir("alice/proj"))
			if forge != mirror {
				t.Errorf("the forge and the mirror differ\nforge:\n%s\nmirror:\n%s", forge, mirror)
			}
		})
	}
}
