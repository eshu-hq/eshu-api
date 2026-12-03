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

// deadCodeComputeProofHandler is the production pair over a scripted
// database: core's real content reader on a pool whose connector is
// the span connector, mounted through coreserve — the wiring the
// boot builds, minus the pgx dial. Every span the proof counts
// comes from the connector; the scripted database emits none.
func deadCodeComputeProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &deadCodeComputeDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeDeadCode(mux, coreserve.CodeDeadCodeDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeDeadCode: %v", err)
	}
	return mux
}

// TestDeadCodeProofRead is the P-READ proof for the dead-code lane:
// the shared-key ON success emits postgresql/read spans from the
// production connector path (the scripted database emits none),
// the credential-less denial stays span-silent, and every leg has
// zero core-origin calls. The harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.
func TestDeadCodeProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithDeadCodeCompute(true).
		WithDeadCodeHandler(deadCodeComputeProofHandler(t))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	statements := deadCodeComputeCanonicalStatements(t)

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "dead-code local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeScanPath, Credential: "valid", Body: deadCodeComputeCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: statements, Max: statements}},
		},
		{
			Name: "dead-code denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: deadCodeScanPath, Credential: "missing", Body: deadCodeComputeCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
