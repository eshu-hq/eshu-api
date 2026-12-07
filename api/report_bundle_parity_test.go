// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

var reportBundleParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

func assertReportBundleHeadersAndStatus(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || reportBundleParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

func normalizeCapture200Body(t *testing.T, label, accept string, raw []byte) []byte {
	t.Helper()
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("%s: unmarshal 200 capture body: %v; body=%q", label, err, string(raw))
	}
	bundleObj := top
	if accept == EnvelopeMIME {
		dataObj, ok := top["data"].(map[string]any)
		if !ok {
			t.Fatalf("%s: envelope response missing data object: %q", label, string(raw))
		}
		if truthObj, ok := top["truth"].(map[string]any); !ok || len(truthObj) == 0 {
			t.Fatalf("%s: envelope response missing truth object: %q", label, string(raw))
		}
		bundleObj = dataObj
	} else if _, wrapped := top["data"]; wrapped {
		t.Fatalf("%s: plain response unexpectedly carried envelope data wrapper: %q", label, string(raw))
	}
	for _, key := range []string{"bundle_id", "created_at"} {
		v, ok := bundleObj[key].(string)
		if !ok || v == "" {
			t.Fatalf("%s: %s = %#v, want non-empty string", label, key, bundleObj[key])
		}
		delete(bundleObj, key)
	}
	canonical, err := json.Marshal(top)
	if err != nil {
		t.Fatalf("%s: re-marshal normalized capture body: %v", label, err)
	}
	return canonical
}

func assertReportBundleCaptureParity(t *testing.T, name, accept string, stripDynamic bool, got, want *httptest.ResponseRecorder) {
	t.Helper()
	assertReportBundleHeadersAndStatus(t, name, got, want)
	if stripDynamic && got.Code == http.StatusOK && want.Code == http.StatusOK {
		gotNorm := normalizeCapture200Body(t, name+"(got)", accept, got.Body.Bytes())
		wantNorm := normalizeCapture200Body(t, name+"(want)", accept, want.Body.Bytes())
		if string(gotNorm) != string(wantNorm) {
			t.Errorf("%s: normalized capture body differs\ngot:  %s\nwant: %s", name, gotNorm, wantNorm)
		}
		return
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
}

func assertReportBundleValidateParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	assertReportBundleHeadersAndStatus(t, name, got, want)
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
}

func TestReportBundleCaptureDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := reportBundleCaptureMux(t)
	directMux := reportBundleCaptureMux(t)
	relayCore := newLingerServer(t, reportBundleCaptureMux(t))
	t.Cleanup(relayCore.Close)

	tel := NewTelemetry(nil)
	localSrv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneReportBundleCapture, true).
		WithWaveComputeHandler(WaveLaneReportBundleCapture, localMux).
		WithWaveComputeReady(WaveLaneReportBundleCapture, true)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneReportBundleCapture, false).
		Handler(DefaultV0Sunset)

	validBody := mustMarshalReportBundle(t, reportBundleSampleCaptureMap())

	largeAccepted := reportBundleSampleCaptureMap()
	largeAccepted["reporter_note"] = strings.Repeat("b", (1<<20)+1024)
	largeAcceptedBody := mustMarshalReportBundle(t, largeAccepted)

	exactCap := reportBundleSampleCaptureMap()
	exactCap["reporter_note"] = ""
	exactCapBase := mustMarshalReportBundle(t, exactCap)
	exactCap["reporter_note"] = strings.Repeat("c", reportBundleCaptureMaxBytes-len(exactCapBase))
	exactCapBody := mustMarshalReportBundle(t, exactCap)
	if len(exactCapBody) != reportBundleCaptureMaxBytes {
		t.Fatalf("exact capture body len = %d, want %d", len(exactCapBody), reportBundleCaptureMaxBytes)
	}

	missingSurface := reportBundleSampleCaptureMap()
	delete(missingSurface, "surface")
	missingTarget := reportBundleSampleCaptureMap()
	delete(missingTarget, "target")
	missingEnvelope := reportBundleSampleCaptureMap()
	delete(missingEnvelope, "envelope")
	emptyEnvelope := reportBundleSampleCaptureMap()
	emptyEnvelope["envelope"] = map[string]any{}

	unknownField := reportBundleSampleCaptureMap()
	unknownField["unknown_extra_field"] = true

	const targetSecret = "s3cr3t-capture-parity-canary"
	credTarget := reportBundleSampleCaptureMap()
	credTarget["target"] = "https://svc:" + targetSecret + "@h.internal/tool"

	oversizeBody := exactSizeReportBundleJSON(`{"reporter_note":"`, `"}`, reportBundleCaptureMaxBytes+1)
	if len(oversizeBody) != reportBundleCaptureMaxBytes+1 {
		t.Fatalf("oversize capture body len = %d, want %d", len(oversizeBody), reportBundleCaptureMaxBytes+1)
	}

	cases := []struct {
		name         string
		target       string
		body         string
		wantCode     int
		stripDynamic bool
		forbidSecret string
	}{
		{"200 happy path", reportBundleCapturePath, validBody, http.StatusOK, true, ""},
		{"200 v1 alias", reportBundleCaptureV1Path, validBody, http.StatusOK, true, ""},
		{"200 >1 MiB accepted under 8 MiB cap", reportBundleCapturePath, largeAcceptedBody, http.StatusOK, true, ""},
		{"200 exact 8 MiB boundary accepted", reportBundleCapturePath, exactCapBody, http.StatusOK, true, ""},
		{"400 empty body", reportBundleCapturePath, ``, http.StatusBadRequest, false, ""},
		{"400 malformed json", reportBundleCapturePath, `{"surface":`, http.StatusBadRequest, false, ""},
		{"400 unknown field", reportBundleCapturePath, mustMarshalReportBundle(t, unknownField), http.StatusBadRequest, false, ""},
		{"400 trailing json", reportBundleCapturePath, validBody + " {}", http.StatusBadRequest, false, ""},
		{"400 missing surface", reportBundleCapturePath, mustMarshalReportBundle(t, missingSurface), http.StatusBadRequest, false, ""},
		{"400 missing target", reportBundleCapturePath, mustMarshalReportBundle(t, missingTarget), http.StatusBadRequest, false, ""},
		{"400 missing envelope", reportBundleCapturePath, mustMarshalReportBundle(t, missingEnvelope), http.StatusBadRequest, false, ""},
		{"400 empty envelope", reportBundleCapturePath, mustMarshalReportBundle(t, emptyEnvelope), http.StatusBadRequest, false, ""},
		{"413 >8 MiB exact boundary+1", reportBundleCapturePath, oversizeBody, http.StatusRequestEntityTooLarge, false, ""},
		{"422 credential-bearing target", reportBundleCapturePath, mustMarshalReportBundle(t, credTarget), http.StatusUnprocessableEntity, false, targetSecret},
		{"404 trailing slash v0", reportBundleCapturePath + "/", validBody, http.StatusNotFound, false, ""},
		{"404 trailing slash v1", reportBundleCaptureV1Path + "/", validBody, http.StatusNotFound, false, ""},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.forbidSecret != "" && strings.Contains(gotLocal.Body.String(), tc.forbidSecret) {
				t.Errorf("%s: response echoed forbidden secret", label)
			}
			assertReportBundleCaptureParity(t, label+" vs direct", accept, tc.stripDynamic, gotLocal, wantDirect)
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

	fam := classifyFamily(reportBundleCapturePath)
	if got := tel.snapshot().dispatches[fam][viaNative][outcomeLocalOK]; got < uint64(len(cases)*3) {
		t.Errorf("viaNative outcomeLocalOK (%s) = %d, want >= %d", fam, got, len(cases)*3)
	}
}

func TestReportBundleValidateDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := reportBundleValidateMux(t)
	directMux := reportBundleValidateMux(t)
	relayCore := newLingerServer(t, reportBundleValidateMux(t))
	t.Cleanup(relayCore.Close)

	tel := NewTelemetry(nil)
	localSrv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithWaveCompute(WaveLaneReportBundleValidate, true).
		WithWaveComputeHandler(WaveLaneReportBundleValidate, localMux).
		WithWaveComputeReady(WaveLaneReportBundleValidate, true)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneReportBundleValidate, false).
		Handler(DefaultV0Sunset)

	validBundleRaw := captureValidReportBundleRaw(t)
	validReqBody := mustMarshalReportBundle(t, map[string]any{"bundle": validBundleRaw})

	var tampered map[string]any
	if err := json.Unmarshal(validBundleRaw, &tampered); err != nil {
		t.Fatalf("unmarshal valid bundle: %v", err)
	}
	const plantedSecret = "s3cr3t-validate-parity-canary"
	tampered["query"].(map[string]any)["target"] = "/api/v0/search/code?api_key=" + plantedSecret
	tamperedReqBody := mustMarshalReportBundle(t, map[string]any{
		"bundle":         tampered,
		"require_public": true,
	})

	exactValPad := reportBundleValidateMaxBytes - len(`{"bundle":}`) - len(validBundleRaw)
	exactValBody := `{"bundle":` + strings.Repeat(" ", exactValPad) + string(validBundleRaw) + `}`
	if len(exactValBody) != reportBundleValidateMaxBytes {
		t.Fatalf("exact validate body len = %d, want %d", len(exactValBody), reportBundleValidateMaxBytes)
	}

	oversizeBody := exactSizeReportBundleJSON(`{"bundle":{"reporter_note":"`, `"}}`, reportBundleValidateMaxBytes+1)
	if len(oversizeBody) != reportBundleValidateMaxBytes+1 {
		t.Fatalf("oversize validate body len = %d, want %d", len(oversizeBody), reportBundleValidateMaxBytes+1)
	}

	cases := []struct {
		name         string
		target       string
		body         string
		wantCode     int
		wantSubstr   string
		forbidSecret string
	}{
		{"200 valid bundle", reportBundleValidatePath, validReqBody, http.StatusOK, `"valid":true`, ""},
		{"200 valid bundle v1", reportBundleValidateV1Path, validReqBody, http.StatusOK, `"valid":true`, ""},
		{"200 exact 1 MiB boundary accepted", reportBundleValidatePath, exactValBody, http.StatusOK, `"valid":true`, ""},
		{"200 empty {} invalid verdict (no 422)", reportBundleValidatePath, `{}`, http.StatusOK, `"valid":false`, ""},
		{"200 empty {} v1 invalid verdict", reportBundleValidateV1Path, `{}`, http.StatusOK, `"valid":false`, ""},
		{"200 tampered invalid verdict no secret echo", reportBundleValidatePath, tamperedReqBody, http.StatusOK, `"valid":false`, plantedSecret},
		{"400 empty body", reportBundleValidatePath, ``, http.StatusBadRequest, "", ""},
		{"400 malformed json", reportBundleValidatePath, `{"bundle":`, http.StatusBadRequest, "", ""},
		{"400 unknown field", reportBundleValidatePath, `{"bundle":{},"unknown_field":1}`, http.StatusBadRequest, "", ""},
		{"400 trailing json", reportBundleValidatePath, validReqBody + " {}", http.StatusBadRequest, "", ""},
		{"413 >1 MiB exact boundary+1", reportBundleValidatePath, oversizeBody, http.StatusRequestEntityTooLarge, "", ""},
		{"404 trailing slash v0", reportBundleValidatePath + "/", validReqBody, http.StatusNotFound, "", ""},
		{"404 trailing slash v1", reportBundleValidateV1Path + "/", validReqBody, http.StatusNotFound, "", ""},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", "application/json", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, reportBundleReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(gotLocal.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body=%q missing %q", label, gotLocal.Body.String(), tc.wantSubstr)
			}
			if tc.forbidSecret != "" && strings.Contains(gotLocal.Body.String(), tc.forbidSecret) {
				t.Errorf("%s: response echoed forbidden secret", label)
			}
			assertReportBundleValidateParity(t, label+" vs direct", gotLocal, wantDirect)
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

	fam := classifyFamily(reportBundleValidatePath)
	if got := tel.snapshot().dispatches[fam][viaNative][outcomeLocalOK]; got < uint64(len(cases)*3) {
		t.Errorf("viaNative outcomeLocalOK (%s) = %d, want >= %d", fam, got, len(cases)*3)
	}
}
