// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"reflect"
	"strings"
	"testing"
)

// Auth-G5 L1-prep boot (eshu-hq/eshu-api#580): the G5a and G5b build steps
// and attach points exist but build nothing until their L1 leaves land, so
// a flag-on boot with every earlier wave's pool set mounts no G5 mux, logs
// no G5 key, and names only the earlier waves on its info line.

// TestAuthG5BootStubsMountNothing pins the neutral prep boot: with the G2
// pools and the session_write pool set, the boot mounts G2 and G4 exactly
// as before and leaves both G5 muxes nil, with no G5 key on any log line.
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
	if lib.g5a != nil || lib.g5b != nil {
		t.Fatalf("boot built a G5 mux (g5a %v, g5b %v), want none before the G5 L1 leaves", lib.g5a != nil, lib.g5b != nil)
	}
	if want := []string{"auth-G2", "auth-G4"}; !reflect.DeepEqual(lib.mountedWaves(), want) {
		t.Errorf("mountedWaves() = %v, want %v", lib.mountedWaves(), want)
	}
	for _, key := range []string{"auth_g5", "G5a", "G5b", "auth-G5"} {
		if strings.Contains(logs, key) {
			t.Errorf("boot log carries %q, want no G5 output: %s", key, logs)
		}
	}
	assertNoG4Secrets(t, "boot log", logs)
}
