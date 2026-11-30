// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
)

// Observation for the flag-gated terminal-failure read lanes (satellite
// eshu-hq/eshu-api#322; the #321 acknowledgements read joins it): the
// status writer, the per-request note, the store-error hook factory, the
// eshu_api_terminal_failure_reads_total counter, and the one structured
// line per read.
//
// Redaction: raw failure classes and operations never reach this file
// (the store bounds them). scope_id, work_item_id, and the cursor go to
// the response body only. collector_kind and instance_id are logged
// only when the read proved the instance row matched (items returned or
// a not-current refusal), so a caller-supplied selector that names
// nothing never reaches a log. Errors are logged as
// a closed reason and the SQLSTATE, never err.Error().

// Closed operation labels of eshu_api_terminal_failure_reads_total.
const (
	terminalFailureOpCollectorFailuresQuery = "collector_failures_query"
	terminalFailureOpAcknowledgementsQuery  = "acknowledgements_query"
)

// terminalFailureReadOperations lists the closed operation set in
// exposition order.
var terminalFailureReadOperations = []string{terminalFailureOpCollectorFailuresQuery, terminalFailureOpAcknowledgementsQuery}

// Closed result vocabulary of eshu_api_terminal_failure_reads_total,
// plus the closed stage and reason labels of the per-read line.
const (
	terminalFailureResultOK            = "ok"
	terminalFailureResultBadRequest    = "bad_request"
	terminalFailureResultDenied        = "denied"
	terminalFailureResultUnconfigured  = "unconfigured"
	terminalFailureResultNotCurrent    = "projection_not_current"
	terminalFailureResultClientCancel  = "client_canceled"
	terminalFailureResultFailed        = "failed"
	terminalFailureStageValidate       = "validate"
	terminalFailureStageAuthorize      = "authorize"
	terminalFailureStageStore          = "store"
	terminalFailureReasonUnclassified  = "unclassified"
	terminalFailureReasonGrantMissing  = "grant_missing"
	terminalFailureReasonSchemaMissing = "schema_missing"
)

// terminalFailureReadResults lists the closed result set in exposition
// order.
var terminalFailureReadResults = []string{
	terminalFailureResultOK, terminalFailureResultBadRequest, terminalFailureResultDenied,
	terminalFailureResultUnconfigured, terminalFailureResultNotCurrent,
	terminalFailureResultClientCancel, terminalFailureResultFailed,
}

// terminalFailureStoreSteps are the store step labels the served store
// emits (internal/failureread StepPrimary and StepStore); anything else
// files as "store".
var terminalFailureStoreSteps = []string{"primary_check", terminalFailureStageStore}

// Structural views of the store-side typed errors (internal/failureread
// ReadError, ErrReplica, and ProjectionNotCurrentError). The api package
// reads them by method so it imports neither internal/failureread nor
// pgx.
type (
	terminalFailureStepError interface {
		TerminalFailureStep() string
		SQLState() string
	}
	terminalFailureUnconfiguredError interface {
		TerminalFailureUnconfigured() bool
	}
	terminalFailureNotCurrentError interface {
		TerminalFailureProjectionNotCurrent() bool
	}
)

// terminalFailureReadNote is the per-request read record the observer
// and the hook fill and the lane reads after the answer is written.
type terminalFailureReadNote struct {
	result, stage, reason, sqlstate string
	items                           int
	truncated, matched              bool
	kind, instance                  string
}

// terminalFailureNoteKey carries the note through the request context.
type terminalFailureNoteKey struct{}

func withTerminalFailureNote(ctx context.Context, note *terminalFailureReadNote) context.Context {
	return context.WithValue(ctx, terminalFailureNoteKey{}, note)
}

// terminalFailureNoteFrom returns the note on ctx, or nil outside a lane.
func terminalFailureNoteFrom(ctx context.Context) *terminalFailureReadNote {
	note, _ := ctx.Value(terminalFailureNoteKey{}).(*terminalFailureReadNote)
	return note
}

// finish files the outcome apilib answered without reaching the store
// (bad request, deny, nil store) or that no hook classified; nil-safe.
func (n *terminalFailureReadNote) finish(status int) {
	if n == nil || n.result != "" {
		return
	}
	switch status {
	case http.StatusOK:
		n.result = terminalFailureResultOK
	case http.StatusBadRequest:
		n.result, n.stage, n.reason = terminalFailureResultBadRequest, terminalFailureStageValidate, "invalid_request"
	case http.StatusForbidden:
		n.result, n.stage, n.reason = terminalFailureResultDenied, terminalFailureStageAuthorize, "not_all_scopes"
	case http.StatusServiceUnavailable:
		n.result, n.stage, n.reason = terminalFailureResultUnconfigured, terminalFailureStageValidate, "store_unset"
	default:
		n.result, n.stage, n.reason = terminalFailureResultFailed, terminalFailureStageStore, terminalFailureReasonUnclassified
	}
}

// observedCollectorFailureStore records each successful page on the
// request note: the item count, truncation, and whether the instance
// row matched (a non-empty page).
type observedCollectorFailureStore struct {
	inner apilibadmin.CollectorFailureStore
}

func (o observedCollectorFailureStore) ListTerminalFailures(ctx context.Context, filter apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	note := terminalFailureNoteFrom(ctx)
	if note != nil {
		note.kind, note.instance = filter.CollectorKind, filter.InstanceID
	}
	page, err := o.inner.ListTerminalFailures(ctx, filter)
	if err == nil && note != nil {
		note.items, note.truncated, note.matched = len(page.Items), page.Truncated, len(page.Items) > 0
	}
	return page, err
}

