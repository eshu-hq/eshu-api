// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"strings"
	"time"
)

// G1 sign-in-policy compute leaf (Refs eshu-hq/eshu-api#196, second
// of the G1 trio, after #191 providers): flag-gated local
// computation of the public sign-in-policy read
// (GET /api/v0/auth/sign-in-policy).
//
// The SINGLE G1-G7 compute flag (AuthComputeEnvVar) rides dark:
// default OFF means byte-for-byte the current core-fetch behavior
// (servePublicSignInPolicy, untouched). Flag ON serves
// servePublicSignInPolicyLocal from the PG-backed store behind the
// consumer port below. ON with the store absent, unreadable, or
// unreachable fails closed with the permanent local 503 and NEVER
// falls back to the core fetch.
//
// Forced N1 deviation (recorded, not hidden): dest synthesis
// pre-exists in the legacy lane — the OFF path already terminates
// dest-side and synthesizes the 200 from the fetched require_sso
// bit instead of relaying core bytes (see
// api/signinpolicy_terminate.go). This leaf therefore changes only
// the boolean SOURCE, from one anonymous core HTTP fetch to one
// single-column local PG point lookup; it invents no new shape, no
// new header, and no new status. The synthesis the N1 rule would
// otherwise forbid is inherited, and the header here plus the G1
// census carry the record so the deviation stays visible.
//
// Library rule (N1 #446 no-fork): coreserve v0.1.0 did not export
// the policy value type, so the G1 leaf could not implement
// SignInPolicyReadStore and took a consumer-owned port instead — see
// the census. coreserve v0.2.0 now exports both SignInPolicy and
// SignInPolicyReadStore (types.go:29, :67); the port stays
// consumer-owned until a G-wave revisits it. The leaf mounts no
// library handler and hand-copies no core derivation logic: it
// answers the dest-owned signInPolicy bit (the only shape the
// public surface exposes) from the consumer port, which the
// already-wired s.authProviders store satisfies by type assertion.
// No new Server field, setter, DSN, pool, flag, or cmd wiring: the
// lane reuses the #191 store, pool, and budget byte for byte.

// servePublicSignInPolicyRouted is the flag switch for GET
// /api/v0/auth/sign-in-policy: flag OFF serves the legacy
// core-fetch handler untouched (byte-for-byte current behavior);
// flag ON serves the local PG-backed lane. The two closures stay
// textually separate so the route census can certify the ON lane
// core-free while the OFF lane keeps its documented fetch.
func (s *Server) servePublicSignInPolicyRouted(w http.ResponseWriter, r *http.Request) {
	if s.authCompute {
		s.servePublicSignInPolicyLocal(w, r)
		return
	}
	s.servePublicSignInPolicy(w, r)
}

// publicSignInPolicyReader is the consumer-port read behind the
// flag-ON public sign-in-policy lane: the single require_sso bit
// for one tenant. The production authread store implements it over
// the same single-column point lookup the SSO gate runs (the same
// requireSSOQuery constant, one SQL source); the type assertion
// below keeps the lane honest: a wired store that cannot answer
// the port fails closed instead of serving unread.
type publicSignInPolicyReader interface {
	GetPublicRequireSSO(ctx context.Context, tenantID string) (bool, error)
}

// servePublicSignInPolicyLocal terminates one public
// sign-in-policy GET from the local PG-backed store with zero core
// contact.
//
// The lane closes in order: a nil core answers the permanent local
// 503 (origin not configured) before the store is even consulted;
// a nil store answers the same 503 (compute store not configured).
// An empty tenant (missing, empty, or whitespace-only — trimmed
// first) answers the 200 zero default (require_sso:false) with the
// policy Cache-Control posture and zero store, span, and core
// contact, matching the legacy lane's own empty-tenant default.
// Only a non-empty tenant asserts the consumer port INSIDE the
// branch — absent, the lane 503s instead of serving unread — and
// issues exactly one GetPublicRequireSSO read. A read error
// (unreachable pool, scan failure, or caller cancel) closes to the
// permanent local 503 backend_unavailable with never a Retry-After,
// never a require_sso key, and never a Cache-Control: an error
// must never surface as 200-false. A successful read — true OR
// false — answers the 200 signInPolicy bit via the existing
// writeJSON (both Accept shapes match the legacy lane
// automatically), with Cache-Control (public, max-age=30) on the
// 200 only.
//
// True is data, never denial: require_sso=true is the answer the
// route exists to report, not a gate to close through — the
// providers lane closes on this same bit, this lane reports it.
// Dest synthesizes no Location and no Set-Cookie on this route:
// the 200 carries neither. The lane files local_ok on a 200 and
// local_503 otherwise — never a core outcome, since no core
// answered.
func (s *Server) servePublicSignInPolicyLocal(w http.ResponseWriter, r *http.Request) {
	entryStart := time.Now()
	if s.coreMissingForLocal() {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	store := s.authProviders
	if store == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store is not configured")
		return
	}
	tenant := strings.TrimSpace(r.URL.Query().Get("tenant_id"))
	if tenant == "" {
		s.dispatchLocalOutcome(r, outcomeLocalOK, time.Since(entryStart))
		w.Header().Set("Cache-Control", "public, max-age=30")
		writeJSON(w, http.StatusOK, signInPolicy{RequireSSO: false})
		return
	}
	reader, ok := store.(publicSignInPolicyReader)
	if !ok {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: auth compute store cannot answer the sign-in policy read")
		return
	}
	requireSSO, err := reader.GetPublicRequireSSO(r.Context(), tenant)
	if err != nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(entryStart))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core is unavailable")
		return
	}
	s.dispatchLocalOutcome(r, outcomeLocalOK, time.Since(entryStart))
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeJSON(w, http.StatusOK, signInPolicy{RequireSSO: requireSSO})
}
