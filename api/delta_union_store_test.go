// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// TestDeltaUnionAdmissionArithmetic pins min(2, graph cap) and the
// default for a non-positive admission.
func TestDeltaUnionAdmissionArithmetic(t *testing.T) {
	t.Parallel()

	for graphCap, want := range map[int]int{1: 1, 2: 2, 4: 2, 8: 2} {
		if got := DeltaUnionAdmission(graphCap); got != want {
			t.Errorf("DeltaUnionAdmission(%d) = %d, want %d", graphCap, got, want)
		}
	}
	if g := newDeltaUnionGuard(&fakeDeltaUnionStore{}, 0); g.cap != DefaultDeltaUnionAdmission || cap(g.slots) != 2 {
		t.Errorf("default guard cap = %d/%d, want 2", g.cap, cap(g.slots))
	}
	if DeltaUnionRequestBudget != 30*time.Second || MinDeltaUnionAdmission != 2 {
		t.Errorf("budget %v min %d", DeltaUnionRequestBudget, MinDeltaUnionAdmission)
	}
}

// TestDeltaUnionAdmissionConcurrentOverflow holds two checks in flight
// and proves the third answers the retryable 503 with Retry-After 2,
// files local_retryable_503 and admission_rejected, and never reaches
// the store; the held checks then finish 200. Run under -race.
func TestDeltaUnionAdmissionConcurrentOverflow(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{
		report:  deltaUnionTestReport(),
		block:   make(chan struct{}),
		entered: make(chan struct{}, 2),
	}
	tel := NewTelemetry(nil)
	_, handler, core, _ := deltaUnionServer(t, store, tel)
	target := "/api/v0/admin/delta-union/completeness?scope=s1"

	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = serveDeltaUnion(handler, target, "").Code
		}(i)
	}
	<-store.entered
	<-store.entered
	third := serveDeltaUnion(handler, target, "")
	close(store.block)
	wg.Wait()

	if third.Code != http.StatusServiceUnavailable || third.Header().Get("Retry-After") != "2" {
		t.Errorf("third = %d Retry-After %q, want 503 with 2", third.Code, third.Header().Get("Retry-After"))
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
		t.Errorf("held checks = %v, want both 200", codes)
	}
	if got := store.callCount(); got != 2 || core.hits != 0 {
		t.Errorf("store calls %d core hits %d, want 2 and 0", got, core.hits)
	}
	snap := tel.snapshot()
	if snap.dispatches["admin"][viaNative][outcomeLocalRetryable] != 1 || snap.dispatches["admin"][viaNative][outcomeLocalOK] != 2 {
		t.Errorf("dispatch outcomes = %v", snap.dispatches["admin"][viaNative])
	}
	if snap.deltaUnionChecks[deltaUnionResultAdmission] != 1 || snap.deltaUnionChecks[deltaUnionResultOK] != 2 {
		t.Errorf("check results = %v", snap.deltaUnionChecks)
	}
}

// TestDeltaUnionDeadlineExpiry shortens the budget and proves a check
// that outlives it is cut off: the store sees its context end, and the
// deadline (not a client cancel) answers the fixed 500 like core.
func TestDeltaUnionDeadlineExpiry(t *testing.T) {
	t.Parallel()

	store := &fakeDeltaUnionStore{waitCtx: true}
	srv, handler, _, _ := deltaUnionServer(t, store, nil)
	srv.deltaUnion.(*deltaUnionGuard).budget = 20 * time.Millisecond
	start := time.Now()
	rec := serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness?scope=s1", "")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("check ran %v past a 20ms budget", elapsed)
	}
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), deltaUnionFailedDetail) {
		t.Errorf("deadline = %d %q, want the fixed 500", rec.Code, rec.Body.String())
	}
}

