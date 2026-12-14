// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aimd54/releve/internal/gate"
	"github.com/aimd54/releve/internal/gittest"
	"github.com/aimd54/releve/internal/session"
)

// appForge is a GitHub stand-in: a gittest forge that takes the
// installation token as the password of x-access-token, and an API that
// hands out that token. The JWT itself is checked in the internal tests.
type appForge struct {
	forge  *gittest.Forge
	api    *httptest.Server
	status atomic.Int32
	mints  atomic.Int32
}

func newAppForge(t *testing.T) *appForge {
	t.Helper()
	a := &appForge{forge: gittest.NewForge(t, gate.AppTokenUser, botToken)}
	a.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mints.Add(1)
		if s := a.status.Load(); s != 0 {
			http.Error(w, "refused", int(s))
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": botToken, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	}))
	t.Cleanup(a.api.Close)
	return a
}

func newAppFixture(t *testing.T, a *appForge, annotations map[string]string) *fixture {
	t.Helper()
	a.forge.CreateRepo("alice/proj", map[string]string{"README.md": "proj\n"}, "agent/t")
	a.forge.CreateRepo("alice/state", map[string]string{"group/a.md": "status a\n"})
	a.forge.CreateRepo("alice/memories", map[string]string{"global/rules.md": "rules\n"})
	dir := t.TempDir()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "app.pem")
	writeFile(t, keyFile, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	cfg := gate.Config{
		Listen: "127.0.0.1:0", Root: filepath.Join(dir, "gate", "mirrors"),
		HooksDir: filepath.Join(dir, "gate", "hooks"), AnnotationsFile: filepath.Join(dir, "annotations"),
		ForgeURL: a.forge.URL(), StateRepo: "alice/state", StateBranch: "main", MemoryRepo: "alice/memories",
		AppID: "7", InstallationID: "42", AppKeyFile: keyFile, APIURL: a.api.URL,
	}
	writeAnnotations(t, cfg.AnnotationsFile, annotations)
	if err := gate.PrepareHooks(cfg.HooksDir, gateBin); err != nil {
		t.Fatal(err)
	}
	k, err := gate.LoadAppKey(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	tokens := &gate.AppTokens{
		APIURL: cfg.APIURL, AppID: cfg.AppID, InstallationID: cfg.InstallationID, Key: k,
		File: cfg.AppTokenFile(), Client: a.api.Client(), Now: time.Now, Margin: 10 * time.Minute,
	}
	h, err := gate.NewHandler(cfg, tokens)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &fixture{t: t, forge: a.forge, cfg: cfg, url: srv.URL}
}

func TestAppModeClonesAndPushesWithAMintedToken(t *testing.T) {
	a := newAppForge(t)
	f := newAppFixture(t, a, sessionAnnotations())
	dir := f.sessionClone()
	head := f.commitFile(dir, "src/b.txt", "b\n")
	f.pushed(dir, "alice/proj", "refs/heads/agent/t", head, "origin", "HEAD:refs/heads/agent/t")
	if a.mints.Load() != 1 {
		t.Fatalf("minted %d tokens for one session within the hour, want 1", a.mints.Load())
	}
}

func TestAppModeRefusesWhenMintingFails(t *testing.T) {
	a := newAppForge(t)
	a.status.Store(http.StatusForbidden)
	f := newAppFixture(t, a, sessionAnnotations())
	logged := captureLog(t)
	resp, err := http.Get(f.url + "/alice/proj.git/info/refs?service=git-upload-pack")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("info/refs with a refused mint = %d, want %d", resp.StatusCode, http.StatusBadGateway)
	}
	if got := strings.TrimSpace(string(body)); got != "minting a forge token failed" {
		t.Fatalf("502 body = %q, want the constant text without the upstream error", got)
	}
	if a.mints.Load() != 1 {
		t.Fatalf("the refused mint was attempted %d times, want 1", a.mints.Load())
	}
	if got := logged.String(); !strings.HasPrefix(got, "gate: mint app token: 403 ") {
		t.Fatalf("log = %q, want one line starting with the gate's prefix once", got)
	}
}

func TestAppModeRefusesASessionRepositoryOfAnotherOwner(t *testing.T) {
	a := newAppForge(t)
	ann := sessionAnnotations()
	ann[session.KeyRepository] = "bob/proj"
	f := newAppFixture(t, a, ann)
	out, code := gittest.Run(t, "", "clone", "--quiet", f.url+"/bob/proj.git", filepath.Join(t.TempDir(), "w"))
	if code == 0 || a.mints.Load() != 0 {
		t.Fatalf("clone of another owner's repository: exit %d, %d mints; want a refusal and none\n%s", code, a.mints.Load(), out)
	}
	if !strings.Contains(out, "502") {
		t.Fatalf("clone output lacks the 502\n%s", out)
	}
}
