// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// Admin replay-events query native termination (satellite
// eshu-hq/eshu-api#332, the fifth D3 store-backed promotion). This
// file owns the serving contract for the one Admin POST the
// promotion lifts out of the D3 wave: the bounded replay-event
// audit read. The route rides the untouched D3 wave gate in
// d3_terminate.go (AUTH peer owns that file): a valid shared key
// terminates locally on the pinned apilib body served from the
// reader-role PG store, while foreign credential classes relay
// explicitly and credential-less callers keep the standing 401 —
// the same matrix the wave registration served, with the terminal
// swapped from the core forward to the local store read.
//
// Lane rule (arbiter D-wave ruling, decision 4, via the D3 wave):
// shared-key callers terminate locally with zero core contact;
// credential classes dest cannot resolve (scoped tokens, OIDC
// bearers, browser sessions) relay explicitly — core judges, core
// bytes come back untouched, dest invents no 401, 403, 404, or 500
// for them; credential-less callers get the standing dest 401. A
// missing store answers the apilib local 503 (never a forward); a
// failed store answers the apilib fixed 500 (never the backend
// text). The only other dest-synthesized errors on the terminated
// path are the gate 401, the family 403, and the permanent local
// 503 when no core origin is configured (never Retry-After).
//
// Cookie rule (D2 follow-up lesson): only session-cookie-shaped
// credentials relay — the gate reuses hasSessionCookie
// (name-shape only), so the credential matrix is bit-identical
// to the wave loop this route leaves. A stale-suffixed or
// otherwise non-session cookie stays credential-less (dest 401
// with zero core contact), exactly as today; an exact-name
// cookie of any value relays for the core to judge.
//
// Store rule: the reader is SELECT-only on fact_replay_events (see
// internal/adminread replayevents.go). A nil store is the
// unconfigured lane, not a defect: it answers the apilib 503
// locally and never forwards.
//
// Admission pin: the apilib replay-events contract v0 (the pinned
// external apilib v0.5.0, no replace). The served bytes are the
// apilib ServeReplayEventsQuery rendering of the reader rows:
// {count, events} with core field/RFC3339/pointer-omission parity —
// the apilib handler owns that shape, this lane owns only the gate,
// the store handle, and the telemetry. Core requires no fields on
// this read (an absent limit defaults to 100 inside the apilib,
// exactly like core), so this lane forks no validation of its own.

// adminReplayEventsRoute is the promoted singleton: the
// replay-events query POST. Registered ahead of the D3 loops with
// its trailing-slash twin on the same gate (never-split), exactly
// like the wave loop below; under Go 1.22+ mux semantics the twin
// is a subtree match, so deeper POST spellings terminate locally
// too, while non-POST spellings stay on the generic relay.
const adminReplayEventsRoute = "POST /api/v0/admin/replay-events/query"

// WithReplayEventStore attaches store as this server's reader-role
// replay-events source and returns the server for chaining. A nil
// store is the unconfigured lane: shared-key calls answer the
// apilib local 503 and never forward. The binary wires this from
// the ESHU_API_ADMIN_READ_DSN environment; tests attach fakes.
func (s *Server) WithReplayEventStore(store apilibadmin.ReplayEventStore) *Server {
	s.replayEvents = store
	return s
}

// registerAdminReplayEventsQuery mounts the promoted route
// explicitly inside the D3 wave gate, ahead of the D3 loops and the
// generic proxy. Lives here (not in routes()) so the shared router
// stays under the file-size cap — the sign-in-policy precedent.
func (s *Server) registerAdminReplayEventsQuery(mux *http.ServeMux) {
	gated := s.instrumented(viaNative, s.d3ReadGate(http.HandlerFunc(s.serveAdminReplayEventsTerminated)))
	mux.Handle(adminReplayEventsRoute, gated)
	mux.Handle(adminReplayEventsRoute+"/", gated)
}

// serveAdminReplayEventsTerminated terminates the replay-events
// query for a shared-key caller: the family authorizer runs first,
// then the query serves locally from the reader-role store with no
// core contact.
func (s *Server) serveAdminReplayEventsTerminated(w http.ResponseWriter, r *http.Request) {
	s.serveAdminReplayEventsTerminatedAs(w, r, true)
}

// serveAdminReplayEventsTerminatedAs is the testable core of the
// terminated reader: allScopes is the resolved caller scope. The
// wave gate always passes true today (the shared key maps to
// AllScopes in core); the false branch is the hookup point for the
// day dest gains a scoped/session resolver, and it stays a plain
// deny until then. Like dispatch, it fails closed with the
// permanent 503 when no core origin is configured, so the
// unconfigured edge keeps the wave behavior bit for bit.
func (s *Server) serveAdminReplayEventsTerminatedAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	// The family authorizer judgment counts on both branches, so
	// the unreachable deny branch stays observable from dest
	// signals. A deny never dispatches: it files the denied outcome
	// on the native lane. The authorizer is the shared D3 trust
	// root (see api/d3_terminate.go): one trust root for the admin
	// read family until D8 resolves per-class handling.
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeD3SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d3FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	// Local termination: the lane files local_ok (never a core
	// outcome — no core answered) with zero core latency, then
	// serves the apilib bounded-list rendering of the reader rows.
	// A nil store is the unconfigured lane: apilib answers its 503
	// locally and the call never forwards.
	s.dispatchOutcome(r, viaNative, outcomeLocalOK, 0, false)
	apilibadmin.ServeReplayEventsQuery(w, r, s.replayEvents, nil)
}
