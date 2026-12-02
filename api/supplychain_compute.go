// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

// Supply-chain flag-gated local compute (epic #69): the L-SCAN
// pilot (eshu-hq/eshu-api#311) wired the vulnerability-scanner
// contract route; L-ADV (eshu-hq/eshu-api#295, #296, #310) extends
// this seam with the three advisory reads, and L-CIMG
// (eshu-hq/eshu-api#297, #298, #299) with the three container-image
// identity reads, and L-IMPACT (eshu-hq/eshu-api#300, #301, #302,
// #303) with the four impact reads, L-SBOM
// (eshu-hq/eshu-api#304, #305, #306) with the three SBOM-attestation
// attachment reads, and L-SECALERT (eshu-hq/eshu-api#307, #308,
// #309) with the three security-alert reconciliation reads, on
// the same store-ready gate.
// The routes keep their D6
// wave entries (api/d6_wave.go) and the registerD6Wave loop picks
// their terminals through d6WaveTerminal, behind the untouched D6
// wave gate — the delta-union shape (api/delta_union_compute.go).
//
// Flag OFF (default) is byte-for-byte today's behavior: the terminal
// is serveD6Terminated, the core forward, and the library is never
// touched. Flag ON serves the shared-key class locally: the pinned
// coreserve library mux (NewCoreServeMux over CoreServeDeps, built
// by cmd/eshu-api/supplychain_boot.go) answers in-process with zero
// core-origin HTTP calls — one extracted implementation, no fork of
// the handlers or their payloads (ADR-0002 section 2). ON never
// falls back to core: a missing library answers the local 503, never
// the relay (ADR-0002 binary ownership).
//
// The scanner-contract handler is static (no store port;
// contracts/upstream/supply-chain-read-wire-shapes.txt): a mux built
// with DB nil answers it correctly. The advisory handlers are
// store-backed — NewCoreServeMux builds advisory.CatalogStore and
// advisory.EvidenceStore from CoreServeDeps.DB — and settled
// empirically against coreserve v0.4.1 a DB-nil mux answers the
// three advisory routes with the library's own store-down 500
// ("advisory catalog read failed" and its siblings), not the dest
// lanes' not-configured 503. So the seam splits the seventeen wired
// routes by store need: the boot builds ONE mux (DB = the probed
// supplyread reader pool when one is configured, nil otherwise) and
// reports it through WithSupplyChainStoreReady; flag-ON store-backed
// calls (the three advisory, three container-image, four impact,
// three SBOM-attestation attachment, and three security-alert
// reconciliation routes) reach
// the library only when the store is ready, and otherwise answer
// the lane's local 503 before the library is touched, while the
// static route serves from either mux. Empty
// deps would answer anonymously (the library's dev mode), so the
// boot attaches a mux only with an enforcement source. The request
// reaches the library with its credential intact — the D6 gate
// already judged the shared key, and the library's own auth chain
// re-judges it identically, the way the auth-G6 lanes hand requests
// to their muxes (serveAuthLibraryLocal).
//
// Foreign credential classes still reach core through d6ReadGate,
// exactly as on every sibling lane; the census claim covers the
// shared-key class only. The trailing-slash spellings ride the same
// terminals and the library 404s them exactly as core does today
// (pinned by the differential parity suites).

// SupplyChainComputeEnvVar is the supply-chain compute flag. Read
// once at boot by cmd/eshu-api; unset or any other value keeps the
// family on its core forwards. "1" or "true" (trimmed,
// case-insensitive) switches the wired routes' shared-key class to
// local computation. It is deliberately not the G1-G7 auth compute
// flag nor the delta-union flag: rollback is this one boolean.
const SupplyChainComputeEnvVar = "ESHU_API_SUPPLY_CHAIN_COMPUTE"

// supplyChainScannerContractPath is the route path the D6 wave
// carries for the L-SCAN pilot (#311).
const supplyChainScannerContractPath = "/api/v0/supply-chain/vulnerability-scanner/contract"

// Store-backed route paths the D6 wave carries for L-ADV (#295,
// #296, #310). They reach the library only when the boot reports
// the reader store ready; otherwise the local lane answers its 503.
const (
	supplyChainAdvisoriesPath = "/api/v0/supply-chain/advisories"
	supplyChainEvidencePath   = "/api/v0/supply-chain/advisories/evidence"
	supplyChainVulnDetailPath = "/api/v0/supply-chain/vulnerabilities/{advisory_id}"
)

