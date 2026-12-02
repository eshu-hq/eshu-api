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

// codeFlowCfgProofHandler is the production pair over a scripted
// database: core's real reader on a pool whose connector is
// codeflowread's span connector, mounted through coreserve — the
// exact wiring the boot builds, minus the pgx dial. Every span
// the proof counts comes from internal/codeflowread; the scripted
// database emits none.
func codeFlowCfgProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &codeFlowCfgDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeFlowCfgSummary(mux, coreserve.CodeFlowCfgSummaryDeps{
		CodeFlow: coreserve.NewCodeFlowReader(db),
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

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeFlowCfgSummaryCompute(true).
		WithCodeFlowCfgSummaryHandler(codeFlowCfgProofHandler(t))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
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
