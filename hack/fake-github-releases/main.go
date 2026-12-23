// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command fake-github-releases serves the part of the GitHub releases API
// that goreleaser and ci/scripts/refuse-published call, for their tests in
// hack. It starts with one draft release for -tag, named after the tag,
// holding two assets, listed by name in asset_names. As on GitHub, the
// by-tag endpoint finds only published releases and the list endpoint
// includes drafts. -repo-status and -release-status make the repository and
// by-tag endpoints fail. GET /state returns every release as JSON.
package main

import (
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type release struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	TagName string   `json:"tag_name"`
	Draft   bool     `json:"draft"`
	Assets  []string `json:"asset_names"`
}

type server struct {
	mu       sync.Mutex
	releases map[int64]*release
	nextID   int64
	// HTTP statuses to answer with in place of the real answer; 0 for none.
	repoStatus, releaseStatus int
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "listen address")
	tag := flag.String("tag", "", "tag of the draft release present at start")
	repoStatus := flag.Int("repo-status", 0, "HTTP status the repository endpoint fails with")
	releaseStatus := flag.Int("release-status", 0, "HTTP status the by-tag endpoint fails with")
	flag.Parse()
	s := &server{
		releases: map[int64]*release{
			7: {ID: 7, Name: *tag, TagName: *tag, Draft: true, Assets: []string{"checksums.txt", "images.yaml"}},
		},
		nextID:        100,
		repoStatus:    *repoStatus,
		releaseStatus: *releaseStatus,
	}
	srv := &http.Server{Addr: *addr, Handler: s, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func (s *server) sorted() []*release {
	out := make([]*release, 0, len(s.releases))
	for _, r := range s.releases {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ServeHTTP routes on the path with go-github's enterprise prefixes
// /api/v3 and /api/uploads removed.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := r.URL.Path
	upload := strings.HasPrefix(p, "/api/uploads/")
	p = strings.TrimPrefix(strings.TrimPrefix(p, "/api/v3"), "/api/uploads")
	parts := strings.Split(strings.Trim(p, "/"), "/")

	switch {
	case p == "/state":
		reply(w, http.StatusOK, s.sorted())
	case p == "/rate_limit":
		reply(w, http.StatusOK, map[string]any{"resources": map[string]any{"core": map[string]any{"limit": 5000, "remaining": 5000}}})
	case len(parts) == 3 && parts[0] == "repos" && s.repoStatus != 0:
		reply(w, s.repoStatus, nil)
	case len(parts) == 6 && parts[4] == "tags" && s.releaseStatus != 0:
		reply(w, s.releaseStatus, nil)
	case len(parts) == 3 && parts[0] == "repos":
		reply(w, http.StatusOK, map[string]any{"full_name": parts[1] + "/" + parts[2], "default_branch": "main"})
	case len(parts) == 4 && parts[3] == "releases" && r.Method == http.MethodGet:
		reply(w, http.StatusOK, s.sorted())
	case len(parts) == 4 && parts[3] == "releases" && r.Method == http.MethodPost:
		var req release
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			reply(w, http.StatusBadRequest, nil)
			return
		}
		rel := &release{ID: s.nextID, Name: req.Name, TagName: req.TagName, Draft: req.Draft, Assets: []string{}}
		s.nextID++
		s.releases[rel.ID] = rel
		reply(w, http.StatusCreated, rel)
	case len(parts) == 6 && parts[4] == "tags":
		for _, rel := range s.sorted() {
			if rel.TagName == parts[5] && !rel.Draft {
				reply(w, http.StatusOK, rel)
				return
			}
		}
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	case len(parts) == 5 && parts[3] == "releases":
		s.one(w, r, parts[4])
	case len(parts) == 6 && parts[5] == "assets" && upload:
		id, _ := strconv.ParseInt(parts[4], 10, 64)
		rel, ok := s.releases[id]
		if !ok {
			reply(w, http.StatusNotFound, nil)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		name := r.URL.Query().Get("name")
		for _, a := range rel.Assets {
			if a == name {
				reply(w, http.StatusUnprocessableEntity, map[string]string{"message": "Validation Failed"})
				return
			}
		}
		rel.Assets = append(rel.Assets, name)
		reply(w, http.StatusCreated, map[string]any{"id": len(rel.Assets), "name": name})
	default:
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
	}
}

// one serves GET, PATCH and DELETE on a release by id.
func (s *server) one(w http.ResponseWriter, r *http.Request, idText string) {
	id, err := strconv.ParseInt(idText, 10, 64)
	rel, ok := s.releases[id]
	if err != nil || !ok {
		reply(w, http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	switch r.Method {
	case http.MethodDelete:
		delete(s.releases, id)
		reply(w, http.StatusNoContent, nil)
	case http.MethodPatch:
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			reply(w, http.StatusBadRequest, nil)
			return
		}
		if d, ok := req["draft"].(bool); ok {
			rel.Draft = d
		}
		if n, ok := req["name"].(string); ok {
			rel.Name = n
		}
		reply(w, http.StatusOK, rel)
	default:
		reply(w, http.StatusOK, rel)
	}
}
