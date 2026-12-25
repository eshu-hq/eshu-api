// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/eshu-hq/eshu-api/internal/query/codequery"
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
	db := sql.OpenDB(pgpools.WrapReadSpanConnector(d, "code-flow read"))
	t.Cleanup(func() { _ = db.Close() })
	handler, err := buildCodeSearchHandler(db, nil)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler: %v", err)
	}
	if handler == nil {
		t.Fatal("buildCodeSearchHandler returned nil without error")
	}

	srv := NewServer(skeletonTestKey).
		WithCodeSearchHandler(handler)
	rec := &RecordingStoreSpans{}
	proofHandler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	RunProof(t, proofHandler, rec, []ProofCase{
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

// codeSearchReversingRanker is a counting fake ranker with an
// observable effect: it reverses the page and reports applied, so
// the lane must serve the reranked page carrying the hybrid backend
// mark. A builder that dropped the ranker serves the lexical page
// with zero calls — every leg below fails.
type codeSearchReversingRanker struct{ calls atomic.Int32 }

func (r *codeSearchReversingRanker) Rerank(_ context.Context, _, _ string, results []map[string]any) ([]map[string]any, bool) {
	r.calls.Add(1)
	out := make([]map[string]any, len(results))
	for i, row := range results {
		out[len(results)-1-i] = row
	}
	return out, true
}

// TestCodeSearchBuilderThreadsDeps pins the production builder
// contract the boot will call: MountCodeSearch over
// NewCodeContentReader on the already-open pool, nil Neo4j, the
// threaded ranker, and the defaulted production profile —
// byte-identical to a direct mount of the same deps. Both sides
// thread a counting reverser (separate instances so each side's
// consultation is pinned) over the no-match request, the one leg
// that reaches the ranker: the repo-scoped legs answer through the
// nil-graph graph path, which never consults it. The rerank must
// reach the response carrying the hybrid backend mark, diverging
// from the nil-ranker lexical reference. Mutating
// `HybridRanker: ranker` to nil in the builder breaks parity,
// silences the builder-side fake, and restores the lexical page —
// every leg fails.
func TestCodeSearchBuilderThreadsDeps(t *testing.T) {
	t.Parallel()

	builderRanker := &codeSearchReversingRanker{}
	d := &codeSearchDB{}
	db := sql.OpenDB(d)
	t.Cleanup(func() { _ = db.Close() })
	got, err := buildCodeSearchHandler(db, builderRanker)
	if err != nil {
		t.Fatalf("buildCodeSearchHandler: %v", err)
	}
	if got == nil {
		t.Fatal("buildCodeSearchHandler returned nil without error")
	}

	directRanker := &codeSearchReversingRanker{}
	direct := http.NewServeMux()
	deps := codequery.CodeSearchDeps{
		Content:      localquery.NewCodeContentReader(db, nil),
		HybridRanker: directRanker,
	}
	if err := codequery.MountCodeSearch(direct, deps); err != nil {
		t.Fatalf("MountCodeSearch: %v", err)
	}

	for _, accept := range []string{"", EnvelopeMIME} {
		wantReq := codeSearchAuthedPost(codeSearchPath, codeSearchEmptyBody, accept)
		wantReq = wantReq.WithContext(localquery.ContextWithSharedAuthContext(wantReq.Context()))
		want := httptest.NewRecorder()
		beforeDirect := directRanker.calls.Load()
		direct.ServeHTTP(want, wantReq)
		if directRanker.calls.Load() == beforeDirect {
			t.Errorf("Accept %q: direct mount never consulted its ranker", accept)
		}

		gotReq := codeSearchAuthedPost(codeSearchPath, codeSearchEmptyBody, accept)
		gotReq = gotReq.WithContext(localquery.ContextWithSharedAuthContext(gotReq.Context()))
		rec := httptest.NewRecorder()
		beforeBuilder := builderRanker.calls.Load()
		got.ServeHTTP(rec, gotReq)
		if builderRanker.calls.Load() == beforeBuilder {
			t.Errorf("Accept %q: builder never consulted the threaded ranker (HybridRanker dropped?)", accept)
		}

		if rec.Code != want.Code || rec.Body.String() != want.Body.String() {
			t.Errorf("Accept %q: builder %d %q, want direct %d %q", accept, rec.Code, rec.Body.String(), want.Code, want.Body.String())
		}

		// The rerank reaches the response: the empty fallback page
		// carries the hybrid backend mark.
		if !strings.Contains(rec.Body.String(), "hybrid") {
			t.Errorf("Accept %q: body carries no hybrid mark on the reranked leg: %q", accept, rec.Body.String())
		}

		// The reranked leg diverges from the nil-ranker lexical
		// reference: a dropped ranker collapses onto it.
		lexical := codeSearchReferenceAnswer(t, codeSearchEmptyBody, accept, nil, nil)
		if rec.Code != http.StatusOK || lexical.Code != http.StatusOK {
			t.Fatalf("Accept %q: builder = %d, lexical reference = %d, want both 200", accept, rec.Code, lexical.Code)
		}
		if rec.Body.String() == lexical.Body.String() {
			t.Errorf("Accept %q: builder response matches the nil-ranker lexical page, the threaded ranker had no effect", accept)
		}
	}
}
