// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/aimd54/releve/internal/report"
)

func TestWorkIsCleanOnlyWhenNothingWouldBeLost(t *testing.T) {
	if !(report.Work{Branch: "agent/x", Head: "abc"}).Clean() {
		t.Error("a pushed, clean workspace is not clean")
	}
	for _, w := range []report.Work{
		{Head: "abc", Dirty: 1}, {Head: "abc", Unpushed: 1}, {Head: "abc", Stashes: 1},
		{Head: "abc", Error: "fetch failed"}, {Branch: "agent/x"}, {},
	} {
		if w.Clean() {
			t.Errorf("%+v is clean", w)
		}
	}
}

const pushed = "2026-12-09T10:00:00Z"

func delivered() report.Flush {
	return report.Flush{Configured: true, Gellee: &report.GelleeFlush{
		Project:  "work/app",
		Memories: report.Store{Configured: true, Delivered: true, PushedAt: pushed},
		State:    report.Store{Delivered: true, PushedAt: pushed},
	}}
}

func TestFlushProblems(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*report.Flush)
		want []string
	}{
		"delivered":           {func(*report.Flush) {}, nil},
		"no state repository": {func(f *report.Flush) { *f = report.Flush{} }, nil},
		"no memory store":     {func(f *report.Flush) { f.Gellee.Memories = report.Store{} }, nil},
		"gellee failed": {func(f *report.Flush) {
			f.Gellee, f.Error = nil, `gellee flush: exit status 2: gellee: unknown command "flush"`
		}, []string{`gellee flush: exit status 2: gellee: unknown command "flush"`}},
		"no report": {func(f *report.Flush) { f.Gellee = nil }, []string{"gellee flush printed no report"}},
		"memories unreachable": {func(f *report.Flush) {
			f.Gellee.Memories.Delivered, f.Gellee.Memories.Error = false, "the remote did not answer"
		}, []string{"memory store: the remote did not answer"}},
		"memories unpushed":       {func(f *report.Flush) { f.Gellee.Memories.Delivered, f.Gellee.Memories.Unpushed = false, 2 }, []string{"memory store: 2 commits not pushed"}},
		"state undelivered":       {func(f *report.Flush) { f.Gellee.State.Delivered = false }, []string{"state repository: not delivered"}},
		"state with no push time": {func(f *report.Flush) { f.Gellee.State.PushedAt = "" }, []string{"state repository: no recorded push time"}},
		"both failed":             {func(f *report.Flush) { f.Gellee.Memories.Error, f.Gellee.State.Error = "a", "b" }, []string{"memory store: a", "state repository: b"}},
	} {
		f := delivered()
		tc.edit(&f)
		if got := f.Problems(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: Problems = %q, want %q", name, got, tc.want)
		}
	}
}

func TestFlushSummaryNamesEachPushTime(t *testing.T) {
	f := delivered()
	if got := f.Summary(); got != "memory store pushed at "+pushed+"; state repository pushed at "+pushed {
		t.Errorf("Summary = %q", got)
	}
	f.Gellee.Memories = report.Store{}
	if got := f.Summary(); got != "state repository pushed at "+pushed {
		t.Errorf("Summary = %q", got)
	}
}

func TestFlushReadsGelleesReport(t *testing.T) {
	// gellee flush --json, as gellee v0.4.0 prints it.
	gellee := `{"project":"work/app","memories":{"configured":true,"delivered":true,"pushed_at":"` + pushed +
		`","unpushed":0,"error":""},"state":{"delivered":true,"pushed_at":"` + pushed +
		`","unpushed":0,"committed":"","private":{},"error":""}}`
	var f report.Flush
	if err := json.Unmarshal([]byte(`{"configured":true,"gellee":`+gellee+`}`), &f); err != nil {
		t.Fatal(err)
	}
	if p := f.Problems(); p != nil || f.Gellee.Project != "work/app" {
		t.Errorf("report = %+v, problems %q", f.Gellee, p)
	}
}

func TestFlushWithoutConfiguredIsNoReport(t *testing.T) {
	for _, in := range []string{`{}`, `{"configured":null}`, `{"gellee":null,"error":""}`} {
		var f report.Flush
		if err := json.Unmarshal([]byte(in), &f); err == nil {
			t.Errorf("%s decodes to %+v", in, f)
		}
	}
	for _, f := range []report.Flush{{}, delivered()} {
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		var back report.Flush
		if err := json.Unmarshal(data, &back); err != nil || back.Configured != f.Configured {
			t.Errorf("%s decodes to %+v, %v", data, back, err)
		}
	}
}
