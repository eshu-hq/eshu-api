// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence findings P-READ proof (satellite
// eshu-hq/eshu-api#380, epic #69): the shared-key ON success
// emits postgresql/read spans from the production connector path
// (the scripted database emits none), the credential-less denial
// stays span-silent, and every leg has zero core-origin calls.
// The harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.

import (
	"database/sql"
	"net/http"
	"testing"
)

// TestCodeDivergenceFindingsProofRead is the P-READ proof for the
// findings lane: the shared-key ON success emits postgresql/read
// spans from the satellite span path and every leg has zero
// core-origin calls.
func TestCodeDivergenceFindingsProofRead(t *testing.T) {
	t.Parallel()

	d := &codeDivergenceFindingsDB{}
	db := sql.OpenDB(codeDivergenceFindingsSpanConnector{inner: d})
	t.Cleanup(func() { _ = db.Close() })
	handler := codeDivergenceFindingsLaneHandler(t, db)

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeDivergenceFindingsCompute(true).
		WithCodeDivergenceFindingsHandler(handler)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, counter, rec, []ProofCase{
		{
			Name: "findings local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceFindingsPath, Credential: "valid", Body: codeDivergenceFindingsCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "findings denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceFindingsPath, Credential: "missing", Body: codeDivergenceFindingsCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
