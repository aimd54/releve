// Copyright The releve Authors
// SPDX-License-Identifier: Apache-2.0

//go:build testgate

package sessioninit

// gateSchemes, in the build session-init's bats suite runs, also accept
// file: so that bare repositories on disk stand in for the gate.
var gateSchemes = []string{"http", "file"}
