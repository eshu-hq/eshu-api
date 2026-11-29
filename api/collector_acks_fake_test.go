// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// fakeCollectorAckStore is the in-memory apilib TerminalFailureAckReader
// the lane matrix runs against. It records every call, the filter, and
// the context deadline, and answers canned records or an error. waitCtx
// holds the call until the context ends and returns its error. It emits
// no spans: span evidence comes from the production reader in the
// P-READ proof.
type fakeCollectorAckStore struct {
	mu       sync.Mutex
	records  []apilibadmin.TerminalFailureAckRecord
	err      error
	calls    int
	filters  []apilibadmin.TerminalFailureAckListFilter
	deadline time.Time
	waitCtx  bool
}

func (f *fakeCollectorAckStore) ListTerminalFailureAcks(ctx context.Context, filter apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	f.mu.Lock()
	f.calls++
	f.filters = append(f.filters, filter)
	f.deadline, _ = ctx.Deadline()
	wait := f.waitCtx
	f.mu.Unlock()
	if wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return f.records, f.err
}

func (f *fakeCollectorAckStore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// collectorAcksTestRecords are two acknowledgements, the success body
// the parity tests compare. Every row value is a distinct marker so the
// redaction tests can look for it in the log.
func collectorAcksTestRecords() []apilibadmin.TerminalFailureAckRecord {
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	return []apilibadmin.TerminalFailureAckRecord{
		{
			CollectorKind: "jira", InstanceID: "inst-1", ScopeID: "scope-zzz", FailureClass: "permission_hidden",
			FailureAt: at, WorkItemID: "wi-zzz", Reason: "reason-zzz", ActorClass: "shared_token",
			CorrelationID: "stored-corr-zzz", AcknowledgedAt: at.Add(time.Minute),
		},
		{
			CollectorKind: "jira", InstanceID: "inst-2", ScopeID: "scope-yyy", FailureClass: "extension_defined",
			FailureAt: at, WorkItemID: "wi-yyy", Reason: "reason-yyy", ActorClass: "shared_token",
			AcknowledgedAt: at,
		},
	}
}

// collectorAcksBody is a valid request body with padded selectors the
// store, not apilib, trims.
const collectorAcksBody = `{"collector_kind":" jira ","instance_id":" sel-inst-zzz ","scope_id":" sel-scope-zzz ","limit":7}`

// collectorAcksServer builds a server with the lane ON over store, a
// live stub core, and a counting transport, returning the production
// handler. A nil store leaves the lane unconfigured.
func collectorAcksServer(t *testing.T, store apilibadmin.TerminalFailureAckReader, tel *Telemetry) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(upstream.URL, skeletonTestKey).WithTelemetry(tel).WithCollectorAcksCompute(true)
	if store != nil {
		srv.WithCollectorAckStore(store)
	}
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

// serveCollectorAcks sends one shared-key POST through handler.
func serveCollectorAcks(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, collectorFailuresRequest(target, body, accept))
	return rec
}

// apilibCollectorAcksAnswer is what the pinned apilib handler writes for
// body over store with no gate and no hook: the reference bytes the
// lane must reproduce.
func apilibCollectorAcksAnswer(store apilibadmin.TerminalFailureAckReader, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	apilibadmin.ServeAcknowledgementsQuery(rec, collectorFailuresRequest(adminCollectorAcksQueryPath, body, ""), store, nil)
	return rec
}
