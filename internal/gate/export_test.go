// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

package gate

import "time"

// SetBodySilence replaces how long h waits for more of a request's body.
func (h *Handler) SetBodySilence(d time.Duration) { h.bodySilence = d }
