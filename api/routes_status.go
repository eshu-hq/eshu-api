// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Status, supply-chain core, W8a, and freshness route registration
// (formerly the D6, W8a, and Wave-1 freshness waves, eshu#9669).

const (
	d6ServeGated        = "gated"
	w8aServeGated       = "gated"
	freshnessServeGated = "gated"
)

const (
	freshnessChangedSincePath        = "/api/v0/freshness/changed-since"
	freshnessGenerationsPath         = "/api/v0/freshness/generations"
	freshnessServiceChangedSincePath = "/api/v0/freshness/services/changed-since"
)

type d6Route struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var d6Wave = []d6Route{
	{Method: "GET", Path: "/api/v0/collector-readiness", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/collector_readiness.go"},
	{Method: "GET", Path: "/api/v0/collectors", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/index-status", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_extra_reads.go"},
	{Method: "GET", Path: "/api/v0/ingesters", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/ingesters/{ingester}", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/status/collector-readiness", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/collector_readiness.go"},
	{Method: "GET", Path: "/api/v0/status/collectors", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/status/freshness-causality", Family: "status", Serve: d6ServeGated, Fragment: "paths/freshness/causality.go"},
	{Method: "GET", Path: "/api/v0/status/index", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_extra_reads.go"},
	{Method: "GET", Path: "/api/v0/status/ingesters", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/status/ingesters/{ingester}", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/status/operations", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/operations.go"},
	{Method: "GET", Path: "/api/v0/status/operator-control-plane", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/operator_control_plane.go"},
	{Method: "GET", Path: "/api/v0/status/pipeline", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/status_reads.go"},
	{Method: "GET", Path: "/api/v0/status/semantic-extraction", Family: "status", Serve: d6ServeGated, Fragment: "paths/status/semantic.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/advisories", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/advisory_catalog.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/advisories/evidence", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/advisory_evidence.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/container-images/identities", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/container_images.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/container-images/identities/count", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/container_image_identity_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/container-images/identities/inventory", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/container_image_identity_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/impact/explain", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/impact_explain.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/impact/findings", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/impact_findings.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/impact/findings/count", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/impact_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/impact/inventory", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/impact_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/sbom-attestations/attachments", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/sbom_attestations.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/sbom-attestations/attachments/count", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/sbom_attestation_attachment_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/sbom-attestations/attachments/inventory", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/sbom_attestation_attachment_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/security-alerts/reconciliations", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/security_alerts.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/security-alerts/reconciliations/count", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/security_alert_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/security-alerts/reconciliations/inventory", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/security_alert_aggregate.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/vulnerabilities/{advisory_id}", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/advisory_evidence.go"},
	{Method: "GET", Path: "/api/v0/supply-chain/vulnerability-scanner/contract", Family: "supply_chain", Serve: d6ServeGated, Fragment: "paths/supply/chain/vulnerability_scanner_contract.go"},
}

type w8aRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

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

type freshnessRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var freshnessWave = []freshnessRoute{
	{Method: "GET", Path: freshnessChangedSincePath, Family: "freshness", Serve: freshnessServeGated, Fragment: "paths/freshness/changed_since.go"},
	{Method: "GET", Path: freshnessGenerationsPath, Family: "freshness", Serve: freshnessServeGated, Fragment: "paths/freshness/generations.go"},
	{Method: "GET", Path: freshnessServiceChangedSincePath, Family: "freshness", Serve: freshnessServeGated, Fragment: "paths/freshness/service_changed_since.go"},
}

// registerStatusRoutes mounts status, supply-chain core, W8a, and freshness
// routes, each with its trailing-slash twin.
func (s *Server) registerStatusRoutes(mux *http.ServeMux) {
	for _, entry := range d6Wave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.d6ReadGate(http.HandlerFunc(s.d6WaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range w8aWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.w8aWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range freshnessWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.freshnessReadGate(http.HandlerFunc(s.freshnessWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
