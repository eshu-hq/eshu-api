// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// Code-imports-investigate flag-gated local compute (satellite
// eshu-hq/eshu-api#387, epic #69): the third dark lane of the
// code-scan census, on the pattern the complexity lane (#375)
// proved and the code-flow lanes (cfg-summary #383, taint-path
// #386) established. The route keeps its W6b wave entry
// (api/code_scan_wave.go) and the registerCodeScanWave loop; only
// the terminal behind the untouched wave gate changes, through
// codeScanWaveTerminal, and only for
// imports/investigate.
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeScanTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally: the pinned coreserve imports-investigate mount
// (MountCodeImportsInvestigate over CodeGraphScanDeps, built by
// cmd/eshu-api over the graph reader plus the guarded Postgres
// content reader) answers in-process with zero core-origin HTTP
// calls. Byte parity comes from running core code: this lane owns
// no SQL, no handler bytes, and no fixed messages.
//
// Upstream has no nil-Neo4j guard: MountCodeImportsInvestigate
// dispatches on the graph reader without a nil check, so the lane
// builder (and the boot) must refuse a nil graph and leave the
// leaf handler nil instead of mounting — flag-ON then answers the
// dest local 503 via the handler-nil branch, never a forward and
// never a nil-reader mount. Content nil mounts degraded
// (selector-only): the canonical "repo-1" list path short-circuits
// the selector and performs no enrichment, so it answers the full
// 200 page; a name/slug selector answers core's 400 where prod
// (with Content) resolves it.
//
// Named divergences are the flow pilot's, pinned by tests and
// recorded in the census: only canonical repository ids resolve;
// the slash twin gets the library mux's 404, as core's own mux
// answers it; the 30 s budget answers the retryable 503 when the
// library returns without writing after expiry.
//
// The shared scan local core (one file per family) has not been
// extracted yet: this lane spells the scan variant of the flow
// local core inline (same order — unconfigured origin, family
// authorizer, request budget on core's shared principal, outcome
// filing from the answer written) with the scan authorizer and
// deny message. The sibling scan leaves duplicate this shape
// until the shared extraction; the writer, status writer, and
// outcome filing are already shared (codeFlowLocalStatusWriter,
// fileCodeFlowLocalOutcome — both family-neutral).

// codeImportsInvestigatePath is the route path the W6b wave carries
// for this lane. The api tests spell the same path; the wave table
// is the frozen source.
const codeImportsInvestigatePath = "/api/v0/code/imports/investigate"

// CodeImportsInvestigateRequestBudget bounds one local imports
// library call end to end; it is the shared code-flow local
// budget (api/code_flow_local.go).
const CodeImportsInvestigateRequestBudget = codeFlowLocalBudget

// codeImportsInvestigateBudgetMessage is the fixed expiry message.
// It names no store, driver, or role.
const codeImportsInvestigateBudgetMessage = "eshu-api: the code imports-investigate compute library did not answer within the request budget; retry"

// WithCodeImportsInvestigateHandler attaches h as the flag-ON local
// handler (the coreserve mount the boot built over the graph
// reader) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeImportsInvestigateHandler(h http.Handler) *Server {
	s.codeImportsInvestigateHandler = h
	return s
}

// codeImportsInvestigateHandler builds the flag-ON local handler over
// deps: the pinned coreserve imports-investigate mount over the
// already-opened graph reader plus the guarded content reader. It
// opens no drivers, pools, or transports. A nil Neo4j reader never
// reaches the mount — upstream MountCodeImportsInvestigate
// dispatches on it with no nil guard — so the builder returns nil
// and the lane stays unconfigured: flag-ON calls answer the dest
// local 503, never a forward and never a panic. A nil Content still
// mounts degraded (selector-only): the canonical "repo-1" list path
// short-circuits the selector and answers the full 200 page. A
// mount failure on the builder-owned mux maps to nil the same way.
// The boot attaches a non-nil result through
// WithCodeImportsInvestigateHandler and leaves the lane unconfigured
// otherwise.
func codeImportsInvestigateHandler(deps codequery.CodeGraphScanDeps) http.Handler {
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := codequery.MountCodeImportsInvestigate(mux, deps); err != nil {
		return nil
	}
	return mux
}

// serveCodeImportsInvestigateLocal terminates one shared-key
// imports-investigate POST locally with zero core contact.
func (s *Server) serveCodeImportsInvestigateLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeImportsInvestigateLocalAs(w, r, true)
}

// serveCodeImportsInvestigateLocalAs is the imports-investigate
// spelling of the shared local core (api/code_flow_local.go),
// kept as the test seam the deny branch drives. Order mirrors
// serveCodeScanTerminatedAs: unconfigured origin, the scan family
// authorizer, then the library under the request budget on core's
// shared principal. The dispatch outcome is filed from the answer
// actually written. ON never falls back to core (ADR-0002 binary
// ownership): a missing handler answers the dest local 503 naming
// the lane message, and a handler is never mounted over a nil
// reader (see the package doc: nil graph refuses at build).
func (s *Server) serveCodeImportsInvestigateLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeCodeScanSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			codeScanFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	if s.codeImportsInvestigateHandler == nil {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code imports-investigate compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeImportsInvestigateRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		s.codeImportsInvestigateHandler.ServeHTTP(sw, r.WithContext(s.withLegacySharedAuthContext(ctx)))
	})
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeImportsInvestigateBudgetMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}
