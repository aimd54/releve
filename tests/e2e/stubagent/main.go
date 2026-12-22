// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command stubagent stands in for opencode in the end to end test: it
// commits one file in the workspace once, then serves a page behind
// opencode's basic auth on the address it is given, or, started as
// opencode's terminal interface, answers each line typed in the terminal.
package main

import (
	"bufio"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

const stubFile = "e2e-stub.txt"

// The interfaces session-init starts opencode with.
const (
	modeServe    = "serve"
	modeTerminal = "terminal"
)

// mode is the interface args start, or empty for any other command line.
func mode(args []string) string {
	switch {
	case len(args) > 0 && args[0] == "serve":
		return modeServe
	case slices.Equal(args, []string{"--standalone", "--continue"}):
		return modeTerminal
	}
	return ""
}

func main() {
	m := mode(os.Args[1:])
	if m == "" {
		fmt.Fprintln(os.Stderr, "stubagent: usage: opencode serve --hostname H --port P | opencode --standalone --continue")
		os.Exit(2)
	}
	dir, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	if err := commitOnce(dir); err != nil {
		log.Fatal(err)
	}
	if m == modeTerminal {
		if err := terminal(os.Stdin, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}
	fl := flag.NewFlagSet("serve", flag.ExitOnError)
	host := fl.String("hostname", "127.0.0.1", "address to listen on")
	port := fl.Int("port", 4096, "port to listen on")
	_ = fl.Parse(os.Args[2:])
	srv := &http.Server{
		Addr:              net.JoinHostPort(*host, strconv.Itoa(*port)),
		Handler:           handler(os.Getenv("OPENCODE_PASSWORD")),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

// terminal greets on w, then repeats each line of r until r ends.
func terminal(r io.Reader, w io.Writer) error {
	fmt.Fprintln(w, "releve e2e stub terminal")
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fmt.Fprintf(w, "stub heard: %s\n", sc.Text())
	}
	return sc.Err()
}

// commitOnce writes and commits stubFile in dir unless it exists.
func commitOnce(dir string) error {
	path := filepath.Join(dir, stubFile)
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.WriteFile(path, []byte("stub\n"), 0o600); err != nil {
		return err
	}
	for _, args := range [][]string{{"add", stubFile}, {"commit", "-q", "-m", "test: e2e stub commit"}} {
		cmd := exec.Command("git", args...) //nolint:gosec // an argument vector built here, no shell
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	return nil
}

// handler answers user opencode with secret, as opencode serve does.
func handler(secret string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || secret == "" || user != "opencode" ||
			subtle.ConstantTimeCompare([]byte(pass), []byte(secret)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="opencode"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fmt.Fprintln(w, "releve e2e stub")
	})
}
