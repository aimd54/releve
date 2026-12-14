// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !testgate

package sessioninit

// gateSchemes are the schemes RELEVE_GATE_URL may use: the gate's HTTP
// service only.
var gateSchemes = []string{"http"}
