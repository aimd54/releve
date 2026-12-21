// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Package report holds the JSON reports that session-init's
// subcommands print in the session container, and the checks releve's
// command-line tool makes on them.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Work is what a workspace holds that its remote does not.
type Work struct {
	Branch   string `json:"branch"`   // the checked-out branch; empty when HEAD is detached
	Head     string `json:"head"`     // HEAD's commit
	Dirty    int    `json:"dirty"`    // changed and untracked paths, ignored ones left out
	Unpushed int    `json:"unpushed"` // commits of HEAD and local branches that no origin branch holds
	Stashes  int    `json:"stashes"`
	Error    string `json:"error,omitempty"` // the check failed: the counts are not to be trusted
}

// Clean reports whether deleting the workspace loses nothing. A report
// without HEAD's commit was not checked, so it is not clean.
func (w Work) Clean() bool {
	return w.Error == "" && w.Head != "" && w.Dirty == 0 && w.Unpushed == 0 && w.Stashes == 0
}

// Flush is session-init flush's report.
type Flush struct {
	Configured bool         `json:"configured"` // false when the session has no state repository
	Gellee     *GelleeFlush `json:"gellee,omitempty"`
	Error      string       `json:"error,omitempty"` // gellee did not run or printed no report
}

// UnmarshalJSON decodes a report that states configured; one without it
// is not session-init flush's report.
func (f *Flush) UnmarshalJSON(data []byte) error {
	type flush Flush
	var v struct {
		flush
		Configured *bool `json:"configured"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v.Configured == nil {
		return errors.New("the report does not say whether a state repository is configured")
	}
	*f = Flush(v.flush)
	f.Configured = *v.Configured
	return nil
}

// GelleeFlush is the part of gellee flush --json that stop reads.
type GelleeFlush struct {
	Project  string `json:"project"`
	Memories Store  `json:"memories"`
	State    Store  `json:"state"`
}

// Store is one store in gellee's report. Configured is reported for the
// memory store only: the state repository always is.
type Store struct {
	Configured bool   `json:"configured"`
	Delivered  bool   `json:"delivered"`
	PushedAt   string `json:"pushed_at"` // the last push the remote accepted, RFC 3339
	Unpushed   int    `json:"unpushed"`
	Error      string `json:"error"`
}

// Problems lists why f does not show every configured store holding the
// session's memories and private files: an error, commits not pushed,
// or no recorded push. None means the volume may go.
func (f Flush) Problems() []string {
	if f.Error != "" {
		return []string{f.Error}
	}
	if !f.Configured {
		return nil
	}
	if f.Gellee == nil {
		return []string{"gellee flush printed no report"}
	}
	var out []string
	if f.Gellee.Memories.Configured {
		out = append(out, f.Gellee.Memories.problems("memory store")...)
	}
	return append(out, f.Gellee.State.problems("state repository")...)
}

func (s Store) problems(name string) []string {
	switch {
	case s.Error != "":
		return []string{name + ": " + s.Error}
	case s.Unpushed > 0:
		return []string{fmt.Sprintf("%s: %d commits not pushed", name, s.Unpushed)}
	case !s.Delivered:
		return []string{name + ": not delivered"}
	}
	if _, err := time.Parse(time.RFC3339, s.PushedAt); err != nil {
		return []string{name + ": no recorded push time"}
	}
	return nil
}

// Summary names each store's last push, for a delivered report.
func (f Flush) Summary() string {
	if f.Gellee == nil {
		return ""
	}
	var parts []string
	if f.Gellee.Memories.Configured {
		parts = append(parts, "memory store pushed at "+f.Gellee.Memories.PushedAt)
	}
	parts = append(parts, "state repository pushed at "+f.Gellee.State.PushedAt)
	return strings.Join(parts, "; ")
}

// Logout is session-init logout's report.
type Logout struct {
	LoggedOut          bool   `json:"logged_out"` // claude auth logout exited 0
	LogoutError        string `json:"logout_error,omitempty"`
	CredentialsRemoved bool   `json:"credentials_removed"` // the file is absent, checked after removing it
	Error              string `json:"error,omitempty"`
}

// Password is session-init password's report: how to reach opencode serve.
type Password struct {
	User      string `json:"user"`
	Secret    string `json:"password"`
	Port      int    `json:"port"`                // opencode serve's port in the pod
	Workspace string `json:"workspace,omitempty"` // the session's checkout in the pod
	Starting  bool   `json:"starting,omitempty"`  // opencode serve does not answer yet; Error may say why
	Error     string `json:"error,omitempty"`
}

// Link is session-init link's report: Remote Control's link, when the
// agent's terminal shows one.
type Link struct {
	URL   string `json:"url"`
	Error string `json:"error,omitempty"`
}