// Store-backed route paths the D6 wave carries for L-CIMG (#297,
// #298, #299): the container-image identity list, count, and
// inventory reads, behind the same store-ready gate as L-ADV.
const (
	supplyChainContainerIdentitiesPath = "/api/v0/supply-chain/container-images/identities"
	supplyChainContainerCountPath      = "/api/v0/supply-chain/container-images/identities/count"
	supplyChainContainerInventoryPath  = "/api/v0/supply-chain/container-images/identities/inventory"
)

// Store-backed route paths the D6 wave carries for L-IMPACT
// (#300, #301, #302, #303): the impact explanation, findings list,
// findings count, and grouped inventory reads, behind the same
// store-ready gate as L-ADV and L-CIMG.
const (
	supplyChainImpactExplainPath   = "/api/v0/supply-chain/impact/explain"
	supplyChainImpactFindingsPath  = "/api/v0/supply-chain/impact/findings"
	supplyChainImpactCountPath     = "/api/v0/supply-chain/impact/findings/count"
	supplyChainImpactInventoryPath = "/api/v0/supply-chain/impact/inventory"
)

// Store-backed route paths the D6 wave carries for L-SBOM
// (#304, #305, #306): the SBOM-attestation attachment list, count,
// and inventory reads, behind the same store-ready gate.
const (
	supplyChainSBOMAttachmentsPath = "/api/v0/supply-chain/sbom-attestations/attachments"
	supplyChainSBOMCountPath       = "/api/v0/supply-chain/sbom-attestations/attachments/count"
	supplyChainSBOMInventoryPath   = "/api/v0/supply-chain/sbom-attestations/attachments/inventory"
)

// Store-backed route paths the D6 wave carries for L-SECALERT
// (#307, #308, #309): the security-alert reconciliation list,
// count, and inventory reads, behind the same store-ready gate.
const (
	supplyChainSecurityAlertsPath          = "/api/v0/supply-chain/security-alerts/reconciliations"
	supplyChainSecurityAlertsCountPath     = "/api/v0/supply-chain/security-alerts/reconciliations/count"
	supplyChainSecurityAlertsInventoryPath = "/api/v0/supply-chain/security-alerts/reconciliations/inventory"
)

// SupplyChainRequestBudget bounds one local supply-chain library
// call end to end. It equals the relay dispatch timeout and stays
// under the server write timeout (45 s), the delta-union choice.
const SupplyChainRequestBudget = 30 * time.Second

// supplyChainBudgetRetryAfter is the Retry-After the expiry 503 carries.
const supplyChainBudgetRetryAfter = "1"

// supplyChainBudgetMessage is the fixed expiry message. It names no
// store, driver, or role.
const supplyChainBudgetMessage = "eshu-api: the supply-chain compute library did not answer within the request budget; retry"

// supplyChainRequestBudget is the budget this server applies: the
// configured field, or SupplyChainRequestBudget when it is unset.
func (s *Server) supplyChainRequestBudget() time.Duration {
	if s.supplyChainBudget > 0 {
		return s.supplyChainBudget
	}
	return SupplyChainRequestBudget
}

