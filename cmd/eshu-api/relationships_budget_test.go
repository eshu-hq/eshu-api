// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type relBudgetGraphFake struct {
	mu     sync.Mutex
	block  bool
	runErr error
}

func (f *relBudgetGraphFake) NewReadSession(context.Context) graphread.Session {
	return &relBudgetFakeSession{f: f}
}

func (f *relBudgetGraphFake) Close(context.Context) error { return nil }

type relBudgetFakeSession struct{ f *relBudgetGraphFake }

func (s *relBudgetFakeSession) Close(context.Context) error { return nil }

func (s *relBudgetFakeSession) Run(ctx context.Context, cypher string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	block := s.f.block
	err := s.f.runErr
	s.f.mu.Unlock()

	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(cypher, "RETURN count(r) AS count"):
		return []map[string]any{{"count": int64(2)}}, nil
	case strings.Contains(cypher, "RETURN type(r) AS verb"):
		return []map[string]any{{"verb": "DEPENDS_ON", "source_tool": "terraform", "count": int64(2)}}, nil
	default:
		return []map[string]any{{
			"source_id": "wl:api", "source_name": "orders-api",
			"target_id": "wl:db", "target_name": "orders-db",
			"evidence": "boot-seeded", "source_tool": "terraform",
		}}, nil
	}
}

