// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command releve-gate is the push gate. Started as pre-receive, through
// the link in its hooks directory, it is the hook; started as
// releve-credential, git's credential helper; otherwise it serves git on the loopback address GATE_LISTEN names.
package main

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/aimd54/releve/internal/gate"
)

func main() {
	switch filepath.Base(os.Args[0]) {
	case gate.HookName:
		os.Exit(gate.HookMain(os.Stdin, os.Stderr))
	case gate.CredentialName:
		os.Exit(gate.CredentialMain(os.Args[1:], os.Stdout, os.Stderr))
	}
	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg, err := gate.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	if err := gate.PrepareHooks(cfg.HooksDir, self); err != nil {
		log.Fatal(err)
	}
	var tokens *gate.AppTokens
	if cfg.AppMode() {
		key, err := gate.LoadAppKey(cfg.AppKeyFile)
		if err != nil {
			log.Fatal(err)
		}
		tokens = &gate.AppTokens{
			APIURL: cfg.APIURL, AppID: cfg.AppID, InstallationID: cfg.InstallationID, Key: key,
			File: cfg.AppTokenFile(), Client: &http.Client{Timeout: 30 * time.Second},
			Now: time.Now, Margin: 10 * time.Minute,
		}
	}
	h, err := gate.NewHandler(cfg, tokens)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: cfg.Listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("releve-gate listening on %s", cfg.Listen)
	log.Fatal(srv.ListenAndServe())
}