// TestDeltaUnionClassifiesEveryResult walks the closed result set
// through the guard and pins the note: result, stage, reason, and the
// SQLSTATE / Neo.* code carried by method.
func TestDeltaUnionClassifiesEveryResult(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name                         string
		ctx                          context.Context
		err                          error
		result, stage, reason, sqlst string
		neo4j                        string
	}{
		{"pg", context.Background(), fakeStepErr{step: "facts", sqlstate: "42501", err: errors.New("x")}, deltaUnionResultFailed, deltaUnionStageActive, "facts", "42501", ""},
		{"pg deadline", context.Background(), fakeStepErr{step: "facts", err: context.DeadlineExceeded}, deltaUnionResultFailed, deltaUnionStageActive, "facts_deadline", "", ""},
		{"replica", context.Background(), fakeStepErr{step: "primary_check", err: fakeReplicaErr{}}, deltaUnionResultUnconfigured, deltaUnionStageActive, "replica", "", ""},
		{"row cap", context.Background(), fakeStepErr{step: "facts", err: &apilibadmin.DeltaUnionCapError{Unit: "or more fact rows"}}, deltaUnionResultCap, deltaUnionStageActive, "fact_row_cap", "", ""},
		{"repo cap", context.Background(), &apilibadmin.DeltaUnionCapError{Unit: "repositories"}, deltaUnionResultCap, deltaUnionStageValidate, "repo_cap", "", ""},
		{"scope cap", context.Background(), &apilibadmin.DeltaUnionCapError{Unit: "scopes"}, deltaUnionResultCap, deltaUnionStageValidate, "scope_cap", "", ""},
		{"client cancel", canceled, fakeStepErr{step: "facts", err: context.Canceled}, deltaUnionResultCanceled, deltaUnionStageActive, "facts", "", ""},
		{"graph unavailable", context.Background(), fakeGraphErr{sentinel: apilibadmin.ErrGraphUnavailable, reason: "connectivity"}, deltaUnionResultGraphUnavailable, deltaUnionStageGraph, "connectivity", "", ""},
		{"graph deadline", context.Background(), fakeGraphErr{sentinel: apilibadmin.ErrGraphReadDeadline, reason: "deadline", code: "Neo.X"}, deltaUnionResultGraphDeadline, deltaUnionStageGraph, "deadline", "", "Neo.X"},
		{"unknown", context.Background(), errors.New("x"), deltaUnionResultFailed, deltaUnionStageGraph, "unclassified", "", ""},
	} {
		note := &deltaUnionNote{}
		guard := newDeltaUnionGuard(&fakeDeltaUnionStore{err: tc.err}, 2)
		if _, err := guard.CheckDeltaUnionCompleteness(withDeltaUnionNote(tc.ctx, note), []string{"s1"}); err == nil {
			t.Fatalf("%s: want the error", tc.name)
		}
		if note.result != tc.result || note.stage != tc.stage || note.reason != tc.reason || note.sqlstate != tc.sqlst || note.neo4jCode != tc.neo4j {
			t.Errorf("%s: note = %+v", tc.name, *note)
		}
	}
	// Outside the lane the note is absent and the guard stays safe.
	if _, err := newDeltaUnionGuard(&fakeDeltaUnionStore{}, 1).CheckDeltaUnionCompleteness(context.Background(), []string{"s"}); err != nil {
		t.Errorf("note-less success: %v", err)
	}
}

// TestDeltaUnionTelemetryLogAndMetrics pins the operator signals: the
// counter on /metrics, one log line per non-ok check (error for a
// failure, warn for a client-side outcome) with closed fields and no
// backend text, one info line per success, and the dispatch outcome
// labels.
func TestDeltaUnionTelemetryLogAndMetrics(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&buf, nil)))
	store := &fakeDeltaUnionStore{report: deltaUnionTestReport()}
	_, handler, _, _ := deltaUnionServer(t, store, tel)
	serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness?scope=s1&scope=s2", "")
	serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness", "")
	store.err = fakeStepErr{step: "facts", sqlstate: "42501", err: errors.New("permission denied hunter2")}
	serveDeltaUnion(handler, "/api/v0/admin/delta-union/completeness?scope=s1", "")

	var checks []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if strings.HasPrefix(entry["msg"].(string), "delta-union") {
			checks = append(checks, entry)
		}
	}
	if len(checks) != 3 {
		t.Fatalf("check lines = %d, want 3: %s", len(checks), buf.String())
	}
	if c := checks[0]; c["level"] != "INFO" || c["repos"] != float64(2) || c["mismatches"] != float64(1) || c["skipped"] != float64(1) {
		t.Errorf("success line = %v", c)
	}
	if c := checks[1]; c["level"] != "WARN" || c["result"] != deltaUnionResultBadRequest || c["stage"] != deltaUnionStageValidate || c["scope_count"] != float64(0) {
		t.Errorf("bad request line = %v", c)
	}
	if c := checks[2]; c["level"] != "ERROR" || c["result"] != deltaUnionResultFailed || c["stage"] != deltaUnionStageActive ||
		c["reason"] != "facts" || c["sqlstate"] != "42501" || c["correlation_id"] == "" {
		t.Errorf("failure line = %v", c)
	}
	if strings.Contains(buf.String(), "hunter2") {
		t.Error("backend text reached the log")
	}
	rec := httptest.NewRecorder()
	(&Server{telemetry: tel}).metrics(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, want := range []string{
		`eshu_api_delta_union_checks_total{result="ok"} 1`,
		`eshu_api_delta_union_checks_total{result="bad_request"} 1`,
		`eshu_api_delta_union_checks_total{result="failed"} 1`,
		`eshu_api_dispatch_total{family="admin",via="native",outcome="local_error"} 1`,
		`eshu_api_dispatch_total{family="admin",via="native",outcome="local_ok"} 2`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}

// TestDeltaUnionTelemetryEdges pins the nil registry, the closed-set
// fallback, the note-less result inference, and the direct-call
// dispatch filing outside the instrumented chain.
func TestDeltaUnionTelemetryEdges(t *testing.T) {
	t.Parallel()

	var nilTel *Telemetry
	nilTel.observeDeltaUnionCheck(nil, nil, nil, 0, 0)
	tel := NewTelemetry(nil)
	tel.countDeltaUnionCheck("not-a-result")
	sw := &deltaUnionStatusWriter{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}
	tel.observeDeltaUnionCheck(httptest.NewRequest(http.MethodGet, "/x", nil), sw, &deltaUnionNote{}, 1, 0)
	sw.status = http.StatusInternalServerError
	tel.observeDeltaUnionCheck(httptest.NewRequest(http.MethodGet, "/x", nil), sw, &deltaUnionNote{}, 1, 0)
	if got := tel.snapshot().deltaUnionChecks; got[deltaUnionResultFailed] != 2 || got[deltaUnionResultOK] != 1 {
		t.Errorf("checks = %v", got)
	}
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel).WithDeltaUnionCompute(true).WithDeltaUnionStore(&fakeDeltaUnionStore{}, 2)
	rec := httptest.NewRecorder()
	srv.serveAdminDeltaUnionLocal(rec, authedRequest(http.MethodGet, adminDeltaUnionPath+"?scope=s1"))
	if tel.snapshot().dispatches["admin"][viaNative][outcomeLocalOK] != 1 {
		t.Errorf("direct call dispatch = %v", tel.snapshot().dispatches)
	}
	if srv.WithDeltaUnionStore(nil, 2).deltaUnion != nil {
		t.Error("nil store must leave the lane unconfigured")
	}
}

