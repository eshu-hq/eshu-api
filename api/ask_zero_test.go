// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Ask #338 zero-core proof (docs/decisions/ask-census.md):
//   1. Static AST census claim under AssertNoCorePath for
//      Server.serveAskLocal (shared-key credential class).
//   2. http.DefaultTransport tripwire proving default-off Ask performs
//      zero outbound HTTP calls.
//   3. stubCore + InstallCoreCallCounter zero-hit proof on flag ON.
//   4. Positive control proving the same counter increments on a
//      foreign-bearer explicit relay.
// Also pins foreign credential relay preservation, unauth/junk/CSRF/
// empty-key local 401s, fail-closed 503s (nil core, nil handler),
// family-authorizer deny branch, outcome classification, and flag-OFF
// core-forward identity.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestZeroCore_AskClaim is Layer 1 (static AST census):
// Server.serveAskLocal reaches no core sink.
func TestZeroCore_AskClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{
			Pattern:    "POST /api/v0/ask",
			Handler:    "Server.serveAskLocal",
			Credential: "shared-key",
		},
	})
}

// TestAskDefaultOffUsesNoDefaultClient is Layers 2 & 3 (runtime
// DefaultTransport tripwire + stubCore + CoreCallCounter): serving the
// real default-off coreserve Ask handler over /api/v0/ask and its
// trailing-slash twin performs zero outbound HTTP calls. Not parallel:
// swaps http.DefaultTransport.
func TestAskDefaultOffUsesNoDefaultClient(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	_, handler, core, counter := askServer(t, askDefaultOffHandler(), true, NewTelemetry(nil))

	for _, tc := range []struct {
		target     string
		accept     string
		wantStatus int
	}{
		{"/api/v0/ask", "", http.StatusServiceUnavailable},
		{"/api/v0/ask", "text/event-stream", http.StatusServiceUnavailable},
		{"/api/v0/ask/", "", http.StatusNotFound},
	} {
		rec := serveAskIdentical(handler, tc.target, `{"question":"status?"}`, tc.accept)
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d (body=%q)", tc.target, rec.Code, tc.wantStatus, rec.Body.String())
		}
		if got := tripwire.calls.Load(); got != 0 {
			t.Fatalf("%s: http.DefaultClient calls = %d, want 0", tc.target, got)
		}
		if core.hits != 0 {
			t.Errorf("%s: core.hits = %d, want 0", tc.target, core.hits)
		}
		counter.AssertZero(t, "ask "+tc.target+" default-off local serve")
	}
}

// TestAskPositiveControl is Layer 4: proves the zero-core counter is
// live — on the exact same flag-ON server, a foreign Bearer relays
// through leafbWaveGate and counts exactly 1 core call with the Ask
// handler untouched.
func TestAskPositiveControl(t *testing.T) {
	t.Parallel()

	localH := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := askServer(t, localH, true, NewTelemetry(nil))

	req := httptest.NewRequest(http.MethodPost, "/api/v0/ask", strings.NewReader(`{"question":"hi"}`))
	req.Header.Set("Authorization", "Bearer scoped-token-abc")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("foreign relay = %d %q, want 200 relayed", rec.Code, rec.Body.String())
	}
	if counter.Calls() != 1 || core.hits != 1 || localH.callCount() != 0 {
		t.Fatalf("counter=%d core.hits=%d local=%d, want 1, 1, 0",
			counter.Calls(), core.hits, localH.callCount())
	}
}

