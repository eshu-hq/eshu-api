// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	reportBundleCapturePath      = "/api/v0/report/bundle/capture"
	reportBundleCaptureV1Path    = "/api/v1/report/bundle/capture"
	reportBundleValidatePath     = "/api/v0/report/bundle/validate"
	reportBundleValidateV1Path   = "/api/v1/report/bundle/validate"
	reportBundleCaptureMaxBytes  = 8 << 20
	reportBundleValidateMaxBytes = 1 << 20
	reportBundleCorrID           = "report-bundle-parity-corr"
)

func reportBundleCaptureMux(t testing.TB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountReportBundleCapture(mux); err != nil {
		t.Fatalf("MountReportBundleCapture: %v", err)
	}
	return mux
}

func reportBundleValidateMux(t testing.TB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountReportBundleValidate(mux); err != nil {
		t.Fatalf("MountReportBundleValidate: %v", err)
	}
	return mux
}

func reportBundleSampleCaptureMap() map[string]any {
	return map[string]any{
		"surface": "api",
		"target":  "/api/v0/search/code",
		"method":  "GET",
		"params":  map[string]any{"q": "auth middleware"},
		"profile": "production",
		"envelope": map[string]any{
			"data": map[string]any{"repositories": []any{}},
			"truth": map[string]any{
				"level":     "derived",
				"basis":     "hybrid",
				"freshness": map[string]any{"state": "fresh"},
			},
		},
		"reporter_note": "expected the auth middleware repo",
	}
}

func mustMarshalReportBundle(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal report bundle payload: %v", err)
	}
	return string(raw)
}