// TestDeltaUnionAdmissionErrorAndTerminalSelector pins the overflow
// text (cap and the apilib sentinel, no backend detail) and that a trio
// entry other than delta-union keeps the core-forward terminal.
func TestDeltaUnionAdmissionErrorAndTerminalSelector(t *testing.T) {
	t.Parallel()

	err := &deltaUnionAdmissionError{cap: 2}
	if !errors.Is(err, apilibadmin.ErrGraphUnavailable) || !strings.Contains(err.Error(), "admission cap 2") {
		t.Errorf("admission error = %v", err)
	}
	core := &stubCore{status: http.StatusOK, body: `{"other":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()
	srv := NewServer(upstream.URL, skeletonTestKey).WithDeltaUnionCompute(true).WithDeltaUnionStore(&fakeDeltaUnionStore{}, 2)
	rec := httptest.NewRecorder()
	srv.d3TrioTerminal(d3TrioRoute{Method: "GET", Path: "/api/v0/admin/other"})(rec, authedRequest(http.MethodGet, "/api/v0/admin/other"))
	if core.hits != 1 || rec.Body.String() != core.body {
		t.Errorf("other trio entry: core hits %d body %q, want the core forward", core.hits, rec.Body.String())
	}
}

// TestDeltaUnionClientOutcomesLogAtWarn pins the log level per result:
// a bad request or a client cancel is the caller's doing and logs at
// WARN, every other non-ok result is a service failure and logs at
// ERROR, so an alert on ERROR never pages for a caller typo or a hangup.
func TestDeltaUnionClientOutcomesLogAtWarn(t *testing.T) {
	t.Parallel()

	for result, want := range map[string]string{
		deltaUnionResultBadRequest:       "WARN",
		deltaUnionResultCanceled:         "WARN",
		deltaUnionResultFailed:           "ERROR",
		deltaUnionResultUnconfigured:     "ERROR",
		deltaUnionResultAdmission:        "ERROR",
		deltaUnionResultGraphUnavailable: "ERROR",
		deltaUnionResultGraphDeadline:    "ERROR",
		deltaUnionResultCap:              "ERROR",
	} {
		var buf bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&buf, nil)))
		sw := &deltaUnionStatusWriter{ResponseWriter: httptest.NewRecorder(), status: http.StatusBadRequest}
		tel.observeDeltaUnionCheck(httptest.NewRequest(http.MethodGet, "/x", nil), sw, &deltaUnionNote{result: result}, 1, 0)
		var entry map[string]any
		if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
			t.Fatalf("%s: log line %q: %v", result, buf.String(), err)
		}
		if entry["level"] != want || entry["result"] != result {
			t.Errorf("%s: logged %v at %v, want level %s", result, entry["result"], entry["level"], want)
		}
	}
}
