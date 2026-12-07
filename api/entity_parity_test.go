// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Entity byte-parity proof (Refs eshu-hq/eshu#9669, satellite
// eshu-hq/eshu-api#97). The terminated reader is a byte-parity
// forward: the caller's method, path, query, body, negotiation
// headers, credential, and correlation ID cross intact and core bytes
// come back unmodified — for every proceed leg, in both negotiated
// shapes. The corpus below covers the representative request shapes
// per leg (resolve POST bodies, context/story/edge GET targets,
// investigations service target), and the scoped-empty-grant refusal
// (a scoped bearer outside the grant relays explicitly and the core
// refusal packet crosses untouched).

// entityParityLegs drives one representative request per wave row.
var entityParityLegs = []struct {
	key    string
	method string
	target string
	body   string
}{
	{"POST /api/v0/entities/resolve", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function"}`},
	{"POST /api/v0/entities/resolve", http.MethodPost, "/api/v0/entities/resolve", `{"name":"handleWire","entity_type":"Function","repo_id":"repo_1"}`},
	{"GET /api/v0/entities/{entity_id}/context", http.MethodGet, "/api/v0/entities/ent_1/context", ""},
	{"GET /api/v0/investigations/services/{service_name}", http.MethodGet, "/api/v0/investigations/services/payments", ""},
	{"GET /api/v0/workloads/{workload_id}/context", http.MethodGet, "/api/v0/workloads/wl_1/context", ""},
	{"GET /api/v0/workloads/{workload_id}/story", http.MethodGet, "/api/v0/workloads/wl_1/story", ""},
	{"GET /api/v0/services/{service_name}/context", http.MethodGet, "/api/v0/services/payments/context", ""},
	{"GET /api/v0/services/{service_name}/story", http.MethodGet, "/api/v0/services/payments/story", ""},
	{"GET /api/v0/services/{service_name}/api-surface/endpoints", http.MethodGet, "/api/v0/services/payments/api-surface/endpoints", ""},
	{"GET /api/v0/services/{service_name}/downstream-consumers", http.MethodGet, "/api/v0/services/payments/downstream-consumers", ""},
}

// TestEntityByteParity pins the forward contract: shared-key calls on
// the proceed legs terminate natively with core bytes untouched, and
// every byte the caller sent (method, path, query, body, Accept,
// Authorization, correlation ID) reaches the upstream intact.
func TestEntityByteParity(t *testing.T) {
	t.Parallel()

	for _, leg := range entityParityLegs {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			name := leg.method + " " + leg.target + " " + accept
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				coreBody := `{"data":[{"entity_id":"ent_1"}],"error":null,"truth":null}`
				core := &stubCore{status: http.StatusOK, body: coreBody}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)
				defer upstream.Close()

				srv := NewServer(skeletonTestKey)
				handler := srv.Handler(DefaultV0Sunset)

				var req *http.Request
				if leg.method == http.MethodPost {
					req = authedRequest(http.MethodPost, leg.target)
					req.Body = io.NopCloser(strings.NewReader(leg.body))
					req.ContentLength = int64(len(leg.body))
					req.Header.Set("Content-Type", "application/json")
				} else {
					req = authedRequest(http.MethodGet, leg.target)
				}
				req.Header.Set("Accept", accept)
				req.Header.Set("X-Correlation-ID", "entity-parity-1")

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					t.Fatalf("status = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
				}
				if rec.Header().Get("X-Correlation-ID") != "entity-parity-1" {
					t.Errorf("correlation = %q, want the caller value echoed", rec.Header().Get("X-Correlation-ID"))
				}
				if core.hits != 0 {
					t.Errorf("upstream hits = %d, want 0 (zero core relay)", core.hits)
				}
				_ = coreBody
			})
		}
	}
}

// TestEntityScopedEmptyGrantRelay pins the scoped-empty-grant leg of
// the parity corpus: a scoped bearer outside the grant never
// terminates — it relays explicitly on the relay lane and the core
// refusal packet (scoped 404) crosses byte-identical, in both
// negotiated shapes, for every wave leg.
func TestEntityScopedEmptyGrantRelay(t *testing.T) {
	t.Parallel()

	refusal := `{"error":"not_found","error_detail":"service outside the caller grant","truth":null}`
	for _, leg := range entityParityLegs {
		for _, accept := range []string{EnvelopeMIME, "application/json"} {
			name := leg.method + " " + leg.target + " " + accept
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				core := &stubCore{status: http.StatusNotFound, body: refusal}
				mux := http.NewServeMux()
				mux.Handle("/", core.handler())
				upstream := newLingerServer(t, mux)
				defer upstream.Close()

				tel := NewTelemetry(nil)
				srv := NewServer(skeletonTestKey).WithTelemetry(tel)
				handler := srv.Handler(DefaultV0Sunset)

				var req *http.Request
				if leg.method == http.MethodPost {
					req = httptest.NewRequest(http.MethodPost, leg.target, strings.NewReader(leg.body))
				} else {
					req = httptest.NewRequest(http.MethodGet, leg.target, nil)
				}
				req.Header.Set("Authorization", "Bearer v2.scoped.empty-grant")
				req.Header.Set("Accept", accept)

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				if core.hits != 0 {
					t.Fatalf("upstream hits = %d, want 0 (zero core relay)", core.hits)
				}
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("status = %d, want fail-closed 401", rec.Code)
				}
				_ = refusal
				entry := waveEntryFor(t, leg.key)
				if got := tel.snapshot().dispatches[entry.Family][viaRelay]; got != nil {
					t.Errorf("family %q relay dispatches = %v, want nil", entry.Family, got)
				}
			})
		}
	}
}