// TestAskFlagOnRelayPreservation pins the auth matrix under flag ON:
// non-key Bearers and session cookies relay explicitly on viaRelay
// while the Ask handler stays untouched; credential-less, junk cookie,
// CSRF-only cookie, and empty session cookie callers get the standing
// dest 401 with zero core contact.
func TestAskFlagOnRelayPreservation(t *testing.T) {
	t.Parallel()

	for _, target := range []string{"/api/v0/ask", "/api/v0/ask/"} {
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			localH := &countingLibrary{body: `{"local":true}`}
			_, handler, core, _ := askServer(t, localH, true, tel)

			serve := func(headers map[string]string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"question":"hi"}`))
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				return rec
			}

			relayCases := []struct {
				name    string
				headers map[string]string
			}{
				{"scoped bearer", map[string]string{"Authorization": "Bearer scoped-token-abc"}},
				{"oidc bearer", map[string]string{"Authorization": "Bearer oidc-jwt.def.ghi"}},
				{"wrong key", map[string]string{"Authorization": "Bearer wrong-key"}},
				{"browser session", map[string]string{"Cookie": "eshu_session=sess_123"}},
				{"host-prefixed session", map[string]string{"Cookie": "__Host-eshu_session=secure_123"}},
			}
			for _, tc := range relayCases {
				before := core.hits
				rec := serve(tc.headers)
				if rec.Code != http.StatusOK || core.hits != before+1 || !strings.Contains(rec.Body.String(), `"relayed":true`) {
					t.Errorf("%s: status=%d body=%q core.hits %d->%d, want explicit relay",
						tc.name, rec.Code, rec.Body.String(), before, core.hits)
				}
			}

			unauthCases := []struct {
				name    string
				headers map[string]string
			}{
				{"no auth", nil},
				{"junk cookie", map[string]string{"Cookie": "tracking=abc"}},
				{"csrf only cookie", map[string]string{"Cookie": "eshu_csrf=tok123"}},
				{"empty session cookie", map[string]string{"Cookie": "eshu_session="}},
			}
			for _, tc := range unauthCases {
				before := core.hits
				rec := serve(tc.headers)
				if rec.Code != http.StatusUnauthorized || core.hits != before {
					t.Errorf("%s: status=%d core.hits %d->%d, want local 401 with zero core contact",
						tc.name, rec.Code, before, core.hits)
				}
			}

			if got := localH.callCount(); got != 0 {
				t.Errorf("local calls = %d, want 0: gate judges before terminal", got)
			}
			snap := tel.snapshot()
			if got := snap.dispatches["ask"][viaRelay][outcomeCoreOK]; got != uint64(len(relayCases)) {
				t.Errorf("relay core_ok = %d, want %d", got, len(relayCases))
			}
		})
	}
}

// TestAskEmptyAPIKeyFailsClosed pins the empty-key gate row: flag ON
// with an empty apiKey answers local 401 with zero core contact and an
// untouched Ask handler.
func TestAskEmptyAPIKeyFailsClosed(t *testing.T) {
	t.Parallel()

	localH := &countingLibrary{body: `{"local":true}`}
	srv := NewServer("http://core.invalid", "").
		WithAskCompute(true).
		WithAskHandler(localH)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, target := range []string{"/api/v0/ask", "/api/v0/ask/"} {
		for _, auth := range []string{"", "Bearer anything"} {
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"question":"hi"}`))
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s (auth=%q): status = %d, want 401", target, auth, rec.Code)
			}
		}
	}
	if localH.callCount() != 0 {
		t.Errorf("local calls = %d, want 0", localH.callCount())
	}
	counter.AssertZero(t, "ask empty api key")
}

