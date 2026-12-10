// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// AppTokenUser is the user name git sends with an installation token.
const AppTokenUser = "x-access-token"

// AppTokens mints GitHub App installation tokens limited to a session's
// repositories, with write access to their contents, and keeps the
// current one in File, which the hook and the mirrors read.
type AppTokens struct {
	APIURL         string
	AppID          string
	InstallationID string
	Key            *rsa.PrivateKey
	File           string
	Client         *http.Client
	Now            func() time.Time
	Margin         time.Duration // renew when less than this remains

	mu      sync.Mutex
	names   []string
	expires time.Time
}

// Ensure leaves in File a token for repos, all owner/name under one
// owner, with more than Margin left; it mints one when there is none,
// when repos changed or when the current one is inside the margin. A
// failed mint removes File, so no stale token is sent.
func (a *AppTokens) Ensure(ctx context.Context, repos []string) error {
	names, err := repoNames(repos)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.Now()
	if slices.Equal(names, a.names) && now.Add(a.Margin).Before(a.expires) {
		return nil
	}
	tok, exp, err := a.mint(ctx, names, now)
	if err != nil {
		a.names, a.expires = nil, time.Time{}
		_ = os.Remove(a.File)
		return err
	}
	if !now.Add(a.Margin).Before(exp) {
		a.names, a.expires = nil, time.Time{}
		_ = os.Remove(a.File)
		return fmt.Errorf("gate: the minted token expires at %s, inside the renewal margin", exp.Format(time.RFC3339))
	}
	if err := writeSecret(a.File, tok+"\n"); err != nil {
		return err
	}
	a.names, a.expires = names, exp
	return nil
}

// repoNames returns the sorted, distinct names of repos, refusing
// repositories of more than one owner: a token covers one installation.
func repoNames(repos []string) ([]string, error) {
	var owner string
	var names []string
	for _, r := range repos {
		o, n, ok := strings.Cut(r, "/")
		if !ok || o == "" || n == "" {
			return nil, fmt.Errorf("gate: %q is not owner/name", r)
		}
		if owner == "" {
			owner = o
		} else if o != owner {
			return nil, fmt.Errorf("gate: an app token covers one owner's repositories, got %s and %s", owner, o)
		}
		names = append(names, n)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func (a *AppTokens) mint(ctx context.Context, names []string, now time.Time) (string, time.Time, error) {
	jwt, err := signJWT(a.Key, a.AppID, now)
	if err != nil {
		return "", time.Time{}, err
	}
	body, err := json.Marshal(map[string]any{
		"repositories": names,
		"permissions":  map[string]string{"contents": "write"},
	})
	if err != nil {
		return "", time.Time{}, err
	}
	url := strings.TrimSuffix(a.APIURL, "/") + "/app/installations/" + a.InstallationID + "/access_tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("gate: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := a.Client.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("gate: mint app token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", time.Time{}, fmt.Errorf("gate: mint app token: %s: %s", resp.Status, bytes.TrimSpace(msg))
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil {
		return "", time.Time{}, fmt.Errorf("gate: mint app token: %w", err)
	}
	if out.Token == "" {
		return "", time.Time{}, errors.New("gate: mint app token: the answer holds no token")
	}
	return out.Token, out.ExpiresAt, nil
}

// writeSecret replaces file with content, mode 0600, through a rename,
// so a reader sees the old token or the new one, never a partial one.
func writeSecret(file, content string) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".token-")
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("gate: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	return nil
}