// SupplyChainComputeEnabled reports whether the supply-chain compute
// flag is switched on for this process. Default off: today's
// behavior.
func SupplyChainComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(SupplyChainComputeEnvVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// WithSupplyChainCompute switches the supply-chain compute flag on
// this server and returns the server for chaining. Default (zero
// value) is off: the core forward, byte for byte.
func (s *Server) WithSupplyChainCompute(on bool) *Server {
	s.supplyChainCompute = on
	return s
}

// WithSupplyChainLibrary attaches h as the flag-ON library handler
// for the wired supply-chain routes and returns the server for
// chaining. A nil h is the unconfigured lane: flag-ON calls answer
// the local 503 and never forward. Tests attach fakes.
func (s *Server) WithSupplyChainLibrary(h http.Handler) *Server {
	s.supplyChainLibrary = h
	return s
}

// WithSupplyChainStoreReady reports whether the attached library
// mux was built over a probed reader pool (CoreServeDeps.DB), so
// the store-backed routes (the three advisory, three
// container-image identity, four impact, three
// SBOM-attestation attachment, and three security-alert
// reconciliation routes) may be handed
// to it, and returns
// the server for chaining. Default (zero value) is not ready:
// flag-ON store-backed calls answer the local 503 before the
// library is touched — a DB-nil mux would answer them with the
// library's own store-down 500 — while the static
// scanner-contract route keeps serving from the same mux.
func (s *Server) WithSupplyChainStoreReady(ready bool) *Server {
	s.supplyChainStoreReady = ready
	return s
}

// d6WaveTerminal picks the terminal behind the D6 wave gate for one
// wave entry: the scanner-contract, advisory, container-image,
// impact, SBOM-attestation, and security-alert routes take the
// supply-chain flag switch, the status spellings (the ingesters
// list in api/status_compute.go, the PR1 snapshot-core and PR2
// projection spellings in api/status_snapshot_compute.go) take the
// status flag switch, and any other entry keeps the core forward.
func (s *Server) d6WaveTerminal(entry d6Route) http.HandlerFunc {
	switch entry.Path {
	case statusIngestersPath, statusIngestersAliasPath:
		return s.serveStatusIngestersRouted
	case statusCollectorsPath, statusCollectorsAliasPath:
		return s.serveStatusCollectorsRouted
	case statusIngesterDetailPath, statusIngesterDetailAliasPath:
		return s.serveStatusIngesterDetailRouted
	case statusPipelinePath:
		return s.serveStatusPipelineRouted
	case statusCollectorReadinessPath, statusCollectorReadinessAliasPath:
		return s.serveStatusCollectorReadinessRouted
	case statusFreshnessCausalityPath:
		return s.serveStatusFreshnessCausalityRouted
	case statusSemanticExtractionPath:
		return s.serveStatusSemanticExtractionRouted
	case supplyChainScannerContractPath:
		return s.serveSupplyChainScannerRouted
	case supplyChainAdvisoriesPath, supplyChainEvidencePath, supplyChainVulnDetailPath:
		return s.serveSupplyChainAdvisoryRouted
	case supplyChainContainerIdentitiesPath, supplyChainContainerCountPath, supplyChainContainerInventoryPath:
		return s.serveSupplyChainContainerRouted
	case supplyChainImpactExplainPath, supplyChainImpactFindingsPath, supplyChainImpactCountPath, supplyChainImpactInventoryPath:
		return s.serveSupplyChainImpactRouted
	case supplyChainSBOMAttachmentsPath, supplyChainSBOMCountPath, supplyChainSBOMInventoryPath:
		return s.serveSupplyChainSBOMRouted
	case supplyChainSecurityAlertsPath, supplyChainSecurityAlertsCountPath, supplyChainSecurityAlertsInventoryPath:
		return s.serveSupplyChainSecurityAlertsRouted
	default:
		return s.serveD6Terminated
	}
}

// serveSupplyChainScannerRouted is the flag switch: OFF serves the
// core forward untouched; ON serves the local lane. The two
// branches stay textually separate so the census can certify the ON
// lane core-free while the OFF lane keeps its documented forward.
func (s *Server) serveSupplyChainScannerRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainScannerLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainAdvisoryRouted is the flag switch for the three
// store-backed advisory routes, the scanner switch's sibling: OFF
// serves the core forward untouched; ON serves the local lane.
func (s *Server) serveSupplyChainAdvisoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainAdvisoryLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainScannerLocal terminates one shared-key
// scanner-contract GET locally with zero core contact.
func (s *Server) serveSupplyChainScannerLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainScannerLocalAs(w, r, true)
}

// serveSupplyChainAdvisoryLocal terminates one shared-key advisory
// GET locally with zero core contact.
func (s *Server) serveSupplyChainAdvisoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainAdvisoryLocalAs(w, r, true)
}

// serveSupplyChainContainerRouted is the flag switch for the three
// store-backed container-image identity routes, the advisory
// switch's sibling: OFF serves the core forward untouched; ON
// serves the local lane.
func (s *Server) serveSupplyChainContainerRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainContainerLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainContainerLocal terminates one shared-key
// container-image identity GET locally with zero core contact.
func (s *Server) serveSupplyChainContainerLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainContainerLocalAs(w, r, true)
}

// serveSupplyChainImpactRouted is the flag switch for the four
// store-backed impact routes, the container switch's sibling: OFF
// serves the core forward untouched; ON serves the local lane.
func (s *Server) serveSupplyChainImpactRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainImpactLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainImpactLocal terminates one shared-key impact GET
// locally with zero core contact.
func (s *Server) serveSupplyChainImpactLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainImpactLocalAs(w, r, true)
}

// serveSupplyChainSBOMRouted is the flag switch for the three
// store-backed SBOM-attestation attachment routes: OFF serves the
// core forward untouched; ON serves the local lane.
func (s *Server) serveSupplyChainSBOMRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainSBOMLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainSBOMLocal terminates one shared-key SBOM GET
// locally with zero core contact.
func (s *Server) serveSupplyChainSBOMLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainSBOMLocalAs(w, r, true)
}

