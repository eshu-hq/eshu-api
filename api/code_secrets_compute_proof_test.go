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

// codeSecretsProofHandler is the production pair over a scripted
// database: core's real content reader on a pool whose connector
// is the shared span connector (codeflowread's, relabeled to the
// code-content read span name exactly as codecontentread.Open
// wraps it), mounted through coreserve — the exact wiring the
// boot builds, minus the pgx dial. The scripted database emits
// no spans itself.
func codeSecretsProofHandler(t *testing.T) http.Handler {
	t.Helper()
	d := &codeSecretsDB{ready: true, rows: []codeSecretsRow{codeSecretsVisibleRow}}
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(d, "code-content read"))
	t.Cleanup(func() { _ = db.Close() })
	mux := http.NewServeMux()
	if err := coreserve.MountCodeHardcodedSecrets(mux, coreserve.CodeHardcodedSecretsDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}); err != nil {
		t.Fatalf("MountCodeHardcodedSecrets: %v", err)
	}
	return mux
}

// TestCodeSecretsProofRead is the P-READ proof: the shared-key ON
// success emits three postgresql/read spans from the production
// connector path (readiness, snapshot recheck, rows — the
// scripted database emits none), the credential-less denial stays
// span-silent, and every leg has zero core-origin calls. The
// harness positive control
// (TestZeroCore_PositiveControlRelayCountsOne) is what makes the
// zero believable.
func TestCodeSecretsProofRead(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeSecretsCompute(true).
		WithCodeSecretsHandler(codeSecretsProofHandler(t))
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, rec, []ProofCase{
		{
			Name: "secrets local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSecretsPath, Credential: "valid", Body: codeSecretsCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 3, Max: 3}},
		},
		{
			Name: "secrets denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSecretsPath, Credential: "missing", Body: codeSecretsCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}
