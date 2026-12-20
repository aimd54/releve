// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// maxReason keeps a refusal's line, where a byte takes up to four once
// quoted, within the 4096 bytes a pipe takes in one piece.
const maxReason = 800

// refusalLine is the log line of a refusal. The session controls parts of
// reason, so it is quoted: it cannot break the line or reach a terminal.
func refusalLine(what, reason string) string {
	cut := ""
	if len(reason) > maxReason {
		reason, cut = reason[:maxReason], " (cut)"
	}
	return fmt.Sprintf("gate: refused %s: %q%s\n", what, reason, cut)
}

// refusalsPipe is the named pipe that carries refusals from the hook to
// the server: git relays the hook's own stderr to the client.
func (c Config) refusalsPipe() string { return filepath.Join(c.HooksDir, "refusals") }

// logRefusals creates the pipe and logs every line written to it.
func logRefusals(c Config) error {
	name := c.refusalsPipe()
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("gate: %w", err)
	}
	if err := syscall.Mkfifo(name, 0o600); err != nil {
		return fmt.Errorf("gate: create %s: %w", name, err)
	}
	// Open for writing too, the pipe never reports an end of file between
	// two hooks.
	f, err := os.OpenFile(name, os.O_RDWR, 0) //nolint:gosec // the path comes from the gate's configuration
	if err != nil {
		return fmt.Errorf("gate: %w", err)
	}
	go func() {
		defer func() { _ = f.Close() }()
		r := bufio.NewReader(f)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				log.Printf("gate: refusals are no longer logged: %v", err)
				return
			}
			log.Print(line)
		}
	}()
	return nil
}

// reportRefusal sends a refusal to the server's log. It fails at once
// when no server listens, and after five seconds when one does not read.
func reportRefusal(c Config, what, reason string) error {
	f, err := os.OpenFile(c.refusalsPipe(), os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	_, err = f.WriteString(refusalLine(what, reason))
	return err
}
