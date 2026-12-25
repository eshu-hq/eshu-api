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

// codeFlowCfgProofHandler is the production pair over a scripted
// database: core's real reader on a pool whose connector is
// codeflowread's span connector, mounted through coreserve — the
// exact wiring the boot builds, minus the pgx dial. Every span
// the proof counts comes from internal/codeflowread; the scripted
// database emits none.
func codeFlowCfgProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &codeFlowCfgDB{}
	db := sql.OpenDB(pgpools.WrapReadSpanConnector(d, "code-flow read"))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := codequery.MountCodeFlowCfgSummary(mux, codequery.CodeFlowCfgSummaryDeps{
		CodeFlow: localquery.NewCodeFlowReader(db),
	}); err != nil {
		t.Fatalf("MountCodeFlowCfgSummary: %v", err)
	}
	return mux
}

// TestCodeFlowCfgSummaryProofRead is the P-READ proof: the
// shared-key ON success emits one postgresql/read span from the
// production connector path (the scripted database emits none),
// the credential-less denial stays span-silent, and every leg has
// zero core-origin calls. The harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.
func TestCodeFlowCfgSummaryProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey).
		WithCodeFlowCfgSummaryHandler(codeFlowCfgProofHandler(t))
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, rec, []ProofCase{
		{
			Name: "cfg-summary local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowCfgSummaryPath, Credential: "valid", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "cfg-summary denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeFlowCfgSummaryPath, Credential: "missing", Body: codeFlowCfgCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
