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

// deadCrossRepoComputeProofHandler is the production pair over a
// scripted database: core's real content reader on a pool whose
// connector is the span connector, mounted through coreserve — the
// wiring the boot builds, minus the pgx dial. Every span the proof
// counts comes from the connector; the scripted database emits
// none.
func deadCrossRepoComputeProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &deadCrossRepoComputeDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCodeCrossRepo(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCodeCrossRepo: %v", err)
	}
	return mux
}

// TestDeadCodeCrossRepoProofRead is the P-READ proof for the
// cross-repo lane: the shared-key ON success emits
// postgresql/read spans from the production connector path (the
// scripted database emits none), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls. The
// harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.
func TestDeadCodeCrossRepoProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithDeadCodeCrossRepoCompute(true).
		WithDeadCodeCrossRepoHandler(deadCrossRepoComputeProofHandler(t))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	statements := deadCrossRepoComputeCanonicalStatements(t)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "dead-code cross-repo local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeCrossRepoPath, Credential: "valid", Body: deadCrossRepoComputeCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: statements, Max: statements}},
		},
		{
			Name: "dead-code cross-repo denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeCrossRepoPath, Credential: "missing", Body: deadCrossRepoComputeCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