// serveSupplyChainSecurityAlertsRouted is the flag switch for
// the three store-backed security-alert reconciliation routes:
// OFF serves the core forward untouched; ON serves the local
// lane.
func (s *Server) serveSupplyChainSecurityAlertsRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainSecurityAlertsLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainSecurityAlertsLocal terminates one shared-key
// security-alert reconciliation GET locally with zero core
// contact.
func (s *Server) serveSupplyChainSecurityAlertsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainSecurityAlertsLocalAs(w, r, true)
}

// serveSupplyChainSecurityAlertsLocalAs is the security-alerts
// lane's testable core: the shared local serve behind the
// store-ready gate.
func (s *Server) serveSupplyChainSecurityAlertsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, true)
}

// serveSupplyChainSBOMLocalAs is the SBOM lane's testable core:
// the shared local serve behind the store-ready gate.
func (s *Server) serveSupplyChainSBOMLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, true)
}

// serveSupplyChainImpactLocalAs is the impact lane's testable core:
// the shared local serve behind the store-ready gate, exactly as
// the advisory and container-image lanes'.
func (s *Server) serveSupplyChainImpactLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, true)
}

// serveSupplyChainContainerLocalAs is the container-image lane's
// testable core: the shared local serve behind the store-ready
// gate, exactly as the advisory lane's.
func (s *Server) serveSupplyChainContainerLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, true)
}

// serveSupplyChainScannerLocalAs is the scanner lane's testable
// core: the shared local serve with no store need.
func (s *Server) serveSupplyChainScannerLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, false)
}

// serveSupplyChainAdvisoryLocalAs is the advisory lane's testable
// core: the shared local serve behind the store-ready gate.
func (s *Server) serveSupplyChainAdvisoryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveSupplyChainLocalAs(w, r, allScopes, true)
}

// serveSupplyChainLocalAs is the testable core of the local lane;
// allScopes is the resolved caller scope (always true behind the
// wave gate today) and needsStore splits the store-backed routes
// from the static one. Order mirrors serveD6TerminatedAs:
// unconfigured origin, family authorizer, then the library under
// the request budget — reached on a store-backed route only when
// the boot reported the reader store ready. The dispatch outcome
// is filed from the answer actually written.
func (s *Server) serveSupplyChainLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, needsStore bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeD6SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden),
			d6FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	library := s.supplyChainLibrary
	if library == nil || (needsStore && !s.supplyChainStoreReady) {
		// The store-backed routes stop here when the boot built the
		// mux without a probed reader pool: handing the request to a
		// DB-nil mux would leak the library's store-down 500 where
		// every sibling lane answers this not-configured 503.
		s.dispatchLocalOutcome(r, outcomeLocal503, time.Since(start))
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: supply-chain compute is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.supplyChainRequestBudget())
	defer cancel()
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	library.ServeHTTP(sw, r.WithContext(ctx))
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The library returned without writing after the request
		// budget expired: answer the lane's retryable 503 (the auth
		// read lane's answerIfExpired shape) instead of filing
		// local_ok on an implicit empty 200. A canceled caller is
		// not an expiry, so a no-write return under a live budget
		// keeps today's pass-through. The answer goes through the
		// status writer so the dispatch outcome files from the real
		// answer, the delta-union shape.
		sw.Header().Set("Retry-After", supplyChainBudgetRetryAfter)
		writeBackendUnavailable(sw, r, supplyChainBudgetMessage, reasonTimeout)
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}

// fileSupplyChainOutcome files the native-lane dispatch outcome
// from the answer the lane wrote, with the local latency: a 503
// carrying Retry-After is local_retryable_503, any other 503
// local_503, and every other answer local_ok. No core answered, so
// the core latency stays zero. No failure reason is filed: the
// delta-union read lane shape, not the auth lane's timeout line.
func (s *Server) fileSupplyChainOutcome(r *http.Request, sw *supplyChainStatusWriter, elapsed time.Duration) {
	outcome, retryAfter := outcomeLocalOK, false
	if sw.status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// supplyChainStatusWriter passes every call straight through to the
// client writer and remembers the first status and the Retry-After
// header the lane writes, without buffering the body, so the
// dispatch outcome files from the real answer.
type supplyChainStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *supplyChainStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *supplyChainStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the client writer to http.ResponseController.
func (w *supplyChainStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
