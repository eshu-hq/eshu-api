// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import "testing"

// TestLocalAuthResolver pins the N3 credential front wiring moved out
// of build: OFF (the default) builds no resolver, so the relay gates
// keep their legacy behavior; ON builds one enabled resolver over the
// shared key with no session store.
func TestLocalAuthResolver(t *testing.T) {
	t.Parallel()

	for _, off := range []string{"", "0", "false", "yes"} {
		if res := localAuthResolver(bootEnv(map[string]string{localAuthEnvVar: off}), "key"); res != nil {
			t.Fatalf("%s=%q: resolver = %v, want none", localAuthEnvVar, off, res)
		}
	}
	for _, on := range []string{"1", "true", " TRUE "} {
		res := localAuthResolver(bootEnv(map[string]string{localAuthEnvVar: on}), "key")
		if res == nil || !res.Enabled {
			t.Fatalf("%s=%q: resolver = %v, want one enabled resolver", localAuthEnvVar, on, res)
		}
	}
}
