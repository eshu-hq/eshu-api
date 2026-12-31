// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// Dispatch 503 failure reasons: closed vocabulary carried on /readyz and
// unconfigured local 503 responses. Keeping details.reason in this set
// preserves telemetry and operator alerting schemas across P8 zero-relay
// operation.
const (
	reasonConnectionRefused = "connection_refused"
	reasonTimeout           = "timeout"
	reasonOther             = "other"
	reasonUnconfigured      = "unconfigured"
)

// backendUnavailableCode is the stable error code for local 503s when no
// compute lane is configured or a local dependency budget expires.
const backendUnavailableCode = "backend_unavailable"

// methodNotAllowedCode is the stable error code for local 405s when a
// registered route receives a disallowed HTTP method.
const methodNotAllowedCode = "method_not_allowed"

// standardHTTPMethods lists standard HTTP methods in sorted Allow-header
// order used to probe registered route patterns on /api/ fallback.
var standardHTTPMethods = []string{
	http.MethodDelete,
	http.MethodGet,
	http.MethodHead,
	http.MethodOptions,
	http.MethodPatch,
	http.MethodPost,
	http.MethodPut,
}

// dispatchTimeout is the baseline local request budget (30 s), matched
// against the 45 s server write bound so normal local handler deadlines
// complete cleanly inside the write timeout.
const dispatchTimeout = 30 * time.Second

// fallbackHandler handles /api/ requests that did not match an explicit
// method+path mount: if the path matches a registered route under another
// HTTP method, it returns 405 Method Not Allowed with a sorted Allow header;
// otherwise it delegates to dispatch (fail-closed 503 unconfigured).
func (s *Server) fallbackHandler(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allowed := allowedMethodsForMux(mux, r); len(allowed) > 0 {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			s.dispatchOutcome(r, viaFallback, outcomeLocalOK, 0, false)
			writeError(w, r, http.StatusMethodNotAllowed, methodNotAllowedCode, "method not allowed")
			return
		}
		s.dispatch(w, r)
	})
}

func allowedMethodsForMux(mux *http.ServeMux, r *http.Request) []string {
	if mux == nil || r == nil || r.URL == nil {
		return nil
	}
	escapedPath := r.URL.EscapedPath()
	var allowed []string
	for _, method := range standardHTTPMethods {
		if method == r.Method {
			continue
		}
		probe := &http.Request{
			Method:     method,
			URL:        r.URL,
			Host:       r.Host,
			RequestURI: r.RequestURI,
		}
		_, pattern := mux.Handler(probe)
		if isExactRegisteredPattern(pattern, escapedPath) {
			allowed = append(allowed, method)
		}
	}
	return allowed
}

func isExactRegisteredPattern(pattern, escapedPath string) bool {
	if pattern == "" || pattern == "/api/" {
		return false
	}
	_, patternPath, hasMethod := strings.Cut(pattern, " ")
	if !hasMethod {
		patternPath = pattern
	}
	if !strings.HasSuffix(patternPath, "/") {
		return true
	}
	// Trailing-slash patterns in Go's ServeMux match entire subtrees. Treat
	// them as registered route hits only for the exact trailing-slash twin,
	// never for unregistered deeper subpaths.
	if !strings.HasSuffix(escapedPath, "/") {
		return false
	}
	return pathSegmentCount(patternPath) == pathSegmentCount(escapedPath)
}

func pathSegmentCount(p string) int {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "/") + 1
}

// dispatch is the /api/ catch-all fallback: any route without a wired
// local compute handler fails closed locally with 503
// backend_unavailable (details.reason = unconfigured, never Retry-After).
// Zero outbound core HTTP client or relay remains in P8.
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	s.dispatchOutcome(r, viaFallback, outcomeLocal503, 0, false)
	noteDispatchFailure(r, reasonUnconfigured)
	writeBackendUnavailable(w, r,
		"eshu-api: local compute lane is not configured",
		reasonUnconfigured)
}

// dispatchOutcome files one dispatch step. Inside the instrumented
// chain it notes the outcome on the middleware record (which files the
// row and the log line after next returns); on a direct call with no
// record it files the row immediately. Either way the family comes
// from the request path and the labels stay in the closed vocabulary.
func (s *Server) dispatchOutcome(r *http.Request, via, outcome string, coreLatency time.Duration, retryAfter bool) {
	if rec := dispatchNote(r); rec != nil {
		rec.outcome = outcome
		rec.coreLatency = coreLatency
		rec.retryAfter = retryAfter
		if outcome == outcomeLocal503 && rec.failure == "" {
			rec.failure = reasonUnconfigured
		}
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeDispatch(classifyFamily(r.URL.Path), via, outcome, coreLatency)
	}
}

// writeBackendUnavailable writes the permanent 503 backend_unavailable
// in the caller's negotiated shape with the closed failure reason in
// details.reason (connection_refused, timeout, other, unconfigured).
// It never sets Retry-After: the unconfigured 503 is permanent.
func writeBackendUnavailable(w http.ResponseWriter, r *http.Request, message, reason string) {
	details := map[string]string{"reason": reason}
	if acceptsEnvelope(r) {
		writeJSON(w, http.StatusServiceUnavailable, envelope{
			Error: &envelopeError{
				Code:          backendUnavailableCode,
				Message:       message,
				CorrelationID: CorrelationID(r),
				Details:       details,
			},
		})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, errorBody{
		ErrorCode:     backendUnavailableCode,
		Message:       message,
		CorrelationID: CorrelationID(r),
		Details:       details,
	})
}

// noteDispatchFailure records the closed failure reason on the
// middleware record so the structured log line captures why the local
// readiness check or unconfigured lane failed.
func noteDispatchFailure(r *http.Request, reason string) {
	if rec := dispatchNote(r); rec != nil {
		rec.failure = reason
	}
}

// dispatchFailureReason maps a readiness or local error to the closed
// reason vocabulary so probe bodies and telemetry metrics remain uniform.
func dispatchFailureReason(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return reasonTimeout
		}
		err = urlErr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return reasonTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return reasonConnectionRefused
	}
	lowered := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lowered, "connection refused"):
		return reasonConnectionRefused
	case strings.Contains(lowered, "deadline exceeded"),
		strings.Contains(lowered, "timeout"),
		strings.Contains(lowered, "time out"):
		return reasonTimeout
	default:
		return reasonOther
	}
}
