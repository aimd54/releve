// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

// Command releve starts, lists, reaches and stops coding-agent
// sessions in Kubernetes, through kubectl and the user's kubectl configuration.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/aimd54/releve/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv)
	stop()
	os.Exit(code)
}
