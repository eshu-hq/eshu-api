// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	factSchemaListV0Path    = "/api/v0/fact-schema-versions"
	factSchemaListV1Path    = "/api/v1/fact-schema-versions"
	factSchemaBlankV0Path   = "/api/v0/fact-schema-versions/%20"
	factSchemaUnknownV0Path = "/api/v0/fact-schema-versions/nonexistent-fact-kind"
	factSchemaFileSlashV0   = "/api/v0/fact-schema-versions/file/"
	factSchemaFileSubV0     = "/api/v0/fact-schema-versions/file/extra"
	factSchemaFileSubV1     = "/api/v1/fact-schema-versions/file/extra"
	factSchemaParityCorrID  = "fact-schema-versions-parity-corr"
)

func firstRegisteredFactSchemaKind(t testing.TB, h http.Handler) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, factSchemaComputeReq(factSchemaListV0Path+"?limit=1", "Bearer "+skeletonTestKey, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("discover fact kind: status = %d; body=%q", rec.Code, rec.Body.String())
	}
	var doc struct {
		FactSchemaVersions []struct {
			FactKind      string `json:"fact_kind"`
			SchemaVersion string `json:"schema_version"`
		} `json:"fact_schema_versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || len(doc.FactSchemaVersions) == 0 {
		t.Fatalf("discover fact kind: err=%v body=%q", err, rec.Body.String())
	}
	return doc.FactSchemaVersions[0].FactKind, doc.FactSchemaVersions[0].SchemaVersion
}

var factSchemaParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

func factSchemaCoreMux(t testing.TB) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		GraphVerify:               nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func factSchemaComputeReq(target, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, factSchemaParityCorrID)
	return req
}

func assertFactSchemaParity(t *testing.T, name string, got, want *httptest.ResponseRecorder, exactBody bool) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d\ngot:  %q\nwant: %q", name, got.Code, want.Code, got.Body.String(), want.Body.String())
		return
	}
	if exactBody {
		if got.Body.String() != want.Body.String() {
			t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
		}
	} else {
		gotNorm := g2ParityNormalize(t, got.Body.Bytes())
		wantNorm := g2ParityNormalize(t, want.Body.Bytes())
		if !reflect.DeepEqual(gotNorm, wantNorm) {
			t.Errorf("%s: normalized json differs\ngot:  %s\nwant: %s", name, got.Body.String(), want.Body.String())
		}
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || factSchemaParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// TestZeroCore_FactSchemaVersionsClaim is Layer 4 of the zero-core proof:
// the static AST call graph from Server.serveWaveComputeLocalAs reaches zero
// core sinks for both #224 and #225 under shared-key auth.
func TestZeroCore_FactSchemaVersionsClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/fact-schema-versions", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/fact-schema-versions/{fact_kind}", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestFactSchemaVersionsDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := factSchemaCoreMux(t)
	directMux := factSchemaCoreMux(t)
	relayCore := newLingerServer(t, factSchemaCoreMux(t))
	t.Cleanup(relayCore.Close)

	screaming := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected core-origin call on local flag-ON lane: %s %s", r.Method, r.URL.RequestURI())
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(screaming.Close)

	localSrv := NewServer(screaming.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneFactSchemaVersions, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersions, localMux).
		WithWaveComputeReady(WaveLaneFactSchemaVersions, true).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersionsKind, localMux).
		WithWaveComputeReady(WaveLaneFactSchemaVersionsKind, true)
	localCounter := InstallCoreCallCounter(localSrv)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(relayCore.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneFactSchemaVersions, false).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, false).
		Handler(DefaultV0Sunset)

	knownKind, knownVer := firstRegisteredFactSchemaKind(t, localHandler)
	kindV0 := factSchemaListV0Path + "/" + knownKind
	kindV1 := factSchemaListV1Path + "/" + knownKind

	cases := []struct {
		name      string
		target    string
		wantCode  int
		exactBody bool
	}{
		// #224 GET /api/v0/fact-schema-versions
		{"list default", factSchemaListV0Path, http.StatusOK, false},
		{"list limit=5", factSchemaListV0Path + "?limit=5", http.StatusOK, false},
		{"list v1", factSchemaListV1Path, http.StatusOK, false},
		{"list limit=0 400", factSchemaListV0Path + "?limit=0", http.StatusBadRequest, false},
		{"list limit=501 400", factSchemaListV0Path + "?limit=501", http.StatusBadRequest, false},
		{"list limit=abc 400", factSchemaListV0Path + "?limit=abc", http.StatusBadRequest, false},
		{"list trailing slash 404", factSchemaListV0Path + "/", http.StatusNotFound, true},
		{"list v1 trailing slash 404", factSchemaListV1Path + "/", http.StatusNotFound, true},
		// #225 GET /api/v0/fact-schema-versions/{fact_kind}
		{"kind known", kindV0, http.StatusOK, false},
		{"kind known candidate supported", kindV0 + "?candidate=" + knownVer, http.StatusOK, false},
		{"kind known candidate unsupported_major", kindV0 + "?candidate=99.0.0", http.StatusOK, false},
		{"kind v1", kindV1, http.StatusOK, false},
		{"kind blank 400", factSchemaBlankV0Path, http.StatusBadRequest, false},
		{"kind unknown 404", factSchemaUnknownV0Path, http.StatusNotFound, false},
		{"kind trailing slash 404", kindV0 + "/", http.StatusNotFound, true},
		{"kind v1 trailing slash 404", kindV1 + "/", http.StatusNotFound, true},
		{"kind file trailing slash 404", factSchemaFileSlashV0, http.StatusNotFound, true},
		{"kind multi-segment 404", kindV0 + "/extra", http.StatusNotFound, true},
		{"kind file multi-segment 404", factSchemaFileSubV0, http.StatusNotFound, true},
		{"kind v1 multi-segment 404", factSchemaFileSubV1, http.StatusNotFound, true},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			assertFactSchemaParity(t, label+" vs direct", gotLocal, wantDirect, tc.exactBody)
			assertFactSchemaParity(t, label+" vs relay", gotLocal, wantRelay, tc.exactBody)

			if tc.wantCode == http.StatusBadRequest || (tc.target == factSchemaUnknownV0Path && tc.wantCode == http.StatusNotFound) {
				assertFactSchemaContractErrorEnvelope(t, label, accept, gotLocal)
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 response carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 response missing Deprecation header", label)
			}
		}
	}
	localCounter.AssertZero(t, "fact-schema-versions differential parity")
}

func assertFactSchemaContractErrorEnvelope(t *testing.T, label, accept string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("%s: invalid error JSON: %v; body=%q", label, err, rec.Body.String())
	}
	if accept == EnvelopeMIME {
		errObj, ok := doc["error"].(map[string]any)
		if !ok || errObj["code"] == "" || errObj["capability"] == "" {
			t.Errorf("%s: envelope error missing 'error.code' or 'error.capability': %v", label, doc)
		}
		wantCode := "invalid_argument"
		if rec.Code == http.StatusNotFound {
			wantCode = "not_found"
		}
		if errObj["code"] != wantCode {
			t.Errorf("%s: envelope error.code = %v, want %q", label, errObj["code"], wantCode)
		}
		return
	}
	if _, ok := doc["detail"].(string); !ok {
		t.Errorf("%s: plain contract error missing 'detail': %v", label, doc)
	}
	if _, ok := doc["error"].(string); !ok {
		t.Errorf("%s: plain contract error missing 'error': %v", label, doc)
	}
}

// TestFactSchemaVersionsZeroEgressTripwire proves Layers 1-3 simultaneously:
// CoreCallCounter == 0, http.DefaultTransport calls == 0, and screaming core
// untouched on both #224 and #225 local calls and local 401 rejections.
// Not parallel: swaps http.DefaultTransport.
func TestFactSchemaVersionsZeroEgressTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	screaming := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("screaming core hit: %s %s", r.Method, r.URL.RequestURI())
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(screaming.Close)

	mux := factSchemaCoreMux(t)
	srv := NewServer(screaming.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneFactSchemaVersions, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersions, mux).
		WithWaveComputeReady(WaveLaneFactSchemaVersions, true).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersionsKind, mux).
		WithWaveComputeReady(WaveLaneFactSchemaVersionsKind, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	knownKind, knownVer := firstRegisteredFactSchemaKind(t, h)
	kindV0 := factSchemaListV0Path + "/" + knownKind

	for _, tc := range []struct {
		target   string
		auth     string
		wantCode int
	}{
		{factSchemaListV0Path, "Bearer " + skeletonTestKey, http.StatusOK},
		{factSchemaListV0Path + "?limit=5", "Bearer " + skeletonTestKey, http.StatusOK},
		{kindV0, "Bearer " + skeletonTestKey, http.StatusOK},
		{kindV0 + "?candidate=" + knownVer, "Bearer " + skeletonTestKey, http.StatusOK},
		{factSchemaListV0Path + "/", "Bearer " + skeletonTestKey, http.StatusNotFound},
		{kindV0 + "/", "Bearer " + skeletonTestKey, http.StatusNotFound},
		{factSchemaFileSubV0, "Bearer " + skeletonTestKey, http.StatusNotFound},
		{factSchemaListV0Path, "", http.StatusUnauthorized},
		{kindV0, "", http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, factSchemaComputeReq(tc.target, tc.auth, ""))
		if rec.Code != tc.wantCode {
			t.Fatalf("%s auth=%q status = %d, want %d; body=%q", tc.target, tc.auth, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	counter.AssertZero(t, "fact-schema-versions zero egress")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
}

func TestFactSchemaVersionsAuthMatrixAndRelay(t *testing.T) {
	t.Parallel()

	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	tel := NewTelemetry(nil)
	mux := factSchemaCoreMux(t)
	srv := NewServer(relayCore.URL, skeletonTestKey).WithTelemetry(tel).
		WithWaveCompute(WaveLaneFactSchemaVersions, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersions, mux).
		WithWaveComputeReady(WaveLaneFactSchemaVersions, true).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, true).
		WithWaveComputeHandler(WaveLaneFactSchemaVersionsKind, mux).
		WithWaveComputeReady(WaveLaneFactSchemaVersionsKind, true)
	h := srv.Handler(DefaultV0Sunset)
	knownKind, _ := firstRegisteredFactSchemaKind(t, h)
	kindV0 := factSchemaListV0Path + "/" + knownKind

	// 1. Keyless and junk-cookie callers get local 401 with zero core contact.
	for _, target := range []string{factSchemaListV0Path, kindV0} {
		junk := factSchemaComputeReq(target, "", "")
		junk.Header.Set("Cookie", "junk=1")
		for _, req := range []*http.Request{factSchemaComputeReq(target, "", ""), junk} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s keyless/junk = %d, want 401", target, rec.Code)
			}
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("401 touched core: hits=%d", coreHits.Load())
	}

	// 2. Empty apiKey fails closed with local 401 and zero core contact.
	emptySrv := NewServer(relayCore.URL, "").
		WithWaveCompute(WaveLaneFactSchemaVersions, true).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, true)
	for _, target := range []string{factSchemaListV0Path, kindV0} {
		rec := httptest.NewRecorder()
		emptySrv.Handler(DefaultV0Sunset).ServeHTTP(rec, factSchemaComputeReq(target, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey %s = %d, want 401", target, rec.Code)
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("empty apiKey touched core: hits=%d", coreHits.Load())
	}

	// 3. Authorizer deny branch returns 403 without touching core.
	for _, tc := range []struct {
		lane   WaveComputeLane
		target string
	}{
		{WaveLaneFactSchemaVersions, factSchemaListV0Path},
		{WaveLaneFactSchemaVersionsKind, kindV0},
	} {
		rec := httptest.NewRecorder()
		idx := mustWaveComputeLaneIndex(tc.lane)
		srv.serveWaveComputeLocalAs(rec, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, ""), false, idx, authorizeG2SharedKey, g2FamilyDenyMessage)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("deny %s = %d, want 403", tc.lane, rec.Code)
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("403 deny touched core: hits=%d", coreHits.Load())
	}

	// 4. Foreign bearer and session cookies relay explicitly (viaRelay) under family "other".
	for _, target := range []string{factSchemaListV0Path, kindV0} {
		fRec := httptest.NewRecorder()
		h.ServeHTTP(fRec, factSchemaComputeReq(target, "Bearer foreign-scoped-token", ""))
		if fRec.Code != http.StatusOK || fRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("foreign %s = %d %q, want 200 core relay", target, fRec.Code, fRec.Body.String())
		}
		for _, cookieName := range []string{"eshu_session", "__Host-eshu_session"} {
			cReq := factSchemaComputeReq(target, "", "")
			cReq.AddCookie(&http.Cookie{Name: cookieName, Value: "sess-1"})
			cRec := httptest.NewRecorder()
			h.ServeHTTP(cRec, cReq)
			if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
				t.Fatalf("cookie %s %s = %d %q, want 200 core relay", cookieName, target, cRec.Code, cRec.Body.String())
			}
		}
	}
	if coreHits.Load() != 6 {
		t.Fatalf("relay coreHits = %d, want 6", coreHits.Load())
	}
	snap := tel.snapshot()
	if got := snap.dispatches["other"][viaRelay][outcomeCoreOK]; got != 6 {
		t.Fatalf("telemetry dispatches[other][viaRelay][core_ok] = %d, want 6", got)
	}
}

func TestFactSchemaVersionsFailClosedUnwiredUnreadyBudgetAndRollback(t *testing.T) {
	t.Parallel()

	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	lanes := []struct {
		lane   WaveComputeLane
		target string
	}{
		{WaveLaneFactSchemaVersions, factSchemaListV0Path},
		{WaveLaneFactSchemaVersionsKind, factSchemaUnknownV0Path},
	}

	// 1. Unwired and unready lanes fail closed with local 503, no Retry-After, 0 core calls.
	for _, tc := range lanes {
		unwired := NewServer(relayCore.URL, skeletonTestKey).WithWaveCompute(tc.lane, true)
		for _, accept := range []string{"", EnvelopeMIME} {
			rec := httptest.NewRecorder()
			unwired.Handler(DefaultV0Sunset).ServeHTTP(rec, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, accept))
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("unwired %s accept=%q = %d retry=%q body=%q", tc.lane, accept, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}

		unready := NewServer(relayCore.URL, skeletonTestKey).
			WithWaveCompute(tc.lane, true).
			WithWaveComputeHandler(tc.lane, factSchemaCoreMux(t)).
			WithWaveComputeReady(tc.lane, false)
		rec := httptest.NewRecorder()
		unready.Handler(DefaultV0Sunset).ServeHTTP(rec, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("unready %s = %d retry=%q body=%q", tc.lane, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}

		// 2. Budget expiry answers 503 with Retry-After: 1 and reason timeout; default budget is 30s.
		tel := NewTelemetry(nil)
		budgetSrv := NewServer(relayCore.URL, skeletonTestKey).WithTelemetry(tel).
			WithWaveCompute(tc.lane, true).
			WithWaveComputeHandler(tc.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))
		if got := budgetSrv.waveCompute.lanes[mustWaveComputeLaneIndex(tc.lane)].requestBudget(); got != WaveComputeRequestBudget {
			t.Fatalf("%s default budget = %v, want %v", tc.lane, got, WaveComputeRequestBudget)
		}
		budgetSrv.WithWaveComputeRequestBudget(tc.lane, 10*time.Millisecond)
		bRec := httptest.NewRecorder()
		budgetSrv.Handler(DefaultV0Sunset).ServeHTTP(bRec, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, ""))
		if bRec.Code != http.StatusServiceUnavailable || bRec.Header().Get("Retry-After") != "1" || !strings.Contains(bRec.Body.String(), `"reason":"timeout"`) {
			t.Fatalf("budget %s = %d retry=%q body=%q, want 503 Retry-After=1 timeout", tc.lane, bRec.Code, bRec.Header().Get("Retry-After"), bRec.Body.String())
		}
		if got := tel.snapshot().dispatches["other"][viaNative][outcomeLocalRetryable]; got != 1 {
			t.Fatalf("budget %s local_retryable_503 = %d, want 1", tc.lane, got)
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("fail-closed 503 paths touched core: hits=%d", coreHits.Load())
	}

	// 3. Flag-OFF rollback restores byte-identical core forward.
	rollbackSrv := NewServer(relayCore.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneFactSchemaVersions, false).
		WithWaveComputeHandler(WaveLaneFactSchemaVersions, factSchemaCoreMux(t)).
		WithWaveCompute(WaveLaneFactSchemaVersionsKind, false).
		WithWaveComputeHandler(WaveLaneFactSchemaVersionsKind, factSchemaCoreMux(t))
	for _, tc := range lanes {
		rec := httptest.NewRecorder()
		rollbackSrv.Handler(DefaultV0Sunset).ServeHTTP(rec, factSchemaComputeReq(tc.target, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("rollback %s = %d %q, want 200 core forward", tc.lane, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != 2 {
		t.Fatalf("rollback coreHits = %d, want 2", coreHits.Load())
	}
}
