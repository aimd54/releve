// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"strings"
	"testing"
)

// A write to a pipe is whole up to 4096 bytes: beyond, two hooks' lines
// could mix.
func TestRefusalLineFitsOnePipeWrite(t *testing.T) {
	for _, unit := range []string{"\x01", "\xff", "\u2028", "a", "\U0010ffff"} {
		line := refusalLine("a push to "+strings.Repeat("o", 100)+"/"+strings.Repeat("r", 100), strings.Repeat(unit, 5000))
		if len(line) > 4096 {
			t.Errorf("%q repeated: line of %d bytes, want at most 4096", unit, len(line))
		}
		if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\" (cut)\n") {
			t.Errorf("%q repeated: line ends with %q, want one line marked as cut", unit, line[len(line)-20:])
		}
	}
}
