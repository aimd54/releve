// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/aimd54/releve/internal/report"
	"github.com/aimd54/releve/internal/session"
)

const subcommandUsage = "usage: session-init [check|flush|logout|password|link]"

// Subcommand runs one of the commands releve's command-line tool execs
// in the session container. Each prints one JSON report on stdout and
// exits 0 once it is printed, whatever the report says: a non-zero
// exit means the report is missing, never that the work is unsafe.
func Subcommand(ctx context.Context, c Config, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, subcommandUsage)
		return 2
	}
	var v any
	switch args[0] {
	case "check":
		s, err := session.Load(c.AnnotationsFile)
		if err != nil {
			v = report.Work{Error: err.Error()}
		} else {
			v = CheckWork(ctx, c.Workspace(s))
		}
	case "flush":
		v = Flush(ctx, c)
	case "logout":
		v = Logout(ctx, c)
	case "password":
		v = ReadPassword(ctx, c)
	case "link":
		v = Link(ctx)
	default:
		fmt.Fprintf(stderr, "session-init: unknown command %q\n%s\n", args[0], subcommandUsage)
		return 2
	}
	if err := json.NewEncoder(stdout).Encode(v); err != nil {
		fmt.Fprintf(stderr, "session-init: %v\n", err)
		return 1
	}
	return 0
}
