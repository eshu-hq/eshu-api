// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// entityWaveTerminal returns the terminal behind entityReadGate for one
// frozen Entity wave entry: the four Wave 1 services routes (#277, #278,
// #279, #281) dispatch through serveServicesRouted (api/services_compute.go),
// Wave compute routes (such as GET /api/v0/investigations/services/{service_name})
// switch per request on their compute flag via waveComputeTerminal, and
// every other entityWave row stays untouched on serveEntityTerminated.
func (s *Server) entityWaveTerminal(entry entityRoute) http.HandlerFunc {
	switch entry.Path {
	case serviceContextPath, serviceStoryPath, serviceAPISurfaceEndpointsPath, serviceDownstreamConsumersPath:
		return s.serveServicesRouted
	case entityResolvePath, entityContextPath:
		return s.serveEntitiesRouted
	}
	return s.waveComputeTerminal(entry.Method, entry.Path, s.serveEntityTerminated,
		authorizeEntitySharedKey, entityFamilyDenyMessage)
}

// compextWaveTerminal returns the terminal behind compextReadGate for one
// frozen Wave-1b component-extension entry: both routes (#210, #211)
// dispatch through serveComponentExtensionsRouted
// (api/component_extensions_compute.go), keeping the frozen compextWave
// table untouched.
func (s *Server) compextWaveTerminal(_ compextRoute) http.HandlerFunc {
	return s.serveComponentExtensionsRouted
}

// freshnessWaveTerminal returns the terminal behind freshnessReadGate for
// one frozen Wave-1 Freshness entry. The three Wave 2B freshness routes
// (#226, #227, #228) dispatch through serveFreshnessRouted
// (api/freshness_compute.go); every non-wave entry falls through to
// freshnessTerminatedHandler(entry.Path).
func (s *Server) freshnessWaveTerminal(entry freshnessRoute) http.HandlerFunc {
	switch entry.Path {
	case freshnessChangedSincePath, freshnessGenerationsPath, freshnessServiceChangedSincePath:
		return s.serveFreshnessRouted
	}
	return s.freshnessTerminatedHandler(entry.Path)
}

// g2WaveTerminal returns the terminal behind g2ReadGate for one G2 wave
// entry: storeless G2 pure-compute routes (#312, #445) dispatch through
// g2PureWaveTerminal, collector-extraction-readiness routes (#206, #207)
// dispatch through collectorExtractionReadinessWaveTerminal, Wave 2 compute
// routes switch per request on their compute flag, and every other row uses
// g2TerminatedHandler directly.
func (s *Server) g2WaveTerminal(entry g2Route) http.HandlerFunc {
	if pure := s.g2PureWaveTerminal(entry); pure != nil {
		return pure
	}
	if readiness := s.collectorExtractionReadinessWaveTerminal(entry); readiness != nil {
		return readiness
	}
	return s.waveComputeTerminal(entry.Method, entry.Path, s.g2TerminatedHandler(entry.Path),
		authorizeG2SharedKey, g2FamilyDenyMessage)
}