func captureValidReportBundleRaw(t testing.TB) json.RawMessage {
	t.Helper()
	mux := reportBundleCaptureMux(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, reportBundleReq(reportBundleCapturePath, mustMarshalReportBundle(t, reportBundleSampleCaptureMap()), "", "application/json"))
	if rec.Code != http.StatusOK {
		t.Fatalf("seed capture status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	return append(json.RawMessage(nil), rec.Body.Bytes()...)
}

func reportBundleReq(target, body, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, reportBundleCorrID)
	return req
}

func exactSizeReportBundleJSON(prefix, suffix string, targetSize int) string {
	pad := targetSize - len(prefix) - len(suffix)
	if pad < 0 {
		pad = 0
	}
	return prefix + strings.Repeat("a", pad) + suffix
}

func TestReportBundleZeroCoreASTClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/report/bundle/capture", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "POST /api/v0/report/bundle/validate", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

// TestReportBundleZeroEgressTripwire proves both flag-ON report-bundle routes
// and local rejections make zero outbound HTTP calls across CoreCallCounter,
// http.DefaultTransport, and a screaming core, while recording native
// outcomeLocalOK dispatch telemetry.
// Not parallel: swaps http.DefaultTransport.
func TestReportBundleZeroEgressTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	screamingCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("screaming core unexpectedly hit: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(screamingCore.Close)

	tel := NewTelemetry(nil)
	srv := NewServer(screamingCore.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneReportBundleCapture, true).
		WithWaveComputeHandler(WaveLaneReportBundleCapture, reportBundleCaptureMux(t)).
		WithWaveComputeReady(WaveLaneReportBundleCapture, true).
		WithWaveCompute(WaveLaneReportBundleValidate, true).
		WithWaveComputeHandler(WaveLaneReportBundleValidate, reportBundleValidateMux(t)).
		WithWaveComputeReady(WaveLaneReportBundleValidate, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	capBody := mustMarshalReportBundle(t, reportBundleSampleCaptureMap())
	capRec := httptest.NewRecorder()
	h.ServeHTTP(capRec, reportBundleReq(reportBundleCapturePath, capBody, "Bearer "+skeletonTestKey, ""))
	if capRec.Code != http.StatusOK {
		t.Fatalf("capture status = %d, want 200; body=%q", capRec.Code, capRec.Body.String())
	}

	valBody := mustMarshalReportBundle(t, map[string]any{"bundle": json.RawMessage(capRec.Body.Bytes())})
	valRec := httptest.NewRecorder()
	h.ServeHTTP(valRec, reportBundleReq(reportBundleValidatePath, valBody, "Bearer "+skeletonTestKey, ""))
	if valRec.Code != http.StatusOK || !strings.Contains(valRec.Body.String(), `"valid":true`) {
		t.Fatalf("validate status = %d, body=%q, want 200 valid:true", valRec.Code, valRec.Body.String())
	}

	emptyValRec := httptest.NewRecorder()
	h.ServeHTTP(emptyValRec, reportBundleReq(reportBundleValidatePath, `{}`, "Bearer "+skeletonTestKey, ""))
	if emptyValRec.Code != http.StatusOK || !strings.Contains(emptyValRec.Body.String(), `"valid":false`) {
		t.Fatalf("validate {} status = %d, body=%q, want 200 valid:false", emptyValRec.Code, emptyValRec.Body.String())
	}

	const secret = "s3cr3t-egress-canary"
	credMap := reportBundleSampleCaptureMap()
	credMap["target"] = "https://svc:" + secret + "@h.internal/tool"
	credRec := httptest.NewRecorder()
	h.ServeHTTP(credRec, reportBundleReq(reportBundleCapturePath, mustMarshalReportBundle(t, credMap), "Bearer "+skeletonTestKey, ""))
	if credRec.Code != http.StatusUnprocessableEntity || strings.Contains(credRec.Body.String(), secret) {
		t.Fatalf("capture 422 status = %d leaked=%v body=%q", credRec.Code, strings.Contains(credRec.Body.String(), secret), credRec.Body.String())
	}

	for _, path := range []string{reportBundleCapturePath, reportBundleValidatePath} {
		unauthRec := httptest.NewRecorder()
		h.ServeHTTP(unauthRec, reportBundleReq(path, `{}`, "", ""))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("keyless %s status = %d, want 401", path, unauthRec.Code)
		}
	}

	counter.AssertZero(t, "report bundle 4-layer zero egress")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	fam := classifyFamily(reportBundleCapturePath)
	snap := tel.snapshot()
	if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != 4 {
		t.Errorf("viaNative outcomeLocalOK (%s) = %d, want 4", fam, got)
	}
	if got := snap.dispatches[fam][viaRelay][outcomeCoreOK]; got != 0 {
		t.Errorf("viaRelay outcomeCoreOK (%s) = %d, want 0", fam, got)
	}
}

func TestReportBundleAuthMatrixAndTelemetry(t *testing.T) {
	t.Parallel()

	capBody := mustMarshalReportBundle(t, reportBundleSampleCaptureMap())
	valBody := mustMarshalReportBundle(t, map[string]any{"bundle": captureValidReportBundleRaw(t)})

	cases := []struct {
		name  string
		lane  WaveComputeLane
		path  string
		body  string
		muxFn func(testing.TB) http.Handler
	}{
		{"capture", WaveLaneReportBundleCapture, reportBundleCapturePath, capBody, reportBundleCaptureMux},
		{"validate", WaveLaneReportBundleValidate, reportBundleValidatePath, valBody, reportBundleValidateMux},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			tel := NewTelemetry(nil)
			srv := NewServer(relayCore.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithWaveCompute(tc.lane, true).
				WithWaveComputeHandler(tc.lane, tc.muxFn(t)).
				WithWaveComputeReady(tc.lane, true)
			counter := InstallCoreCallCounter(srv)
			h := srv.Handler(DefaultV0Sunset)

			// 1. Shared-key local compute executes with 0 core calls.
			okRec := httptest.NewRecorder()
			h.ServeHTTP(okRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
			if okRec.Code != http.StatusOK || coreHits.Load() != 0 {
				t.Fatalf("shared-key ON = %d coreHits=%d, want 200 and 0 core", okRec.Code, coreHits.Load())
			}

			// 2. Keyless, junk cookie, empty-session cookies, and CSRF-only cookies -> local 401, 0 core calls.
			unauthReqs := []*http.Request{
				reportBundleReq(tc.path, tc.body, "", ""),
				func() *http.Request {
					r := reportBundleReq(tc.path, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
					return r
				}(),
				func() *http.Request {
					r := reportBundleReq(tc.path, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "eshu_session", Value: ""})
					return r
				}(),
				func() *http.Request {
					r := reportBundleReq(tc.path, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: ""})
					return r
				}(),
				func() *http.Request {
					r := reportBundleReq(tc.path, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "eshu_csrf", Value: "csrf-token-1"})
					return r
				}(),
				func() *http.Request {
					r := reportBundleReq(tc.path, tc.body, "", "")
					r.AddCookie(&http.Cookie{Name: "__Host-eshu_csrf", Value: "csrf-token-2"})
					return r
				}(),
			}
			for i, req := range unauthReqs {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("unauth case %d status = %d, want 401", i, rec.Code)
				}
			}
			counter.AssertZero(t, tc.name+" local + 401")

			// 3. Empty apiKey server rejects even shared-key Bearer with 401 and 0 core calls.
			emptySrv := NewServer(relayCore.URL, "").
				WithWaveCompute(tc.lane, true).
				WithWaveComputeHandler(tc.lane, tc.muxFn(t)).
				WithWaveComputeReady(tc.lane, true)
			emptyCounter := InstallCoreCallCounter(emptySrv)
			emptyRec := httptest.NewRecorder()
			emptySrv.Handler(DefaultV0Sunset).ServeHTTP(emptyRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
			if emptyRec.Code != http.StatusUnauthorized {
				t.Fatalf("empty apiKey status = %d, want 401", emptyRec.Code)
			}
			emptyCounter.AssertZero(t, tc.name+" empty apiKey")

			// 4. Authorizer deny branch returns 403 without touching core.
			denyRec := httptest.NewRecorder()
			idx := mustWaveComputeLaneIndex(tc.lane)
			srv.serveWaveComputeLocalAs(denyRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""), false, idx, authorizeLeafBSharedKey, leafbFamilyDenyMessage)
			if denyRec.Code != http.StatusForbidden {
				t.Fatalf("authorizer deny status = %d, want 403", denyRec.Code)
			}
			counter.AssertZero(t, tc.name+" authorizer deny")

			// 5. Foreign bearer and valid session cookies explicitly relay via viaRelay.
			foreignRec := httptest.NewRecorder()
			h.ServeHTTP(foreignRec, reportBundleReq(tc.path, tc.body, "Bearer foreign-scoped-token", ""))
			if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` {
				t.Fatalf("foreign bearer = %d %q, want 200 relay", foreignRec.Code, foreignRec.Body.String())
			}
			for _, cookieName := range []string{"eshu_session", "__Host-eshu_session"} {
				cReq := reportBundleReq(tc.path, tc.body, "", "")
				cReq.AddCookie(&http.Cookie{Name: cookieName, Value: "sess-valid"})
				cRec := httptest.NewRecorder()
				h.ServeHTTP(cRec, cReq)
				if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
					t.Fatalf("cookie %s = %d %q, want 200 relay", cookieName, cRec.Code, cRec.Body.String())
				}
			}
			if coreHits.Load() != 3 || counter.Calls() != 3 {
				t.Fatalf("relay calls coreHits=%d counter=%d, want 3 and 3", coreHits.Load(), counter.Calls())
			}

			fam := classifyFamily(tc.path)
			snap := tel.snapshot()
			if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != 1 {
				t.Errorf("viaNative outcomeLocalOK = %d, want 1", got)
			}
			if got := snap.dispatches[fam][viaNative][outcomeDenied]; got != 1 {
				t.Errorf("viaNative outcomeDenied = %d, want 1", got)
			}
			if got := snap.dispatches[fam][viaRelay][outcomeCoreOK]; got != 3 {
				t.Errorf("viaRelay outcomeCoreOK = %d, want 3", got)
			}
			if got := snap.authorizer[fam][decisionAllow]; got != 1 {
				t.Errorf("authorizer allow = %d, want 1", got)
			}
			if got := snap.authorizer[fam][decisionDeny]; got != 1 {
				t.Errorf("authorizer deny = %d, want 1", got)
			}
		})
	}
}

func TestReportBundleFailClosed503AndBudgetExpiry(t *testing.T) {
	t.Parallel()

	capBody := mustMarshalReportBundle(t, reportBundleSampleCaptureMap())
	cases := []struct {
		name          string
		lane          WaveComputeLane
		path          string
		body          string
		muxFn         func(testing.TB) http.Handler
		unconfMessage string
		budgetMessage string
	}{
		{
			name:          "capture",
			lane:          WaveLaneReportBundleCapture,
			path:          reportBundleCapturePath,
			body:          capBody,
			muxFn:         reportBundleCaptureMux,
			unconfMessage: "eshu-api: report bundle capture compute is not configured",
			budgetMessage: "eshu-api: the report bundle capture compute library did not answer within the request budget; retry",
		},
		{
			name:          "validate",
			lane:          WaveLaneReportBundleValidate,
			path:          reportBundleValidatePath,
			body:          `{}`,
			muxFn:         reportBundleValidateMux,
			unconfMessage: "eshu-api: report bundle validate compute is not configured",
			budgetMessage: "eshu-api: the report bundle validate compute library did not answer within the request budget; retry",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
			tel := NewTelemetry(nil)

			// Unwired lane fails closed with local 503 and no Retry-After.
			unwiredSrv := NewServer(core.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithWaveCompute(tc.lane, true)
			unwiredCounter := InstallCoreCallCounter(unwiredSrv)
			unwiredRec := httptest.NewRecorder()
			unwiredSrv.Handler(DefaultV0Sunset).ServeHTTP(unwiredRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
			if unwiredRec.Code != http.StatusServiceUnavailable || unwiredRec.Header().Get("Retry-After") != "" || !strings.Contains(unwiredRec.Body.String(), tc.unconfMessage) {
				t.Fatalf("unwired = %d retry=%q body=%q", unwiredRec.Code, unwiredRec.Header().Get("Retry-After"), unwiredRec.Body.String())
			}
			unwiredCounter.AssertZero(t, tc.name+" unwired")

			// Unready lane fails closed with local 503 and no Retry-After.
			unreadySrv := NewServer(core.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithWaveCompute(tc.lane, true).
				WithWaveComputeHandler(tc.lane, tc.muxFn(t)).
				WithWaveComputeReady(tc.lane, false)
			unreadyCounter := InstallCoreCallCounter(unreadySrv)
			unreadyRec := httptest.NewRecorder()
			unreadySrv.Handler(DefaultV0Sunset).ServeHTTP(unreadyRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, EnvelopeMIME))
			if unreadyRec.Code != http.StatusServiceUnavailable || unreadyRec.Header().Get("Retry-After") != "" || !strings.Contains(unreadyRec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("unready = %d retry=%q body=%q", unreadyRec.Code, unreadyRec.Header().Get("Retry-After"), unreadyRec.Body.String())
			}
			unreadyCounter.AssertZero(t, tc.name+" unready")

			// Budget expiry answers 503 with Retry-After: 1 and reason: timeout.
			budgetSrv := NewServer(core.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithWaveCompute(tc.lane, true).
				WithWaveComputeRequestBudget(tc.lane, 5*time.Millisecond).
				WithWaveComputeHandler(tc.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
				}))
			budgetCounter := InstallCoreCallCounter(budgetSrv)
			budgetRec := httptest.NewRecorder()
			budgetSrv.Handler(DefaultV0Sunset).ServeHTTP(budgetRec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
			if budgetRec.Code != http.StatusServiceUnavailable || budgetRec.Header().Get("Retry-After") != "1" || !strings.Contains(budgetRec.Body.String(), tc.budgetMessage) {
				t.Fatalf("budget = %d retry=%q body=%q", budgetRec.Code, budgetRec.Header().Get("Retry-After"), budgetRec.Body.String())
			}
			budgetCounter.AssertZero(t, tc.name+" budget expiry")

			if coreHits.Load() != 0 {
				t.Fatalf("coreHits = %d, want 0", coreHits.Load())
			}
			fam := classifyFamily(tc.path)
			snap := tel.snapshot()
			if got := snap.dispatches[fam][viaNative][outcomeLocal503]; got != 2 {
				t.Errorf("viaNative outcomeLocal503 = %d, want 2", got)
			}
			if got := snap.dispatches[fam][viaNative][outcomeLocalRetryable]; got != 1 {
				t.Errorf("viaNative outcomeLocalRetryable = %d, want 1", got)
			}
		})
	}
}

func TestReportBundleIndependentTogglesAndRollback(t *testing.T) {
	t.Parallel()

	capBody := mustMarshalReportBundle(t, reportBundleSampleCaptureMap())
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"from_core":true}`)
	tel := NewTelemetry(nil)
	srv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveComputeHandler(WaveLaneReportBundleCapture, reportBundleCaptureMux(t)).
		WithWaveComputeReady(WaveLaneReportBundleCapture, true).
		WithWaveComputeHandler(WaveLaneReportBundleValidate, reportBundleValidateMux(t)).
		WithWaveComputeReady(WaveLaneReportBundleValidate, true)
	h := srv.Handler(DefaultV0Sunset)

	// 1. Capture ON, Validate OFF.
	srv.WithWaveCompute(WaveLaneReportBundleCapture, true).WithWaveCompute(WaveLaneReportBundleValidate, false)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, reportBundleReq(reportBundleCapturePath, capBody, "Bearer "+skeletonTestKey, ""))
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, reportBundleReq(reportBundleValidatePath, `{}`, "Bearer "+skeletonTestKey, ""))
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), `"schema_version":"wrong_answer_report.v1"`) {
		t.Fatalf("capture ON = %d %s", rec1.Code, rec1.Body.String())
	}
	if rec2.Code != http.StatusOK || rec2.Body.String() != `{"from_core":true}` || coreHits.Load() != 1 {
		t.Fatalf("validate OFF = %d %s hits=%d", rec2.Code, rec2.Body.String(), coreHits.Load())
	}

	// 2. Capture OFF, Validate ON.
	srv.WithWaveCompute(WaveLaneReportBundleCapture, false).WithWaveCompute(WaveLaneReportBundleValidate, true)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, reportBundleReq(reportBundleCapturePath, capBody, "Bearer "+skeletonTestKey, ""))
	rec4 := httptest.NewRecorder()
	h.ServeHTTP(rec4, reportBundleReq(reportBundleValidatePath, `{}`, "Bearer "+skeletonTestKey, ""))
	if rec3.Code != http.StatusOK || rec3.Body.String() != `{"from_core":true}` || coreHits.Load() != 2 {
		t.Fatalf("capture OFF = %d %s hits=%d", rec3.Code, rec3.Body.String(), coreHits.Load())
	}
	if rec4.Code != http.StatusOK || !strings.Contains(rec4.Body.String(), `"valid":false`) {
		t.Fatalf("validate ON = %d %s", rec4.Code, rec4.Body.String())
	}

	// 3. Full rollback: both OFF forward cleanly to core.
	srv.WithWaveCompute(WaveLaneReportBundleCapture, false).WithWaveCompute(WaveLaneReportBundleValidate, false)
	for _, tc := range []struct{ path, body string }{
		{reportBundleCapturePath, capBody},
		{reportBundleValidatePath, `{}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reportBundleReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"from_core":true}` {
			t.Fatalf("rollback %s = %d %s, want core forward", tc.path, rec.Code, rec.Body.String())
		}
	}
	if coreHits.Load() != 4 {
		t.Fatalf("coreHits after rollback = %d, want 4", coreHits.Load())
	}
	fam := classifyFamily(reportBundleCapturePath)
	snap := tel.snapshot()
	if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != 2 {
		t.Errorf("viaNative outcomeLocalOK = %d, want 2", got)
	}
	if got := snap.dispatches[fam][viaNative][outcomeCoreOK]; got != 4 {
		t.Errorf("viaNative outcomeCoreOK = %d, want 4", got)
	}
}
