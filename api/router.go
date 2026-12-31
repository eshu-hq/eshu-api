// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// writeError writes a status-coded JSON error in the caller's negotiated
// shape: the envelope error section for envelope callers, the plain
// error_code shape otherwise. Local 403 and 503 answers carry the
// closed reason in details (see localErrorDetails; local 401s carry
// theirs via WriteUnauthorized); every other status keeps the
// historical bare shape so unrelated error bytes never change.
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	details := localErrorDetails(status, code, message)
	if acceptsEnvelope(r) {
		writeJSON(w, status, envelope{
			Error: &envelopeError{
				Code:          code,
				Message:       message,
				CorrelationID: CorrelationID(r),
				Details:       details,
			},
		})
		return
	}
	writeJSON(w, status, errorBody{
		ErrorCode:     code,
		Message:       message,
		CorrelationID: CorrelationID(r),
		Details:       details,
	})
}

// routes registers the dispatch surface. Health, readiness, and metrics
// are public; /api/* is auth-gated locally via requireAuthGate (which
// rejects unresolved/missing credentials locally with 401) and served by
// mounted local compute lanes, except the pre-auth carve-outs in
// registerAuthMounts and registerPublicRoutes. Unmounted or unconfigured
// routes hit the /api/ fallback (dispatch.go) and fail closed locally
// with 503 backend_unavailable (details.reason=unconfigured) and zero
// outbound core HTTP relay. Every dispatch handler runs inside the
// telemetry middleware (outside the auth gate, so gate denials count per
// family too); probes never do.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	// GET /healthz is the standard spelling of the health probe
	// (issue #943): an exact alias of GET /health, public and
	// uninstrumented like the other probes.
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /metrics", s.metrics)

	s.registerNativeSingles(mux)

	mux.Handle(retireUnclaimedRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retireUnclaimedRoute, nil))))
	mux.Handle(retireUnclaimedRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retireUnclaimedRoute, nil))))

	for _, route := range iacNativeRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
	}
	for _, route := range iacResourcesRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
	}

	s.registerAuthMounts(mux)

	for _, route := range d7Routes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, nil))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, nil))))
	}
	for _, route := range recoveryRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, nil))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, nil))))
	}

	// Domain-grouped route registrations (see api/routes_*.go).
	s.registerCatalogRoutes(mux)
	s.registerAdminReadRoutes(mux)
	s.registerRepositoryRoutes(mux)
	s.registerCodeRoutes(mux)
	s.registerCodeAnalysisRoutes(mux)
	s.registerCodeFlowRoutes(mux)
	s.registerServiceRoutes(mux)
	s.registerImpactRoutes(mux)
	s.registerCloudRoutes(mux)
	s.registerStatusRoutes(mux)
	s.registerContentRoutes(mux)
	s.registerSupplyChainRoutes(mux)
	s.registerInfraRoutes(mux)
	s.registerEvidenceRoutes(mux)
	s.registerPublicRoutes(mux)

	// Catch-all /api/ fallback: returns 405 with Allow for disallowed methods
	// on registered routes, or fails closed 503 unconfigured for unmounted
	// paths (see dispatch.go).
	mux.Handle("/api/", s.instrumented(viaFallback, s.requireAuthGate(s.fallbackHandler(mux))))
	return mux
}

// Handler returns the production middleware chain over the dispatch
// routes. Layering is load-bearing and pinned by tests:
//
//	HTTP server tracing (outermost: opens the server span on the
//	  original path and filters the probes out, see otel_http.go)
//	  -> deprecation (sees the original path, so /api/v1/* never
//	  carries deprecation headers) -> v1 alias rewrite -> auth gate
//	  (sees the rewritten /api/v0/* path) -> routes.
//
// otelHTTPRouteMiddleware wraps the route mux inside the alias
// rewrite on purpose: the alias clones the request, so a capture
// outside it would read the pre-rewrite request, whose Pattern the
// mux never sets — /api/v1/* spans would lose their route name,
// http.route attribute, and http_route metric label (#943 F1).
//
// The sunset date comes from V0SunsetFromEnv at wiring time.
func (s *Server) Handler(sunset string) http.Handler {
	return otelHTTPMiddleware(deprecationHeadersMiddleware(v1PrefixAliasMiddleware(otelHTTPRouteMiddleware(s.routes())), sunset))
}
