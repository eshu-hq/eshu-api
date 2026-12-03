// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence investigate P-READ proof (satellite
// eshu-hq/eshu-api#381, epic #69): the shared-key ON success emits
// postgresql/read spans from the production connector path (the
// scripted database emits none), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls. The
// harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.

import (
	"database/sql"
	"net/http"
	"testing"
)

// TestCodeDivergenceInvestigateProofRead is the P-READ proof for
// the investigate lane: the shared-key ON success emits
// postgresql/read spans from the satellite span path and every leg
// has zero core-origin calls.
func TestCodeDivergenceInvestigateProofRead(t *testing.T) {
	t.Parallel()

	d := &codeDivergenceInvestigateDB{}
	db := sql.OpenDB(codeDivergenceInvestigateSpanConnector{inner: d})
	t.Cleanup(func() { _ = db.Close() })
	handler := codeDivergenceInvestigateLaneHandler(t, db)

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeDivergenceInvestigateCompute(true).
		WithCodeDivergenceInvestigateHandler(handler)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, counter, rec, []ProofCase{
		{
			Name: "investigate local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceInvestigatePath, Credential: "valid", Body: codeDivergenceInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "investigate denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceInvestigatePath, Credential: "missing", Body: codeDivergenceInvestigateCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
