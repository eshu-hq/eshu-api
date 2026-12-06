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
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	answerQualityScoreTestPath   = "/api/v0/answer-quality/score"
	answerQualityScoreTestV1Path = "/api/v1/answer-quality/score"
	answerQualityScoreMaxBytes   = 1 << 20
	answerQualityScoreCorrID     = "answer-quality-score-parity-corr"
)

func answerQualityScoreMux(t testing.TB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountAnswerQualityScore(mux); err != nil {
		t.Fatalf("MountAnswerQualityScore: %v", err)
	}
	return mux
}

func answerQualitySampleEvidenceMap() map[string]any {
	return map[string]any{
		"version": "answer-quality-scorecard/v1",
		"run_id":  "eshu-api-337-test",
		"prompts": []any{
			map[string]any{
				"id":                   "p1",
				"family":               "code_topic",
				"prompt":               "where is auth enforced",
				"expected_truth_class": "deterministic",
				"required_surfaces":    []any{"api"},
				"results": []any{
					map[string]any{
						"surface":          "api",
						"useful":           true,
						"supported":        true,
						"answer_summary":   "Auth is enforced in WrapCoreAuth.",
						"truth_class":      "deterministic",
						"freshness":        "fresh",
						"citation_handles": []any{"go/internal/query/serve.go:244"},
					},
				},
			},
		},
	}
}

func mustMarshalAnswerQuality(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal answer-quality payload: %v", err)
	}
	return string(raw)
}

func answerQualityScoreReq(target, body, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, answerQualityScoreCorrID)
	return req
}

func TestAnswerQualityScoreZeroCoreASTClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/answer-quality/score", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

// TestAnswerQualityScoreZeroEgressTripwire proves flag-ON answer-quality score
// and local rejections make zero outbound HTTP calls across CoreCallCounter,
// http.DefaultTransport, and a screaming core, while recording native
// outcomeLocalOK dispatch telemetry.
// Not parallel: swaps http.DefaultTransport.
func TestAnswerQualityScoreZeroEgressTripwire(t *testing.T) {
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
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, answerQualityScoreMux(t)).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	validBody := mustMarshalAnswerQuality(t, answerQualitySampleEvidenceMap())
	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), `"version":"answer-quality-scorecard/v1"`) {
		t.Fatalf("score v0 status = %d, body=%q, want 200 scorecard verdict", okRec.Code, okRec.Body.String())
	}

	v1Rec := httptest.NewRecorder()
	h.ServeHTTP(v1Rec, answerQualityScoreReq(answerQualityScoreTestV1Path, validBody, "Bearer "+skeletonTestKey, EnvelopeMIME))
	if v1Rec.Code != http.StatusOK || v1Rec.Header().Get("Deprecation") != "" {
		t.Fatalf("score v1 status = %d Deprecation=%q, want 200 without Deprecation", v1Rec.Code, v1Rec.Header().Get("Deprecation"))
	}

	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, answerQualityScoreReq(answerQualityScoreTestPath, `{}`, "Bearer "+skeletonTestKey, ""))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("score {} status = %d, want 400; body=%q", badRec.Code, badRec.Body.String())
	}

	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", ""))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("keyless status = %d, want 401", unauthRec.Code)
	}

	counter.AssertZero(t, "answer quality score 4-layer zero egress")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	fam := classifyFamily(answerQualityScoreTestPath)
	snap := tel.snapshot()
	if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != 3 {
		t.Errorf("viaNative outcomeLocalOK (%s) = %d, want 3", fam, got)
	}
	if got := snap.dispatches[fam][viaRelay][outcomeCoreOK]; got != 0 {
		t.Errorf("viaRelay outcomeCoreOK (%s) = %d, want 0", fam, got)
	}
}

