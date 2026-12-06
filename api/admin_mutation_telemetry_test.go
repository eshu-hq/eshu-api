// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Admin mutation lane telemetry (eshu-hq/eshu-api#497): the closed
// result counter, the dispatch outcome filed from the real answer, the
// per-request log line and its hygiene, and the panic path.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// adminMutationLogRig is a rig whose registry logs JSON into buf.
func adminMutationLogRig(t *testing.T) (*adminMutationRig, *bytes.Buffer) {
	t.Helper()
	buf := &bytes.Buffer{}
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return newAdminMutationRig(t, tel), buf
}

// adminMutationLogLines returns the decoded lane log lines in order.
func adminMutationLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if raw == "" {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("decode log line %q: %v", raw, err)
		}
		if line["msg"] == "admin mutation lane request" {
			lines = append(lines, line)
		}
	}
	return lines
}

// TestAdminMutationTelemetryFilesClosedResults pins the counter rows in
// table and result order, the dispatch outcomes, and one log line per
// ON request at the level its result names.
func TestAdminMutationTelemetryFilesClosedResults(t *testing.T) {
	t.Parallel()

	rig, buf := adminMutationLogRig(t)
	replay := &adminMutationFake{}
	rig.srv.WithAdminMutationAuthContext(adminMutationTestInject).
		WithAdminMutationCompute(AdminMutationReplay, true).
		WithAdminMutationHandler(AdminMutationReplay, replay.handler()).
		WithAdminMutationCompute(AdminMutationReopen, true)

	steps := []struct {
		target string
		status int
		header http.Header
		level  string
		result string
	}{
		{"/api/v0/admin/replay", http.StatusOK, nil, "INFO", "ok"},
		{"/api/v0/admin/replay", 0, nil, "INFO", "ok"},
		{"/api/v0/admin/replay", http.StatusConflict, nil, "WARN", "rejected"},
		{"/api/v0/admin/replay", http.StatusInternalServerError, nil, "ERROR", "failed"},
		{"/api/v0/admin/replay", http.StatusServiceUnavailable, http.Header{"Retry-After": {"2"}}, "ERROR", "failed"},
		{"/api/v0/admin/reopen", 0, nil, "ERROR", "unconfigured"},
	}
	for _, step := range steps {
		replay.mu.Lock()
		replay.status, replay.header = step.status, step.header
		replay.mu.Unlock()
		serveAdminMutation(rig.handler, http.MethodPost, step.target, strings.NewReader(`{}`), nil)
	}

	metrics := rig.tel.render()
	wantRows := strings.Join([]string{
		`eshu_api_admin_mutation_lane_total{operation="replay",result="ok"} 2`,
		`eshu_api_admin_mutation_lane_total{operation="replay",result="rejected"} 1`,
		`eshu_api_admin_mutation_lane_total{operation="replay",result="failed"} 2`,
		`eshu_api_admin_mutation_lane_total{operation="reopen",result="unconfigured"} 1`,
	}, "\n")
	if !strings.Contains(metrics, "# TYPE eshu_api_admin_mutation_lane_total counter\n"+wantRows+"\n") {
		t.Fatalf("metrics missing ordered rows:\n%s", metrics)
	}
	native := rig.tel.snapshot().dispatches["recovery"]["native"]
	if native[outcomeLocalOK] != 3 || native[outcomeLocalError] != 1 || native[outcomeLocal503] != 1 || native[outcomeLocalRetryable] != 1 {
		t.Fatalf("recovery native dispatch = %v, want local_ok 3, local_error 1, local_503 1, local_retryable_503 1", native)
	}

	lines := adminMutationLogLines(t, buf)
	if len(lines) != len(steps) {
		t.Fatalf("lane log lines = %d, want %d:\n%s", len(lines), len(steps), buf.String())
	}
	for i, step := range steps {
		line := lines[i]
		wantOp := strings.TrimPrefix(step.target, "/api/v0/admin/")
		if line["level"] != step.level || line["result"] != step.result || line["operation"] != wantOp ||
			line["correlation_id"] != adminMutationCorrelation {
			t.Errorf("line %d = %v, want level %s result %s operation %s", i, line, step.level, step.result, wantOp)
		}
		if _, ok := line["status"]; !ok {
			t.Errorf("line %d has no status", i)
		}
		if _, ok := line["duration_ms"]; !ok {
			t.Errorf("line %d has no duration_ms", i)
		}
	}
}

