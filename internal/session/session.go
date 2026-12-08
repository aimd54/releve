// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package session reads a session's identity from the annotations that
// its claim places on the pod, as the downward API writes them to a file.
package session

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Annotation keys a claim sets on its pod.
const (
	KeyRepository = "releve.aimd54.github.io/repository"
	KeyBranch     = "releve.aimd54.github.io/branch"
	KeyName       = "releve.aimd54.github.io/session"
	KeyProject    = "releve.aimd54.github.io/project"
)

// BranchPrefix is the only branch namespace a session works in.
const BranchPrefix = "agent/"

// ErrIncomplete means the pod has not been claimed yet: the annotations
// do not name the session.
var ErrIncomplete = errors.New("session: annotations incomplete")

// Session identifies the work a pod was claimed for.
type Session struct {
	Repository string // owner/name on the forge
	Branch     string // agent/<topic>
	Name       string // the claim's name
	Project    string // gellee project, group/name
}

var (
	segmentRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	nameRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// ParseAnnotations reads a downward API annotations file: one
// key="value" line per annotation, the value quoted as Go quotes it.
func ParseAnnotations(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("session: annotations line %d has no '='", n)
		}
		uv, err := strconv.Unquote(v)
		if err != nil {
			return nil, fmt.Errorf("session: annotations line %d: %w", n, err)
		}
		out[k] = uv
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("session: read annotations: %w", err)
	}
	return out, nil
}

// Load reads the annotations file at path. A missing file, or one that
// does not name the session yet, gives ErrIncomplete.
func Load(path string) (Session, error) {
	f, err := os.Open(path) //nolint:gosec // the path comes from the gate's configuration
	if errors.Is(err, fs.ErrNotExist) {
		return Session{}, ErrIncomplete
	}
	if err != nil {
		return Session{}, fmt.Errorf("session: %w", err)
	}
	defer func() { _ = f.Close() }()
	a, err := ParseAnnotations(f)
	if err != nil {
		return Session{}, err
	}
	return FromAnnotations(a)
}

// FromAnnotations builds a Session and validates every field.
func FromAnnotations(a map[string]string) (Session, error) {
	s := Session{Repository: a[KeyRepository], Branch: a[KeyBranch], Name: a[KeyName], Project: a[KeyProject]}
	if s.Repository == "" || s.Branch == "" || s.Name == "" || s.Project == "" {
		return Session{}, ErrIncomplete
	}
	if !ValidRepository(s.Repository) {
		return Session{}, fmt.Errorf("session: invalid repository %q", s.Repository)
	}
	if !strings.HasPrefix(s.Branch, BranchPrefix) || !validPath(s.Branch) {
		return Session{}, fmt.Errorf("session: invalid branch %q: want %s<topic>", s.Branch, BranchPrefix)
	}
	if !nameRe.MatchString(s.Name) {
		return Session{}, fmt.Errorf("session: invalid session name %q", s.Name)
	}
	if !validPath(s.Project) || strings.Count(s.Project, "/") != 1 {
		return Session{}, fmt.Errorf("session: invalid project %q: want group/name", s.Project)
	}
	return s, nil
}

// ValidRepository reports whether r is owner/name, neither part hidden,
// and the name not ending in .git.
func ValidRepository(r string) bool {
	return strings.Count(r, "/") == 1 && validPath(r) && !strings.HasSuffix(r, ".git")
}

// validPath reports whether p is slash-separated segments of letters,
// digits, '_', '.' and '-', none empty, none starting with '.', none
// ending in .lock.
func validPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if !segmentRe.MatchString(seg) || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".lock") {
			return false
		}
	}
	return true
}