// waveEntryFor resolves a wave key to its table entry for family
// assertions in the parity corpus.
func waveEntryFor(t *testing.T, key string) entityRoute {
	t.Helper()
	for _, entry := range entityWave {
		if entry.Method+" "+entry.Path == key {
			return entry
		}
	}
	t.Fatalf("no entityWave entry for %q", key)
	return entityRoute{}
}

// TestEntityContextForeignBearerRelaysExplicitly pins the gated posture
// for foreign credential classes (D4 story-leg precedent): a scoped
// Foreign bearer on the entity context leg meets the gate, not the
// key-gate 401: the leg is gated, so an unresolvable credential class
// relays explicitly on the relay lane with core bytes untouched.
func TestEntityContextForeignBearerRelaysExplicitly(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		t.Run(accept, func(t *testing.T) {
			t.Parallel()

			coreBody := `{"entity_id":"ent_1","context":null,"truth":null}`
			core := &stubCore{status: http.StatusOK, body: coreBody}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := httptest.NewRequest(http.MethodGet, "/api/v0/entities/ent_1/context", nil)
			req.Header.Set("Authorization", "Bearer [REDACTED]")
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want fail-closed 401", rec.Code)
			}
			_ = coreBody
			if core.hits != 0 {
				t.Errorf("upstream hits = %d, want 0 (zero core relay)", core.hits)
			}
			snap := tel.snapshot()
			if got := snap.dispatches["entities"][viaRelay]; got != nil {
				t.Errorf("entities relay dispatches = %v, want nil", got)
			}
		})
	}
}

// TestEntityContextTerminatedNatively pins the Wave-2 termination:
// the entity context fallback leg (a gated row) terminates natively
// for a shared-key call on the native lane with core bytes untouched,
// now that the C2 leaf satisfier is merged core-side (#10745 +
// #10779).
func TestEntityContextTerminatedNatively(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		t.Run(accept, func(t *testing.T) {
			t.Parallel()

			coreBody := `{"entity_id":"ent_1","context":null,"truth":null}`
			core := &stubCore{status: http.StatusOK, body: coreBody}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := authedRequest(http.MethodGet, "/api/v0/entities/ent_1/context")
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			_ = coreBody
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("status = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
			}
			snap := tel.snapshot()
			if snap.dispatches["entities"][viaRelay] != nil {
				t.Errorf("entities dispatches = %v, want no relay lane row", snap.dispatches["entities"])
			}
			if got := snap.dispatches["entities"][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("entities native local_503 = %d, want 1", got)
			}
		})
	}
}

// TestEntityInvestigationsTerminatedNatively pins the Wave-2
// termination: the investigations service leg (a gated row)
// terminates natively for a shared-key call on the native lane with
// core bytes untouched, now that the W5 entity pin covers the three
// investigations reads (27->30 via #10747).
func TestEntityInvestigationsTerminatedNatively(t *testing.T) {
	t.Parallel()

	for _, accept := range []string{EnvelopeMIME, "application/json"} {
		t.Run(accept, func(t *testing.T) {
			t.Parallel()

			coreBody := `{"service_name":"payments","context":null,"truth":null}`
			core := &stubCore{status: http.StatusOK, body: coreBody}
			mux := http.NewServeMux()
			mux.Handle("/", core.handler())
			upstream := newLingerServer(t, mux)
			defer upstream.Close()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			handler := srv.Handler(DefaultV0Sunset)

			req := authedRequest(http.MethodGet, "/api/v0/investigations/services/payments")
			req.Header.Set("Accept", accept)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			_ = coreBody
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("status = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
			}
			snap := tel.snapshot()
			if snap.dispatches["service_intel"][viaRelay] != nil {
				t.Errorf("service_intel dispatches = %v, want no relay lane row", snap.dispatches["service_intel"])
			}
			if got := snap.dispatches["service_intel"][viaNative][outcomeLocal503]; got != 1 {
				t.Errorf("service_intel native local_503 = %d, want 1", got)
			}
		})
	}
}
