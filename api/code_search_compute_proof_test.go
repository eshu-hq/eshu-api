// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// TestCodeSearchProofRead is the P-READ proof for the search lane:
// the shared-key ON success emits two postgresql/read spans (the
// name+source path) and every leg has zero core-origin calls. The
// spans come from the shared test connector wrapper; the
// production content-pool connector lands with the shared
// code-stores base and emits the same (system, operation) pair.
func TestCodeSearchProofRead(t *testing.T) {
	t.Parallel()

	d := &codeSearchDB{}
	db := sql.OpenDB(codeflowread.WrapConnector(d))
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeSearchHandler(db, nil)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler: %v", err)
	}
	if handler == nil {
		t.Fatal("buildCodeSearchHandler returned nil without error")
	}

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithCodeSearchCompute(true).
		WithCodeSearchHandler(handler)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, counter, rec, []ProofCase{
		{
			Name: "search local success", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSearchPath, Credential: "valid", Body: codeSearchCanonicalBody}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 2, Max: 2}},
		},
		{
			Name: "search denial silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: codeSearchPath, Credential: "missing", Body: codeSearchCanonicalBody}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
}

// TestCodeSearchBuilderThreadsDeps pins the production builder
// contract the boot will call: MountCodeSearch over
// NewCodeContentReader on the already-open pool, nil Neo4j, the
// threaded ranker, and the defaulted production profile —
// byte-identical to a direct mount of the same deps. The reranked
// leg would diverge if the builder dropped the ranker; it stays
// lexical here because the threaded ranker is nil.
func TestCodeSearchBuilderThreadsDeps(t *testing.T) {
	t.Parallel()

	d := &codeSearchDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	got, err := buildCodeSearchHandler(db, nil)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler: %v", err)
	}
	if got == nil {
		t.Fatal("buildCodeSearchHandler returned nil without error")
	}

	direct := http.NewServeMux()
	deps := coreserve.CodeSearchDeps{
		Content: coreserve.NewCodeContentReader(db, nil),
	}
	if err := coreserve.MountCodeSearch(direct, deps); err != nil {
		t.Fatalf("MountCodeSearch: %v", err)
	}

	for _, accept := range []string{"", EnvelopeMIME} {
		wantReq := codeSearchAuthedPost(codeSearchPath, codeSearchCanonicalBody, accept)
		wantReq = wantReq.WithContext(coreserve.ContextWithSharedAuthContext(wantReq.Context()))
		want := httptest.NewRecorder()
		direct.ServeHTTP(want, wantReq)

		gotReq := codeSearchAuthedPost(codeSearchPath, codeSearchCanonicalBody, accept)
		gotReq = gotReq.WithContext(coreserve.ContextWithSharedAuthContext(gotReq.Context()))
		rec := httptest.NewRecorder()
		got.ServeHTTP(rec, gotReq)

		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: builder %d %q, want direct %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}
	}
}
