// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// noopWirer is a registered wirer that serves nothing.
func noopWirer(adminMutationBootDeps) (http.Handler, []string, error) {
	return http.NotFoundHandler(), nil, nil
}

// TestAdminMutationPrepareGetsExactlyTheWirableOps pins pass one: Prepare
// runs once, before any wirer, with exactly the ops that are on, have a
// wirer, and have an auth context.
func TestAdminMutationPrepareGetsExactlyTheWirableOps(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{
		api.AdminMutationComputeEnvVar(api.AdminMutationReplay): "true",
		api.AdminMutationComputeEnvVar(api.AdminMutationSkip):   "1",
		api.AdminMutationComputeEnvVar(api.AdminMutationReopen): "",
	}}
	var calls [][]api.AdminMutationOp
	var events []string
	wirer := func(op api.AdminMutationOp) adminMutationWirer {
		return func(adminMutationBootDeps) (http.Handler, []string, error) {
			events = append(events, "wire "+string(op))
			return http.NotFoundHandler(), nil, nil
		}
	}
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: wirer(api.AdminMutationReplay),
		api.AdminMutationReopen: wirer(api.AdminMutationReopen),
		// skip is on but has no wirer: it is not prepared.
	}
	deps := adminMutationBootDeps{AuthContext: bootInject, Prepare: func(ops []api.AdminMutationOp) error {
		calls = append(calls, ops)
		events = append(events, "prepare")
		return nil
	}}
	srv := api.NewServer("http://core.invalid", "key")
	if err := applyAdminMutationLanes(srv, env.get, wirers, deps, nil); err != nil {
		t.Fatalf("boot error = %v", err)
	}
	if len(calls) != 1 || !slices.Equal(calls[0], []api.AdminMutationOp{api.AdminMutationReplay}) {
		t.Fatalf("Prepare calls = %v, want one call with [replay]", calls)
	}
	if !slices.Equal(events, []string{"prepare", "wire replay"}) {
		t.Fatalf("events = %v, want Prepare before the wirer", events)
	}
	for _, op := range api.AdminMutationOps() {
		n := 0
		for _, k := range env.read {
			if k == api.AdminMutationComputeEnvVar(op) {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("flag of %s read %d times, want once", op, n)
		}
	}
}

// TestAdminMutationPrepareNotCalledWhenNothingWires pins that Prepare,
// which opens pools, never runs for a boot that wires no lane.
func TestAdminMutationPrepareNotCalledWhenNothingWires(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		env    map[string]string
		wirers map[api.AdminMutationOp]adminMutationWirer
		deps   adminMutationBootDeps
	}{
		"every flag off": {nil, map[api.AdminMutationOp]adminMutationWirer{api.AdminMutationReplay: noopWirer}, adminMutationBootDeps{AuthContext: bootInject}},
		"on without wirer": {
			map[string]string{api.AdminMutationComputeEnvVar(api.AdminMutationReplay): "true"},
			nil,
			adminMutationBootDeps{AuthContext: bootInject},
		},
		"on without auth context": {
			map[string]string{api.AdminMutationComputeEnvVar(api.AdminMutationReplay): "true"},
			map[api.AdminMutationOp]adminMutationWirer{api.AdminMutationReplay: noopWirer},
			adminMutationBootDeps{},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			called := false
			tc.deps.Prepare = func([]api.AdminMutationOp) error { called = true; return nil }
			env := &recordingEnv{vars: tc.env}
			if err := applyAdminMutationLanes(api.NewServer("http://core.invalid", "key"), env.get, tc.wirers, tc.deps, nil); err != nil {
				t.Fatalf("boot error = %v", err)
			}
			if called {
				t.Fatal("Prepare ran for a boot that wires no lane")
			}
		})
	}
}

// TestAdminMutationPrepareErrorRefusesBoot pins that a Prepare error
// (invalid writer configuration) refuses the boot, names the prepared ops
// and their flags, calls no wirer, and echoes no environment value.
func TestAdminMutationPrepareErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	env := replayOn(map[string]string{"ESHU_API_TEST_DSN": "postgres://u:hunter2@h/db"})
	wired := false
	wirers := map[api.AdminMutationOp]adminMutationWirer{
		api.AdminMutationReplay: func(adminMutationBootDeps) (http.Handler, []string, error) {
			wired = true
			return http.NotFoundHandler(), nil, nil
		},
	}
	deps := adminMutationBootDeps{AuthContext: bootInject, Prepare: func([]api.AdminMutationOp) error {
		return errors.New("writer budget refused")
	}}
	err := applyAdminMutationLanes(api.NewServer("http://core.invalid", "key"), env.get, wirers, deps, nil)
	if err == nil {
		t.Fatal("boot error = nil, want a refusal")
	}
	msg := err.Error()
	if !strings.Contains(msg, "replay") || !strings.Contains(msg, api.AdminMutationComputeEnvVar(api.AdminMutationReplay)) ||
		!strings.Contains(msg, "writer budget refused") || strings.Contains(msg, "hunter2") {
		t.Fatalf("boot error = %q, want ops, flags, and cause without env values", msg)
	}
	if wired {
		t.Fatal("a wirer ran after Prepare refused")
	}
}
