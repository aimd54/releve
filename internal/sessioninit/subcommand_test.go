// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package sessioninit

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aimd54/releve/internal/report"
)

func TestSubcommandCheckPrintsAReportBeforeTheClaim(t *testing.T) {
	c := Config{Home: t.TempDir()}
	c.AnnotationsFile = filepath.Join(c.Home, "missing")
	var out, errw bytes.Buffer
	if code := Subcommand(context.Background(), c, []string{"check"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, errw.String())
	}
	var w report.Work
	if err := json.Unmarshal(out.Bytes(), &w); err != nil {
		t.Fatalf("stdout %q: %v", out.String(), err)
	}
	if !strings.Contains(w.Error, "annotations incomplete") || w.Clean() {
		t.Errorf("work = %+v", w)
	}
}

func TestSubcommandRefusesAnUnknownCommand(t *testing.T) {
	var out, errw bytes.Buffer
	for _, args := range [][]string{{"nope"}, {"check", "extra"}, {}} {
		out.Reset()
		if code := Subcommand(context.Background(), Config{}, args, &out, &errw); code != 2 || out.Len() != 0 {
			t.Errorf("%v: exit %d, stdout %q", args, code, out.String())
		}
	}
}

func TestSubcommandPasswordPrintsTheReport(t *testing.T) {
	c := Config{Home: t.TempDir(), OpencodePort: 4096}
	var out, errw bytes.Buffer
	if code := Subcommand(context.Background(), c, []string{"password"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d", code)
	}
	var p report.Password
	if err := json.Unmarshal(out.Bytes(), &p); err != nil || p.Error == "" {
		t.Errorf("password report %+v, %v", p, err)
	}
}
