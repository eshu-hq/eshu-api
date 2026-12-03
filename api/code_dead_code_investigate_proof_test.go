// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// deadCodeInvestigateComputeProofHandler is the production pair
// over a scripted database: core's real content reader on a pool
// whose connector is the span connector, mounted through coreserve
// — the wiring the boot builds, minus the pgx dial. Every span the
// proof counts comes from the connector; the scripted database
// emits none.
func deadCodeInvestigateComputeProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &deadCodeInvestigateComputeDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCodeInvestigate(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCodeInvestigate: %v", err)
	}
	return mux
}

// TestDeadCodeInvestigateProofRead is the P-READ proof for the
// investigate lane: the shared-key ON success emits
// postgresql/read spans from the production connector path (the
// scripted database emits none), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls. The
// harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.
func TestDeadCodeInvestigateProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithDeadCodeInvestigateCompute(true).
		WithDeadCodeInvestigateHandler(deadCodeInvestigateComputeProofHandler(t))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	statements := deadCodeInvestigateComputeCanonicalStatements(t)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "dead-code investigate local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeInvestigatePath, Credential: "valid", Body: deadCodeInvestigateComputeCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: statements, Max: statements}},
		},
		{
			Name: "dead-code investigate denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeInvestigatePath, Credential: "missing", Body: deadCodeInvestigateComputeCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
