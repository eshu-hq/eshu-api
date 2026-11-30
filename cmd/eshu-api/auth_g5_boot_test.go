// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"reflect"
	"strings"
	"testing"
)

// Auth-G5 L1-prep boot (eshu-hq/eshu-api#580): the G5a build step and
// attach point exist but build nothing until the G5a L1 leaf lands, so a
// flag-on boot with every earlier wave's pool set mounts no G5a mux, logs
// no mounted G5 wave, and names only the earlier waves on its info line. The G5b
// half moved to auth_g5b_boot_test.go with the G5b L1 leaf
// (eshu-hq/eshu-api#582).

// TestAuthG5BootStubsMountNothing pins the neutral prep boot: with the G2
// pools and the session_write pool set (no identity_write pool), the boot
// mounts G2 and G4 exactly as before and leaves both G5 muxes nil, with no
// mounted G5 wave on any log line.
func TestAuthG5BootStubsMountNothing(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	_, lib, logs, err := g2Apply(t, core.URL, g2BootEnv(t, nil), g4TestPools(t, true, true, true))
	if err != nil {
		t.Fatalf("applyAuthComputeWith() = %v", err)
	}
	if lib == nil || lib.g2 == nil || lib.g4 == nil {
		t.Fatal("boot did not mount the G2 and G4 libraries")
	}
	// The G5b half landed with the G5b L1 leaf (eshu-hq/eshu-api#582); its
	// boot assertions live in auth_g5b_boot_test.go. This test keeps the
	// G5a half until the G5a L1 leaf lands.
	if lib.g5a != nil || lib.g5b != nil {
		t.Fatalf("boot built a G5 mux (g5a %v, g5b %v), want none: the G5a stub builds nothing and no identity_write pool is set", lib.g5a != nil, lib.g5b != nil)
	}
	if want := []string{"auth-G2", "auth-G4"}; !reflect.DeepEqual(lib.mountedWaves(), want) {
		t.Errorf("mountedWaves() = %v, want %v", lib.mountedWaves(), want)
	}
	// Neither G5 wave may report a mounted mux. Each wave's unmounted WARN
	// and its *_mounted=false key may appear (each is pinned by that
	// wave's own boot test), so this check holds whichever of the G5a
	// (eshu-hq/eshu-api#581) and G5b (eshu-hq/eshu-api#582) L1 leaves
	// lands first.
	for _, key := range []string{`"auth_g5a_mounted":true`, `"auth_g5b_mounted":true`, "auth-G5a routes are mounted", "auth-G5b routes are mounted"} {
		if strings.Contains(logs, key) {
			t.Errorf("boot log carries %q, want no mounted G5 wave: %s", key, logs)
		}
	}
	assertNoG4Secrets(t, "boot log", logs)
}