// terminalFailureStoreErrorHook builds a lane's StoreErrorHandler. It
// classifies every failure on the note. A standby refusal answers through
// unconfigured (the lane's own apilib handler with a nil store) and
// claims the answer; anything else returns false so apilib writes its
// fixed 500 or, for a client cancel, the 499.
func terminalFailureStoreErrorHook(unconfigured func(http.ResponseWriter, *http.Request)) apilibadmin.StoreErrorHandler {
	return func(w http.ResponseWriter, r *http.Request, err error) bool {
		if classifyTerminalFailureError(r.Context(), err, terminalFailureNoteFrom(r.Context())) == terminalFailureResultUnconfigured {
			unconfigured(w, r)
			return true
		}
		return false
	}
}

// classifyTerminalFailureError returns the closed result of one failed
// read and files it with its stage, reason, and SQLSTATE on note
// (nil-safe). ctx is the lane context: a parent cancel reads Canceled
// there, a budget expiry DeadlineExceeded.
func classifyTerminalFailureError(ctx context.Context, err error, note *terminalFailureReadNote) string {
	stage, sqlstate := terminalFailureStageStore, ""
	var step terminalFailureStepError
	if errors.As(err, &step) {
		if slices.Contains(terminalFailureStoreSteps, step.TerminalFailureStep()) {
			stage = step.TerminalFailureStep()
		}
		sqlstate = step.SQLState()
	}
	var (
		replica    terminalFailureUnconfiguredError
		notCurrent terminalFailureNotCurrentError
	)
	result, reason, matched := terminalFailureResultFailed, terminalFailureReasonUnclassified, false
	switch {
	case errors.As(err, &replica) && replica.TerminalFailureUnconfigured():
		result, reason = terminalFailureResultUnconfigured, "replica"
	case errors.As(err, &notCurrent) && notCurrent.TerminalFailureProjectionNotCurrent():
		result, reason, matched = terminalFailureResultNotCurrent, "projection_not_current", true
	case errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled):
		result, reason = terminalFailureResultClientCancel, "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "deadline"
	case sqlstate == "42501":
		reason = terminalFailureReasonGrantMissing
	case sqlstate == "42703" || sqlstate == "42P01":
		reason = terminalFailureReasonSchemaMissing
	}
	if note != nil {
		note.result, note.stage, note.reason, note.sqlstate = result, stage, reason, sqlstate
		note.matched = note.matched || matched
	}
	return result
}

// terminalFailureStatusWriter sniffs the status the lane writes without
// buffering the body, so the dispatch outcome files from the answer.
type terminalFailureStatusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader records the first status, then forwards.
func (w *terminalFailureStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write defaults the status to 200 like net/http, then forwards.
func (w *terminalFailureStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// fileTerminalFailureReadOutcome files the native-lane dispatch outcome
// from the status written, with the local latency: 503 is local_503
// (never Retry-After), 403 is denied, anything else local_ok. No core
// answered, so the core latency stays zero.
func (s *Server) fileTerminalFailureReadOutcome(r *http.Request, status int, elapsed time.Duration) {
	outcome := outcomeLocalOK
	switch status {
	case http.StatusServiceUnavailable:
		outcome = outcomeLocal503
	case http.StatusForbidden:
		outcome = outcomeDenied
	}
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.localLatency = elapsed
		rec.retryAfter = false
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), viaNative, outcome, 0)
	}
}

// observeTerminalFailureRead files one read on the counter and emits
// its structured line: error level for failed, unconfigured, and
// projection_not_current; warn for bad_request, denied, and
// client_canceled; info for ok. Nil-safe.
func (t *Telemetry) observeTerminalFailureRead(r *http.Request, sw *terminalFailureStatusWriter, note *terminalFailureReadNote, operation string, elapsed time.Duration) {
	if t == nil || note == nil {
		return
	}
	t.countTerminalFailureRead(operation, note.result)
	if t.logger == nil {
		return
	}
	correlationID := sw.Header().Get(correlationHeader)
	if correlationID == "" {
		correlationID = CorrelationID(r)
	}
	attrs := []any{
		"correlation_id", correlationID,
		"operation", operation,
		"result", note.result,
		"items", note.items,
		"truncated", note.truncated,
		"duration_ms", elapsed.Milliseconds(),
	}
	if note.matched {
		attrs = append(attrs, "collector_kind", note.kind, "instance_id", note.instance)
	}
	if note.result == terminalFailureResultOK {
		t.logger.Info("terminal-failure read", attrs...)
		return
	}
	attrs = append(attrs, "stage", note.stage, "reason", note.reason, "sqlstate", note.sqlstate)
	level := slog.LevelError
	switch note.result {
	case terminalFailureResultBadRequest, terminalFailureResultDenied, terminalFailureResultClientCancel:
		level = slog.LevelWarn
	}
	t.logger.Log(r.Context(), level, "terminal-failure read failed", attrs...)
}

// countTerminalFailureRead files one read. An unknown result files under
// failed; an unknown operation is not counted, so both label sets stay
// closed.
func (t *Telemetry) countTerminalFailureRead(operation, result string) {
	if !slices.Contains(terminalFailureReadOperations, operation) {
		return
	}
	if !slices.Contains(terminalFailureReadResults, result) {
		result = terminalFailureResultFailed
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.terminalFailureReads == nil {
		t.terminalFailureReads = make(map[string]map[string]uint64)
	}
	if t.terminalFailureReads[operation] == nil {
		t.terminalFailureReads[operation] = make(map[string]uint64)
	}
	t.terminalFailureReads[operation][result]++
}
