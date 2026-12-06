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

// Shared local-compute core for the code dark lanes (epic #69):
// the code-flow family core (api/code_flow_local.go) extracted to
// its family-neutral shape so the 24 remaining lanes serve through
// one implementation. A lane is its handler, its family
// authorizer, its deny message, and its two fixed messages;
// everything else — origin check, shared-principal injection,
// request budget, outcome filing — is this file. The code-flow
// lane keeps its name through serveCodeFlowLocalAs, now a thin
// caller of this core; flow behavior and flow tests are unchanged.
//
// Telemetry matches the pilot: the lane files its dispatch outcome
// on the native lane (local_ok / local_503 / local_retryable_503
// with local latency, core latency zero) and the shared-key
// authorizer decision, exactly as the flow lane did; store-query
// spans come from the reader pool's connector on the pool the boot
// built. An operator finds a dark-lane failure from the dispatch
// outcome series plus the postgresql/read spans, never from a
// core-origin call (there are none on this path).

// serveCodeStoresLocalAs is the shared testable core of every code
// dark-lane local serve; allScopes is the resolved caller scope
// (always true behind the wave gates). Order mirrors
// serveCodeFlowTerminatedAs: unconfigured origin, the family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// unconfiguredMessage. authorize is the lane family's shared-key
// check (authorizeCodeFlowSharedKey and its per-family siblings);
// denyMessage is the family's 403 body.
func (s *Server) serveCodeStoresLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, handler http.Handler, authorize func(allScopes bool) bool, denyMessage, budgetMessage, unconfiguredMessage string) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorize(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			denyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if handler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			unconfiguredMessage)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), codeFlowLocalBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		handler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, budgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