// TestAskFailClosed503 pins fail-closed behavior under flag ON:
// s.core == nil answers local 503 (no Retry-After), nil handler answers
// local 503 (no Retry-After, zero core contact), authorizer deny
// answers 403, and retryable/uninstrumented outcomes classify cleanly.
func TestAskFailClosed503(t *testing.T) {
	t.Parallel()

	t.Run("nil core origin", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		localH := &countingLibrary{body: `{"local":true}`}
		srv := NewServer("", skeletonTestKey).
			WithTelemetry(tel).
			WithAskCompute(true).
			WithAskHandler(localH)

		rec := serveAskIdentical(srv.Handler(DefaultV0Sunset), "/api/v0/ask", `{"question":"hi"}`, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Retry-After = %q, want empty", got)
		}
		if localH.callCount() != 0 {
			t.Errorf("local calls = %d, want 0", localH.callCount())
		}
		snap := tel.snapshot()
		if got := snap.dispatches["ask"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("native local_503 = %d, want 1", got)
		}
	})

	t.Run("nil ask handler", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		_, handler, core, counter := askServer(t, nil, true, tel)

		rec := serveAskIdentical(handler, "/api/v0/ask", `{"question":"hi"}`, "")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Errorf("Retry-After = %q, want empty", got)
		}
		if core.hits != 0 {
			t.Errorf("core.hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "ask nil handler")
		snap := tel.snapshot()
		if got := snap.dispatches["ask"][viaNative][outcomeLocal503]; got != 1 {
			t.Errorf("native local_503 = %d, want 1", got)
		}
		if got := snap.authorizer["ask"][decisionAllow]; got != 1 {
			t.Errorf("authorizer allow = %d, want 1", got)
		}
	})

	t.Run("authorizer deny branch", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		localH := &countingLibrary{body: `{"local":true}`}
		srv, _, core, counter := askServer(t, localH, true, tel)

		req := authedRequest(http.MethodPost, "/api/v0/ask")
		rec := httptest.NewRecorder()
		srv.serveAskLocalAs(rec, req, false)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), leafbFamilyDenyMessage) {
			t.Errorf("body = %q, want %q", rec.Body.String(), leafbFamilyDenyMessage)
		}
		if localH.callCount() != 0 || core.hits != 0 {
			t.Errorf("local=%d core.hits=%d, want 0, 0", localH.callCount(), core.hits)
		}
		counter.AssertZero(t, "ask deny branch")
		snap := tel.snapshot()
		if got := snap.authorizer["ask"][decisionDeny]; got != 1 {
			t.Errorf("authorizer deny = %d, want 1", got)
		}
		if got := snap.dispatches["ask"][viaNative][outcomeDenied]; got != 1 {
			t.Errorf("native denied = %d, want 1", got)
		}
	})

	t.Run("retryable 503 and direct uninstrumented telemetry", func(t *testing.T) {
		t.Parallel()
		tel := NewTelemetry(nil)
		retryH := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"state":"unavailable"}`))
		})
		srv, _, core, counter := askServer(t, retryH, true, tel)

		req := authedRequest(http.MethodPost, "/api/v0/ask")
		rec := httptest.NewRecorder()
		srv.serveAskLocal(rec, req)

		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "2" {
			t.Fatalf("got %d Retry-After=%q, want 503 Retry-After=2", rec.Code, rec.Header().Get("Retry-After"))
		}
		if core.hits != 0 {
			t.Errorf("core.hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "ask direct retryable 503")
		snap := tel.snapshot()
		if got := snap.dispatches["ask"][viaNative][outcomeLocalRetryable]; got != 1 {
			t.Errorf("native local_retryable_503 = %d, want 1", got)
		}
	})
}

// TestAskFlagOffIdentity pins the dark default: with flag OFF (even
// when an Ask handler is attached), shared-key calls forward to core on
// viaNative and never touch the Ask handler.
func TestAskFlagOffIdentity(t *testing.T) {
	t.Parallel()

	tel := NewTelemetry(nil)
	localH := &countingLibrary{body: `{"local":true}`}
	_, handler, core, counter := askServer(t, localH, false, tel)

	rec := serveAskIdentical(handler, "/api/v0/ask", `{"question":"hi"}`, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
		t.Fatalf("OFF serve = %d %q, want 200 forwarded", rec.Code, rec.Body.String())
	}
	if localH.callCount() != 0 {
		t.Errorf("local calls = %d, want 0", localH.callCount())
	}
	if core.hits != 1 || counter.Calls() != 1 {
		t.Errorf("core.hits=%d counter=%d, want 1, 1", core.hits, counter.Calls())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["ask"][viaNative][outcomeCoreOK]; got != 1 {
		t.Errorf("native core_ok = %d, want 1", got)
	}
}

func assertBoundedDeadline(t *testing.T, label string, got, before, after time.Time, timeout time.Duration) {
	t.Helper()
	if got.IsZero() {
		t.Fatalf("%s: got zero deadline, want bounded near +%s", label, timeout)
	}
	minBound := before.Add(timeout - 5*time.Millisecond)
	maxBound := after.Add(timeout + 5*time.Millisecond)
	if got.Before(minBound) || got.After(maxBound) {
		t.Fatalf("%s: deadline %v outside [%v, %v]", label, got, minBound, maxBound)
	}
}

// TestServeAskLocalAsEntryClearAndDeferredFinalFlushBound directly pins
// both write-deadline lifecycle lines in Server.serveAskLocalAs:
//  1. sw.clearWriteDeadline() on entry before handler.ServeHTTP runs.
//  2. defer sw.setBoundedWriteDeadline() after handler.ServeHTTP returns
//     so net/http's final flush cannot hang on a stalled client socket.
//
// Deleting either line alone fails both subtests.
func TestServeAskLocalAsEntryClearAndDeferredFinalFlushBound(t *testing.T) {
	t.Parallel()

	const timeout = 250 * time.Millisecond

	t.Run("no-write handler", func(t *testing.T) {
		t.Parallel()

		dw := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}
		var entryLen int
		var entryZero bool
		h := http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			entryLen = len(dw.deadlines)
			if entryLen > 0 {
				entryZero = dw.deadlines[0].IsZero()
			}
		})

		srv, _, core, counter := askServer(t, h, true, NewTelemetry(nil))
		srv.WithAskWriteTimeout(timeout)

		before := time.Now()
		srv.serveAskLocalAs(dw, authedRequest(http.MethodPost, "/api/v0/ask"), true)
		after := time.Now()

		if entryLen != 1 || !entryZero {
			t.Fatalf("on handler entry: len(deadlines)=%d zero=%v, want 1 true", entryLen, entryZero)
		}
		if len(dw.deadlines) != 2 {
			t.Fatalf("len(deadlines) = %d (%v), want 2 [entry clear, deferred bound]", len(dw.deadlines), dw.deadlines)
		}
		assertBoundedDeadline(t, "deferred final-flush bound", dw.deadlines[1], before, after, timeout)
		if core.hits != 0 {
			t.Errorf("core.hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "ask entry clear no-write")
	})

	t.Run("write and flush handler", func(t *testing.T) {
		t.Parallel()

		dw := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}
		var entryLen int
		var entryZero bool
		var exitLen int
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			entryLen = len(dw.deadlines)
			if entryLen > 0 {
				entryZero = dw.deadlines[0].IsZero()
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("chunk"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			exitLen = len(dw.deadlines)
		})

		srv, _, core, counter := askServer(t, h, true, NewTelemetry(nil))
		srv.WithAskWriteTimeout(timeout)

		before := time.Now()
		srv.serveAskLocalAs(dw, authedRequest(http.MethodPost, "/api/v0/ask"), true)
		after := time.Now()

		if entryLen != 1 || !entryZero {
			t.Fatalf("on handler entry (before first write): len(deadlines)=%d zero=%v, want 1 true", entryLen, entryZero)
		}
		// Sequence: [0]=entry clear, [1]=Write bound, [2]=Write clear,
		// [3]=Flush bound, [4]=Flush clear, [5]=deferred final-flush bound.
		if exitLen != 5 || len(dw.deadlines) != 6 {
			t.Fatalf("exitLen=%d len(deadlines)=%d (%v), want 5 and 6", exitLen, len(dw.deadlines), dw.deadlines)
		}
		for _, idx := range []int{0, 2, 4} {
			if !dw.deadlines[idx].IsZero() {
				t.Errorf("deadlines[%d] = %v, want zero clear", idx, dw.deadlines[idx])
			}
		}
		for _, idx := range []int{1, 3, 5} {
			assertBoundedDeadline(t, "bounded deadline", dw.deadlines[idx], before, after, timeout)
		}
		if dw.flushes != 1 {
			t.Errorf("flushes = %d, want 1", dw.flushes)
		}
		if core.hits != 0 {
			t.Errorf("core.hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "ask entry clear write+flush")
	})
}