func TestRelationshipsProductionBudgetExpiryAndNonBudgetErrors(t *testing.T) {
	t.Parallel()

	routes := []struct {
		name      string
		lane      api.WaveComputeLane
		path      string
		v1Path    string
		body      string
		err500Sub string
		okSub     string
	}{
		{
			name:      "catalog",
			lane:      api.WaveLaneRelationshipsCatalog,
			path:      relCatalogPath,
			v1Path:    relCatalogV1Path,
			body:      `{}`,
			err500Sub: "relationships catalog read failed",
			okSub:     `"verb_count":33`,
		},
		{
			name:      "edges",
			lane:      api.WaveLaneRelationshipsEdges,
			path:      relEdgesPath,
			v1Path:    relEdgesV1Path,
			body:      `{"verb":"DEPENDS_ON","source_tool":"terraform"}`,
			err500Sub: "relationship edges read failed",
			okSub:     `"orders-api"`,
		},
	}

	for _, rt := range routes {
		t.Run(rt.name+"/budget_expiry_503_retry_after_1", func(t *testing.T) {
			t.Parallel()

			_, hits := countingCore(t)
			get := bootEnv(relAllOnEnv(nil))
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			graph, _ := relBootGraphRuntime(b, get, &relBudgetGraphFake{block: true})
			var logBuf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&logBuf, nil))
			srv := api.NewServer("key").
				WithTelemetry(api.NewTelemetry(log)).
				WithWaveComputeRequestBudget(rt.lane, 15*time.Millisecond)
			if err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, Log: log,
			}); err != nil {
				t.Fatalf("applyWaveComputeLanes = %v", err)
			}
			h := srv.Handler(api.DefaultV0Sunset)

			targets := []struct {
				path   string
				accept string
			}{
				{rt.path, ""},
				{rt.path, api.EnvelopeMIME},
				{rt.v1Path, ""},
			}
			for _, reqTC := range targets {
				req := relBootReq(reqTC.path, rt.body, "Bearer key")
				if reqTC.accept != "" {
					req.Header.Set("Accept", reqTC.accept)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s accept=%q = %d %q, want 503", reqTC.path, reqTC.accept, rec.Code, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != "1" {
					t.Errorf("%s accept=%q Retry-After = %q, want 1", reqTC.path, reqTC.accept, got)
				}
				if !strings.Contains(rec.Body.String(), "backend_unavailable") || !strings.Contains(rec.Body.String(), `"reason":"timeout"`) {
					t.Errorf("%s accept=%q body = %q, want backend_unavailable with reason timeout", reqTC.path, reqTC.accept, rec.Body.String())
				}
			}
			if hits.Load() != 0 {
				t.Fatalf("core hits = %d, want 0", hits.Load())
			}
			if !strings.Contains(logBuf.String(), `"outcome":"local_retryable_503"`) {
				t.Errorf("request logs missing local_retryable_503:\n%s", logBuf.String())
			}
			metricsRec := httptest.NewRecorder()
			h.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			wantMetric := `eshu_api_dispatch_total{family="infra",via="native",outcome="local_retryable_503"} 3`
			if metricsRec.Code != http.StatusOK || !strings.Contains(metricsRec.Body.String(), wantMetric) {
				t.Errorf("/metrics (%d) missing %q:\n%s", metricsRec.Code, wantMetric, metricsRec.Body.String())
			}
		})

		t.Run(rt.name+"/non_budget_500_504_503_200_404_passthrough", func(t *testing.T) {
			t.Parallel()

			_, hits := countingCore(t)
			get := bootEnv(relAllOnEnv(nil))
			fake := &relBudgetGraphFake{}
			b := &boot{}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
			graph, _ := relBootGraphRuntime(b, get, fake)
			srv := api.NewServer("key").WithTelemetry(api.NewTelemetry(slog.New(slog.DiscardHandler)))
			if err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph,
			}); err != nil {
				t.Fatalf("applyWaveComputeLanes = %v", err)
			}
			h := srv.Handler(api.DefaultV0Sunset)

			// Real non-budget 500 (r.Context().Err() == nil) passes through untouched without leaking secret.
			fake.mu.Lock()
			fake.runErr = errors.New("bolt://secret-host:7687 password=hunter2 boom")
			fake.mu.Unlock()
			rec500 := httptest.NewRecorder()
			h.ServeHTTP(rec500, relBootReq(rt.path, rt.body, "Bearer key"))
			if rec500.Code != http.StatusInternalServerError || rec500.Header().Get("Retry-After") != "" || !strings.Contains(rec500.Body.String(), rt.err500Sub) {
				t.Fatalf("non-budget 500 = %d retry=%q %q, want 500 containing %q", rec500.Code, rec500.Header().Get("Retry-After"), rec500.Body.String(), rt.err500Sub)
			}
			if strings.Contains(rec500.Body.String(), "hunter2") || strings.Contains(rec500.Body.String(), "secret-host") {
				t.Errorf("non-budget 500 leaked secret: %q", rec500.Body.String())
			}

			// Graph-query 504 deadline (r.Context().Err() == nil) passes through untouched.
			fake.mu.Lock()
			fake.runErr = &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}
			fake.mu.Unlock()
			rec504 := httptest.NewRecorder()
			h.ServeHTTP(rec504, relBootReq(rt.path, rt.body, "Bearer key"))
			if rec504.Code != http.StatusGatewayTimeout || rec504.Header().Get("Retry-After") != "" || !strings.Contains(rec504.Body.String(), "graph query exceeded its deadline") {
				t.Fatalf("graph 504 = %d retry=%q %q, want 504", rec504.Code, rec504.Header().Get("Retry-After"), rec504.Body.String())
			}

			// Graph-unavailable 503 passes through with Retry-After: 2 untouched.
			fake.mu.Lock()
			fake.runErr = &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}
			fake.mu.Unlock()
			rec503 := httptest.NewRecorder()
			h.ServeHTTP(rec503, relBootReq(rt.path, rt.body, "Bearer key"))
			if rec503.Code != http.StatusServiceUnavailable || rec503.Header().Get("Retry-After") != "2" || !strings.Contains(rec503.Body.String(), "graph temporarily unavailable") {
				t.Fatalf("graph 503 = %d retry=%q %q, want 503 Retry-After=2", rec503.Code, rec503.Header().Get("Retry-After"), rec503.Body.String())
			}

			// Normal 200 and 404 (plus 400 on edges) pass through untouched.
			fake.mu.Lock()
			fake.runErr = nil
			fake.mu.Unlock()
			rec200 := httptest.NewRecorder()
			h.ServeHTTP(rec200, relBootReq(rt.path, rt.body, "Bearer key"))
			if rec200.Code != http.StatusOK || !strings.Contains(rec200.Body.String(), rt.okSub) {
				t.Fatalf("200 = %d %q, want 200 containing %q", rec200.Code, rec200.Body.String(), rt.okSub)
			}
			rec404 := httptest.NewRecorder()
			h.ServeHTTP(rec404, relBootReq(rt.path+"/", rt.body, "Bearer key"))
			if rec404.Code != http.StatusNotFound {
				t.Fatalf("404 = %d %q, want 404", rec404.Code, rec404.Body.String())
			}
			if rt.lane == api.WaveLaneRelationshipsEdges {
				rec400 := httptest.NewRecorder()
				h.ServeHTTP(rec400, relBootReq(rt.path, `{"verb":"UNKNOWN"}`, "Bearer key"))
				if rec400.Code != http.StatusBadRequest {
					t.Fatalf("400 = %d %q, want 400", rec400.Code, rec400.Body.String())
				}
			}
			if hits.Load() != 0 {
				t.Fatalf("core hits = %d, want 0", hits.Load())
			}
		})
	}

	t.Run("budget_writer_unwrap_and_write_guards", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		bw := &relationshipsBudgetWriter{ResponseWriter: rec, ctx: ctx}
		if bw.Unwrap() != rec {
			t.Fatalf("Unwrap() did not return underlying ResponseWriter")
		}
		bw.WriteHeader(http.StatusInternalServerError)
		bw.WriteHeader(http.StatusOK) // duplicate WriteHeader after write is ignored
		if _, err := bw.Write([]byte("suppressed")); err != nil {
			t.Fatalf("suppressed Write = %v", err)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("suppressed body leaked %q", rec.Body.String())
		}

		passRec := httptest.NewRecorder()
		pw := &relationshipsBudgetWriter{ResponseWriter: passRec, ctx: context.Background()}
		if _, err := pw.Write([]byte("ok")); err != nil {
			t.Fatalf("direct Write = %v", err)
		}
		if passRec.Body.String() != "ok" {
			t.Fatalf("direct Write body = %q, want ok", passRec.Body.String())
		}

		// Budget-expired 500s and 504s are both suppressed so the wave
		// terminal can answer its 503 instead (#824). Expiry here is the
		// real expired ctx above, decided by the shared
		// api.WaveBudgetExpired predicate the wave terminal also applies.
		for _, code := range []int{http.StatusInternalServerError, http.StatusGatewayTimeout} {
			lagRec := httptest.NewRecorder()
			lw := &relationshipsBudgetWriter{ResponseWriter: lagRec, ctx: ctx}
			lw.WriteHeader(code)
			if !lw.suppressed {
				t.Errorf("expired budget WriteHeader(%d) suppressed = false, want true", code)
			}
			if _, err := lw.Write([]byte("suppressed")); err != nil {
				t.Errorf("expired budget suppressed Write(%d) = %v", code, err)
			}
			if lagRec.Body.Len() != 0 {
				t.Errorf("expired budget %d body leaked %q", code, lagRec.Body.String())
			}
		}

		// Timer-delivery lag window (eshu-hq/eshu-api#824): the deadline
		// instant has passed but Err() still reports nil. The writer
		// must decide expiry from the deadline instant (via the shared
		// api.WaveBudgetExpired predicate), not from the sampled Err()
		// alone: a graph-deadline 504 synthesized in that window must
		// be suppressed like a 500 so the wave terminal can answer its
		// 503 instead. An Err()-only regression in the writer's
		// predicate call turns exactly this loop red.
		lagCtx := laggingDeadlineContext{deadline: time.Now().Add(-time.Second)}
		for _, code := range []int{http.StatusInternalServerError, http.StatusGatewayTimeout} {
			lagRec := httptest.NewRecorder()
			lw := &relationshipsBudgetWriter{ResponseWriter: lagRec, ctx: lagCtx}
			lw.WriteHeader(code)
			if !lw.suppressed {
				t.Errorf("lagging deadline WriteHeader(%d) suppressed = false, want true", code)
			}
			if _, err := lw.Write([]byte("suppressed")); err != nil {
				t.Errorf("lagging deadline suppressed Write(%d) = %v", code, err)
			}
			if lagRec.Body.Len() != 0 {
				t.Errorf("lagging deadline %d body leaked %q", code, lagRec.Body.String())
			}
		}

		// A genuine graph 504 with a live budget, and a 503 even after
		// the deadline instant, still pass straight through.
		liveCtx, liveCancel := context.WithDeadline(context.Background(), time.Now().Add(time.Minute))
		defer liveCancel()
		liveRec := httptest.NewRecorder()
		liveW := &relationshipsBudgetWriter{ResponseWriter: liveRec, ctx: liveCtx}
		liveW.WriteHeader(http.StatusGatewayTimeout)
		if liveW.suppressed || liveRec.Code != http.StatusGatewayTimeout {
			t.Errorf("live budget 504 suppressed = %v code = %d, want pass-through 504", liveW.suppressed, liveRec.Code)
		}
		pass503Rec := httptest.NewRecorder()
		w503 := &relationshipsBudgetWriter{ResponseWriter: pass503Rec, ctx: ctx}
		w503.WriteHeader(http.StatusServiceUnavailable)
		if w503.suppressed || pass503Rec.Code != http.StatusServiceUnavailable {
			t.Errorf("expired budget 503 suppressed = %v code = %d, want pass-through 503", w503.suppressed, pass503Rec.Code)
		}
		// The same 503 in the lag window (deadline instant passed,
		// Err() still nil) also passes straight through: only 500
		// and 504 are suppressed.
		lag503Rec := httptest.NewRecorder()
		lagW503 := &relationshipsBudgetWriter{ResponseWriter: lag503Rec, ctx: lagCtx}
		lagW503.WriteHeader(http.StatusServiceUnavailable)
		if lagW503.suppressed || lag503Rec.Code != http.StatusServiceUnavailable {
			t.Errorf("lagging deadline 503 suppressed = %v code = %d, want pass-through 503", lagW503.suppressed, lag503Rec.Code)
		}
	})
}

// laggingDeadlineContext is a deterministic stub for the context timer
// delivery lag window (eshu-hq/eshu-api#824): Deadline reports deadline
// while Err reports err, with no coupling between the two, so a test can
// hold the exact state a descheduled goroutine observes when wall-clock
// time is past the deadline but cancellation has not been delivered yet.
type laggingDeadlineContext struct {
	deadline time.Time
	err      error
}

// Deadline returns the stub's fixed deadline instant.
func (c laggingDeadlineContext) Deadline() (time.Time, bool) { return c.deadline, true }

// Done returns nil: the stub never delivers cancellation.
func (laggingDeadlineContext) Done() <-chan struct{} { return nil }

// Err returns the stub's fixed error, independent of the deadline.
func (c laggingDeadlineContext) Err() error { return c.err }

// Value returns nil for every key; the stub carries no values.
func (laggingDeadlineContext) Value(any) any { return nil }
