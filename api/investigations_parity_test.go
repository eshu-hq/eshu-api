// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type investigationsParityCase struct {
	name       string
	lane       WaveComputeLane
	method     string
	target     string
	accept     string
	wantStatus int
}

func newInvestigationsParityMux(t testing.TB, extraEnv map[string]string) http.Handler {
	t.Helper()
	db := sql.OpenDB(servicesEmptyPGConnector{})
	t.Cleanup(func() { _ = db.Close() })
	muxGetenv := func(k string) string {
		if extraEnv != nil {
			return extraEnv[k]
		}
		return ""
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     servicesFakeGraph{},
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
		Getenv:                    muxGetenv,
		Profile:                   coreserve.QueryProfile("production"),
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func wireAllInvestigationsLanes(srv *Server, on bool, h http.Handler) *Server {
	for _, lane := range []WaveComputeLane{
		WaveLaneInvestigationsDeployableUnit,
		WaveLaneInvestigationsDrift,
		WaveLaneInvestigationsServices,
		WaveLaneInvestigationsSupplyChainImpact,
	} {
		srv.WithWaveCompute(lane, on).
			WithWaveComputeHandler(lane, h).
			WithWaveComputeReady(lane, true)
	}
	return srv
}

func serveInvestigationsRequest(h http.Handler, method, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(method, target)
	req.Header.Set("X-Correlation-Id", "inv-parity-cid")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertInvestigationsResponseParity(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d (got=%q want=%q)", label, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	gBody := normalizeIncidentParityBody(got.Body.String())
	wBody := normalizeIncidentParityBody(want.Body.String())
	if gBody != wBody {
		t.Errorf("%s: body differs\ngot:  %q\nwant: %q", label, gBody, wBody)
	}
	seen := map[string]bool{}
	for _, hdr := range []http.Header{got.Header(), want.Header()} {
		for k := range hdr {
			if seen[k] || scannerParitySkipHeaders[k] {
				continue
			}
			seen[k] = true
			if gv, wv := got.Header().Values(k), want.Header().Values(k); !equalStrings(gv, wv) {
				t.Errorf("%s: header %s = %q, want %q", label, k, gv, wv)
			}
		}
	}
}

// TestInvestigationsDifferentialParity proves byte-identical differential
// parity across all four investigations routes (#240, #241, #242, #243)
// comparing flag ON local vs flag OFF core forward and vs direct coreserve
// mux across 200, 400, 404, /api/v1 aliases, trailing-slash 404, HEAD, and
// Accept: application/eshu.envelope+json.
func TestInvestigationsDifferentialParity(t *testing.T) {
	t.Parallel()

	library := newInvestigationsParityMux(t, map[string]string{
		"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ":     "false",
		"ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED": "true",
	})
	var coreHits atomic.Int64
	upstream := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.Add(1)
		library.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)

	onSrv := wireAllInvestigationsLanes(NewServer(upstream.URL, skeletonTestKey), true, library)
	counter := InstallCoreCallCounter(onSrv)
	onHandler := onSrv.Handler(DefaultV0Sunset)
	offHandler := wireAllInvestigationsLanes(NewServer(upstream.URL, skeletonTestKey), false, library).Handler(DefaultV0Sunset)
	standalone := deprecationHeadersMiddleware(v1PrefixAliasMiddleware(onSrv.instrumented(viaNative, library)), DefaultV0Sunset)

	cases := []investigationsParityCase{
		// #240 deployable-unit packet
		{"240 200 plain", WaveLaneInvestigationsDeployableUnit, http.MethodGet, "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1", "", http.StatusOK},
		{"240 200 envelope", WaveLaneInvestigationsDeployableUnit, http.MethodGet, "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1", EnvelopeMIME, http.StatusOK},
		{"240 v1 alias", WaveLaneInvestigationsDeployableUnit, http.MethodGet, "/api/v1/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1", "", http.StatusOK},
		{"240 HEAD 200", WaveLaneInvestigationsDeployableUnit, http.MethodHead, "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1", "", http.StatusOK},
		{"240 400 missing params", WaveLaneInvestigationsDeployableUnit, http.MethodGet, "/api/v0/investigations/deployable-unit/packet", "", http.StatusBadRequest},
		{"240 trailing slash 404", WaveLaneInvestigationsDeployableUnit, http.MethodGet, "/api/v0/investigations/deployable-unit/packet/?scope_id=scope-1&generation_id=gen-1", "", http.StatusNotFound},
		// #241 drift packet
		{"241 200 plain", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v0/investigations/drift/packet?scope_id=aws-account-1", "", http.StatusOK},
		{"241 200 envelope", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v0/investigations/drift/packet?scope_id=aws-account-1", EnvelopeMIME, http.StatusOK},
		{"241 v1 alias", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v1/investigations/drift/packet?scope_id=aws-account-1", "", http.StatusOK},
		{"241 HEAD 200", WaveLaneInvestigationsDrift, http.MethodHead, "/api/v0/investigations/drift/packet?scope_id=aws-account-1", "", http.StatusOK},
		{"241 400 missing scope", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v0/investigations/drift/packet", "", http.StatusBadRequest},
		{"241 400 bogus provider", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v0/investigations/drift/packet?scope_id=aws-account-1&provider=bogus", "", http.StatusBadRequest},
		{"241 trailing slash 404", WaveLaneInvestigationsDrift, http.MethodGet, "/api/v0/investigations/drift/packet/?scope_id=aws-account-1", "", http.StatusNotFound},
		// #242 services investigation
		{"242 200 plain", WaveLaneInvestigationsServices, http.MethodGet, "/api/v0/investigations/services/payments", "", http.StatusOK},
		{"242 200 envelope", WaveLaneInvestigationsServices, http.MethodGet, "/api/v0/investigations/services/payments", EnvelopeMIME, http.StatusOK},
		{"242 v1 alias", WaveLaneInvestigationsServices, http.MethodGet, "/api/v1/investigations/services/payments", "", http.StatusOK},
		{"242 HEAD 200", WaveLaneInvestigationsServices, http.MethodHead, "/api/v0/investigations/services/payments", "", http.StatusOK},
		{"242 404 unknown", WaveLaneInvestigationsServices, http.MethodGet, "/api/v0/investigations/services/missing", "", http.StatusNotFound},
		{"242 trailing slash 404", WaveLaneInvestigationsServices, http.MethodGet, "/api/v0/investigations/services/payments/", "", http.StatusNotFound},
		// #243 supply-chain impact packet
		{"243 200 plain", WaveLaneInvestigationsSupplyChainImpact, http.MethodGet, "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1", "", http.StatusOK},
		{"243 200 envelope", WaveLaneInvestigationsSupplyChainImpact, http.MethodGet, "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1", EnvelopeMIME, http.StatusOK},
		{"243 v1 alias", WaveLaneInvestigationsSupplyChainImpact, http.MethodGet, "/api/v1/investigations/supply-chain/impact/packet?finding_id=finding-1", "", http.StatusOK},
		{"243 HEAD 200", WaveLaneInvestigationsSupplyChainImpact, http.MethodHead, "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1", "", http.StatusOK},
		{"243 400 missing scope", WaveLaneInvestigationsSupplyChainImpact, http.MethodGet, "/api/v0/investigations/supply-chain/impact/packet", "", http.StatusBadRequest},
		{"243 trailing slash 404", WaveLaneInvestigationsSupplyChainImpact, http.MethodGet, "/api/v0/investigations/supply-chain/impact/packet/?finding_id=finding-1", "", http.StatusNotFound},
	}

	onHTTP := newLingerServer(t, onHandler)
	t.Cleanup(onHTTP.Close)
	offHTTP := newLingerServer(t, offHandler)
	t.Cleanup(offHTTP.Close)
	headFetch := func(srv *httptest.Server, target string) (int, http.Header, []byte) {
		req, err := http.NewRequest(http.MethodHead, srv.URL+target, nil)
		if err != nil {
			t.Fatalf("new HEAD request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		req.Header.Set("X-Correlation-Id", "inv-parity-cid")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("HEAD %s%s: %v", srv.URL, target, err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read HEAD body: %v", err)
		}
		return resp.StatusCode, resp.Header, body
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := coreHits.Load()
			if tc.method == http.MethodHead {
				onCode, onHdr, onBody := headFetch(onHTTP, tc.target)
				if onCode != tc.wantStatus || len(onBody) != 0 {
					t.Fatalf("ON HEAD = (%d, len=%d), want (%d, 0)", onCode, len(onBody), tc.wantStatus)
				}
				if coreHits.Load() != before {
					t.Fatalf("ON HEAD contacted core: hits %d -> %d", before, coreHits.Load())
				}
				counter.AssertZero(t, tc.name)
				offCode, offHdr, offBody := headFetch(offHTTP, tc.target)
				if coreHits.Load() != before+1 {
					t.Fatalf("OFF HEAD core hits = %d -> %d, want +1", before, coreHits.Load())
				}
				if onCode != offCode || len(offBody) != 0 {
					t.Fatalf("HEAD parity mismatch: ON=%d OFF=(%d, len=%d)", onCode, offCode, len(offBody))
				}
				for _, hdr := range []string{"Content-Type", "Sunset", "Deprecation", "X-Correlation-ID"} {
					if gv, wv := onHdr.Values(hdr), offHdr.Values(hdr); len(gv) == 0 || !equalStrings(gv, wv) {
						t.Errorf("HEAD header %s: ON=%q OFF=%q", hdr, gv, wv)
					}
				}
				if got := onHdr.Get("Sunset"); got != DefaultV0Sunset {
					t.Errorf("HEAD Sunset = %q, want %q", got, DefaultV0Sunset)
				}
				if got := onHdr.Get("Deprecation"); got != "true" {
					t.Errorf("HEAD Deprecation = %q, want true", got)
				}
				if got := onHdr.Get("X-Correlation-ID"); got != "inv-parity-cid" {
					t.Errorf("HEAD X-Correlation-ID = %q, want inv-parity-cid", got)
				}
				return
			}
			gotOn := serveInvestigationsRequest(onHandler, tc.method, tc.target, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%q", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if coreHits.Load() != before {
				t.Fatalf("ON contacted core: hits %d -> %d", before, coreHits.Load())
			}
			counter.AssertZero(t, tc.name)

			gotOff := serveInvestigationsRequest(offHandler, tc.method, tc.target, tc.accept)
			if coreHits.Load() != before+1 {
				t.Fatalf("OFF core hits = %d -> %d, want +1", before, coreHits.Load())
			}
			assertInvestigationsResponseParity(t, tc.name+"/off-forward", gotOn, gotOff)

			gotDirect := serveInvestigationsRequest(standalone, tc.method, tc.target, tc.accept)
			assertInvestigationsResponseParity(t, tc.name+"/standalone", gotOn, gotDirect)
		})
	}
}

// TestInvestigationsLocalTelemetryAndLogLine verifies that every flag-ON
// local investigations serve emits via="native", outcome="local_ok", and
// core_latency_ms=0 with zero core-origin HTTP hits.
func TestInvestigationsLocalTelemetryAndLogLine(t *testing.T) {
	t.Parallel()

	library := newInvestigationsParityMux(t, map[string]string{
		"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ": "false",
	})
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)

	targets := []struct {
		name string
		path string
	}{
		{"deployable_unit", "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1"},
		{"drift", "/api/v0/investigations/drift/packet?scope_id=aws-account-1"},
		{"services", "/api/v0/investigations/services/payments"},
		{"supply_chain_impact", "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1"},
	}

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
			srv := wireAllInvestigationsLanes(
				NewServer(core.URL, skeletonTestKey).WithTelemetry(tel),
				true,
				library,
			)
			rec := serveInvestigationsRequest(srv.Handler(DefaultV0Sunset), http.MethodGet, tc.path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d body=%q, want 200", tc.name, rec.Code, rec.Body.String())
			}
			logs := logBuf.String()
			for _, want := range []string{`"via":"native"`, `"outcome":"local_ok"`, `"core_latency_ms":0`} {
				if !strings.Contains(logs, want) {
					t.Errorf("%s log missing %s: %s", tc.name, want, logs)
				}
			}
			fam := classifyFamily(strings.SplitN(tc.path, "?", 2)[0])
			if got := tel.snapshot().dispatches[fam][viaNative][outcomeLocalOK]; got != 1 {
				t.Errorf("%s telemetry native/local_ok (%s) = %d, want 1", tc.name, fam, got)
			}
		})
	}
	if coreHits.Load() != 0 {
		t.Fatalf("core hits = %d, want 0", coreHits.Load())
	}
}

func BenchmarkInvestigationsLocalVsRelay(b *testing.B) {
	routes := []struct {
		name string
		path string
	}{
		{"deployable_unit", "/api/v0/investigations/deployable-unit/packet?scope_id=scope-1&generation_id=gen-1"},
		{"drift", "/api/v0/investigations/drift/packet?scope_id=aws-account-1"},
		{"services", "/api/v0/investigations/services/payments"},
		{"supply_chain_impact", "/api/v0/investigations/supply-chain/impact/packet?finding_id=finding-1"},
	}

	for _, rt := range routes {
		b.Run(rt.name+"/local", func(b *testing.B) {
			library := newInvestigationsParityMux(b, map[string]string{
				"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ": "false",
			})
			core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
			upstream := newLingerServer(b, core.handler())
			b.Cleanup(upstream.Close)
			h := wireAllInvestigationsLanes(NewServer(upstream.URL, skeletonTestKey), true, library).Handler(DefaultV0Sunset)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authedRequest(http.MethodGet, rt.path))
			if rec.Code != http.StatusOK || core.hits != 0 {
				b.Fatalf("warmup local = %d core=%d, want 200/0", rec.Code, core.hits)
			}
			b.ReportAllocs()
			for range b.N {
				rec = httptest.NewRecorder()
				h.ServeHTTP(rec, authedRequest(http.MethodGet, rt.path))
			}
		})
		b.Run(rt.name+"/relay", func(b *testing.B) {
			library := newInvestigationsParityMux(b, map[string]string{
				"ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ": "false",
			})
			var hits atomic.Int64
			upstream := newLingerServer(b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				library.ServeHTTP(w, r)
			}))
			b.Cleanup(upstream.Close)
			h := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authedRequest(http.MethodGet, rt.path))
			if rec.Code != http.StatusOK || hits.Load() != 1 {
				b.Fatalf("warmup relay = %d core=%d, want 200/1", rec.Code, hits.Load())
			}
			b.ReportAllocs()
			for range b.N {
				rec = httptest.NewRecorder()
				h.ServeHTTP(rec, authedRequest(http.MethodGet, rt.path))
			}
		})
	}
}