// w8bNarrowWaveTerminal returns the terminal behind w8bNarrowReadGate for
// one W8b-narrow wave entry: opted-in dark local-compute routes
// (dependenciesPath, graphEntitiesPath, codeownersOwnershipPath) dispatch
// through their routed handlers, Wave 2 compute routes switch per request on
// their compute flag, and every other row uses serveW8bNarrowTerminated.
func (s *Server) w8bNarrowWaveTerminal(entry w8bNarrowRoute) http.HandlerFunc {
	switch entry.Method + " " + entry.Path {
	case workItemEvidenceRoute:
		return s.serveWorkItemEvidenceRouted()
	case serviceCatalogCorrelationsRoute:
		return s.serveServiceCatalogCorrelationsRouted()
	}
	if entry.Path == dependenciesPath {
		return s.serveDependenciesRouted
	}
	if entry.Path == graphEntitiesPath {
		return s.serveGraphEntitiesRouted
	}
	if entry.Path == codeownersOwnershipPath {
		return s.serveCodeownersOwnershipRouted
	}
	return s.waveComputeTerminal(entry.Method, entry.Path, s.serveW8bNarrowTerminated,
		authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
}

// w8aWaveComputeTerminal returns the per-request flag-switch terminal if
// entry is a Wave 2 compute route, or nil otherwise so w8aWaveTerminal
// keeps its existing fallback.
func (s *Server) w8aWaveComputeTerminal(entry w8aRoute) http.HandlerFunc {
	idx, ok := waveComputeRouteIndex(entry.Method, entry.Path)
	if !ok {
		return nil
	}
	return s.waveComputeSwitch(idx, s.serveW8aTerminated, authorizeW8aSharedKey, w8aFamilyDenyMessage)
}

// leafbWaveTerminal returns the terminal behind leafbWaveGate for one
// Leaf B gated wave entry: capabilities (api/capabilities_compute.go),
// service-report compose (api/service_report_compute.go), service
// intelligence report (api/service_intelligence_compute.go), and ask
// (api/ask_compute.go) route through their dark compute switches, Wave 2
// compute routes switch per request on their compute flag, and every
// other row uses serveLeafBTerminated.
func (s *Server) leafbWaveTerminal(entry leafbRoute) http.HandlerFunc {
	switch entry.Path {
	case capabilitiesPath:
		return s.serveCapabilitiesRouted
	case serviceReportComposePath:
		return s.serveServiceReportComposeRouted
	case serviceIntelligenceReportPath:
		return s.serveServiceIntelligenceReportRouted
	case askPath:
		return s.serveAskRouted
	}
	return s.waveComputeTerminal(entry.Method, entry.Path, s.serveLeafBTerminated,
		authorizeLeafBSharedKey, leafbFamilyDenyMessage)
}

func (s *Server) waveComputeTerminal(method, path string, forward http.HandlerFunc, authorize func(bool) bool, denyMessage string) http.HandlerFunc {
	idx, ok := waveComputeRouteIndex(method, path)
	if !ok {
		return forward
	}
	return s.waveComputeSwitch(idx, forward, authorize, denyMessage)
}

func (s *Server) waveComputeSwitch(idx int, forward http.HandlerFunc, authorize func(bool) bool, denyMessage string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.waveCompute.lanes[idx].on {
			s.serveWaveComputeLocalAs(w, r, true, idx, authorize, denyMessage)
			return
		}
		forward(w, r)
	}
}

// serveWaveComputeLocalAs executes a flag-ON Wave 2 compute lane on the
// native lane with zero core-origin calls. Unwired or unready handlers fail
// closed with local 503 backend_unavailable (never falling back to relay).
func (s *Server) serveWaveComputeLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, idx int, authorize func(bool) bool, denyMessage string) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorize(allScopes) {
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
	spec := waveComputeTable[idx]
	lane := s.waveCompute.lanes[idx]
	if lane.handler == nil || lane.unready {
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode, spec.unconfiguredMessage)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), lane.requestBudget())
	defer cancel()
	if spec.containPanic {
		sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
		s.callLibraryWithPanicContainment(ctx, sw, r, spec.path, lane.handler)
		writeWaveBudgetExpiry503(sw, r, sw.status, ctx, spec.budgetMessage)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
		return
	}
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		lane.handler.ServeHTTP(sw, r.WithContext(ctx))
	})
	writeWaveBudgetExpiry503(sw, r, sw.status, ctx, spec.budgetMessage)
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}

// writeWaveBudgetExpiry503 is the post-handler terminal decision shared
// by both serveWaveComputeLocalAs branches: if the lane handler wrote
// nothing (status is still 0, for example because its response was
// suppressed upstream) and the request budget has expired, it answers
// the retryable 503 backend_unavailable timeout with Retry-After. It
// writes through w itself so the caller's status writer records the
// 503 and the Retry-After exactly as before.
func writeWaveBudgetExpiry503(w http.ResponseWriter, r *http.Request, status int, ctx context.Context, budgetMessage string) {
	if status == 0 && WaveBudgetExpired(ctx) {
		w.Header().Set("Retry-After", waveComputeBudgetRetryAfter)
		writeBackendUnavailable(w, r, budgetMessage, reasonTimeout)
	}
}

// WaveBudgetExpired reports whether ctx's request budget has expired,
// judging by the deadline instant itself as well as the sampled Err().
// A goroutine descheduled past the deadline can observe Err() == nil
// after wall-clock time has passed the deadline because timer
// cancellation delivery lags (eshu-hq/eshu-api#824); deciding the
// terminal 503 on Err() alone would let a suppressed lane response in
// that window fall through to an implicit 200. A nil context, a
// context with no deadline, a live deadline, or a plain cancel is
// unexpired, so callers without a budget deadline see exactly the
// Err()-only behavior. Lane handlers wired outside this package (for
// example the relationships boot writer) call it to decide budget
// expiry with the same rule the wave terminal applies.
func WaveBudgetExpired(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	dl, ok := ctx.Deadline()
	return ok && !time.Now().Before(dl)
}
