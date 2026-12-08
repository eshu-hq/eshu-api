// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
)

// W8a satellite termination (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#100, D13 tracker eshu-hq/eshu#10491). This file
// owns the frozen wave table: the 16 routes the seven deliberate
// pins cover. The behavior lives in w8a_terminate.go; the proofs in
// w8a_conformance_test.go, w8a_auth_test.go, the w8a parity suites,
// and w8a_latency_test.go; the spec posture in
// openapi/spec_w8a_test.go; the record in
// contracts/w8a-termination.md.
//
// Production binding (post-P8, ADR-0002 Phase P8 `#818`): dest owns
// the route (caller gate, family authorizer, response mapping) and
// answers locally — no versioned core read port, no forwarded
// credential, no negotiation headers, and no core-side backstop
// re-judging any call. The shared-key (AllScopes) class terminates on
// the local terminal; credential classes dest cannot resolve fail
// closed at the wave gate (the gate 401, zero core contact); and
// credential-less callers keep the standing dest 401. That binding is
// the terminated leg. The flag-on local terminals (the three status
// rows, the five secrets/IAM GETs, terraform drift, AWS runtime
// drift, and metrics timeseries, see registerW8aWave) run core's
// library handlers inside eshu-api over dest handles instead.
//
// Transport pins (recorded byte-identical at the core HEAD
// eshu-hq/eshu#e504e328a7, re-verified in-lane with zero drift since
// each pin merge):
//   - SecretsIAMReadAdmission v0
//     (contracts/secretsiam-read-admission.md) covers the 5
//     secrets/IAM rows.
//   - StatusGovernanceReadAdmission v0
//     (contracts/status-governance-read-admission.md) covers the
//     governance row's Summary leg; the snapshot leg rides the
//     already-recorded StatusReadAdmission v0.
//   - StatusHostedReadinessReadAdmission v0
//     (contracts/status-hosted-readiness-read-admission.md) covers
//     the hosted-readiness row's graph legs; the snapshot leg rides
//     StatusReadAdmission v0.
//   - IaCReadAdmission v0 (contracts/iac-read-admission.md) covers
//     the 5 IaC rows.
//   - MetricsReadAdmission v0 (contracts/metrics-read-admission.md)
//     covers the metrics row.
//   - SemanticSearchReadAdmission v0
//     (contracts/semantic-search-read-admission.md) covers the
//     semantic row.
//   - TerraformDriftReadAdmission v0
//     (contracts/terraform-drift-read-admission.md) covers the
//     terraform row.
// The answer-narration row clears on StatusReadAdmission v0 alone:
// NarrationPosture is a handler func field, not a port — it is
// dest-supplied via coreserve.BuildAsk on the flag-on local lane
// (ESHU_API_STATUS_COMPUTE=1, zero PG/Graph handles) and answers
// serveW8aTerminated (the terminated local 503, zero core contact)
// with the flag off. The minting rule forbids
// inventing pins beyond these; the S3 external-principal grant leg
// stays OUT of the secrets pin and answers the terminated local 503
// with the flag off (with ESHU_API_SECRETS_IAM_COMPUTE on, the pinned library
// handler blends it over the dest graph adapter, still unpinned);
// the suppressions mutation stays out via SuppressionAdmission;
// Compare terminated in its gap-04 lane (see api/compare_wave.go).
//
// Scoping line (hard, from the pin contracts and the arbiter W8a
// ruling): recording a pin whole never authorizes terminating routes
// beyond these 16. The IaC legs outside the W3 IaC-6 slice, the
// index-status Neo4j-count legs, and the impact packet terminate with
// the reason disclosed per route in the contract (own lane or the
// dispatch catch-all local 503 — post-P8 nothing stays relay); unused pin
// methods (the IaC Run/Summary/Reachability trio on these routes)
// stay unconsumed. (GET /api/v0/iac/resources terminated natively in
// the W3 lane on its own supplemental pin; the two drift routes
// terminate natively in the Wave-4 Drift lane on the CloudRuntimeDrift
// pin — see api/drift_wave.go; POST /api/v0/code/call-graph/metrics
// terminated natively in the Wave-7 G-a lane on the CodeGraph pin —
// see api/code_graph_wave.go.)
//
// The route stays inside RequireAuth: the wave gate below answers
// every credential shape (shared-key terminate, foreign-class local
// 401, credential-less 401), so no keyless caller gains a new public
// surface here. There is no public carve-out in this lane — every
// W8a read is an authed reader-port read.

// W8a satellite serve kind. Every W8a route is wave-gated:
// shared-key callers terminate, unresolvable credential classes fail
// closed locally at w8aReadGate (the gate 401, zero core contact),
// and credential-less callers (and junk-cookie carriers) keep the
// standing dest 401.
const w8aServeGated = "gated"

