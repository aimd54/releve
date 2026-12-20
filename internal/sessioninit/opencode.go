// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
)

// OpencodeConfig returns opencode's configuration: one provider, the
// model gateway as an OpenAI-compatible endpoint, and its model as the
// default, shown under its id at the gateway. The gateway holds the provider keys; the session holds none.
// The policies deny every other provider, the built-in free ones
// included, so opencode cannot fall back to a model outside the gateway.
func OpencodeConfig(gateway, model string, contextTokens, outputTokens int) ([]byte, error) {
	return marshal(map[string]any{
		"model": "releve/default",
		"policies": []map[string]string{
			{"action": "provider.use", "resource": "*", "effect": "deny"},
			{"action": "provider.use", "resource": "releve", "effect": "allow"},
		},
		"providers": map[string]any{
			"releve": map[string]any{
				"name":     "Model gateway",
				"package":  "@opencode/ai/providers/openai-compatible",
				"settings": map[string]any{"baseURL": gateway},
				"models": map[string]any{
					"default": map[string]any{
						"modelID": model,
						"name":    model,
						"capabilities": map[string]any{
							"tools": true, "input": []string{"text"}, "output": []string{"text"},
						},
						"limit": map[string]any{"context": contextTokens, "output": outputTokens},
					},
				},
			},
		},
	})
}

var passwordRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// NewPassword returns 32 bytes read from r, as hex.
func NewPassword(r io.Reader) (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", fmt.Errorf("sessioninit: read random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ValidPassword reports whether p has NewPassword's form.
func ValidPassword(p string) bool { return passwordRe.MatchString(p) }