// TestAdminMutationLogCarriesNoSecrets pins log hygiene: no credential,
// idempotency key, body, or reason text reaches any log line, and the
// lane line carries only its closed fields.
func TestAdminMutationLogCarriesNoSecrets(t *testing.T) {
	t.Parallel()

	rig, buf := adminMutationLogRig(t)
	fake := &adminMutationFake{status: http.StatusBadRequest, respBody: `{"detail":"reason-text-in-response"}`}
	rig.srv.WithAdminMutationAuthContext(adminMutationTestInject).
		WithAdminMutationCompute(AdminMutationSkip, true).
		WithAdminMutationHandler(AdminMutationSkip, fake.handler())
	serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/skip", strings.NewReader(`{"reason":"secret-operator-note"}`), func(r *http.Request) {
		r.Header.Set("Idempotency-Key", "idem-value-497")
	})
	logs := buf.String()
	for _, secret := range []string{skeletonTestKey, "idem-value-497", "secret-operator-note", "reason-text-in-response"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs leak %q:\n%s", secret, logs)
		}
	}
	lines := adminMutationLogLines(t, buf)
	if len(lines) != 1 {
		t.Fatalf("lane lines = %d, want 1", len(lines))
	}
	allowed := map[string]bool{"time": true, "level": true, "msg": true, "operation": true, "result": true, "status": true, "duration_ms": true, "correlation_id": true}
	for key := range lines[0] {
		if !allowed[key] {
			t.Errorf("lane line carries unexpected field %q", key)
		}
	}
}

// TestAdminMutationPanicCountsFailed pins #702 + #710: a panicking
// handler is contained to a 500 JSON error response instead of dropping
// the connection, files result failed, logs at error with status 500,
// and files outcome local_error in eshu_api_dispatch_total.
func TestAdminMutationPanicCountsFailed(t *testing.T) {
	t.Parallel()

	rig, buf := adminMutationLogRig(t)
	fake := &adminMutationFake{panics: true}
	rig.srv.WithAdminMutationAuthContext(adminMutationTestInject).
		WithAdminMutationCompute(AdminMutationBackfill, true).
		WithAdminMutationHandler(AdminMutationBackfill, fake.handler())
	rec := serveAdminMutation(rig.handler, http.MethodPost, "/api/v0/admin/backfill", strings.NewReader(`{}`), nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%q", rec.Code, rec.Body.String())
	}
	if got := rig.tel.snapshot().adminMutations["backfill"]["failed"]; got != 1 {
		t.Fatalf("backfill failed = %d, want 1", got)
	}
	if got := rig.tel.snapshot().dispatches["admin"][viaNative][outcomeLocalError]; got != 1 {
		t.Fatalf("admin native local_error = %d, want 1", got)
	}
	lines := adminMutationLogLines(t, buf)
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["result"] != "failed" {
		t.Fatalf("panic log lines = %v, want one error line with result failed", lines)
	}
	if status, ok := lines[0]["status"]; !ok || status != float64(http.StatusInternalServerError) {
		t.Fatalf("panic log status = %v, want 500", status)
	}
}

// TestAdminMutationDirectCallFilesDispatch pins the dispatch filing
// outside the instrumented chain, a nil registry, and the status
// writer's Unwrap.
func TestAdminMutationDirectCallFilesDispatch(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(tel)
	rec := httptest.NewRecorder()
	srv.serveAdminMutationLocal(rec, httptest.NewRequest(http.MethodPost, "/api/v0/admin/reindex", nil), AdminMutationReindex)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("direct unconfigured = %d, want 503", rec.Code)
	}
	if got := tel.snapshot().dispatches["admin"]["native"][outcomeLocal503]; got != 1 {
		t.Fatalf("admin native local_503 = %d, want 1", got)
	}

	silent := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(nil)
	rec = httptest.NewRecorder()
	silent.serveAdminMutationLocal(rec, httptest.NewRequest(http.MethodPost, "/api/v0/admin/reindex", nil), AdminMutationReindex)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil-registry unconfigured = %d, want 503", rec.Code)
	}

	under := httptest.NewRecorder()
	sw := &adminMutationStatusWriter{ResponseWriter: under}
	if sw.Unwrap() != under {
		t.Fatal("Unwrap must return the wrapped writer")
	}
	if err := http.NewResponseController(sw).Flush(); err != nil || !under.Flushed {
		t.Fatalf("flush through Unwrap: err %v, flushed %v", err, under.Flushed)
	}
}

// TestAdminMutationCounterClosesVocabulary pins the fail-closed filing:
// an unknown result files failed, and a nil registry is a no-op.
func TestAdminMutationCounterClosesVocabulary(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	tel.countAdminMutation(AdminMutationReplay, "bogus")
	if got := tel.snapshot().adminMutations["replay"]; got["failed"] != 1 || len(got) != 1 {
		t.Fatalf("unknown result filed as %v, want failed 1", got)
	}
	var nilTel *Telemetry
	nilTel.observeAdminMutation(httptest.NewRequest(http.MethodPost, "/", nil), AdminMutationReplay, "ok", http.StatusOK, 0, "c")
}

// TestAdminMutationMetricsDarkShowsOnlyHeader pins the all-off /metrics
// shape: the family's HELP and TYPE lines and no row.
func TestAdminMutationMetricsDarkShowsOnlyHeader(t *testing.T) {
	t.Parallel()

	metrics := NewTelemetry(nil).render()
	if !strings.Contains(metrics, "# HELP eshu_api_admin_mutation_lane_total ") ||
		!strings.Contains(metrics, "# TYPE eshu_api_admin_mutation_lane_total counter\n") {
		t.Fatalf("metrics missing the family header:\n%s", metrics)
	}
	if strings.Contains(metrics, "eshu_api_admin_mutation_lane_total{") {
		t.Fatalf("dark registry exposes a row:\n%s", metrics)
	}
}
