// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"sort"
	"text/tabwriter"
	"time"

	"github.com/aimd54/releve/internal/claim"
	"github.com/aimd54/releve/internal/report"
)

// List prints every session, oldest first. With check it execs into
// each running session to say whether its work is pushed.
func (a App) List(ctx context.Context, check bool) error {
	cls, err := a.Claims.List(ctx)
	if err != nil {
		return err
	}
	pods, err := a.Claims.Pods(ctx)
	if err != nil {
		return err
	}
	running := map[string]claim.Pod{}
	for _, p := range pods {
		if p.Running && !p.Deleting {
			running[p.ClaimUID] = p
		}
	}
	sort.SliceStable(cls, func(i, j int) bool { return cls[i].Created.Before(cls[j].Created) })
	tw := tabwriter.NewWriter(a.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tPROFILE\tREPOSITORY\tBRANCH\tAGE\tSTATE\tWORK")
	for _, c := range cls {
		pod, ok := running[c.UID]
		state := "starting"
		switch {
		case c.Deleting:
			state = "stopping"
		case c.Ready && ok:
			state = "running"
		case c.Paused():
			state = "paused"
		case c.Reason != "":
			state = c.Reason
		}
		work := "-"
		if check && ok && !c.Deleting {
			cctx, cancel := context.WithTimeout(ctx, checkTimeout)
			var w report.Work
			err := a.execReport(cctx, pod.Name, &w, "check")
			cancel()
			work = describeWork(w, err)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			c.Name, c.Profile, c.Repository, c.Branch, age(a.Now().Sub(c.Created)), state, work)
	}
	if err := tw.Flush(); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	return nil
}

// age is d in minutes under an hour, hours under two days, else days.
func age(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}
