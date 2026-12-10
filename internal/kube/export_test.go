// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package kube

import "time"

// SetStopGrace sets how long Stop waits before killing kubectl, and
// returns the function that restores it.
func SetStopGrace(d time.Duration) func() {
	old := stopGrace
	stopGrace = d
	return func() { stopGrace = old }
}
