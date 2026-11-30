// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"net/http"
	"strings"
	"testing"
)

// Auth-G6/G7 L1-prep boot (eshu-hq/eshu-api#593): the six class build
// steps and attach points exist but build nothing until their L1 leaves
// land, so a flag-on boot with the earlier waves' pools set and no G6 or G7
// pool mounts no G6 or G7 mux and logs no mounted G6 or G7 wave. The
// assertions hold whichever L1 leaves land first: each leaf builds only
// when its own pool is configured, and none is configured here.

// TestAuthG6G7BootStubsMountNothing pins the neutral prep boot: with the G2
// pools and the session_write pool set, the boot mounts G2 and G4 as before
// and leaves all six G6 and G7 muxes nil.
func TestAuthG6G7BootStubsMountNothing(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	_, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g4TestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g4 == nil {
		t.Fatal("boot did not mount the G2 and G4 libraries")
	}
	for name, mux := range map[string]http.Handler{
		"g6a": lib.g6a, "g6b": lib.g6b, "g6c": lib.g6c, "g6d": lib.g6d, "g7a": lib.g7a, "g7b": lib.g7b,
	} {
		if mux != nil {
			t.Errorf("boot built the %s mux, want none: no %s pool is set", name, name)
		}
	}
	for _, wave := range lib.mountedWaves() {
		if strings.HasPrefix(wave, "auth-G6") || strings.HasPrefix(wave, "auth-G7") {
			t.Errorf("mountedWaves() = %v names %s, want no G6 or G7 wave", lib.mountedWaves(), wave)
		}
	}
	for _, class := range []string{"g6a", "g6b", "g6c", "g6d", "g7a", "g7b"} {
		upper := "auth-" + strings.ToUpper(class[:2]) + class[2:]
		for _, key := range []string{`"auth_` + class + `_mounted":true`, upper + " routes are mounted", upper + ","} {
			if strings.Contains(logs, key) {
				t.Errorf("boot log carries %q, want no mounted %s wave: %s", key, class, logs)
			}
		}
	}
	assertNoG4Secrets(t, "boot log", logs)
}
