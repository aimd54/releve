// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cgi" //nolint:gosec // the handler drops the Proxy header, so httpoxy does not apply
	"os/exec"
	"path"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// Handler serves the session's three repositories through git
// http-backend, from mirrors refreshed on every ref advertisement.
type Handler struct {
	cfg     Config
	tokens  *AppTokens
	mirrors *Mirrors
	backend *cgi.Handler
}

// NewHandler returns the gate's HTTP handler, once every existing mirror
// is free of an earlier gate's remains and carries the current settings. The hooks directory must exist: the
// handler logs the refusals the hook reports there. tokens mints the
// forge credential in app mode and is nil otherwise.
func NewHandler(c Config, tokens *AppTokens) (*Handler, error) {
	if c.AppMode() != (tokens != nil) {
		return nil, errors.New("gate: app tokens are given exactly in app mode")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("gate: %w", err)
	}
	f := c.ForgeConfig()
	mirrors := NewMirrors(f)
	if err := mirrors.Recover(context.Background()); err != nil {
		return nil, err
	}
	if err := logRefusals(c); err != nil {
		return nil, err
	}
	return &Handler{
		cfg:     c,
		tokens:  tokens,
		mirrors: mirrors,
		backend: &cgi.Handler{
			Path: gitPath,
			Args: []string{"http-backend"},
			Env: append([]string{"GIT_PROJECT_ROOT=" + c.Root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=releve"},
				f.Environ()...),
			InheritEnv: inheritedEnv,
		},
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s, err := session.Load(h.cfg.AnnotationsFile)
	if err != nil {
		if !errors.Is(err, session.ErrIncomplete) {
			log.Printf("gate: %v", err)
		}
		http.Error(w, "no session assigned", http.StatusServiceUnavailable)
		return
	}
	repo, ok := h.route(s, r.URL.Path)
	if !ok {
		log.Print(refusalLine("a request", r.URL.Path+": repository not served"))
		http.Error(w, "repository not served", http.StatusForbidden)
		return
	}
	if h.tokens != nil {
		if err := h.tokens.Ensure(r.Context(), []string{s.Repository, h.cfg.StateRepo, h.cfg.MemoryRepo}); err != nil {
			log.Print(err)
			http.Error(w, "minting a forge token failed", http.StatusBadGateway)
			return
		}
	}
	if strings.HasSuffix(r.URL.Path, "/info/refs") {
		if err := h.mirrors.Refresh(r.Context(), repo); err != nil {
			// Refresh's errors carry the gate: prefix except git's own.
			log.Printf("gate: refresh %s: %s", repo, strings.TrimPrefix(err.Error(), "gate: "))
			http.Error(w, "fetch from the forge failed", http.StatusBadGateway)
			return
		}
	}
	if strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
		// A refresh during the push would move the refs receive-pack
		// updates once the forge accepted.
		defer h.mirrors.lock(repo)()
		r = inflated(r)
	}
	h.backend.ServeHTTP(w, withoutLength(r))
}

// inflated returns r with its gzip body inflated. git http-backend ends
// receive-pack with a signal on a gzip body that is cut short, and git
// then leaves the push's quarantine in the mirror.
func inflated(r *http.Request) *http.Request {
	encoding := r.Header.Get("Content-Encoding")
	if r.ContentLength == 0 || encoding != "gzip" && encoding != "x-gzip" {
		return r
	}
	r = r.Clone(r.Context())
	r.Header.Del("Content-Encoding")
	r.ContentLength = -1
	r.Body = &gzipBody{ReadCloser: r.Body}
	return r
}

// gzipBody inflates the body it holds, from the first read on.
type gzipBody struct {
	io.ReadCloser
	gz *gzip.Reader
}

func (b *gzipBody) Read(p []byte) (int, error) {
	if b.gz == nil {
		gz, err := gzip.NewReader(b.ReadCloser)
		if err != nil {
			return 0, err
		}
		b.gz = gz
	}
	return b.gz.Read(p)
}

// withoutLength returns r with a body of unknown length, which git
// http-backend passes on until it ends: given a length, it reads a body
// that is cut short forever. net/http has already decoded a body that
// comes in chunks, which net/http/cgi refuses.
func withoutLength(r *http.Request) *http.Request {
	if r.ContentLength == 0 {
		return r
	}
	r = r.Clone(r.Context())
	r.TransferEncoding = nil
	r.ContentLength = -1
	return r
}

// route returns the served repository p belongs to. A path that is not
// clean is refused.
func (h *Handler) route(s session.Session, p string) (string, bool) {
	if p != path.Clean(p) {
		return "", false
	}
	for _, repo := range []string{s.Repository, h.cfg.StateRepo, h.cfg.MemoryRepo} {
		if strings.HasPrefix(p, "/"+repo+".git/") {
			return repo, true
		}
	}
	return "", false
}
