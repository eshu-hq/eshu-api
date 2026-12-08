// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// Compare terminated-leg termination (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#72, gap 04). This file owns the frozen wave table:
// the single Compare POST the deliberate later pin covers. The
// behavior lives in compare_terminate.go; the proofs in
// compare_conformance_test.go, compare_auth_test.go,
// compare_failclosed_test.go, and compare_latency_test.go; the spec
// posture in openapi/spec_compare_test.go; the record in
// contracts/compare-termination.md.
//
// Production binding (post-P8, ADR-0002 Phase P8 `#818`): dest owns
// the route (caller gate, family authorizer, response mapping) and
// answers locally — no versioned core read port, no forwarded
// credential, no negotiation headers, and no core-side backstop
// re-judging any call. The shared-key (AllScopes) class terminates on
// the local terminal; credential classes dest cannot resolve fail
// closed at the wave gate (the gate 401, zero core contact); and
// credential-less callers keep the standing dest 401. That binding is
// the terminated leg.
//
// Transport pin: CompareReadAdmission v0
// (contracts/compare-read-admission.md, recorded at the core merge
// eshu-hq/eshu#10425) covers this route's workload and
// environment-snapshot graph reads (Run, RunSingle) and its
// service-evidence content reads (ListRepoFiles, GetFileContent).
// The minting rule forbids pinning the shared graph/content ports
// directly; the pin re-declares the four reads in this
// Compare-scoped shape instead, so no other family can cite it as
// coverage — and this lane cites no other pin.
//
// The route stays inside RequireAuth: the wave gate below answers
// every credential shape (shared-key terminate, foreign-class local
// 401, credential-less 401), so no keyless caller gains a new public
// surface here. There is no public carve-out in this lane — the
// Compare POST is an authed read.

// Compare satellite serve kind. The route is wave-gated: a shared
// key terminates, unresolvable credential classes fail closed locally
// at the wave gate (the gate 401, zero core contact),
// credential-less callers (and junk-cookie carriers) keep the
// standing dest 401.
const compareServeGated = "gated"

// compareRoute is one frozen Compare wave entry: the exact
// cross-repo surface this lane terminates. Serve tells the router
// how this lane serves it; Fragment names the core-side Decision
// 5(c) fragment the follow-up spec-port lane will vendor — this
// lane ports no fragment (the spec absence stays disclosed, see
// contracts/compare-termination.md), so the field carries the core
// path, not a satellite one.
type compareRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

// compareWave is the frozen Compare termination target: the single
// Compare POST behind CompareReadAdmission v0.
// TestCompareWaveFrozen pins it entry by entry; a wave change moves
// the ownership note, the fragment reference, and this mirror
// together.
var compareWave = []compareRoute{
	{Method: "POST", Path: "/api/v0/compare/environments", Family: "compare", Serve: compareServeGated, Fragment: "go/internal/query/openapi/paths/status/compare.go"},
}

// registerCompareWave mounts the gap-04 Compare wave gate ahead of the
// /api/ dispatch catch-all local 503: shared-key callers terminate
// (or compute locally when ESHU_API_COMPARE_COMPUTE is on, via
// compareWaveTerminal), foreign classes fail closed locally at the
// wave gate (the gate 401, zero core contact), credential-less
// callers keep the standing 401, and the slash twin rides along
// never-split. Lives here (not in
// routes()) so the shared router stays under the file-size cap.
func (s *Server) registerCompareWave(mux *http.ServeMux) {
	for _, entry := range compareWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.compareReadGate(s.compareWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

// compareWaveTerminal selects the terminal behind compareReadGate for
// one Compare wave entry: POST /api/v0/compare/environments routes
// through serveCompareEnvironmentsRouted (flag-gated, dark by default),
// and any other entry falls back to serveCompareTerminated.
func (s *Server) compareWaveTerminal(entry compareRoute) http.HandlerFunc {
	if entry.Path == compareEnvironmentsPath {
		return s.serveCompareEnvironmentsRouted
	}
	return s.serveCompareTerminated
}
