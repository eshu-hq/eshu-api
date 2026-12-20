// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
)

// Supply-chain impact packet relay-leg termination conformance (Refs
// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#97). TDD record: the
// frozen wave fails RED before the implementation lands (packetWave
// undefined), and the ahead-of-relay assertion fails next (the packet
// GET still crosses the generic relay); both are green with the wave
// gate registered ahead of the generic proxy. Until the lane lands,
// the packet call crosses the generic byte-relay, so the
// ahead-of-relay assertion fails first.

// TestPacketWaveFrozen pins the exact surface the satellite
// terminates: the W5f packet single behind
// SupplyChainImpactPacketReadAdmission v0. Decision 2 proof closes in
// this lane (the 7-case suppression corpus in packet_parity_test.go),
// it is not held. A wave change moves the ownership note, the fragment
// reference, and this mirror together.
func TestPacketWaveFrozen(t *testing.T) {
	t.Parallel()

	want := []string{
		"GET /api/v0/investigations/supply-chain/impact/packet supply_chain gated go/internal/query/openapi/paths/evidence/investigations.go",
	}
	var got []string
	for _, entry := range packetWave {
		got = append(got, entry.Method+" "+entry.Path+" "+entry.Family+" "+entry.Serve+" "+entry.Fragment)
	}
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("packetWave holds %d entries, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("packetWave differs at index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// packetConcreteTarget is the concrete packet target the behavior
// tests drive.
const packetConcreteTarget = "/api/v0/investigations/supply-chain/impact/packet?scope_id=scope_1"

// TestPacketWaveRegisteredNative pins that the packet leg is an explicit
// registration ahead of the generic proxy: a shared-key call must
// file its dispatch on the native lane (viaNative), not the relay
// lane. Until the lane lands, the call crosses the generic relay and
// this test is RED.
func TestPacketWaveRegisteredNative(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"packet":{},"truth":null}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	defer upstream.Close()

	tel := NewTelemetry(nil)
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	handler := srv.Handler(DefaultV0Sunset)

	req := authedRequest(http.MethodGet, packetConcreteTarget)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Correlation-ID", "packet-parity-1")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want fail-closed 503", rec.Code)
	}
	assertBackendUnavailable(t, rec)
	_ = io.Discard
	snap := tel.snapshot()
	lanes, ok := snap.dispatches["supply_chain"]
	if !ok {
		t.Fatalf("family supply_chain has no dispatch rows, want the explicit wave route ahead of relay")
	}
	if lanes[viaNative] == nil {
		t.Errorf("family supply_chain dispatches = %v, want a native lane row for the shared-key wave call", lanes)
	}
	if got := lanes[viaNative][outcomeLocal503]; got != 1 {
		t.Errorf("family supply_chain native core_ok = %d, want 1", got)
	}
}
