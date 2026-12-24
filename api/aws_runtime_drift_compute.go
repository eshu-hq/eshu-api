// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// AWS runtime-drift findings on the findings lane (eshu-hq/eshu-api#369;
// epic #69). POST /api/v0/aws/runtime-drift/findings flips behind
// ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE: it keeps its W8a wave entry
// (api/w8a_wave.go) and untouched w8aReadGate, and w8aWaveTerminal hands
// it here through findingsTerminal. Keeping its own selector leaves
// iacTerminal (api/findings_iac.go) untouched for the RequireAuth IaC
// routes.
//
// The route is PG-only (two statements on the shared findings reader
// pool: count and list over fact_records joined to ingestion_scopes,
// zero graph leg). needsDB is mandatory because coreserve panics when
// deps.DB is nil inside PostgresIaCManagementStoreWithReadStore;
// needsGraph is false so an unready graph never 503s this route.

// Flipped AWS runtime-drift route path.
const awsRuntimeDriftFindingsPath = "/api/v0/aws/runtime-drift/findings"

// awsRuntimeDriftTerminal is the AWS runtime-drift findings selector:
// one case for POST /api/v0/aws/runtime-drift/findings, nil for every
// other path. The trailing-slash twin rides the same terminal
// (registerW8aWave mounts both on the same handler) and the library
// 404s it exactly as the core forward does.
func (s *Server) awsRuntimeDriftTerminal(path string) http.HandlerFunc {
	switch path {
	case awsRuntimeDriftFindingsPath:
		return s.serveAWSRuntimeDriftFindingsLocal
	default:
		return nil
	}
}

// serveAWSRuntimeDriftFindingsLocal serves one shared-key POST with
// zero core contact: PG-legged (needsDB=true, mandatory because
// coreserve's management store panics on a nil DB) and graph-free
// (needsGraph=false).
func (s *Server) serveAWSRuntimeDriftFindingsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
