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
// mounted local compute lanes, except the pre-auth carve-outs below.
// Unmounted or unconfigured routes hit the /api/ fallback (dispatch.go)
// and fail closed locally with 503 backend_unavailable
// (details.reason=unconfigured) and zero outbound core HTTP relay.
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
	// AdminRetireUnclaimed writer: explicit route + slash twin ahead of
	// the /api/ fallback, AllScopes-gated (see api/retireunclaimed.go).
	mux.Handle(retireUnclaimedRoute, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retireUnclaimedRoute, s.retireUnclaimedWriteThrough))))
	mux.Handle(retireUnclaimedRoute+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(retireUnclaimedRoute, s.retireUnclaimedWriteThrough))))
	// Native dispatch, IaC reads (W3 IaC-6, see api/iac.go): the four
	// POST legs cleared on IaCReadAdmission v0 plus the dead POST leg
	// cleared on the supplemental IaCDeadContentAdmission v0 dual pin,
	// plus the resources candidate-page GET cleared on
	// IaCInventorySearchAdmission v0 (own slice, own pin, same local
	// compute terminal; unconfigured lanes fail closed locally with 503).
	for _, route := range iacNativeRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
	}
	for _, route := range iacResourcesRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(http.HandlerFunc(s.iacWriteThrough))))
	}
	s.registerAuthMounts(mux)
	// Native dispatch, AdminRecoveryMutations and AdminFourMutations (D7):
	// each mutation route registers explicitly with the AllScopes authorizer
	// ahead of the /api/ fallback. Each trailing-slash spelling stays on the
	// native route for the same never-split reason; unconfigured compute
	// lanes fail closed locally with 503 backend_unavailable (zero outbound
	// core HTTP relay). See api/d7.go and contracts/d7-admin-four.md.
	for _, route := range d7Routes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, s.d7WriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, s.d7WriteThrough))))
	}
	for _, route := range recoveryRoutes {
		mux.Handle(route, s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, s.recoveryWriteThrough))))
		mux.Handle(route+"/", s.instrumented(viaNative, s.requireAuthGate(s.adminMutationTerminal(route, s.recoveryWriteThrough))))
	}
	// D2 Leaf B Native-now termination (Refs eshu-hq/eshu#9669): the
	// wave-gated reads register explicitly inside the wave gate, ahead of
	// the /api/ fallback. Under P8, requireAuthGate resolves configured
	// credentials locally and rejects unresolved/missing credentials locally
	// with 401; unconfigured compute lanes fail closed locally with 503
	// backend_unavailable (zero outbound core HTTP relay). Each
	// trailing-slash spelling stays on the wave route for the same
	// never-split reason. The auth-G6 seam (api/auth_g6_seam.go) returns the
	// gated chain unchanged for every entry outside the G6 sets.
	for _, entry := range leafbWave {
		if entry.Serve != leafbServeGated {
			continue
		}
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG6Seam(pattern, s.leafbWaveGate(http.HandlerFunc(s.leafbWaveTerminal(entry)))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	// Promoted admin lanes: anchors ahead of the D3 loops (api/router_admin.go).
	s.registerAdminLanes(mux)
	// D3 admin/identity/recovery reads termination (Refs
	// eshu-hq/eshu#9669): the 10 D1-pinned read routes register explicitly
	// inside the D3 wave gate, ahead of the /api/ fallback. Under P8,
	// requireAuthGate resolves configured credentials locally and rejects
	// unresolved/missing credentials (including junk cookies) locally with
	// 401; unconfigured compute lanes fail closed locally with 503
	// backend_unavailable (zero outbound core HTTP relay). Each
	// trailing-slash spelling stays on the wave route for the same
	// never-split reason. The 1 remaining Gap 02 Admin GET (delta-union
	// completeness) rides the trio registration below (#322: d3WaveTerminal
	// picks each terminal). The auth-G3 seam (api/auth_g3_wave.go) returns
	// the gated chain unchanged for every entry but the eight G3 admin
	// reads, which switch on the compute flag per request; the registered
	// patterns are identical either way.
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
	// api/delta_union_compute.go (#169 R2b): OFF fails closed locally with
	// 503 backend_unavailable (zero outbound core HTTP relay).
	for _, entry := range d3TrioWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.d3ReadGate(s.d3TrioTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	// D4 Native-next reads termination (Refs eshu-hq/eshu#9669): the
	// 45 Native-next read routes register explicitly inside the D4 wave
	// gate, ahead of the /api/ fallback. (The repositories story GET
	// terminates natively in the W5 story lane below; its spec fragment
	// is served — see api/story_wave.go.) Under P8, requireAuthGate resolves
	// configured credentials locally and rejects unresolved/missing
	// credentials (including junk cookies) locally with 401; unconfigured
	// compute lanes fail closed locally with 503 backend_unavailable (zero
	// outbound core HTTP relay). Each trailing-slash spelling stays on the
	// wave route for the same never-split reason.
	for _, entry := range d4Wave {
		pattern := entry.Method + " " + entry.Path
		// The family picker (d4FamilyTerminal, api/d4_family_terminal.go)
		// routes each D4 family to its local compute switch; any unconfigured
		// lane fails closed locally with 503 backend_unavailable.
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
	// eshu-hq/eshu-api#97): the pinned story single terminates explicitly
	// inside its own wave gate ahead of the /api/ fallback. The explicit
	// registration still shadows the list route's slash subtree (which would
	// otherwise swallow the story path back under the D4 gate). See
	// api/story_wave.go.
	s.registerStoryWave(mux)
	// W5 packet termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): the pinned packet single terminates explicitly
	// inside its own wave gate ahead of the /api/ fallback. See
	// api/packet_wave.go.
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
	// explicitly inside their own wave gate, ahead of the /api/ fallback —
	// never merged into the W6a Code-flow table. See
	// api/code_search_wave.go.
	s.registerCodeSearchWave(mux)
	// W5 entity termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): all 9 pinned entity legs terminate explicitly
	// inside their own wave gate ahead of the /api/ fallback. See
	// api/entity_wave.go.
	s.registerEntityWave(mux)
	// W5 impact termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#97): all 13 pinned impact legs terminate explicitly
	// inside their own wave gate ahead of the /api/ fallback (Wave-3
	// terminated the 2 change-surface adapter legs natively). See
	// api/impact_wave.go.
	s.registerImpactWave(mux)
	// Satellite Wave-4 Drift termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#117): the 2 pinned drift routes register
	// explicitly inside their own wave gate, ahead of the /api/ fallback —
	// never merged into the W8a table. See api/drift_wave.go.
	s.registerDriftWave(mux)
	// W8b-narrow satellite termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#101): the 15 pinned narrow-family reads
	// register explicitly inside their own wave gate, ahead of the /api/
	// fallback — never merged into the W8a or drift tables. See
	// api/w8bnarrow_wave.go and contracts/w8b-narrow-termination.md.
	s.registerW8bNarrowWave(mux)
	// Wave-1b component-extensions termination (Refs eshu-hq/eshu#9669,
	// satellite eshu-hq/eshu-api#101, Wave-1b ruling PROCEED): the 2 pinned
	// component-extension reads register explicitly inside their own wave
	// gate, ahead of the /api/ fallback — never merged into the W8b-narrow
	// table. See api/compext_wave.go and
	// contracts/component-extension-termination.md.
	s.registerCompextWave(mux)
	// G2 reads termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#101 RE:G2V2): the 7 pinned G2 reads register
	// explicitly inside their own wave gate, ahead of the /api/ fallback —
	// never merged into any earlier table. See api/g2_wave.go and
	// contracts/g2-wave.md.
	s.registerG2Wave(mux)
	// D6 Status + SupplyChain reads termination (see api/d6_wave.go).
	s.registerD6Wave(mux)
	// W8a satellite termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#100): the 16 pinned W8a reads register explicitly
	// inside the W8a wave gate, ahead of the /api/ fallback. Under P8,
	// requireAuthGate resolves configured credentials locally and rejects
	// unresolved/missing credentials (including junk cookies) locally with
	// 401; unconfigured lanes fail closed locally with 503
	// backend_unavailable (zero outbound core HTTP relay). Each
	// trailing-slash spelling stays on the wave route for the same
	// never-split reason. See api/w8a_wave.go and
	// contracts/w8a-termination.md.
	s.registerW8aWave(mux)
	// Wave-1 Freshness reads termination (Refs eshu-hq/eshu#9669, D13
	// tracker eshu-hq/eshu#10491): the 3 pinned Freshness GETs register
	// explicitly inside the wave gate, ahead of the /api/ fallback. See
	// api/freshness_wave.go.
	s.registerFreshnessWave(mux)
	// Wave-2 Content point reads termination (Refs eshu-hq/eshu#9669,
	// D13 tracker eshu-hq/eshu#10491): the 3 pinned Content POSTs register
	// explicitly inside the wave gate, ahead of the /api/ fallback. See
	// api/content_wave.go.
	s.registerContentPointReads(mux)
	// W4 Content search termination (Refs eshu-hq/eshu#9669, satellite
	// eshu-hq/eshu-api#111): the 4 pinned search POSTs register explicitly
	// inside their own wave gate, ahead of the /api/ fallback — never merged
	// into the Wave-2 point-read table. See api/content_search_wave.go.
	s.registerContentSearchWave(mux)
	// Epic #12229 and #12308 read routes mirrored at go/coreserve v0.9.11
	// (six read routes: deployed-infrastructure, deployment-config query,
	// cloud DNS records, cloud resource summary, and Terraform
	// provider/module catalog). See api/coreserve_v0911_routes.go.
	s.registerV0911ReadRoutes(mux)
	// Wave 2B (#12306/#12396) graph-only read routes mirrored at
	// go/coreserve v0.9.12 behind ESHU_API_IMPACT_COMPUTE (toxic
	// combinations and host blast radius). See
	// api/coreserve_v0912_routes.go.
	s.registerV0912ReadRoutes(mux)
	// Wave 2B (#12405/#12406) graph-only read route mirrored at
	// go/coreserve v0.9.13 behind ESHU_API_IMPACT_COMPUTE (cloud
	// security findings). See api/coreserve_v0913_routes.go.
	s.registerV0913ReadRoutes(mux)
	// Wave 2A (#12417/#12418, eshu-api#840) DevSecOps security read
	// routes mirrored at go/coreserve v0.9.14: findings/summary behind
	// ESHU_API_IMPACT_COMPUTE, and cve/{cve_id}/correlation, posture,
	// and remediation/top-actions behind ESHU_API_SUPPLY_CHAIN_COMPUTE.
	// See api/coreserve_v0914_routes.go.
	s.registerV0914ReadRoutes(mux)
	// go/coreserve v0.9.14 live Kubernetes read routes (#12232/#12426):
	// resources, resources/summary, and topology/{object_id} behind
	// ESHU_API_KUBERNETES_COMPUTE. See api/coreserve_v0914_k8s_routes.go.
	s.registerV0914KubernetesReadRoutes(mux)
	// go/coreserve v0.9.18 fleet observability and PagerDuty read routes
	// (#12237/#12238): dashboards, rules, and signals behind
	// ESHU_API_OBSERVABILITY_COMPUTE, and incidents, services,
	// escalation-policies, and oncall behind ESHU_API_INCIDENT_COMPUTE.
	// See api/coreserve_v0918_routes.go.
	s.registerV0918ReadRoutes(mux)
	// go/coreserve v0.9.19 batch resource ownership resolution route
	// (#12459/#12463): POST /api/v0/ownership/resolve behind
	// ESHU_API_CODEOWNERS_COMPUTE. See api/coreserve_v0919_routes.go.
	s.registerV0919ReadRoutes(mux)
	// go/coreserve v0.9.20 Wave 3 (#12458/#12514) DevSecOps cloud posture,
	// remediation progress, Trusted Advisor, and SSM host summary routes:
	// GET /api/v0/cloud/ssm-host-inventory/summary behind
	// ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE, and six security routes
	// behind ESHU_API_SUPPLY_CHAIN_COMPUTE. See
	// api/coreserve_v0920_wave3_routes.go.
	s.registerV0920Wave3Routes(mux)
	// go/coreserve v0.9.20 Wave 2-B (#12645/#12672) graph-only repository
	// working-context route behind ESHU_API_REPOSITORIES_COMPUTE. See
	// api/coreserve_v0920_working_context_routes.go.
	s.registerV0920WorkingContextRoutes(mux)
	// go/coreserve v0.9.20 Wave 2-D (#12675/#12685) bounded ecosystem
	// dependency-graph route behind ESHU_API_ECOSYSTEM_COMPUTE. See
	// api/coreserve_v0920_ecosystem_dependency_graph_routes.go.
	s.registerV0920EcosystemDependencyGraphRoutes(mux)
	// go/coreserve v0.9.20 migration 497 (#12257/#12258/#12259) read-model
	// routes: SBOM components and code/secret scanning alerts behind
	// ESHU_API_SUPPLY_CHAIN_COMPUTE, and CI/CD runs and deployments behind
	// ESHU_API_CICD_COMPUTE. See api/coreserve_v0920_readmodel_routes.go.
	s.registerV0920ReadModelRoutes(mux)
	// go/coreserve v0.9.22 Goal 5 (#12262/#12263/#12264) search and
	// read-model routes: Vault structural inventory behind
	// ESHU_API_SECRETS_IAM_COMPUTE, documentation search behind
	// ESHU_API_DOCUMENTATION_COMPUTE, and Jira work-items list and detail
	// behind ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE. See
	// api/coreserve_v0922_goal5_routes.go.
	s.registerV0922Goal5Routes(mux)
	// go/coreserve v0.9.22 at eshu/go 527a1f832f68 graph-only posture
	// routes: replatforming posture and rogue resources behind
	// ESHU_API_IAC_COMPUTE (findings lane, graph leg), and security-group
	// posture and per-resource remediation behind ESHU_API_IMPACT_COMPUTE.
	// See api/coreserve_v0922_posture_routes.go.
	s.registerV0922PostureRoutes(mux)
	// go/coreserve v0.9.22 at eshu/go 41a6b4128aeb Wave 2 security triage
	// routes: findings coverage matrix and bounded CloudTrail activity
	// summaries behind ESHU_API_IMPACT_COMPUTE (impact lane, DB + graph).
	// See api/coreserve_v0922_security_triage_routes.go.
	s.registerV0922SecurityTriageRoutes(mux)
	// go/coreserve v0.9.24 cloud read routes (eshu#13059/#13061/#13062):
	// resource-types and per-resource relationships behind
	// ESHU_API_CLOUD_RESOURCES_COMPUTE (dual-store cloud lane), and
	// security-group rules behind ESHU_API_IMPACT_COMPUTE (graph-only,
	// telemetry family "security"). See api/coreserve_v0924_routes.go.
	s.registerV0924ReadRoutes(mux)
	// D2 wave-public carve-out (core-public parity, Refs
	// eshu-hq/eshu-api#164): the pre-auth documentation routes register
	// explicitly OUTSIDE any gate, ahead of the /api/ fallback. Docs and
	// redoc serve compiled shells locally (each trailing-slash spelling
	// stays on the carve-out — disclosed in contracts/leafb-native-now.md).
	// The assembled spec serves compiled constants the same way (exact path
	// only: the slash twin hits the /api/ fallback behind requireAuthGate,
	// answering 401 for unauthenticated callers and local 503
	// backend_unavailable with details.reason=unconfigured for authorized
	// callers, with zero outbound core HTTP relay). The two login-picker
	// reads are mounted above. No other /api/* route leaves the gate in this
	// lane.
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
			// compiled constants locally with zero outbound HTTP.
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
	// Catch-all /api/ fallback (see dispatch.go): gated locally by
	// requireAuthGate (401 on missing/unresolved credentials) and fails
	// closed locally with 503 backend_unavailable
	// (details.reason=unconfigured) with zero outbound core HTTP relay.
	mux.Handle("/api/", s.instrumented(viaFallback, s.requireAuthGate(http.HandlerFunc(s.dispatch))))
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
