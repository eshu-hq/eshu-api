// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// Admin mutation lane signals (eshu-hq/eshu-api#497): one counter row
// per ON request by operation and closed result, the native dispatch
// outcome filed from the answer actually written, and one log line per
// ON request. Rows appear only for flag-on lanes; OFF traffic keeps its
// existing dispatch signals.

// Closed result vocabulary for eshu_api_admin_mutation_lane_total.
const (
	adminMutationResultOK           = "ok"
	adminMutationResultRejected     = "rejected"
	adminMutationResultFailed       = "failed"
	adminMutationResultUnconfigured = "unconfigured"
)

// adminMutationResults lists the closed result set in exposition order.
var adminMutationResults = []string{
	adminMutationResultOK, adminMutationResultRejected,
	adminMutationResultFailed, adminMutationResultUnconfigured,
}

// adminMutationResultFor maps a handler status to its result: 2xx ok,
// 4xx rejected, anything else failed. Zero (nothing written) is the
// implicit 200.
func adminMutationResultFor(status int) string {
	switch {
	case status == 0 || (status >= 200 && status < 300):
		return adminMutationResultOK
	case status >= 400 && status < 500:
		return adminMutationResultRejected
	default:
		return adminMutationResultFailed
	}
}

// fileAdminMutationOutcome files one ON request: the counter, the log
// line, and (unless the handler panicked) the native dispatch outcome
// with the local latency. A 503 carrying Retry-After is
// local_retryable_503, any other 503 local_503, and every other answer
// local_ok. No core answered, so the core latency stays zero.
func (s *Server) fileAdminMutationOutcome(r *http.Request, sw *adminMutationStatusWriter, op AdminMutationOp, result string, elapsed time.Duration) {
	status := sw.status
	if status == 0 {
		status = http.StatusOK
	}
	correlationID := sw.Header().Get(correlationHeader)
	if correlationID == "" {
		correlationID = CorrelationID(r)
	}
	panicked := result == adminMutationResultFailed && sw.status == 0
	logStatus := status
	if panicked {
		// Nothing was written, so the log must not claim the implicit 200.
		logStatus = 0
	}
	s.telemetry.observeAdminMutation(r, op, result, logStatus, elapsed, correlationID)
	if panicked {
		// The handler panicked before writing: the connection aborts
		// and the instrumented chain files nothing either.
		return
	}
	outcome, retryAfter := outcomeLocalOK, false
	if status == http.StatusServiceUnavailable {
		outcome = outcomeLocal503
		if sw.retryAfter {
			outcome, retryAfter = outcomeLocalRetryable, true
		}
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = retryAfter
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// observeAdminMutation files one counter row and the lane log line:
// operation, result, status, duration_ms, and correlation_id only. The
// body, Authorization, idempotency key, and reason text never appear.
// Info for ok, warn for rejected, error for failed and unconfigured.
func (t *Telemetry) observeAdminMutation(r *http.Request, op AdminMutationOp, result string, status int, elapsed time.Duration, correlationID string) {
	if t == nil {
		return
	}
	result = t.countAdminMutation(op, result)
	if t.logger == nil {
		return
	}
	level := slog.LevelError
	switch result {
	case adminMutationResultOK:
		level = slog.LevelInfo
	case adminMutationResultRejected:
		level = slog.LevelWarn
	}
	t.logger.Log(r.Context(), level, "admin mutation lane request",
		"operation", string(op),
		"result", result,
		"status", status,
		"duration_ms", elapsed.Milliseconds(),
		"correlation_id", correlationID,
	)
}

// countAdminMutation files one row and returns the result it filed: an
// unknown result files under failed so the label set stays closed.
func (t *Telemetry) countAdminMutation(op AdminMutationOp, result string) string {
	known := false
	for _, r := range adminMutationResults {
		if r == result {
			known = true
			break
		}
	}
	if !known {
		result = adminMutationResultFailed
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.adminMutations == nil {
		t.adminMutations = make(map[string]map[string]uint64)
	}
	results, ok := t.adminMutations[string(op)]
	if !ok {
		results = make(map[string]uint64)
		t.adminMutations[string(op)] = results
	}
	results[result]++
	return result
}

// adminMutationRows renders the counter rows in table order for the
// operation and fixed order for the result.
func (snap telemetrySnapshot) adminMutationRows() []string {
	var rows []string
	for _, entry := range adminMutationTable {
		for _, result := range adminMutationResults {
			if count, ok := snap.adminMutations[string(entry.op)][result]; ok {
				rows = append(rows, fmt.Sprintf(
					`eshu_api_admin_mutation_lane_total{operation="%s",result="%s"} %d`,
					entry.op, result, count))
			}
		}
	}
	return rows
}
