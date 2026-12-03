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

// Code bundles flag-gated local compute (satellite
// eshu-hq/eshu-api#371, epic #69): the first lane of the code-scan
// census, on the pattern the code-flow lanes proved
// (api/code_flow_taint_path_compute.go). The route keeps its W6b wave
// entry (api/code_scan_wave.go) and the registerCodeScanWave loop;
// only the terminal behind the untouched wave gate changes, and only
// for bundles (the shared code-scan terminal wiring lands with the
// code-stores boot integration).
//
// Flag OFF (default) is byte-for-byte today's behavior: the
// terminal is serveCodeScanTerminated, the core forward, and the
// handler is never touched. Flag ON serves the shared-key class
// locally: the pinned coreserve bundles mount (MountCodeBundles over
// the guarded graph reader plus the guarded Postgres content reader
// the boot opens, built by buildCodeBundlesHandler) answers
// in-process with zero core-origin HTTP calls. Byte parity comes
// from running core code: this lane owns no SQL and no handler
// bytes.
//
// Named divergences, pinned by tests: the 30 s budget answers the
// retryable 503 when the library returns without writing after
// expiry; the slash twin gets the library mux's 404, as core's own
// mux answers it; and — the bundles-critical posture, because
// upstream MountCodeBundles dispatches on the graph reader with no
// nil guard — a nil graph reader never reaches the mount: the
// builder returns nil, the handler slot stays empty, and flag-ON
// answers the dest local 503 naming the unconfigured lane. Content
// is inert on this route (bundles never runs the repository
// selector the sibling scan legs need), so a nil Content still
// mounts and serves.
//
// Telemetry reuses the flow lane instrumentation shape
// (api/code_flow_local.go): the lane files its dispatch outcome on
// the native lane (local_ok / local_503 / local_retryable_503 with
// local latency, core latency zero) and the shared-key authorizer
// decision, and graph-leg spans come from the graphread adapter on
// the reader the boot builds.

// CodeBundlesComputeEnvVar is the bundles compute flag. Read once
// at boot by cmd/eshu-api; unset or any other value keeps the route
// on its core forward. "1" or "true" (trimmed, case-insensitive)
// switches the shared-key class to local computation. Rollback is
// this one boolean.
const CodeBundlesComputeEnvVar = "ESHU_API_CODE_SCAN_BUNDLES_COMPUTE"

// codeBundlesPath is the route path the W6b wave carries for this
// lane. The api tests spell the same path; the wave table is the
// frozen source.
const codeBundlesPath = "/api/v0/code/bundles"

// CodeBundlesRequestBudget bounds one local bundles library call end
// to end; it is the shared code-flow local budget
// (api/code_flow_local.go), which equals the relay dispatch timeout.
const CodeBundlesRequestBudget = codeFlowLocalBudget

// codeBundlesBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const codeBundlesBudgetMessage = "eshu-api: the code bundles compute library did not answer within the request budget; retry"

// CodeBundlesComputeEnabled reports whether the bundles compute
// flag is on for this process. Default off.
func CodeBundlesComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, CodeBundlesComputeEnvVar)
}

// WithCodeBundlesCompute switches the bundles compute flag on this
// server and returns the server for chaining. Default (zero value)
// is off: the core forward, byte for byte.
func (s *Server) WithCodeBundlesCompute(on bool) *Server {
	s.codeBundlesCompute = on
	return s
}

// WithCodeBundlesHandler attaches h as the flag-ON local handler
// (the coreserve mount the boot built over the graph and content
// readers) and returns the server for chaining. A nil h is the
// unconfigured lane: flag-ON calls answer the dest local 503 and
// never forward. Pass a nil interface, never a typed-nil handler.
func (s *Server) WithCodeBundlesHandler(h http.Handler) *Server {
	s.codeBundlesHandler = h
	return s
}

