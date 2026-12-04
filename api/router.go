// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"

	"github.com/eshu-hq/eshu-api/openapi"
)

// writeError writes a status-coded JSON error in the caller's negotiated
// shape: the envelope error section for envelope callers, the plain
// error_code shape otherwise. Local 403 and 503 answers carry the
// closed reason in details (see localErrorDetails; local 401s carry
// theirs via WriteUnauthorized); every other status keeps the
// historical bare shape so unrelated error bytes never change.
// Relayed core bytes never pass through here.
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
// are public; /api/* is auth-gated and dispatched to the core origin
// byte-for-byte (see dispatch.go), except the pre-auth carve-outs below.
// Every dispatch handler runs inside the telemetry middleware (outside
// the auth gate, so gate denials count per family too); probes never do.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /metrics", s.metrics)
	// Native-dispatch singletons (suppression, sign-in-policy,
	// retirement, terminal-failure): mounted in api/native_singles.go
	// (pure move to hold the file cap; behavior identical).
	s.registerNativeSingles(mux)
	// AdminRetireUnclaimed writer: explicit route + slash twin ahead of the relay, AllScopes-gated (see api/retireunclaimed.go).
	mux.Handle(retireUnclaimedRoute, s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(retireUnclaimedRoute, s.retireUnclaimedWriteThrough))))
	mux.Handle(retireUnclaimedRoute+"/", s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(retireUnclaimedRoute, s.retireUnclaimedWriteThrough))))
	// Native dispatch, IaC reads (W3 IaC-6, see api/iac.go): the four
	// POST legs cleared on IaCReadAdmission v0 plus the dead POST leg
	// cleared on the supplemental IaCDeadContentAdmission v0 dual pin,
	// plus the resources candidate-page GET cleared on
	// IaCInventorySearchAdmission v0 (own slice, own pin, same
	// write-through handler).
	for _, route := range iacNativeRoutes {
		mux.Handle(route, s.instrumented(viaNative, RequireAuth(s.apiKey, http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, RequireAuth(s.apiKey, http.HandlerFunc(s.iacWriteThrough))))
	}
	for _, route := range iacResourcesRoutes {
		mux.Handle(route, s.instrumented(viaNative, RequireAuth(s.apiKey, http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, RequireAuth(s.apiKey, http.HandlerFunc(s.iacWriteThrough))))
	}
	s.registerAuthMounts(mux)
	// Native dispatch, AdminRecoveryMutations (tier C-c2): the four
	// admin recovery mutation routes have their explicit per-family
	// routes with the AllScopes authorizer, ahead of the generic proxy.
	// Each trailing-slash spelling stays on the native route for the
	// same never-split reason; the admin-four (backfill, dead-letter,
	// reindex, skip) ride the D7 tier-C clone lane below and the
	// family's reads stay on the generic relay.
	// Native dispatch, AdminFourMutations (tier C, D7): the four
	// admin-four mutation routes have their explicit per-family routes
	// with the AllScopes authorizer, ahead of the generic proxy. Each
	// trailing-slash spelling stays on the native route for the same
	// never-split reason. See api/d7.go and contracts/d7-admin-four.md:
	// tier-C dispatch only, not termination.
	for _, route := range d7Routes {
		mux.Handle(route, s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(route, s.d7WriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(route, s.d7WriteThrough))))
	}
	for _, route := range recoveryRoutes {
		mux.Handle(route, s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(route, s.recoveryWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, RequireAuth(s.apiKey, s.adminMutationTerminal(route, s.recoveryWriteThrough))))
	}
	// D2 Leaf B Native-now termination (Refs eshu-hq/eshu#9669): the
	// wave-gated reads register explicitly inside the wave gate,
	// ahead of the generic proxy. A valid shared key terminates on the
	// native lane; a foreign credential class (scoped token, OIDC
	// bearer, session cookie) relays explicitly on the relay lane so
	// core judges it; credential-less callers get the standing 401.
	// Each trailing-slash spelling stays on the wave route for the same
	// never-split reason. The family's mutations and every other family
	// still cross their existing lanes. The auth-G6 seam
	// (api/auth_g6_seam.go) returns the gated chain unchanged for every
	// entry outside the G6 sets (the eight non-auth reads always).
	for _, entry := range leafbWave {
		if entry.Serve != leafbServeGated {
			continue
		}
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG6Seam(pattern, s.leafbWaveGate(http.HandlerFunc(s.serveLeafBTerminated))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	// Promoted admin lanes: anchors ahead of the D3 loops (api/router_admin.go).
	s.registerAdminLanes(mux)
	// D3 admin/identity/recovery reads termination (Refs
	// eshu-hq/eshu#9669): the 10 D1-pinned read routes register
	// explicitly inside the D3 wave gate, ahead of the generic proxy.
	// A valid shared key terminates on the native lane; a foreign
	// credential class (scoped token, OIDC bearer, session cookie)
	// relays explicitly on the relay lane so core judges it;
	// credential-less callers — and junk-cookie carriers, per the D2
	// follow-up lesson — get the standing 401. Each trailing-slash
	// spelling stays on the wave route for the same never-split
	// reason. The 1 remaining Gap 02 Admin GET (delta-union
	// completeness) rides the trio registration below
	// (tuning-report promoted to its own lane in #171, work-items
	// query in #335, dead-letters query in #324, decisions query in
	// #325, input-invalid-facts query in #326, poisoned-links query
	// in #319, replay-events query in #332, reindex progress in
	// #170); every other family still
	// crosses its existing lane (#322: d3WaveTerminal picks each terminal).
	// The auth-G3 seam (api/auth_g3_wave.go) returns the gated chain
	// unchanged for every entry but the eight G3 admin reads, which switch
	// on the compute flag per request; the registered patterns are
	// identical either way.
	for _, entry := range d3Wave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG3Seam(pattern, s.d3ReadGate(s.d3WaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	// D3 Gap 02 solo (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#70): the one remaining Gap 02 Admin GET rides
	// the same D3 wave gate (tuning-report promoted out in #171,
	// reindex progress in #170). Its terminal is the flag switch in
	// api/delta_union_compute.go (#169 R2b): OFF keeps the core forward.
	for _, entry := range d3TrioWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.d3ReadGate(s.d3TrioTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	// D4 Native-next reads termination (Refs eshu-hq/eshu#9669): the
	// 45 Native-next read routes register explicitly inside the D4 wave
	// gate, ahead of the generic proxy. (The repositories story GET
	// terminated natively in the W5 story lane below; its spec entry
	// still waits on the schema helper port — see eshu-hq/eshu-api#74.)
	// A valid shared key terminates
	// on the native lane; a foreign credential class (scoped token,
	// OIDC bearer, session cookie) relays explicitly on the relay lane
	// so core judges it; credential-less callers — and junk-cookie
	// carriers, per the D2 follow-up lesson — get the standing 401.
	// Each trailing-slash spelling stays on the wave route for the same
	// never-split reason. Compare, and every other family still cross
	// their existing lanes.
	for _, entry := range d4Wave {
		pattern := entry.Method + " " + entry.Path
		// The family picker (d4FamilyTerminal, api/d4_family_terminal.go) hands
		// the repositories, package_registry and documentation rows to their
		// family switches and returns the untouched forward for
		// every other family and for every row no leaf has flipped
		// yet, so this loop stays byte-identical until a leaf
		// names its routes in a family switch.
		gated := s.instrumented(viaNative, s.d4ReadGate(s.d4FamilyTerminal(entry)))
		mux.Handle(pattern, gated)
		// The four d4SlashSkip literals skip the slash double: their
		// slash subtree would panic against the wildcard sibling (see
		// d4_wave.go). Those spellings still terminate natively under
		// the parent list-subtree registration.
		if !d4SlashSkip[pattern] {
			mux.Handle(pattern+"/", gated)
		}
	}
	// W5 story termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): the pinned story single terminates
	// explicitly inside its own wave gate ahead of the generic proxy,
	// superseding the retired D4 relay leg. The explicit registration
	// still shadows the list route's slash subtree (which would
	// otherwise swallow the story path back under the D4 gate). See
	// api/story_wave.go.
	s.registerStoryWave(mux)
	// W5 packet termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): the pinned packet single terminates
	// explicitly inside its own wave gate ahead of the generic proxy.
	// See api/packet_wave.go.
	s.registerPacketWave(mux)
	s.registerCompareWave(mux)
	s.registerCodeGraphWave(mux)
	s.registerDeadCodeWave(mux)
	s.registerCodeDivergenceWave(mux)
	s.registerRelationshipWave(mux)
	s.registerCodeScanWave(mux)
	s.registerCodeInvestigationWave(mux)
	s.registerCodeSecretsWave(mux)
	s.registerCodeCypherWave(mux)
	s.registerCodeLanguageWave(mux)
	s.registerCodeFlowWave(mux)
	// W4 Code search termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#113): the 2 pinned code search POSTs register
	// explicitly inside their own wave gate, ahead of the generic
	// proxy — never merged into the W6a Code-flow table. See
	// api/code_search_wave.go.
	s.registerCodeSearchWave(mux)
	// W5 entity termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): all 9 pinned entity legs terminate
	// explicitly inside their own wave gate ahead of the generic proxy.
	// See api/entity_wave.go.
	s.registerEntityWave(mux)
	// W5 impact termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): all 13 pinned impact legs terminate
	// explicitly inside their own wave gate ahead of the generic proxy
	// (Wave-3 terminated the 2 change-surface adapter legs natively).
	// See api/impact_wave.go.
	s.registerImpactWave(mux)
	// Satellite Wave-4 Drift termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#117): the 2 pinned drift routes
	// register explicitly inside their own wave gate, ahead of the
	// generic proxy — never merged into the W8a table. See
	// api/drift_wave.go.
	s.registerDriftWave(mux)
	// W8b-narrow satellite termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#101): the 15 pinned narrow-family
	// reads register explicitly inside their own wave gate, ahead of
	// the generic proxy — never merged into the W8a or drift tables.
	// See api/w8bnarrow_wave.go and
	// contracts/w8b-narrow-termination.md.
	s.registerW8bNarrowWave(mux)
	// Wave-1b component-extensions termination (Refs
	// eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#101, Wave-1b
	// ruling PROCEED): the 2 pinned component-extension reads
	// register explicitly inside their own wave gate, ahead of the
	// generic proxy — never merged into the W8b-narrow table. See
	// api/compext_wave.go and
	// contracts/component-extension-termination.md.
	s.registerCompextWave(mux)
	// G2 reads termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#101 RE:G2V2): the 7 pinned G2 reads register
	// explicitly inside their own wave gate, ahead of the generic
	// proxy — never merged into any earlier table. See
	// api/g2_wave.go and contracts/g2-wave.md.
	s.registerG2Wave(mux)
	// D6 Status + SupplyChain reads termination (see api/d6_wave.go).
	s.registerD6Wave(mux)
	// W8a satellite termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#100): the 16 pinned W8a reads register
	// explicitly inside the W8a wave gate, ahead of the generic proxy.
	// A valid shared key terminates on the native lane; a foreign
	// credential class (scoped token, OIDC bearer, session cookie)
	// relays explicitly on the relay lane so core judges it;
	// credential-less callers — and junk-cookie carriers, per the D2
	// follow-up lesson — get the standing 401. Each trailing-slash
	// spelling stays on the wave route for the same never-split
	// reason. See api/w8a_wave.go and contracts/w8a-termination.md.
	s.registerW8aWave(mux)
	// Wave-1 Freshness reads termination (Refs eshu-hq/eshu#9669, D13
	// tracker eshu-hq/eshu#10491): the 3 pinned Freshness GETs register
	// explicitly inside the wave gate, ahead of the generic proxy. See
	// api/freshness_wave.go.
	s.registerFreshnessWave(mux)
	// Wave-2 Content point reads termination (Refs eshu-hq/eshu#9669,
	// D13 tracker eshu-hq/eshu#10491): the 3 pinned Content POSTs
	// register explicitly inside the wave gate, ahead of the generic
	// proxy. See api/content_wave.go.
	s.registerContentPointReads(mux)
	// W4 Content search termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#111): the 4 pinned search POSTs register
	// explicitly inside their own wave gate, ahead of the generic
	// proxy — never merged into the Wave-2 point-read table. See
	// api/content_search_wave.go.
	s.registerContentSearchWave(mux)
	// D2 wave-public carve-out (core-public parity, Refs
	// eshu-hq/eshu-api#164): the routes core serves pre-auth register
	// explicitly OUTSIDE any gate, ahead of the generic proxy. Docs and
	// redoc serve compiled shells with no core fetch (each
	// trailing-slash spelling stays on the carve-out while core 404s
	// it — disclosed in contracts/leafb-native-now.md). The assembled
	// spec serves the compiled constants the same way (exact path only:
	// the slash twin stays relayed, like the login-picker twins). The
	// two login-picker reads are synthesized above. No other /api/*
	// route leaves the gate in this lane.
	for _, entry := range leafbWave {
		if entry.Serve != leafbServePublic {
			continue
		}
		var public http.Handler
		switch entry.Path {
		case "/api/v0/docs":
			public = s.instrumented(viaNative, serveLeafBDocUI(leafbSwaggerUIShell))
		case "/api/v0/redoc":
			public = s.instrumented(viaNative, serveLeafBDocUI(leafbReDocShell))
		case "/api/v0/openapi.json":
			// Native spec (Decision 5(c)): the ported fragments cover
			// the CUTOVER surface, so the document serves from
			// compiled constants — no core fetch, no origin needed.
			public = s.instrumented(viaNative, http.HandlerFunc(openapi.ServeSpec))
		default:
			continue
		}
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, public)
		if entry.Path != "/api/v0/openapi.json" {
			mux.Handle(pattern+"/", public)
		}
	}
	mux.Handle("/api/", s.instrumented(viaRelay, RequireAuth(s.apiKey, http.HandlerFunc(s.dispatch))))
	return mux
}

// Handler returns the production middleware chain over the dispatch
// routes. Layering is load-bearing and pinned by tests:
//
//	deprecation (outer: sees the original path, so /api/v1/* never
//	  carries deprecation headers) -> v1 alias rewrite -> auth gate
//	  (sees the rewritten /api/v0/* path) -> routes.
//
// The sunset date comes from V0SunsetFromEnv at wiring time.
func (s *Server) Handler(sunset string) http.Handler {
	return deprecationHeadersMiddleware(v1PrefixAliasMiddleware(s.routes()), sunset)
}
