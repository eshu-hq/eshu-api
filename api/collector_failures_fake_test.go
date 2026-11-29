// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// fakeCollectorFailureStore is the in-memory apilib CollectorFailureStore
// the lane matrix runs against. It records every call, the filter, and
// the context deadline, and answers a canned page or error. waitCtx
// holds the call until the context ends and returns its error. It emits
// no spans: span evidence comes from the production reader in the
// P-READ proof.
type fakeCollectorFailureStore struct {
	mu       sync.Mutex
	page     apilibadmin.TerminalFailureListPage
	err      error
	calls    int
	filters  []apilibadmin.TerminalFailureListFilter
	deadline time.Time
	waitCtx  bool
}

func (f *fakeCollectorFailureStore) ListTerminalFailures(ctx context.Context, filter apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	f.mu.Lock()
	f.calls++
	f.filters = append(f.filters, filter)
	f.deadline, _ = ctx.Deadline()
	wait := f.waitCtx
	f.mu.Unlock()
	if wait {
		<-ctx.Done()
		return apilibadmin.TerminalFailureListPage{}, ctx.Err()
	}
	return f.page, f.err
}

func (f *fakeCollectorFailureStore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// collectorFailuresTestPage is a truncated page with one unacknowledged
// and one acknowledged item, the success body the parity tests compare.
func collectorFailuresTestPage() apilibadmin.TerminalFailureListPage {
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	return apilibadmin.TerminalFailureListPage{
		Items: []apilibadmin.TerminalFailureListItem{
			{ScopeID: "s1", FailureClass: "permission_hidden", FailureOperation: "fetch_page", FailedAt: at, WorkItemID: "w1"},
			{ScopeID: "s1", FailureClass: "deleted", FailureOperation: "unknown", FailedAt: at, WorkItemID: "w2", Acknowledged: true, AcknowledgedAt: at.Add(time.Minute)},
		},
		Truncated:  true,
		NextCursor: "s1",
	}
}

// collectorFailuresBody is a valid request body.
const collectorFailuresBody = `{"collector_kind":" jira ","instance_id":" inst-1 ","limit":1,"cursor":" s0 "}`

// collectorFailuresServer builds a server with the lane ON over store,
// a live stub core, and a counting transport, returning the production
// handler. A nil store leaves the lane unconfigured.
func collectorFailuresServer(t *testing.T, store apilibadmin.CollectorFailureStore, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCollectorFailuresCompute(true)
	if store != nil {
		srv.WithCollectorFailureStore(store)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// collectorFailuresRequest builds one shared-key POST.
func collectorFailuresRequest(target, body, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// serveCollectorFailures sends one shared-key POST through handler.
func serveCollectorFailures(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, collectorFailuresRequest(target, body, accept))
	return rec
}

// apilibCollectorFailuresAnswer is what the pinned apilib handler
// writes for body over store with no gate and no hook: the reference
// bytes the lane must reproduce.
func apilibCollectorFailuresAnswer(store apilibadmin.CollectorFailureStore, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	apilibadmin.ServeCollectorFailuresQuery(rec, collectorFailuresRequest(adminCollectorFailuresQueryPath, body, ""), store, nil)
	return rec
}
