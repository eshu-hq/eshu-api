// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// #424 bounded-wait proofs through the real muxes (arbiter
// ruling (c), Required proof 2; updated for #713 parent-first
// caller-deadline parity): with the shared 4-slot pool
// saturated by blocked sessions and the queued runner's own
// per-statement budget expiring sooner than a slot can free
// (while the caller context stays live), a queued impact leg
// answers the bridged deadline face — a 504 envelope byte-equal
// between the dest flag-ON lane and the standalone library mux
// — where the superseded fail-fast admission answered an
// instant 503. Conversely, a plain caller deadline that expires
// before the per-statement budget returns raw
// context.DeadlineExceeded so the handler answers its fixed 500
// matching core. The pilot (#415) and one L4 route (#421) carry
// the dest leg here (the L4-followup re-proof: served-or-504
// instead of instant-503); cancel-during-wait runs on the #424
// selector fan-out standalone, asserting zero sessions opened
// for the canceled legs and the handler returning (every
// fan-out WaitGroup drained).

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// gateGraphSessions is a graphread SessionFactory whose
// sessions block until the current gate is released, then
// answer empty. It counts opened sessions and in-flight
// statements so a test can saturate the pool deterministically
// and prove a queued or canceled leg opened nothing.
type gateGraphSessions struct {
	mu       sync.Mutex
	release  chan struct{}
	opened   atomic.Int64
	inflight atomic.Int64
}

func (g *gateGraphSessions) NewReadSession(context.Context) graphread.Session {
	g.opened.Add(1)
	return &gateGraphSession{g: g}
}

func (g *gateGraphSessions) Close(context.Context) error { return nil }

// arm installs a fresh closed gate and returns its release.
func (g *gateGraphSessions) arm() (release func()) {
	ch := make(chan struct{})
	g.mu.Lock()
	g.release = ch
	g.mu.Unlock()
	var once sync.Once
	return func() { once.Do(func() { close(ch) }) }
}

func (g *gateGraphSessions) gate() chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.release
}

type gateGraphSession struct{ g *gateGraphSessions }