// buildCodeBundlesHandler mounts ONLY the POST /api/v0/code/bundles
// route over the already-opened stores and returns it as the
// flag-ON lane handler. deps carries the boot's guarded graph
// reader, guarded content reader, and profile (coreserve v0.8.0
// exports no standalone ContentStore type, so the Deps struct that
// carries all three is the parameter). It opens no drivers, pools,
// or transports: the readers stay owned by the boot's shared
// code-stores base, which also owns their close.
//
// A nil graph reader never reaches the mount — upstream
// MountCodeBundles dispatches on it with no nil guard — so the
// builder returns nil and the lane serves the dest local 503. A nil
// mux-equivalent failure cannot happen: the mount only fails on a
// nil mux, which the builder never passes.
func buildCodeBundlesHandler(deps coreserve.CodeGraphScanDeps) http.Handler {
	if deps.Neo4j == nil {
		return nil
	}
	mux := http.NewServeMux()
	if err := coreserve.MountCodeBundles(mux, deps); err != nil {
		return nil
	}
	return mux
}

// serveCodeBundlesRouted is the flag switch: OFF serves the core
// forward untouched; ON serves the local lane. The two branches stay
// textually separate so the census can certify the ON lane
// core-free while the OFF lane keeps its documented forward.
func (s *Server) serveCodeBundlesRouted(w http.ResponseWriter, r *http.Request) {
	if s.codeBundlesCompute {
		s.serveCodeBundlesLocal(w, r)
		return
	}
	s.serveCodeScanTerminated(w, r)
}

// serveCodeBundlesLocal terminates one shared-key bundles POST
// locally with zero core contact.
func (s *Server) serveCodeBundlesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeBundlesLocalAs(w, r, true)
}

// serveCodeBundlesLocalAs is the bundles spelling of the shared
// code-flow local core (api/code_flow_local.go): order mirrors
// serveCodeScanTerminatedAs — unconfigured origin, the scan-family
// authorizer, then the library under the request budget on core's
// shared principal — with the scan authorizer and deny message the
// flow core cannot carry. Kept as the test seam the deny branch
// drives. ON never falls back to core (ADR-0002 binary ownership):
// a missing handler answers the dest local 503 naming the
// unconfigured lane. A first scan lane owns this copy; the shared
// extraction (api/code_scan_local.go) follows when all four scan
// lanes land.
func (s *Server) serveCodeBundlesLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeCodeScanSharedKey(allScopes) {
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
	handler := s.codeBundlesHandler
	if handler == nil {
		s.fileCodeBundlesLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: code bundles compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), CodeBundlesRequestBudget)
	defer cancel()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	handler.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the
		// supply-chain shape) instead of filing local_ok on an
		// implicit empty 200.
		sw.Header().Set("Retry-After", codeFlowLocalBudgetRetryAfter)
		writeBackendUnavailable(sw, r, codeBundlesBudgetMessage, reasonTimeout)
	}
	s.fileCodeBundlesLocalOutcome(r, outcomeForCodeBundlesStatus(sw), time.Since(start))
}

// outcomeForCodeBundlesStatus maps the answer the lane library
// wrote to its dispatch outcome: a 503 carrying Retry-After is
// local_retryable_503, any other 503 local_503, and every other
// answer local_ok.
func outcomeForCodeBundlesStatus(sw *codeFlowLocalStatusWriter) string {
	if sw.status == http.StatusServiceUnavailable {
		if sw.retryAfter {
			return outcomeLocalRetryable
		}
		return outcomeLocal503
	}
	return outcomeLocalOK
}

// fileCodeBundlesLocalOutcome files the native-lane dispatch outcome
// from the answer the lane wrote, with the local latency; core
// latency stays zero because no core answered. Shape reuses the
// flow lane instrumentation (api/code_flow_local.go).
func (s *Server) fileCodeBundlesLocalOutcome(r *http.Request, outcome string, elapsed time.Duration) {
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = outcome == outcomeLocalRetryable
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}