func TestAnswerQualityScoreAuthMatrixAndTelemetry(t *testing.T) {
	t.Parallel()

	validBody := mustMarshalAnswerQuality(t, answerQualitySampleEvidenceMap())
	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	tel := NewTelemetry(nil)
	srv := NewServer(relayCore.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, answerQualityScoreMux(t)).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	okRec := httptest.NewRecorder()
	h.ServeHTTP(okRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if okRec.Code != http.StatusOK || coreHits.Load() != 0 {
		t.Fatalf("shared-key ON = %d coreHits=%d, want 200 and 0 core", okRec.Code, coreHits.Load())
	}

	unauthReqs := []*http.Request{
		answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", ""),
		func() *http.Request {
			r := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
			r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
			return r
		}(),
		func() *http.Request {
			r := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
			r.AddCookie(&http.Cookie{Name: "eshu_session", Value: ""})
			return r
		}(),
		func() *http.Request {
			r := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
			r.AddCookie(&http.Cookie{Name: "__Host-eshu_session", Value: ""})
			return r
		}(),
		func() *http.Request {
			r := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
			r.AddCookie(&http.Cookie{Name: "eshu_csrf", Value: "csrf-token-1"})
			return r
		}(),
		func() *http.Request {
			r := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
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
	counter.AssertZero(t, "answer quality score local + 401")

	emptySrv := NewServer(relayCore.URL, "").
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, answerQualityScoreMux(t)).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	emptyCounter := InstallCoreCallCounter(emptySrv)
	emptyRec := httptest.NewRecorder()
	emptySrv.Handler(DefaultV0Sunset).ServeHTTP(emptyRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if emptyRec.Code != http.StatusUnauthorized {
		t.Fatalf("empty apiKey status = %d, want 401", emptyRec.Code)
	}
	emptyCounter.AssertZero(t, "answer quality score empty apiKey")

	denyRec := httptest.NewRecorder()
	idx := mustWaveComputeLaneIndex(WaveLaneAnswerQualityScore)
	srv.serveWaveComputeLocalAs(denyRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""), false, idx, authorizeLeafBSharedKey, leafbFamilyDenyMessage)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("authorizer deny status = %d, want 403", denyRec.Code)
	}
	counter.AssertZero(t, "answer quality score authorizer deny")

	foreignRec := httptest.NewRecorder()
	h.ServeHTTP(foreignRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer foreign-scoped-token", ""))
	if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` {
		t.Fatalf("foreign bearer = %d %q, want 200 relay", foreignRec.Code, foreignRec.Body.String())
	}
	for _, cookieName := range []string{"eshu_session", "__Host-eshu_session"} {
		cReq := answerQualityScoreReq(answerQualityScoreTestPath, validBody, "", "")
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

	fam := classifyFamily(answerQualityScoreTestPath)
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
}

func TestAnswerQualityScoreFailClosed503BudgetAndPanicContainment(t *testing.T) {
	t.Parallel()

	validBody := mustMarshalAnswerQuality(t, answerQualitySampleEvidenceMap())
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))

	// 1. Unwired lane fails closed with local 503 and no Retry-After.
	unwiredSrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true)
	unwiredCounter := InstallCoreCallCounter(unwiredSrv)
	unwiredRec := httptest.NewRecorder()
	unwiredSrv.Handler(DefaultV0Sunset).ServeHTTP(unwiredRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if unwiredRec.Code != http.StatusServiceUnavailable || unwiredRec.Header().Get("Retry-After") != "" ||
		!strings.Contains(unwiredRec.Body.String(), "eshu-api: answer quality score compute is not configured") {
		t.Fatalf("unwired = %d retry=%q body=%q", unwiredRec.Code, unwiredRec.Header().Get("Retry-After"), unwiredRec.Body.String())
	}
	unwiredCounter.AssertZero(t, "answer quality score unwired")

	// 2. Unready lane fails closed with local 503 and no Retry-After.
	unreadySrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, answerQualityScoreMux(t)).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, false)
	unreadyCounter := InstallCoreCallCounter(unreadySrv)
	unreadyRec := httptest.NewRecorder()
	unreadySrv.Handler(DefaultV0Sunset).ServeHTTP(unreadyRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, EnvelopeMIME))
	if unreadyRec.Code != http.StatusServiceUnavailable || unreadyRec.Header().Get("Retry-After") != "" ||
		!strings.Contains(unreadyRec.Body.String(), `"reason":"unconfigured"`) {
		t.Fatalf("unready = %d retry=%q body=%q", unreadyRec.Code, unreadyRec.Header().Get("Retry-After"), unreadyRec.Body.String())
	}
	unreadyCounter.AssertZero(t, "answer quality score unready")

	// 3. Budget expiry answers 503 with Retry-After: 1 and reason: timeout.
	budgetSrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeRequestBudget(WaveLaneAnswerQualityScore, 5*time.Millisecond).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
	budgetCounter := InstallCoreCallCounter(budgetSrv)
	budgetRec := httptest.NewRecorder()
	budgetSrv.Handler(DefaultV0Sunset).ServeHTTP(budgetRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if budgetRec.Code != http.StatusServiceUnavailable || budgetRec.Header().Get("Retry-After") != "1" ||
		!strings.Contains(budgetRec.Body.String(), "eshu-api: the answer quality score compute library did not answer within the request budget; retry") {
		t.Fatalf("budget = %d retry=%q body=%q", budgetRec.Code, budgetRec.Header().Get("Retry-After"), budgetRec.Body.String())
	}
	budgetCounter.AssertZero(t, "answer quality score budget expiry")

	// 4. Pre-write panic is contained to fixed 500, increments closed-table counter, and never echoes secret panic value.
	const panicSecret = "s3cr3t-aq-panic-canary"
	panicSrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(panicSecret)
		}))
	panicRec := httptest.NewRecorder()
	panicSrv.Handler(DefaultV0Sunset).ServeHTTP(panicRec, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, EnvelopeMIME))
	if panicRec.Code != http.StatusInternalServerError || !strings.Contains(panicRec.Body.String(), libraryPanicMessage) {
		t.Fatalf("pre-write panic = %d body=%q, want 500 with %q", panicRec.Code, panicRec.Body.String(), libraryPanicMessage)
	}
	if strings.Contains(panicRec.Body.String(), panicSecret) || strings.Contains(logBuf.String(), panicSecret) {
		t.Fatalf("panic containment leaked panic value in body or logs")
	}
	wantMetric := `eshu_api_library_panics_total{route="/api/v0/answer-quality/score"} 1`
	if !strings.Contains(tel.render(), wantMetric) {
		t.Errorf("metrics missing %q:\n%s", wantMetric, tel.render())
	}

	// 5. Post-write panic re-panics http.ErrAbortHandler and increments counter.
	postPanicSrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			panic("post-write-boom")
		}))
	var postRecovered any
	func() {
		defer func() { postRecovered = recover() }()
		postPanicSrv.Handler(DefaultV0Sunset).ServeHTTP(httptest.NewRecorder(), answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	}()
	if postRecovered != http.ErrAbortHandler {
		t.Fatalf("post-write panic recovered %v, want http.ErrAbortHandler", postRecovered)
	}
	wantPostMetric := `eshu_api_library_panics_total{route="/api/v0/answer-quality/score"} 2`
	if !strings.Contains(tel.render(), wantPostMetric) {
		t.Errorf("metrics after post-write panic missing %q:\n%s", wantPostMetric, tel.render())
	}

	// 6. http.ErrAbortHandler passes straight through without incrementing panic counter.
	abortTel := NewTelemetry(nil)
	abortSrv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(abortTel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
	var abortRecovered any
	func() {
		defer func() { abortRecovered = recover() }()
		abortSrv.Handler(DefaultV0Sunset).ServeHTTP(httptest.NewRecorder(), answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	}()
	if abortRecovered != http.ErrAbortHandler {
		t.Fatalf("ErrAbortHandler recovered %v, want http.ErrAbortHandler", abortRecovered)
	}
	if strings.Contains(abortTel.render(), "eshu_api_library_panics_total{") {
		t.Errorf("ErrAbortHandler unexpectedly incremented library panic counter:\n%s", abortTel.render())
	}

	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}
	fam := classifyFamily(answerQualityScoreTestPath)
	snap := tel.snapshot()
	if got := snap.dispatches[fam][viaNative][outcomeLocal503]; got != 2 {
		t.Errorf("viaNative outcomeLocal503 = %d, want 2", got)
	}
	if got := snap.dispatches[fam][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("viaNative outcomeLocalRetryable = %d, want 1", got)
	}
}

func TestAnswerQualityScoreToggleAndRollback(t *testing.T) {
	t.Parallel()

	validBody := mustMarshalAnswerQuality(t, answerQualitySampleEvidenceMap())
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"from_core":true}`)
	tel := NewTelemetry(nil)
	srv := NewServer(core.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, answerQualityScoreMux(t)).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	h := srv.Handler(DefaultV0Sunset)

	// Default OFF forwards cleanly to core.
	recOff := httptest.NewRecorder()
	h.ServeHTTP(recOff, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if recOff.Code != http.StatusOK || recOff.Body.String() != `{"from_core":true}` || coreHits.Load() != 1 {
		t.Fatalf("default OFF = %d %s hits=%d", recOff.Code, recOff.Body.String(), coreHits.Load())
	}

	// Toggle ON serves locally with zero core calls.
	srv.WithWaveCompute(WaveLaneAnswerQualityScore, true)
	recOn := httptest.NewRecorder()
	h.ServeHTTP(recOn, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if recOn.Code != http.StatusOK || !strings.Contains(recOn.Body.String(), `"version":"answer-quality-scorecard/v1"`) || coreHits.Load() != 1 {
		t.Fatalf("ON = %d %s hits=%d", recOn.Code, recOn.Body.String(), coreHits.Load())
	}

	// Rollback OFF returns to byte-identical core forward.
	srv.WithWaveCompute(WaveLaneAnswerQualityScore, false)
	recRollback := httptest.NewRecorder()
	h.ServeHTTP(recRollback, answerQualityScoreReq(answerQualityScoreTestPath, validBody, "Bearer "+skeletonTestKey, ""))
	if recRollback.Code != http.StatusOK || recRollback.Body.String() != `{"from_core":true}` || coreHits.Load() != 2 {
		t.Fatalf("rollback OFF = %d %s hits=%d", recRollback.Code, recRollback.Body.String(), coreHits.Load())
	}

	fam := classifyFamily(answerQualityScoreTestPath)
	snap := tel.snapshot()
	if got := snap.dispatches[fam][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("viaNative outcomeLocalOK = %d, want 1", got)
	}
	if got := snap.dispatches[fam][viaNative][outcomeCoreOK]; got != 2 {
		t.Errorf("viaNative outcomeCoreOK = %d, want 2", got)
	}
}
