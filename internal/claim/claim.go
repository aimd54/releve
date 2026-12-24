// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package claim builds and reads releve's SandboxClaims and the pods
// Agent Sandbox gives them.
package claim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/aimd54/releve/internal/session"
)

// Names of the API objects, labels and annotations releve uses.
const (
	APIVersion          = "extensions.agents.x-k8s.io/v1beta1"
	Resource            = "sandboxclaims.extensions.agents.x-k8s.io"
	LabelKey            = "releve.aimd54.github.io/key"
	LabelProfile        = "releve.aimd54.github.io/profile"
	LabelClaimUID       = "agents.x-k8s.io/claim-uid"
	AnnotationAgent     = "releve.aimd54.github.io/agent"
	AnnotationInterface = "releve.aimd54.github.io/interface"
	Container           = "session"
	SandboxResource     = "sandboxes.agents.x-k8s.io"
	ModeRunning         = "Running"
	ModeSuspended       = "Suspended"
)

var (
	profileRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,48}[a-z0-9])?$`)
	nonAlnum  = regexp.MustCompile(`[^a-z0-9]+`)
)

// Key identifies a repository and branch in a label value: two claims
// with one key would push the same branch.
func Key(repository, branch string) string {
	sum := sha256.Sum256([]byte(repository + "\n" + branch))
	return hex.EncodeToString(sum[:20])
}

// Name is the claim's name and the session's: the repository's name and
// the branch's topic, then 8 hex digits of the key. It is the same for
// one repository and branch, so the API server refuses a second claim
// while the first exists.
func Name(repository, branch string) string {
	_, repo, _ := strings.Cut(repository, "/")
	topic := strings.TrimPrefix(branch, session.BranchPrefix)
	base := strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(repo+"-"+topic), "-"), "-")
	if len(base) > 54 {
		base = strings.TrimRight(base[:54], "-")
	}
	if base == "" {
		base = "session"
	}
	return base + "-" + Key(repository, branch)[:8]
}

// Request is what start asks for.
type Request struct {
	Repository string // owner/name on the forge
	Branch     string // agent/<topic>
	Project    string // gellee project, group/name
	Profile    string // the profile, which names the warm pool
}

// Annotations are the session's, on the claim and on its pod, where
// session-init and the push gate read them.
func (r Request) Annotations() map[string]string {
	return map[string]string{
		session.KeyRepository: r.Repository,
		session.KeyBranch:     r.Branch,
		session.KeyName:       Name(r.Repository, r.Branch),
		session.KeyProject:    r.Project,
	}
}

// Validate refuses a request that session-init would refuse, and a
// profile that is not a name the chart renders.
func (r Request) Validate() error {
	if !profileRe.MatchString(r.Profile) {
		return fmt.Errorf("claim: invalid profile %q", r.Profile)
	}
	if _, err := session.FromAnnotations(r.Annotations()); err != nil {
		if errors.Is(err, session.ErrIncomplete) {
			return errors.New("claim: the repository, the branch and the project are required")
		}
		return fmt.Errorf("claim: %w", err)
	}
	return nil
}

// Manifest is the SandboxClaim for r, as JSON. It sets no env and no
// volumeClaimTemplates, either of which forces a cold start.
func Manifest(r Request) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	a := r.Annotations()
	obj := map[string]any{
		"apiVersion": APIVersion,
		"kind":       "SandboxClaim",
		"metadata": map[string]any{
			"name":        a[session.KeyName],
			"labels":      map[string]string{LabelKey: Key(r.Repository, r.Branch), LabelProfile: r.Profile},
			"annotations": a,
		},
		"spec": map[string]any{
			"warmPoolRef":           map[string]string{"name": r.Profile},
			"additionalPodMetadata": map[string]any{"annotations": a},
		},
	}
	data, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	return data, nil
}
