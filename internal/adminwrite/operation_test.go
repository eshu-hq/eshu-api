// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import "testing"

// TestOperationsClosedSet pins the thirteen mutation operations and their
// stable order. A leaf PR that wants a fourteenth operation edits this test
// in review; no leaf edits a shared file.
func TestOperationsClosedSet(t *testing.T) {
	want := []Operation{
		"workflow_retire_unclaimed", "collector_failures_acknowledge", "replay",
		"reopen", "refinalize", "recover_generations", "backfill",
		"dead_letter", "skip", "reindex", "repository_retirements",
		"scope_retirements", "nvd_baseline_trip_close",
	}
	got := Operations()
	if len(got) != len(want) {
		t.Fatalf("Operations() = %d entries, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Operations()[%d] = %q, want %q", i, got[i], want[i])
		}
		if !got[i].Valid() {
			t.Fatalf("%q must be valid", got[i])
		}
	}
	got[0] = "mutated"
	if Operations()[0] != want[0] {
		t.Fatal("Operations() must return a copy")
	}
}

func TestOperationValid(t *testing.T) {
	for _, bad := range []Operation{"", "Replay", "replay ", "unknown"} {
		if bad.Valid() {
			t.Fatalf("%q must not be valid", bad)
		}
	}
}

func TestOperationEnvNames(t *testing.T) {
	cases := map[Operation][2]string{
		"replay":                  {"ESHU_API_ADMIN_WRITE_REPLAY_DSN", "ESHU_API_ADMIN_WRITE_REPLAY_MAX_CONNS"},
		"recover_generations":     {"ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN", "ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_MAX_CONNS"},
		"nvd_baseline_trip_close": {"ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_DSN", "ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_MAX_CONNS"},
	}
	for op, want := range cases {
		if got := op.DSNEnv(); got != want[0] {
			t.Errorf("%s DSNEnv = %q, want %q", op, got, want[0])
		}
		if got := op.MaxConnsEnv(); got != want[1] {
			t.Errorf("%s MaxConnsEnv = %q, want %q", op, got, want[1])
		}
	}
	seen := map[string]Operation{}
	for _, op := range Operations() {
		for _, name := range []string{op.DSNEnv(), op.MaxConnsEnv()} {
			if prev, dup := seen[name]; dup {
				t.Fatalf("env name %q shared by %s and %s", name, prev, op)
			}
			seen[name] = op
		}
	}
}
