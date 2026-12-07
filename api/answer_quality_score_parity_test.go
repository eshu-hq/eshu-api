// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

var answerQualityParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

func assertAnswerQualityParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || answerQualityParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
}

func TestAnswerQualityScoreDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := answerQualityScoreMux(t)
	directMux := answerQualityScoreMux(t)
	relayCore := newLingerServer(t, answerQualityScoreMux(t))
	t.Cleanup(relayCore.Close)

	tel := NewTelemetry(nil)
	localSrv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneAnswerQualityScore, true).
		WithWaveComputeHandler(WaveLaneAnswerQualityScore, localMux).
		WithWaveComputeReady(WaveLaneAnswerQualityScore, true)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneAnswerQualityScore, false).
		Handler(DefaultV0Sunset)

	validBody := mustMarshalAnswerQuality(t, answerQualitySampleEvidenceMap())

	exactCapPad := answerQualityScoreMaxBytes - len(validBody)
	if exactCapPad < 0 {
		t.Fatalf("sample payload (%d) exceeds max body size (%d)", len(validBody), answerQualityScoreMaxBytes)
	}
	exactCapBody := strings.Repeat(" ", exactCapPad) + validBody
	if len(exactCapBody) != answerQualityScoreMaxBytes {
		t.Fatalf("exact cap body len = %d, want %d", len(exactCapBody), answerQualityScoreMaxBytes)
	}

	oversizeBody := strings.Repeat(" ", exactCapPad+1) + validBody
	if len(oversizeBody) != answerQualityScoreMaxBytes+1 {
		t.Fatalf("oversize body len = %d, want %d", len(oversizeBody), answerQualityScoreMaxBytes+1)
	}

	unknownField := answerQualitySampleEvidenceMap()
	unknownField["unknown_extra_field"] = true

	cases := []struct {
		name       string
		target     string
		body       string
		wantCode   int
		wantSubstr string
	}{
		{"200 happy path v0", answerQualityScoreTestPath, validBody, http.StatusOK, `"version":"answer-quality-scorecard/v1"`},
		{"200 happy path v1", answerQualityScoreTestV1Path, validBody, http.StatusOK, `"version":"answer-quality-scorecard/v1"`},
		{"200 exact 1 MiB boundary accepted", answerQualityScoreTestPath, exactCapBody, http.StatusOK, `"version":"answer-quality-scorecard/v1"`},
		{"400 empty body", answerQualityScoreTestPath, ``, http.StatusBadRequest, ""},
		{"400 malformed json", answerQualityScoreTestPath, `{"version":`, http.StatusBadRequest, ""},
		{"400 invalid empty object", answerQualityScoreTestPath, `{}`, http.StatusBadRequest, ""},
		{"400 unknown field", answerQualityScoreTestPath, mustMarshalAnswerQuality(t, unknownField), http.StatusBadRequest, ""},
		{"400 trailing json", answerQualityScoreTestPath, validBody + " {}", http.StatusBadRequest, "request body must hold one JSON object"},
		{"413 >1 MiB exact boundary+1", answerQualityScoreTestPath, oversizeBody, http.StatusRequestEntityTooLarge, ""},
		{"404 trailing slash v0", answerQualityScoreTestPath + "/", validBody, http.StatusNotFound, ""},
		{"404 trailing slash v1", answerQualityScoreTestV1Path + "/", validBody, http.StatusNotFound, ""},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, answerQualityScoreReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, answerQualityScoreReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, answerQualityScoreReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(gotLocal.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body=%q missing %q", label, gotLocal.Body.String(), tc.wantSubstr)
			}
			assertAnswerQualityParity(t, label+" vs direct", gotLocal, wantDirect)
			if wantRelay.Code != http.StatusServiceUnavailable || !strings.Contains(wantRelay.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("%s off: status = %d %q, want local 503 unconfigured", label, wantRelay.Code, wantRelay.Body.String())
			}

			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 response unexpectedly carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 response missing Deprecation header", label)
			}
		}
	}

	fam := classifyFamily(answerQualityScoreTestPath)
	if got := tel.snapshot().dispatches[fam][viaNative][outcomeLocalOK]; got < uint64(len(cases)*3) {
		t.Errorf("viaNative outcomeLocalOK (%s) = %d, want >= %d", fam, got, len(cases)*3)
	}
}
