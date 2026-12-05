// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Terraform config-vs-state drift read on the findings lane
// (eshu-hq/eshu-api#444; census docs/decisions/terraform-drift-census.md).
// POST /api/v0/terraform/config-state-drift/findings flips behind
// ESHU_API_TERRAFORM_DRIFT_COMPUTE; it keeps its W8a wave entry
// (api/w8a_wave.go) and the untouched w8aReadGate, and w8aWaveTerminal
// hands it here through findingsTerminal.
//
// Upstream (internal/query/terraform/drift/handler.go and
// internal/storage/postgres/terraform_config_state_drift_findings.go)
// reads only Postgres (two read-only SELECTs over public.fact_records
// and public.ingestion_scopes) with zero Graph/Neo4j calls and zero
// writes, so the local terminal requires DB readiness and does not
// require the graph runner (serveFindingsLocalAs(..., true, true, false)).

// terraformDriftFindingsPath is the flipped Terraform drift path.
const terraformDriftFindingsPath = "/api/v0/terraform/config-state-drift/findings"

// terraformDriftTerminal is the Terraform drift selector: one case per
// flipped route, nil for every other path. The slash twin rides the
// same terminal (registerW8aWave mounts both on the same handler), and
// when ESHU_API_TERRAFORM_DRIFT_COMPUTE is enabled the library 404s the
// trailing slash identically to core forward.
func (s *Server) terraformDriftTerminal(path string) http.HandlerFunc {
	switch path {
	case terraformDriftFindingsPath:
		return s.serveTerraformDriftFindingsRouted
	default:
		return nil
	}
}

// serveTerraformDriftFindingsRouted is the flag switch: OFF serves the
// W8a core forward untouched; ON serves the local lane. The two
// branches stay in separate methods so TestZeroCore claims can certify
// the ON closure core-free.
func (s *Server) serveTerraformDriftFindingsRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.TerraformDrift {
		s.serveTerraformDriftFindingsLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

// serveTerraformDriftFindingsLocal serves one shared-key POST locally
// via the findings reader pool with zero core contact and no Graph/Neo4j
// requirement.
func (s *Server) serveTerraformDriftFindingsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
