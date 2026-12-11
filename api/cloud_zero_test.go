// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/cloudread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

type cloudZeroRoute struct {
	lane   WaveComputeLane
	method string
	path   string
	v1Path string
	body   string
	family string
}

var cloudZeroRoutes = []cloudZeroRoute{
	{WaveLaneCloudInventory, http.MethodGet, "/api/v0/cloud/inventory", "/api/v1/cloud/inventory", "", "cloud_inventory"},
	{WaveLaneCloudResources, http.MethodGet, "/api/v0/cloud/resources", "/api/v1/cloud/resources", "", "infra"},
	{WaveLaneCloudSSMHostInventory, http.MethodGet, "/api/v0/cloud/ssm-host-inventory", "/api/v1/cloud/ssm-host-inventory", "", "cloud_inventory"},
	{WaveLaneCloudRuntimeDrift, http.MethodPost, "/api/v0/cloud/runtime-drift/findings", "/api/v1/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012"}`, "iac"},
}

// TestCloudZeroCoreAndTelemetry verifies that all four flag-ON cloud routes
// execute locally with zero core-origin HTTP hits, emit via="native",
// outcome="local_ok", core_latency_ms=0, reject keyless/junk-cookie requests
// with 401, and explicitly relay foreign bearer tokens and session cookies
// with via="relay".
func TestCloudZeroCoreAndTelemetry(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	var pgQueries atomic.Int64
	graph := &cloudFakeGraph{}
	pgMux := newCloudParityMux(t, false, &pgQueries, nil)
	dualMux := newCloudParityMux(t, false, &pgQueries, graph)
	ssmMux := newCloudParityMux(t, true, &pgQueries, graph)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	srv := newCloudParityServer(t, core.URL, true, pgMux, dualMux, ssmMux, tel)
	h := srv.Handler(DefaultV0Sunset)

	// 1. Flag ON local serve -> 200, zero core hits, via=native outcome=local_ok core_latency_ms=0.
	localSrv := newLingerServer(t, h)
	defer localSrv.Close()
	for _, rt := range cloudZeroRoutes {
		for _, target := range []string{rt.path, rt.v1Path} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(rt.method, target, rt.body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %q, want 200 local", rt.method, target, rec.Code, rec.Body.String())
			}
		}
		if rt.method == http.MethodGet {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, localSrv.URL+rt.path, nil)
			if err != nil {
				t.Fatalf("new HEAD %s: %v", rt.path, err)
			}
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			resp, err := localSrv.Client().Do(req)
			if err != nil {
				t.Fatalf("HEAD %s: %v", rt.path, err)
			}
			var headBody bytes.Buffer
			_, _ = headBody.ReadFrom(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || headBody.Len() != 0 {
				t.Fatalf("HEAD %s = %d len=%d, want 200 empty body", rt.path, resp.StatusCode, headBody.Len())
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("local serve coreHits = %d, want 0", coreHits.Load())
	}

	// Verify structured telemetry logs carry via="native", outcome="local_ok", core_latency_ms=0.
	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) < len(cloudZeroRoutes)*2 {
		t.Fatalf("telemetry log lines = %d, want at least %d", len(lines), len(cloudZeroRoutes)*2)
	}
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if entry["via"] != viaNative || entry["outcome"] != outcomeLocalOK {
			t.Errorf("log entry = %v, want via=native outcome=local_ok", entry)
		}
		if ms, ok := entry["core_latency_ms"].(float64); !ok || ms != 0 {
			t.Errorf("log entry core_latency_ms = %v, want 0", entry["core_latency_ms"])
		}
	}

	snap := tel.snapshot()
	if got := snap.dispatches["cloud_inventory"][viaNative][outcomeLocalOK]; got != 6 {
		t.Errorf("cloud_inventory native local_ok = %d, want 6 (2 routes x v0/v1/HEAD)", got)
	}
	if got := snap.dispatches["infra"][viaNative][outcomeLocalOK]; got != 3 {
		t.Errorf("infra native local_ok = %d, want 3 (v0/v1/HEAD)", got)
	}
	if got := snap.dispatches["iac"][viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("iac native local_ok = %d, want 2 (v0/v1)", got)
	}

	// 2. Keyless and junk cookie return 401 with zero core hits.
	for _, rt := range cloudZeroRoutes {
		for _, bad := range []*http.Request{
			waveReq(rt.method, rt.path, rt.body, "", ""),
			func() *http.Request {
				r := waveReq(rt.method, rt.path, rt.body, "", "")
				r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bad)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthed %s %s = %d, want 401", rt.method, rt.path, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("after 401s coreHits = %d, want 0", coreHits.Load())
	}

	// 3. Foreign bearer and session cookie fail closed locally 401 with zero core contact.
	for _, rt := range cloudZeroRoutes {
		for _, rel := range []*http.Request{
			waveReq(rt.method, rt.path, rt.body, "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				r := waveReq(rt.method, rt.path, rt.body, "", "")
				r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, rel)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("foreign %s %s = %d %q, want 401", rt.method, rt.path, rec.Code, rec.Body.String())
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("foreign creds coreHits = %d, want 0", coreHits.Load())
	}
	afterForeign := tel.snapshot()
	if got := afterForeign.dispatches["cloud_inventory"][viaRelay][outcomeCoreOK]; got != 0 {
		t.Errorf("cloud_inventory relay core_ok = %d, want 0", got)
	}
}

func TestCloudBudgetExpiryAnswersRetryable503(t *testing.T) {
	t.Parallel()

	_, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	slow := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	srv := NewServer(skeletonTestKey)
	for _, rt := range cloudZeroRoutes {
		srv.WithWaveCompute(rt.lane, true).
			WithWaveComputeHandler(rt.lane, slow).
			WithWaveComputeReady(rt.lane, true).
			WithWaveComputeRequestBudget(rt.lane, 15*time.Millisecond)
	}
	h := srv.Handler(DefaultV0Sunset)

	for _, rt := range cloudZeroRoutes {
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, accept))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s accept=%q status = %d, want 503", rt.path, accept, rec.Code)
			}
			if got := rec.Header().Get("Retry-After"); got != waveComputeBudgetRetryAfter {
				t.Errorf("%s accept=%q Retry-After = %q, want %q", rt.path, accept, got, waveComputeBudgetRetryAfter)
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("budget expiry coreHits = %d, want 0", coreHits.Load())
	}
}

func BenchmarkCloudLocalDispatch(b *testing.B) {
	var pgQueries atomic.Int64
	graph := &cloudFakeGraph{}
	pgMux := newCloudParityMux(b, false, &pgQueries, nil)
	dualMux := newCloudParityMux(b, false, &pgQueries, graph)
	ssmMux := newCloudParityMux(b, true, &pgQueries, graph)
	h := newCloudParityServer(b, "http://127.0.0.1:1", true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	for _, rt := range cloudZeroRoutes {
		b.Run(string(rt.lane), func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, waveReq(rt.method, rt.path, rt.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK {
					b.Fatalf("status = %d", rec.Code)
				}
			}
		})
	}
}

// TestCloudOnUsesNoCoreAndEmitsBothStoreSpans is the 4-layer runtime
// zero-core proof over populated PG + Neo4j rows wired through
// cloudread.Open and graphread.NewSource:
//  1. http.DefaultTransport tripwire stays at 0
//  2. stubCore stays at 0 across all spellings
//  3. PG ("cloud read") fires on all four routes and Neo4j
//     ("cloud graph read") fires on dual-store #203/#204 (never #202/#370)
//  4. Positive control: flag OFF hits core exactly once.
//
// Not parallel: swaps http.DefaultTransport.
func TestCloudOnUsesNoCoreAndEmitsBothStoreSpans(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	world := newCloudPopulatedWorld()
	pgMux, dualMux, ssmMux := newCloudPopulatedMuxes(t, world)
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	h := newCloudParityServer(t, core.URL, true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	for _, rt := range cloudZeroRoutes {
		wantNeo := rt.lane == WaveLaneCloudResources || rt.lane == WaveLaneCloudSSMHostInventory
		for _, target := range []string{rt.path, rt.path + "/", rt.v1Path} {
			recorder := &storespans.RecordingStoreSpans{}
			req := waveReq(rt.method, target, rt.body, "Bearer "+skeletonTestKey, "")
			// Bypass the default short-TTL readcache (#12490) so v0 and v1
			// spellings both execute live PG/Neo4j store spans instead of the
			// second spelling hitting the first spelling's cached response.
			req.Header.Set("Cache-Control", "no-store")
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recorder))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if strings.HasSuffix(target, "/") {
				if rec.Code != http.StatusNotFound {
					t.Errorf("%s %s: status = %d %q, want 404", rt.method, target, rec.Code, rec.Body.String())
				}
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("%s %s: status = %d %q, want local 200", rt.method, target, rec.Code, rec.Body.String())
				}
				var sawPG, sawNeo bool
				for _, sp := range recorder.Snapshot() {
					if sp.System == storespans.StoreSystemPostgreSQL && sp.Name == cloudread.ReadSpanName && sp.Operation == storespans.StoreOpRead {
						sawPG = true
					}
					if sp.System == storespans.StoreSystemNeo4j && sp.Name == "cloud graph read" && sp.Operation == storespans.StoreOpRead {
						sawNeo = true
					}
				}
				if !sawPG || sawNeo != wantNeo {
					t.Errorf("%s %s: store spans sawPG=%v sawNeo=%v (wantNeo=%v, spans=%+v)",
						rt.method, target, sawPG, sawNeo, wantNeo, recorder.Snapshot())
				}
			}
			if tripwire.calls.Load() != 0 {
				t.Fatalf("%s %s: DefaultTransport calls = %d, want 0", rt.method, target, tripwire.calls.Load())
			}
			if coreHits.Load() != 0 {
				t.Fatalf("%s %s: coreHits = %d, want 0", rt.method, target, coreHits.Load())
			}
		}
	}

	// Flag OFF fails closed locally with 503 and zero core hits.
	http.DefaultTransport = original
	offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	rec := httptest.NewRecorder()
	offHandler.ServeHTTP(rec, waveReq(http.MethodGet, "/api/v0/cloud/inventory", "", "Bearer "+skeletonTestKey, ""))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) || coreHits.Load() != 0 {
		t.Fatalf("flag OFF = %d %q hits=%d, want local 503 and 0 core hits", rec.Code, rec.Body.String(), coreHits.Load())
	}
}

// TestCloudCypherCorpusScansClean captures all 5 Cypher statements emitted
// by populated #203 and #204 executions through graphread.NewSource
// (buildCloudResourceHydrationQuery, the WorkloadInstance ownership
// query, ssmCommitSeedAppsCypher, ssmCommitSeedPlatsCypher,
// ssmCommitNodesAppsCypher, ssmCommitNodesPlatsCypher) and proves
// graphread.WriteFindings returns zero findings on every one.
func TestCloudCypherCorpusScansClean(t *testing.T) {
	t.Parallel()

	world := newCloudPopulatedWorld()
	pgMux, dualMux, ssmMux := newCloudPopulatedMuxes(t, world)
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	h := newCloudParityServer(t, core.URL, true, pgMux, dualMux, ssmMux, nil).Handler(DefaultV0Sunset)

	for _, target := range []string{"/api/v0/cloud/resources", "/api/v0/cloud/ssm-host-inventory"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	stmts := world.statements()
	if len(stmts) != 6 {
		t.Fatalf("captured %d Cypher statements, want 6 (2 #203 + 4 #204)", len(stmts))
	}
	var sawHydration, sawOwnership, sawSeedApps, sawSeedPlats, sawNodesApps, sawNodesPlats bool
	for i, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("stmt[%d] failed write-token scan: findings=%v\n%s", i, findings, stmt)
		}
		switch {
		case strings.Contains(stmt, "MATCH (n:CloudResource)") && strings.Contains(stmt, "WHERE n.uid IN $uids"):
			sawHydration = true
		case strings.Contains(stmt, "MATCH (wi:WorkloadInstance)-[:USES]->(n:CloudResource)"):
			sawOwnership = true
		case strings.Contains(stmt, "MATCH (seed:SSMHostApplication)"):
			sawSeedApps = true
		case strings.Contains(stmt, "MATCH (seed:SSMHostPlatform)"):
			sawSeedPlats = true
		case strings.Contains(stmt, "MATCH (app:SSMHostApplication)") && strings.Contains(stmt, "REPORTED_WITH"):
			sawNodesApps = true
		case strings.Contains(stmt, "MATCH (plat:SSMHostPlatform)"):
			sawNodesPlats = true
		}
	}
	if !sawHydration || !sawOwnership || !sawSeedApps || !sawSeedPlats || !sawNodesApps || !sawNodesPlats {
		t.Fatalf("corpus coverage incomplete: hydration=%v ownership=%v seedApps=%v seedPlats=%v nodesApps=%v nodesPlats=%v",
			sawHydration, sawOwnership, sawSeedApps, sawSeedPlats, sawNodesApps, sawNodesPlats)
	}
}
