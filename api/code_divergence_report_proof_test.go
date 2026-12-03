// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Code-divergence report P-READ proof (satellite
// eshu-hq/eshu-api#382, epic #69): the shared-key ON success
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

// TestCodeDivergenceReportProofRead is the P-READ proof for the
// report lane: the shared-key ON success emits postgresql/read
// spans from the satellite span path and every leg has zero
// core-origin calls.
func TestCodeDivergenceReportProofRead(t *testing.T) {
	t.Parallel()

	d := &codeDivergenceReportDB{}
	db := sql.OpenDB(codeDivergenceReportSpanConnector{inner: d})
	t.Cleanup(func() { _ = db.Close() })
	handler := codeDivergenceReportLaneHandler(t, db)

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeDivergenceReportCompute(true).
		WithCodeDivergenceReportHandler(handler)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, counter, rec, []ProofCase{
		{
			Name: "report local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceReportPath, Credential: "valid", Body: codeDivergenceReportCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 6, Max: 6}},
		},
		{
			Name: "report denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeDivergenceReportPath, Credential: "missing", Body: codeDivergenceReportCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
