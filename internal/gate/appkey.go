// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"
)

// LoadAppKey reads a GitHub App's RSA private key, PEM in PKCS#1 or
// PKCS#8.
func LoadAppKey(file string) (*rsa.PrivateKey, error) {
	b, err := os.ReadFile(file) //nolint:gosec // the path comes from the gate's configuration
	if err != nil {
		return nil, fmt.Errorf("gate: read app key: %w", err)
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("gate: the app key file holds no PEM block")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("gate: parse app key: %w", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("gate: the app key is not an RSA key")
	}
	return rk, nil
}

// signJWT returns the RS256 token that authenticates as app appID: issued
// a minute in the past against clock drift, valid nine minutes, under
// GitHub's ten.
func signJWT(key *rsa.PrivateKey, appID string, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	head, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": appID,
	})
	if err != nil {
		return "", err
	}
	signed := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("gate: sign app jwt: %w", err)
	}
	return signed + "." + enc.EncodeToString(sig), nil
}
