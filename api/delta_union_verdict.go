// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// Core response texts for the delta-union route (eshu 725b5a89,
// go/internal/query/admin/delta_union_completeness.go;
// TestDeltaUnionShapesMatchUpstream pins them against the
// contracts/upstream copy).
const (
	deltaUnionUnconfiguredDetail  = "The delta-union completeness check is not configured on this API instance."
	deltaUnionScopeRequiredDetail = "delta union completeness requires at least one explicit scope filter: pass at least one ?scope= query value"
	deltaUnionFailedDetail        = "delta-union completeness check failed"
)

// deltaUnionClientClosed is the nonstandard 499 core answers when the
// caller canceled its own request.
const deltaUnionClientClosed = 499

// writeDeltaUnionJSON writes value exactly as core querycontract.WriteJSON
// does: the JSON content type, an encoder with HTML escaping off, and
// the encoder's trailing newline. (writeJSON now delegates to
// httpwire.WriteJSON with HTML escaping off and a trailing newline,
// matching querycontract.WriteJSON byte-for-byte.)
func writeDeltaUnionJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
}

// writeDeltaUnionUnconfigured answers the core unconfigured 503: the
// {status:"unavailable"} body, never a Retry-After.
func writeDeltaUnionUnconfigured(w http.ResponseWriter) {
	writeDeltaUnionJSON(w, http.StatusServiceUnavailable, map[string]any{
		"status": "unavailable",
		"detail": deltaUnionUnconfiguredDetail,
	})
}

// writeDeltaUnionStatusDetail answers the core non-verdict error body
// {status:"error", detail} at status, in every negotiated shape (core
// writes it plain regardless of Accept).
func writeDeltaUnionStatusDetail(w http.ResponseWriter, status int, detail string) {
	writeDeltaUnionJSON(w, status, map[string]any{"status": "error", "detail": detail})
}

// deltaUnionStoreError is the always-claiming StoreErrorHandler: the
// unconfigured refusal answers the core unconfigured 503, the pinned
// apilib graph verdicts answer next (retryable 503 with Retry-After,
// 504, permanent 503, envelope when negotiated), and everything else
// takes the core fallthrough: {status:"error"} with the cap text or the
// fixed text, 499 when the caller walked away, else 500. The backend
// error text never reaches the body.
func deltaUnionStoreError(w http.ResponseWriter, r *http.Request, err error) bool {
	var unconfig deltaUnionUnconfiguredError
	if errors.As(err, &unconfig) && unconfig.DeltaUnionUnconfigured() {
		writeDeltaUnionUnconfigured(w)
		return true
	}
	if apilibadmin.DeltaUnionGraphErrorHandler(w, r, err) {
		return true
	}
	detail := deltaUnionFailedDetail
	var capErr *apilibadmin.DeltaUnionCapError
	if errors.As(err, &capErr) {
		detail = capErr.Error()
	}
	status := http.StatusInternalServerError
	if errors.Is(err, context.Canceled) && errors.Is(r.Context().Err(), context.Canceled) {
		status = deltaUnionClientClosed
	}
	writeDeltaUnionStatusDetail(w, status, detail)
	return true
}

// deltaUnionStatusWriter sniffs the status and the Retry-After header
// the lane writes, without buffering the body, so the dispatch outcome
// files from the real answer.
type deltaUnionStatusWriter struct {
	http.ResponseWriter
	status     int
	retryAfter bool
}

