// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// Content local-serve core (epic eshu-hq/eshu-api#69 content
// section). A leaf flips one route by changing that route's line in
// contentTerminatedHandler (point reads) or
// contentSearchTerminatedHandler (searches) from the forward terminal
// to contentLocalTerminal(path, forward); everything else (flag
// switch, origin check, family authorizer, library guard, governed
// provider-profile refusal, request budget, shared principal, outcome
// filing) is this file.
//
// Telemetry matches the code dark lanes: the lane files its dispatch
// outcome on the native lane (local_ok / local_503 /
// local_retryable_503 with local latency, core latency zero) and the
// family authorizer decision; every library call runs inside one
// eshu-api.content.local span, and a library panic is contained there
// (api/content_panic.go: fixed 500 or connection abort, one log, one
// span error, one route-labeled counter row); store-query spans come
// from the content reader pool's connector (internal/contentread, one
// "content read" span per statement); the boot logs the wiring once. An operator finds
// a content dark-lane failure from the dispatch outcome series plus
// those spans, never from a core-origin call (there are none on this
// path). No body value is read, logged, or labeled here.

// contentLocalBudgetRetryAfter is the Retry-After the expiry 503
// carries.
const contentLocalBudgetRetryAfter = "1"

// contentLocalTerminal returns the terminal a flipped route-switch line
// names: OFF (the default, and every path outside the closed table)
// runs forward exactly, so OFF stays byte-for-byte today's behavior;
// ON runs the local lane and never forward. The flag is read once at
// boot into the host, so the switch is one array read per request.
func (s *Server) contentLocalTerminal(path string, forward http.HandlerFunc) http.HandlerFunc {
	i, ok := contentComputeIndex(path)
	if !ok {
		return forward
	}
	route := contentComputeRoutes[i]
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.contentCompute.on[i] {
			forward(w, r)
			return
		}
		s.serveContentLocalAs(w, r, true, route)
	}
}

// serveContentLocalAs is the testable core of the local lane; allScopes
// is the resolved caller scope (always true behind the wave gates,
// which relay every other credential class). Order: unconfigured
// origin, the family authorizer, the library guard, the governed
// provider-profile refusal, the unconfigured library, then the library
// under the request budget on core's shared principal. The library's
// own auth chain re-judges the same shared key; ON never falls back to
// core (ADR-0002 binary ownership).
func (s *Server) serveContentLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, route contentComputeRoute) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	authorize, denyMessage := authorizeContentSharedKey, contentFamilyDenyMessage
	if route.search {
		authorize, denyMessage = authorizeContentSearchSharedKey, contentSearchFamilyDenyMessage
	}
	family := classifyFamily(r.URL.Path)
	if !authorize(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), denyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	switch {
	case !contentLibraryRequest(r, route):
		// The wave registers each route's trailing-slash twin as a
		// subtree pattern, so POST <route>/x arrives here. Core's mux
		// has no pattern for it and answers net/http's standard 404,
		// which the flag-off forward relays; answer the same bytes and
		// never hand the library a request outside the content POSTs.
		http.NotFound(sw, r)
	case route.semantic && s.contentCompute.providerProfiles:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: content "+route.op+" compute is not configured: governed semantic provider profiles are not served locally")
	case s.contentCompute.library == nil:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: content "+route.op+" compute is not configured")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), s.contentCompute.requestBudget())
		defer cancel()
		s.serveContentLibrary(coreserve.ContextWithSharedAuthContext(ctx), sw, r, route)
		if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// The library returned without writing after the budget
			// expired: answer the retryable 503 instead of filing
			// local_ok on an implicit empty 200.
			sw.Header().Set("Retry-After", contentLocalBudgetRetryAfter)
			writeBackendUnavailable(sw, r,
				"eshu-api: the content "+route.op+" compute library did not answer within the request budget; retry", reasonTimeout)
		}
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

// contentLibraryRequest reports whether r may reach the library on
// route: a POST on the route's exact path or its trailing-slash twin.
// Core-api's mux (the library mux) has no twin pattern and answers the
// twin with its own 404; the library answers it here the same way.
func contentLibraryRequest(r *http.Request, route contentComputeRoute) bool {
	if r.Method != http.MethodPost {
		return false
	}
	return r.URL.Path == route.path || r.URL.Path == route.path+"/"
}
