// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// fakeDeltaUnionStore is the in-memory apilib DeltaUnionStore the lane
// matrix runs against. It records every call, whether the context
// carried a deadline, and answers a canned report or error. block,
// when set, holds each call until closed (entered receives one value
// per held call). It emits no spans: span evidence comes from the
// production reader and runner in the P-READ proof.
type fakeDeltaUnionStore struct {
	mu          sync.Mutex
	report      apilibadmin.DeltaUnionCompletenessReport
	err         error
	calls       int
	scopes      [][]string
	sawDeadline bool
	block       chan struct{}
	entered     chan struct{}
	waitCtx     bool
}

func (f *fakeDeltaUnionStore) CheckDeltaUnionCompleteness(ctx context.Context, scopeIDs []string) (apilibadmin.DeltaUnionCompletenessReport, error) {
	f.mu.Lock()
	f.calls++
	f.scopes = append(f.scopes, append([]string(nil), scopeIDs...))
	_, f.sawDeadline = ctx.Deadline()
	block, entered := f.block, f.entered
	f.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if block != nil {
		<-block
	}
	if f.waitCtx {
		<-ctx.Done()
		return apilibadmin.DeltaUnionCompletenessReport{}, ctx.Err()
	}
	return f.report, f.err
}

// callCount returns the number of calls so far.
func (f *fakeDeltaUnionStore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// deltaUnionTestReport is one mismatching repository plus one skipped
// scope, the success body the parity tests compare.
func deltaUnionTestReport() apilibadmin.DeltaUnionCompletenessReport {
	return apilibadmin.DeltaUnionCompletenessReport{
		Repos: []apilibadmin.DeltaUnionRepoReport{
			{
				RepoID: "repo-1", ScopeID: "s1", Outcome: apilibadmin.DeltaUnionRepoMismatch,
				Base:       apilibadmin.DeltaUnionGeneration{GenerationID: "g-base", Status: "superseded"},
				Active:     apilibadmin.DeltaUnionGeneration{GenerationID: "g-delta", Status: "active", IsDelta: true},
				GraphFiles: 1, ActiveFiles: 2, Missing: []string{"b.go"},
				Annotation: "repo=repo-1 scope=s1: <missing> & drift",
			},
			{ScopeID: "s2", Outcome: apilibadmin.DeltaUnionRepoSkipped, Annotation: "repo= scope=s2: no active generation"},
		},
		Mismatches: 1,
	}
}

// deltaUnionServer builds a server with the lane ON over store, a live
// stub core, and a counting transport, returning the production
// handler.
func deltaUnionServer(t *testing.T, store apilibadmin.DeltaUnionStore, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithDeltaUnionCompute(true)
	if store != nil {
		srv.WithDeltaUnionStore(store, 0)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveDeltaUnion sends one shared-key GET with the given Accept.
func serveDeltaUnion(handler http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