func (s *gateGraphSession) Run(ctx context.Context, _ string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.g.inflight.Add(1)
	defer s.g.inflight.Add(-1)
	select {
	case <-s.g.gate():
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *gateGraphSession) Close(context.Context) error { return nil }

func gateQueryRunner(t *testing.T, gate *gateGraphSessions) *graphread.QueryRunner {
	t.Helper()
	runner, err := graphread.NewQueryRunner(gate, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return runner
}

// serveWaitBound issues one shared-key POST under ctx with the
// pinned parity correlation ID.
func serveWaitBound(handler http.Handler, ctx context.Context, target, body string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodPost, target)
	req = req.WithContext(ctx)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// saturatePool parks one #424 request (4-wide selector) on the
// gated sessions until all 4 slots are held, and returns the
// release plus the channel its recorder lands on.
func saturatePool(t *testing.T, handler http.Handler, gate *gateGraphSessions) (func(), <-chan *httptest.ResponseRecorder) {
	t.Helper()
	release := gate.arm()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- serveResourceIdentical(handler, impactResourceInvestigationPath, resourceInvestigationBody)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for gate.inflight.Load() < 4 {
		if time.Now().After(deadline) {
			release()
			t.Fatalf("pool never saturated: in-flight = %d, want 4", gate.inflight.Load())
		}
		time.Sleep(time.Millisecond)
	}
	return release, done
}

// TestImpactQueuedLegDeadline504ByteEqual is Required proof 2
// through the real mux: driven by QueryRunner's per-statement
// budget (WithReadTimeout on the shared 4-slot semaphore, with
// a live request context), a queued leg whose statement budget
// expires while it waits answers the 504, byte-equal dest-vs-
// standalone, and the same request serves 200 once released.
func TestImpactQueuedLegDeadline504ByteEqual(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		body string
	}{
		{"pilot blast-radius", impactBlastRadiusPath, blastRepositoryBody},
		{"l4 entity-map", impactEntityMapPath, `{"from":"payments","from_type":"repository"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gate := &gateGraphSessions{}
			base := gateQueryRunner(t, gate)
			holderLibrary := impactBlastMux(t, nil, base)
			library := impactBlastMux(t, nil, base.WithReadTimeout(60*time.Millisecond))
			srv, handler, core, counter := impactBlastServer(t, library)
			standalone := deprecationHeadersMiddleware(
				v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

			queued504 := func(h http.Handler) *httptest.ResponseRecorder {
				release, saturated := saturatePool(t, holderLibrary, gate)
				rec := serveWaitBound(h, context.Background(), tc.path, tc.body)
				release()
				if holder := <-saturated; holder.Code != http.StatusOK {
					t.Errorf("saturating request = %d %q, want the handler 200 after release", holder.Code, holder.Body.String())
				}
				return rec
			}

			want := queued504(standalone)
			got := queued504(handler)
			assertScannerParity(t, tc.name+"/queued-504", got, want)
			if got.Code != http.StatusGatewayTimeout {
				t.Errorf("queued leg = %d %q, want the bridged deadline 504 (fail-fast answered an instant 503)", got.Code, got.Body.String())
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "impact queued-leg 504 "+tc.name)

			// Served, not refused, once the pool frees.
			rec := serveWaitBound(handler, context.Background(), tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Errorf("post-release %s = %d %q, want the handler 200", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

// TestImpactPlainCallerDeadlineAnswers500 proves the parent-first
// caller-deadline parity (#713): when a plain request deadline
// expires while waiting on the saturated pool (ahead of the 10 s
// per-statement budget), QueryRunner returns raw
// context.DeadlineExceeded and the impact handlers answer their
// fixed 500s matching core, never the bridged 504.
func TestImpactPlainCallerDeadlineAnswers500(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		path    string
		body    string
		wantMsg string
	}{
		{"pilot blast-radius", impactBlastRadiusPath, blastRepositoryBody, "blast radius query failed"},
		{"l4 entity-map", impactEntityMapPath, `{"from":"payments","from_type":"repository"}`, "entity map start resolution failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gate := &gateGraphSessions{}
			library := impactBlastMux(t, nil, gateQueryRunner(t, gate))
			_, handler, core, counter := impactBlastServer(t, library)

			release, saturated := saturatePool(t, library, gate)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			rec := serveWaitBound(handler, ctx, tc.path, tc.body)
			release()
			if holder := <-saturated; holder.Code != http.StatusOK {
				t.Errorf("saturating request = %d %q, want the handler 200 after release", holder.Code, holder.Body.String())
			}
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.wantMsg) {
				t.Errorf("%s plain caller deadline = %d %q, want 500 containing %q", tc.name, rec.Code, rec.Body.String(), tc.wantMsg)
			}
			if core.hits != 0 {
				t.Errorf("core hits = %d, want 0", core.hits)
			}
			counter.AssertZero(t, "impact plain caller deadline 500 "+tc.name)
		})
	}
}

// TestImpactCancelDuringWaitDrainsFanout is the cancel half of
// Required proof 2 on the #424 fan-out itself: canceling the
// request while its selector legs wait for slots opens zero
// sessions for those legs and the handler returns — every
// fan-out WaitGroup drained, no goroutine left on the wait.
func TestImpactCancelDuringWaitDrainsFanout(t *testing.T) {
	t.Parallel()

	gate := &gateGraphSessions{}
	library := impactBlastMux(t, nil, gateQueryRunner(t, gate))
	release, saturated := saturatePool(t, library, gate)
	openedBefore := gate.opened.Load()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- serveWaitBound(library, ctx, impactResourceInvestigationPath, resourceInvestigationBody)
	}()
	// Let the selector legs park: some on the pin's semaphore,
	// the rest inside QueryRunner's slot wait.
	time.Sleep(50 * time.Millisecond)
	select {
	case rec := <-done:
		t.Fatalf("request answered %d before cancel, want its legs still queued", rec.Code)
	default:
	}
	cancel()
	select {
	case rec := <-done:
		t.Logf("canceled request answered %d after its legs drained", rec.Code)
	case <-time.After(2 * time.Second):
		t.Fatal("handler never returned after cancel: a fan-out WaitGroup did not drain")
	}
	if got := gate.opened.Load(); got != openedBefore {
		t.Errorf("sessions opened %d -> %d, want zero sessions for the canceled legs", openedBefore, got)
	}

	release()
	if holder := <-saturated; holder.Code != http.StatusOK {
		t.Errorf("saturating request = %d %q, want the handler 200 after release", holder.Code, holder.Body.String())
	}
}
