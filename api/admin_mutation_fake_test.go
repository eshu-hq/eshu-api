// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Shared fixtures for the admin mutation lane host tests
// (eshu-hq/eshu-api#497): the expected closed operation table, a
// recording fake operation handler, a test-only auth-context injector,
// and a rig wiring a live stub core behind a counting transport.

// adminMutationExpected pins the closed operation table literally:
// op id, the existing route it hosts, and its flag name.
var adminMutationExpected = []struct {
	id, route, flag string
}{
	{"workflow_retire_unclaimed", retireUnclaimedRoute, "ESHU_API_ADMIN_MUTATION_WORKFLOW_RETIRE_UNCLAIMED_COMPUTE"},
	{"collector_failures_acknowledge", terminalFailureRoute, "ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE"},
	{"replay", recoveryReplayRoute, "ESHU_API_ADMIN_MUTATION_REPLAY_COMPUTE"},
	{"reopen", recoveryReopenRoute, "ESHU_API_ADMIN_MUTATION_REOPEN_COMPUTE"},
	{"refinalize", recoveryRefinalizeRoute, "ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE"},
	{"recover_generations", recoveryRecoverGenerationsRoute, "ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE"},
	{"backfill", d7BackfillRoute, "ESHU_API_ADMIN_MUTATION_BACKFILL_COMPUTE"},
	{"dead_letter", d7DeadLetterRoute, "ESHU_API_ADMIN_MUTATION_DEAD_LETTER_COMPUTE"},
	{"skip", d7SkipRoute, "ESHU_API_ADMIN_MUTATION_SKIP_COMPUTE"},
	{"reindex", d7ReindexRoute, "ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE"},
	{"repository_retirements", retirementRoute, "ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE"},
	{"scope_retirements", scopeRetirementRoute, "ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE"},
	{"nvd_baseline_trip_close", nvdBaselineTripCloseRoute, "ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE"},
}

// adminMutationTestCtxKey is the context key the test injector sets,
// standing in for core's shared auth context.
type adminMutationTestCtxKey struct{}

// adminMutationTestInject is the test auth-context injector.
func adminMutationTestInject(ctx context.Context) context.Context {
	return context.WithValue(ctx, adminMutationTestCtxKey{}, "shared_token")
}

// adminMutationCorrelation is the fixed correlation ID every rig
// request carries, so locally synthesized bytes compare exactly.
const adminMutationCorrelation = "corr-497"

// adminMutationFake is a recording operation handler. It records what
// it saw and answers a canned status, header, and body.
type adminMutationFake struct {
	mu       sync.Mutex
	calls    int
	method   string
	path     string
	query    string
	body     string
	idem     string
	ctxValue string
	status   int
	header   http.Header
	respBody string
	panics   bool
}

// handler returns the fake as an http.Handler.
func (f *adminMutationFake) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		value, _ := r.Context().Value(adminMutationTestCtxKey{}).(string)
		f.mu.Lock()
		f.calls++
		f.method, f.path, f.query, f.body = r.Method, r.URL.Path, r.URL.RawQuery, string(raw)
		f.idem, f.ctxValue = r.Header.Get("Idempotency-Key"), value
		status, header, body, panics := f.status, f.header, f.respBody, f.panics
		f.mu.Unlock()
		if panics {
			panic("admin mutation fake: planted panic")
		}
		for key, values := range header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = io.WriteString(w, body)
	})
}

// callCount returns the number of calls so far.
func (f *adminMutationFake) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// adminMutationRig is one server with a live stub core, a counting
// transport, and the production handler chain.
type adminMutationRig struct {
	srv     *Server
	handler http.Handler
	core    *stubCore
	tel     *Telemetry
}

// newAdminMutationRig builds a rig with every lane OFF and nothing
// wired; tel nil selects a log-silent registry.
func newAdminMutationRig(t *testing.T, tel *Telemetry) *adminMutationRig {
	t.Helper()
	core := &stubCore{t: t, status: http.StatusAccepted, body: `{"relayed":true}`, header: http.Header{"X-Core": {"1"}}}
	upstream := httptest.NewServer(core.handler())
	t.Cleanup(upstream.Close)
	if tel == nil {
		tel = NewTelemetry(nil)
	}
	srv := NewServer(skeletonTestKey).WithTelemetry(tel)
	return &adminMutationRig{srv: srv, handler: srv.Handler(DefaultV0Sunset), core: core, tel: tel}
}

// adminMutationSpellings returns the exact path, the slash twin, and
// the v1 alias for one route pattern, plus its method.
func adminMutationSpellings(route string) (string, []string) {
	method, path, _ := strings.Cut(route, " ")
	return method, []string{path, path + "/", "/api/v1" + strings.TrimPrefix(path, "/api/v0")}
}

// adminMutationPath returns the method and exact v0 path of a route.
func adminMutationPath(route string) (string, string) {
	method, path, _ := strings.Cut(route, " ")
	return method, path
}

// countingBody records whether any byte of the request body was read.
type countingBody struct {
	mu    sync.Mutex
	r     io.Reader
	reads int
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	b.reads++
	b.mu.Unlock()
	return b.r.Read(p)
}

func (b *countingBody) readCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads
}

// serveAdminMutation sends one request with the shared key (unless
// auth is overridden), the fixed correlation ID, and body.
func serveAdminMutation(handler http.Handler, method, target string, body io.Reader, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("X-Correlation-ID", adminMutationCorrelation)
	if edit != nil {
		edit(req)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
