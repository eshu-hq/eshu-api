// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
)

// deadCodeComputeProofHandler is the production pair over a scripted
// database: core's real content reader on a pool whose connector is
// the span connector, mounted through coreserve — the wiring the
// boot builds, minus the pgx dial. Every span the proof counts
// comes from the connector; the scripted database emits none.
func deadCodeComputeProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &deadCodeComputeDB{}
	db := sql.OpenDB(pgpools.WrapReadSpanConnector(d, "code-flow read"))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := codequery.MountCodeDeadCode(mux, codequery.CodeDeadCodeDeps{
		Content: localquery.NewCodeContentReader(db, nil),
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

	srv := NewServer(skeletonTestKey).
		WithDeadCodeHandler(deadCodeComputeProofHandler(t))
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	statements := deadCodeComputeCanonicalStatements(t)

	RunProof(t, handler, rec, []ProofCase{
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
