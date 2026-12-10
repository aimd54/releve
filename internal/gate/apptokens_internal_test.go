// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI is GitHub's installation token endpoint for installation 42
// of app 7: it checks the JWT against key's public half and records
// each request's body.
type fakeAPI struct {
	key    *rsa.PrivateKey
	status int
	expiry time.Time
	mu     sync.Mutex
	bodies []map[string]any
	tokens int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/app/installations/42/access_tokens" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	jwt, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !f.validJWT(jwt) {
		http.Error(w, "bad jwt", http.StatusUnauthorized)
		return
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.bodies = append(f.bodies, body)
	f.tokens++
	n, status, expiry := f.tokens, f.status, f.expiry
	f.mu.Unlock()
	if status != 0 {
		http.Error(w, `{"message":"refused"}`, status)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token":      "ghs_" + strings.Repeat("x", n),
		"expires_at": expiry.UTC().Format(time.RFC3339),
	})
}

// set changes the next answers; the race detector does not see the
// order a socket gives, so every shared field goes through mu.
func (f *fakeAPI) set(status int, expiry time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.expiry = status, expiry
}

func (f *fakeAPI) minted() (int, []map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens, slices.Clone(f.bodies)
}

func (f *fakeAPI) validJWT(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var c struct {
		Iss string `json:"iss"`
		Iat int64  `json:"iat"`
		Exp int64  `json:"exp"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return false
	}
	return c.Iss == "7" && c.Exp > c.Iat && c.Exp-c.Iat <= 600
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

type appFixture struct {
	api *fakeAPI
	now time.Time
	tok *AppTokens
}

func newAppFixture(t *testing.T) *appFixture {
	t.Helper()
	key := newKey(t)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	api := &fakeAPI{key: key, expiry: now.Add(time.Hour)}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	f := &appFixture{api: api, now: now}
	f.tok = &AppTokens{
		APIURL: srv.URL, AppID: "7", InstallationID: "42", Key: key,
		File: filepath.Join(t.TempDir(), "app-token"), Client: srv.Client(),
		Now: func() time.Time { return f.now }, Margin: 10 * time.Minute,
	}
	return f
}

var sessionRepos = []string{"alice/proj", "alice/state", "alice/memories"}

func TestEnsureMintsATokenForTheSessionsRepositories(t *testing.T) {
	f := newAppFixture(t)
	if err := f.tok.Ensure(context.Background(), sessionRepos); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(f.tok.File)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ghs_x\n" {
		t.Fatalf("token file = %q, want %q", got, "ghs_x\n")
	}
	fi, err := os.Stat(f.tok.File)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %v, want 0600", fi.Mode().Perm())
	}
	want := map[string]any{
		"repositories": []any{"memories", "proj", "state"},
		"permissions":  map[string]any{"contents": "write"},
	}
	if _, bodies := f.api.minted(); len(bodies) != 1 || !reflect.DeepEqual(bodies[0], want) {
		t.Fatalf("requests = %v, want one with %v", bodies, want)
	}
}

func TestEnsureKeepsATokenUntilTheMargin(t *testing.T) {
	f := newAppFixture(t)
	ctx := context.Background()
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(49 * time.Minute)
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.api.minted(); n != 1 {
		t.Fatalf("minted %d tokens with 11 minutes left, want 1", n)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.api.set(0, f.now.Add(time.Hour))
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(f.tok.File)
	if n, _ := f.api.minted(); n != 2 || string(got) != "ghs_xx\n" {
		t.Fatalf("with 9 minutes left: minted %d, file %q; want 2 and the new token", n, got)
	}
}

func TestEnsureMintsAgainForOtherRepositories(t *testing.T) {
	f := newAppFixture(t)
	ctx := context.Background()
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	if err := f.tok.Ensure(ctx, []string{"alice/other", "alice/state", "alice/memories"}); err != nil {
		t.Fatal(err)
	}
	n, bodies := f.api.minted()
	if n != 2 {
		t.Fatalf("minted %d tokens for two repository sets, want 2", n)
	}
	if got := bodies[1]["repositories"]; !reflect.DeepEqual(got, []any{"memories", "other", "state"}) {
		t.Fatalf("second request names %v, want memories, other, state", got)
	}
	if got, _ := os.ReadFile(f.tok.File); string(got) != "ghs_xx\n" {
		t.Fatalf("token file = %q, want the second token", got)
	}
}

func TestEnsureRefusesRepositoriesOfSeveralOwners(t *testing.T) {
	f := newAppFixture(t)
	err := f.tok.Ensure(context.Background(), []string{"bob/proj", "alice/state", "alice/memories"})
	if err == nil || !strings.Contains(err.Error(), "one owner") {
		t.Fatalf("Ensure = %v, want a refusal naming one owner", err)
	}
	if n, _ := f.api.minted(); n != 0 {
		t.Fatalf("minted %d tokens, want none", n)
	}
}

func TestEnsureFailsAndRemovesTheFileWhenTheAPIRefuses(t *testing.T) {
	f := newAppFixture(t)
	ctx := context.Background()
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(55 * time.Minute)
	f.api.set(http.StatusForbidden, f.now.Add(time.Hour))
	err := f.tok.Ensure(ctx, sessionRepos)
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("Ensure = %v, want an error naming 403", err)
	}
	if _, err := os.Stat(f.tok.File); !os.IsNotExist(err) {
		t.Fatalf("token file still present after a refused renewal: %v", err)
	}
}

func TestEnsureRefusesATokenAlreadyInsideTheMargin(t *testing.T) {
	f := newAppFixture(t)
	ctx := context.Background()
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	f.api.set(0, f.now.Add(5*time.Minute))
	if err := f.tok.Ensure(ctx, []string{"alice/other", "alice/state", "alice/memories"}); err == nil {
		t.Fatal("Ensure accepted a token expiring inside the margin")
	}
	if _, err := os.Stat(f.tok.File); !os.IsNotExist(err) {
		t.Fatalf("token file still present after a refused token: %v", err)
	}
	f.api.set(0, f.now.Add(time.Hour))
	if err := f.tok.Ensure(ctx, sessionRepos); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(f.tok.File)
	if n, _ := f.api.minted(); n != 3 || string(got) != "ghs_xxx\n" {
		t.Fatalf("after the refusal: minted %d, file %q; want 3 and the new token", n, got)
	}
}

func TestLoadAppKeyReadsPKCS1AndPKCS8(t *testing.T) {
	key := newKey(t)
	dir := t.TempDir()
	p8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	for name, block := range map[string]*pem.Block{
		"pkcs1": {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)},
		"pkcs8": {Type: "PRIVATE KEY", Bytes: p8},
	} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadAppKey(file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !got.Equal(key) {
			t.Fatalf("%s: loaded another key", name)
		}
	}
	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAppKey(bad); err == nil {
		t.Fatal("LoadAppKey accepted a file with no PEM block")
	}
}
