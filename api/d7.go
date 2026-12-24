// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Admin-four tier-C dispatch clones (Refs eshu-hq/eshu#9669, part of
// #6707; pins minted in eshu-hq/eshu#10312 as Backfill, DeadLetter,
// Reindex, and Skip Admission v0; arbiter APPROVED-WITH-CONDITIONS on
// that PR). The four operator mutations have their explicit per-family
// routes inside RequireAuth, ahead of the generic /api/ proxy, with
// the AllScopes family authorizer; every other family still crosses
// the byte-relay below. Route registration has no path-key collision:
// the four native paths share no prefix with each other beyond
// /api/v0/admin, and Go matches method and path together, so the POSTs
// ride the native route while every other method and every other path
// stays relayed. The OpenAPI fragment holds the four route entries
// whose path keys are unique to this lane, moved verbatim from the
// pinned core files and proven byte-equal to them (see
// contracts/d7-admin-four.md).
//
// Scope honesty (binding): this lane is tier-C dispatch only — HTTP
// write-through to the current core handlers — not termination, not
// removal readiness. Dest holds no ledger, mints no idempotency key,
// appends no audit event, and runs no finalize. The optional
// Idempotency-Key header claim on the shared admin_replay_requests
// ledger, the request fingerprint, the accepted and deny audit appends,
// and the WithoutCancel + 2s finalize (with the nested 500ms audit
// append) all run inside the core handlers that serve every forwarded
// request (eshu-hq/eshu#11783). Serialization dest-side (queues, dedup
// caches) is no substitute for that ledger. Termination stays last
// among mutations on D0-proven transport only.
const (
	d7BackfillRoute   = "POST /api/v0/admin/backfill"
	d7DeadLetterRoute = "POST /api/v0/admin/dead-letter"
	d7ReindexRoute    = "POST /api/v0/admin/reindex"
	d7SkipRoute       = "POST /api/v0/admin/skip"
)

// d7Routes lists every native-dispatch route of the admin-four family
// in registration order.
var d7Routes = []string{
	d7BackfillRoute,
	d7DeadLetterRoute,
	d7ReindexRoute,
	d7SkipRoute,
}

// d7WriteThroughAs is the testable core of the tier-C clone:
// allScopes is the resolved caller scope. The routes always pass true
// today (the shared key maps to AllScopes in core); the false branch is
// the hookup point for the day dest gains a scoped/session resolver,
// and it stays a plain deny until then. Like dispatch, it fails closed
// with the permanent 503 when no core origin is configured, so the
// native routes can never dereference an unconfigured origin.
func (s *Server) d7WriteThroughAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	// The family authorizer judgment counts on both branches, so the
	// unreachable deny branch stays observable from dest signals. A deny
	// never dispatches: it files the denied outcome on the native lane.
	if !authorizeD7Admin(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer("admin", decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			"all-scopes operator authorization is required")
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer("admin", decisionAllow)
	}
	s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
	writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
		"eshu-api: local compute lane is not configured")
}

// authorizeD7Admin reports whether an identity carrying allScopes may
// call the admin-four mutations. The only identity dest can construct
// today is the shared-key holder, which core maps to AllScopes, so
// callers pass true and core re-judges (tenant scope, permission
// catalog) as backstop. The false branch exists for the day dest gains
// a scoped/session resolver; until then it is unreachable in production
// and must stay a plain deny (no invented reason codes, no audit
// widening).
func authorizeD7Admin(allScopes bool) bool {
	return allScopes
}
