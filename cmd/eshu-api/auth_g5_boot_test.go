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
// no G5a key, and names only the earlier waves on its info line. The G5b
// half moved to auth_g5b_boot_test.go with the G5b L1 leaf
// (eshu-hq/eshu-api#582).

// TestAuthG5BootStubsMountNothing pins the neutral prep boot: with the G2
// pools and the session_write pool set (no identity_write pool), the boot
// mounts G2 and G4 exactly as before and leaves both G5 muxes nil, with no
// G5a key on any log line.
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
	for _, key := range []string{"auth_g5a", "G5a", "auth-G5a"} {
		if strings.Contains(logs, key) {
			t.Errorf("boot log carries %q, want no G5 output: %s", key, logs)
		}
	}
	assertNoG4Secrets(t, "boot log", logs)
}