// WriteHeader records the status and Retry-After, then forwards.
func (w *deltaUnionStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.retryAfter = w.Header().Get("Retry-After") != ""
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *deltaUnionStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Closed result vocabulary for eshu_api_delta_union_checks_total.
const (
	deltaUnionResultOK               = "ok"
	deltaUnionResultBadRequest       = "bad_request"
	deltaUnionResultUnconfigured     = "unconfigured"
	deltaUnionResultAdmission        = "admission_rejected"
	deltaUnionResultGraphUnavailable = "graph_unavailable"
	deltaUnionResultGraphDeadline    = "graph_deadline"
	deltaUnionResultCap              = "cap"
	deltaUnionResultCanceled         = "client_canceled"
	deltaUnionResultFailed           = "failed"
)

// deltaUnionResults lists the closed result set in exposition order.
var deltaUnionResults = []string{
	deltaUnionResultOK, deltaUnionResultBadRequest, deltaUnionResultUnconfigured,
	deltaUnionResultAdmission, deltaUnionResultGraphUnavailable, deltaUnionResultGraphDeadline,
	deltaUnionResultCap, deltaUnionResultCanceled, deltaUnionResultFailed,
}

// Closed stage labels for the per-check log line.
const (
	deltaUnionStageValidate  = "validate"
	deltaUnionStageAdmission = "admission"
	deltaUnionStageActive    = "active_read"
	deltaUnionStageGraph     = "graph_read"
)

// deltaUnionNote is the per-request check record the guard fills and
// the lane reads after the answer is written.
type deltaUnionNote struct {
	result, stage, reason string
	neo4jCode, sqlstate   string
	repos, mismatches     int
	skipped               int
}

// fail records a non-ok outcome; nil-safe.
func (n *deltaUnionNote) fail(result, stage, reason string) {
	if n == nil {
		return
	}
	n.result, n.stage, n.reason = result, stage, reason
}

// succeed records an ok outcome with the report counts; nil-safe.
func (n *deltaUnionNote) succeed(report apilibadmin.DeltaUnionCompletenessReport) {
	if n == nil {
		return
	}
	n.result, n.repos, n.mismatches = deltaUnionResultOK, len(report.Repos), report.Mismatches
	for _, repo := range report.Repos {
		if repo.Outcome == apilibadmin.DeltaUnionRepoSkipped {
			n.skipped++
		}
	}
}

// deltaUnionNoteKey carries the note through the request context.
type deltaUnionNoteKey struct{}

func withDeltaUnionNote(ctx context.Context, note *deltaUnionNote) context.Context {
	return context.WithValue(ctx, deltaUnionNoteKey{}, note)
}

// deltaUnionNoteFrom returns the note on ctx, or nil outside the lane.
func deltaUnionNoteFrom(ctx context.Context) *deltaUnionNote {
	note, _ := ctx.Value(deltaUnionNoteKey{}).(*deltaUnionNote)
	return note
}

// observeDeltaUnionCheck files one check on the counter and emits its
// structured log line: error level for a non-ok check (closed labels,
// SQLSTATE and Neo.* code only, never backend text), warn for the two
// client-side outcomes (bad_request, client_canceled), info for success.
// A result the note never set (a store that is not the guard) files
// failed. Nil-safe.
func (t *Telemetry) observeDeltaUnionCheck(r *http.Request, sw *deltaUnionStatusWriter, note *deltaUnionNote, scopeCount int, elapsed time.Duration) {
	if t == nil {
		return
	}
	result := note.result
	if result == "" {
		result = deltaUnionResultFailed
		if sw.status == http.StatusOK {
			result = deltaUnionResultOK
		}
	}
	t.countDeltaUnionCheck(result)
	if t.logger == nil {
		return
	}
	correlationID := sw.Header().Get(correlationHeader)
	if correlationID == "" {
		correlationID = CorrelationID(r)
	}
	if result == deltaUnionResultOK {
		t.logger.Info("delta-union completeness check",
			"correlation_id", correlationID,
			"repos", note.repos,
			"mismatches", note.mismatches,
			"skipped", note.skipped,
			"duration_ms", elapsed.Milliseconds(),
		)
		return
	}
	level := slog.LevelError
	if result == deltaUnionResultBadRequest || result == deltaUnionResultCanceled {
		level = slog.LevelWarn
	}
	t.logger.Log(r.Context(), level, "delta-union completeness check failed",
		"correlation_id", correlationID,
		"result", result,
		"stage", note.stage,
		"reason", note.reason,
		"neo4j_code", note.neo4jCode,
		"sqlstate", note.sqlstate,
		"scope_count", scopeCount,
		"duration_ms", elapsed.Milliseconds(),
	)
}

// countDeltaUnionCheck files one check result; unknown results file
// under failed so the label set stays closed.
func (t *Telemetry) countDeltaUnionCheck(result string) {
	known := false
	for _, r := range deltaUnionResults {
		if r == result {
			known = true
			break
		}
	}
	if !known {
		result = deltaUnionResultFailed
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.deltaUnionChecks == nil {
		t.deltaUnionChecks = make(map[string]uint64)
	}
	t.deltaUnionChecks[result]++
}
