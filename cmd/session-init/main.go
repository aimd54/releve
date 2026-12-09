// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command session-init is the session container's entrypoint: it waits
// for the claim's annotations, prepares the workspace through the push
// gate, sets up gellee and the agent, and runs the agent in tmux. With
// arguments it runs one of the subcommands releve's command-line tool
// execs in the container, each printing a JSON report.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/aimd54/releve/internal/sessioninit"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	log.SetPrefix("session-init: ")
	cfg, err := sessioninit.ConfigFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 {
		os.Exit(sessioninit.Subcommand(context.Background(), cfg, os.Args[1:], os.Stdout, os.Stderr))
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	err = sessioninit.Run(ctx, cfg, log.Printf)
	stop()
	if err != nil {
		log.Fatal(err)
	}
}