// w8aRoute is one frozen W8a wave entry: the exact cross-repo
// surface this lane terminates. Method+Path+Family mirror the
// CUTOVER rows; Serve tells the router how this lane serves it;
// Fragment names the core-side Decision 5(c) fragment the follow-up
// spec-port lane will vendor — this lane ports no fragment (the
// spec absences stay disclosed, see contracts/w8a-termination.md),
// so the field carries the core path, not a satellite one.
type w8aRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

// w8aWave is the frozen W8a termination target: the 16 routes behind
// the seven W8a pins. TestW8aWaveFrozen pins it entry by entry; a
// wave change moves the ownership map, the fragments, and this
// mirror together.
var w8aWave = []w8aRoute{
	{Method: "GET", Path: "/api/v0/secrets-iam/identity-trust-chains", Family: "secrets_iam", Serve: w8aServeGated, Fragment: "paths/infrastructure/secrets_iam.go"},
	{Method: "GET", Path: "/api/v0/secrets-iam/privilege-posture-observations", Family: "secrets_iam", Serve: w8aServeGated, Fragment: "paths/infrastructure/secrets_iam.go"},
	{Method: "GET", Path: "/api/v0/secrets-iam/secret-access-paths", Family: "secrets_iam", Serve: w8aServeGated, Fragment: "paths/infrastructure/secrets_iam.go"},
	{Method: "GET", Path: "/api/v0/secrets-iam/posture-gaps", Family: "secrets_iam", Serve: w8aServeGated, Fragment: "paths/infrastructure/secrets_iam.go"},
	{Method: "GET", Path: "/api/v0/secrets-iam/posture-summary", Family: "secrets_iam", Serve: w8aServeGated, Fragment: "paths/infrastructure/secrets_iam.go"},
	{Method: "GET", Path: "/api/v0/status/governance", Family: "status", Serve: w8aServeGated, Fragment: "paths/status/governance.go"},
	{Method: "GET", Path: "/api/v0/status/answer-narration", Family: "status", Serve: w8aServeGated, Fragment: "paths/status/answer_narration.go"},
	{Method: "GET", Path: "/api/v0/status/hosted-readiness", Family: "status", Serve: w8aServeGated, Fragment: "paths/status/hosted_readiness.go"},
	{Method: "POST", Path: "/api/v0/aws/runtime-drift/findings", Family: "iac", Serve: w8aServeGated, Fragment: "paths/cloud/aws_runtime_drift.go"},
	{Method: "GET", Path: "/api/v0/replatforming/selectors", Family: "iac", Serve: w8aServeGated, Fragment: "paths/iac/replatforming_selectors.go"},
	{Method: "POST", Path: "/api/v0/replatforming/rollups", Family: "iac", Serve: w8aServeGated, Fragment: "paths/iac/replatforming_rollups.go"},
	{Method: "POST", Path: "/api/v0/replatforming/plans", Family: "iac", Serve: w8aServeGated, Fragment: "paths/iac/replatforming.go"},
	{Method: "POST", Path: "/api/v0/replatforming/ownership-packets", Family: "iac", Serve: w8aServeGated, Fragment: "paths/iac/replatforming_ownership.go"},
	{Method: "GET", Path: "/api/v0/metrics/timeseries", Family: "metrics", Serve: w8aServeGated, Fragment: "paths/status/metrics.go"},
	{Method: "POST", Path: "/api/v0/search/semantic", Family: "semantic_search", Serve: w8aServeGated, Fragment: "paths/search/semantic.go"},
	{Method: "POST", Path: "/api/v0/terraform/config-state-drift/findings", Family: "terraform", Serve: w8aServeGated, Fragment: "paths/iac/terraform_config_state_drift.go"},
}

// registerW8aWave mounts the W8a termination wave ahead of the /api/
// dispatch catch-all: shared-key callers terminate, foreign classes
// fail closed locally at w8aReadGate (the gate 401, zero core
// contact), credential-less callers keep the standing 401, and
// each slash twin rides along never-split. Lives here (not in
// routes()) so the shared router stays under the file-size cap.
// Terminals come from w8aWaveTerminal (api/status_compute.go):
// the three status spellings swap their terminals behind
// ESHU_API_STATUS_COMPUTE (serveStatusGovernanceRouted, see
// api/status_governance_compute.go; serveStatusHostedReadinessRouted,
// see api/status_graph_compute.go; serveStatusAnswerNarrationRouted,
// see api/status_answer_narration_compute.go). The five secrets/IAM GETs go
// through findingsTerminal's selector, which serves them locally
// behind ESHU_API_SECRETS_IAM_COMPUTE (api/secretsiam_compute.go)
// and keeps serveW8aTerminated with the flag off. Every other entry keeps
// serveW8aTerminated (the terminated local 503).
func (s *Server) registerW8aWave(mux *http.ServeMux) {
	for _, entry := range w8aWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.w8aWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
