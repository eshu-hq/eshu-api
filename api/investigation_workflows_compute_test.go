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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	invWorkflowsListPath      = "/api/v0/investigation-workflows"
	invWorkflowsListV1Path    = "/api/v1/investigation-workflows"
	invWorkflowsResolvePath   = "/api/v0/investigation-workflows/resolve"
	invWorkflowsResolveV1Path = "/api/v1/investigation-workflows/resolve"
	invWorkflowsCorrID        = "investigation-workflows-parity-corr"
)

var invWorkflowsParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

func newInvestigationWorkflowsMux(t testing.TB) http.Handler {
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
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		ScopedTokenResolver:       nil,
		BrowserSessionResolver:    nil,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux(investigation_workflows): %v", err)
	}
	return mux
}

func newInvestigationWorkflowsScreamingCore(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected core-origin hit: %s %s", r.Method, r.URL.RequestURI())
		w.WriteHeader(http.StatusInternalServerError)
	}))
}

func invWorkflowsParityReq(method, target, body, auth, accept string) *http.Request {
	req := waveReq(method, target, body, auth, accept)
	req.Header.Set(correlationHeader, invWorkflowsCorrID)
	return req
}

type invWorkflowSample struct {
	id                 string
	validBody          string
	unknownFieldBody   string
	missingRequiredReq string
}

// pickInvestigationWorkflowSample queries GET /api/v0/investigation-workflows?view=full
// on mux to pick a real workflow ID and required inputs from the live catalog.
func pickInvestigationWorkflowSample(t *testing.T, mux http.Handler) invWorkflowSample {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, invWorkflowsParityReq(http.MethodGet, invWorkflowsListPath+"?view=full", "", "Bearer "+skeletonTestKey, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog list = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var listed struct {
		Workflows []struct {
			ID             string `json:"id"`
			RequiredInputs []struct {
				Name     string `json:"name"`
				Required bool   `json:"required"`
			} `json:"required_inputs"`
		} `json:"workflows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if len(listed.Workflows) == 0 {
		t.Fatal("investigation workflow catalog is empty")
	}
	// Prefer a workflow declaring at least one required input so we can prove
	// both valid resolution and missing-required-input 400 validation.
	chosen := listed.Workflows[0]
	for _, wf := range listed.Workflows {
		for _, in := range wf.RequiredInputs {
			if in.Required {
				chosen = wf
				goto picked
			}
		}
	}
picked:
	inputs := map[string]string{}
	for _, in := range chosen.RequiredInputs {
		if in.Required {
			inputs[in.Name] = "CVE-2025-1234"
		}
	}
	if len(inputs) == 0 {
		t.Fatalf("workflow %q has no required inputs to test 400 validation", chosen.ID)
	}
	marshal := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal resolve payload: %v", err)
		}
		return string(raw)
	}
	return invWorkflowSample{
		id: chosen.ID,
		validBody: marshal(map[string]any{
			"workflow_id": chosen.ID,
			"inputs":      inputs,
		}),
		unknownFieldBody: marshal(map[string]any{
			"workflow_id":         chosen.ID,
			"inputs":              inputs,
			"unknown_extra_field": map[string]any{"nested": 123},
		}),
		missingRequiredReq: marshal(map[string]any{
			"workflow_id": chosen.ID,
			"inputs":      map[string]string{},
		}),
	}
}

func assertInvWorkflowsParity(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", label, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", label, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || invWorkflowsParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", label, key, gotV, wantV)
			}
		}
	}
}

func assertListErrorIsPlainJSON(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("%s: decode 400 body %q: %v", label, rec.Body.String(), err)
	}
	if _, ok := decoded["error"].(string); !ok {
		t.Errorf("%s: #239 400 must be plain JSON {\"error\": string} even with envelope Accept, got %v", label, decoded)
	}
	if _, hasData := decoded["data"]; hasData {
		t.Errorf("%s: #239 400 unexpectedly returned envelope with data field: %v", label, decoded)
	}
}

func assertResolveErrorContract(t *testing.T, label, accept string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("%s: decode error body %q: %v", label, rec.Body.String(), err)
	}
	if accept == EnvelopeMIME {
		errObj, ok := decoded["error"].(map[string]any)
		if !ok {
			t.Fatalf("%s: #430 envelope error expected object, got %v", label, decoded)
		}
		if errObj["capability"] != "query.investigation_workflows" {
			t.Errorf("%s: envelope error capability = %v, want query.investigation_workflows", label, errObj["capability"])
		}
		if _, hasData := decoded["data"]; !hasData {
			t.Errorf("%s: envelope error missing data key: %v", label, decoded)
		}
		return
	}
	if _, ok := decoded["error"].(string); !ok {
		t.Errorf("%s: #430 plain error expected string error field, got %v", label, decoded)
	}
}

// TestInvestigationWorkflowsDifferentialParity verifies byte-for-byte parity
// between the flag-ON local lanes, standalone coreserve.NewCoreServeMux, and
// flag-OFF core forward across #239 and #430 — including asymmetric error
// formatting (plain WriteError on #239 vs Accept-honoring writeError on #430)
// and ReadJSON's silent ignore of unknown fields on #430.
func TestInvestigationWorkflowsDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := newInvestigationWorkflowsMux(t)
	directMux := newInvestigationWorkflowsMux(t)
	relayCore := newLingerServer(t, newInvestigationWorkflowsMux(t))
	t.Cleanup(relayCore.Close)

	sample := pickInvestigationWorkflowSample(t, directMux)

	localSrv := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneInvestigationWorkflows, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflows, localMux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflows, true).
		WithWaveCompute(WaveLaneInvestigationWorkflowsResolve, true).
		WithWaveComputeHandler(WaveLaneInvestigationWorkflowsResolve, localMux).
		WithWaveComputeReady(WaveLaneInvestigationWorkflowsResolve, true)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

	cases := []struct {
		name, method, target, body string
		wantCode                   int
		checkListPlainErr          bool
		checkResolveErr            bool
	}{
		// #239 GET /api/v0/investigation-workflows
		{"#239 default", http.MethodGet, invWorkflowsListPath, "", http.StatusOK, false, false},
		{"#239 compact page", http.MethodGet, invWorkflowsListPath + "?limit=5&offset=0&view=compact", "", http.StatusOK, false, false},
		{"#239 full view", http.MethodGet, invWorkflowsListPath + "?view=full", "", http.StatusOK, false, false},
		{"#239 v1 alias", http.MethodGet, invWorkflowsListV1Path, "", http.StatusOK, false, false},
		{"#239 trailing slash 404", http.MethodGet, invWorkflowsListPath + "/", "", http.StatusNotFound, false, false},
		{"#239 v1 trailing slash 404", http.MethodGet, invWorkflowsListV1Path + "/", "", http.StatusNotFound, false, false},
		{"#239 400 limit=0", http.MethodGet, invWorkflowsListPath + "?limit=0", "", http.StatusBadRequest, true, false},
		{"#239 400 limit=201", http.MethodGet, invWorkflowsListPath + "?limit=201", "", http.StatusBadRequest, true, false},
		{"#239 400 limit=abc", http.MethodGet, invWorkflowsListPath + "?limit=abc", "", http.StatusBadRequest, true, false},
		{"#239 400 offset=-1", http.MethodGet, invWorkflowsListPath + "?offset=-1", "", http.StatusBadRequest, true, false},
		{"#239 400 view=bogus", http.MethodGet, invWorkflowsListPath + "?view=bogus", "", http.StatusBadRequest, true, false},

		// #430 POST /api/v0/investigation-workflows/resolve
		{"#430 valid resolve", http.MethodPost, invWorkflowsResolvePath, sample.validBody, http.StatusOK, false, false},
		{"#430 400 unknown fields rejected", http.MethodPost, invWorkflowsResolvePath, sample.unknownFieldBody, http.StatusBadRequest, false, true},
		{"#430 v1 alias", http.MethodPost, invWorkflowsResolveV1Path, sample.validBody, http.StatusOK, false, false},
		{"#430 trailing slash 404", http.MethodPost, invWorkflowsResolvePath + "/", sample.validBody, http.StatusNotFound, false, false},
		{"#430 v1 trailing slash 404", http.MethodPost, invWorkflowsResolveV1Path + "/", sample.validBody, http.StatusNotFound, false, false},
		{"#430 400 invalid json", http.MethodPost, invWorkflowsResolvePath, `{`, http.StatusBadRequest, false, true},
		{"#430 400 blank workflow_id", http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"   "}`, http.StatusBadRequest, false, true},
		{"#430 400 missing required input", http.MethodPost, invWorkflowsResolvePath, sample.missingRequiredReq, http.StatusBadRequest, false, true},
		{"#430 404 unknown workflow_id", http.MethodPost, invWorkflowsResolvePath, `{"workflow_id":"does-not-exist"}`, http.StatusNotFound, false, true},
	}

	var plainValidBody, plainUnknownBody string
	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, invWorkflowsParityReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, invWorkflowsParityReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, invWorkflowsParityReq(tc.method, tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			assertInvWorkflowsParity(t, label+" vs direct", gotLocal, wantDirect)
			if wantRelay.Code != http.StatusServiceUnavailable || !strings.Contains(wantRelay.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("%s vs off: status = %d %q, want local 503 unconfigured", label, wantRelay.Code, wantRelay.Body.String())
			}

			if tc.checkListPlainErr {
				assertListErrorIsPlainJSON(t, label, gotLocal)
			}
			if tc.checkResolveErr {
				assertResolveErrorContract(t, label, accept, gotLocal)
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 response unexpectedly carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 response missing Deprecation header", label)
			}
			if accept == "" && tc.name == "#430 valid resolve" {
				plainValidBody = gotLocal.Body.String()
			}
			if accept == "" && tc.name == "#430 400 unknown fields rejected" {
				plainUnknownBody = gotLocal.Body.String()
			}
		}
	}
	if plainValidBody == "" || !strings.Contains(plainUnknownBody, "unknown_extra_field") {
		t.Errorf("strict JSON rejection (#12278) did not name unknown field:\nvalid:   %s\nunknown: %s", plainValidBody, plainUnknownBody)
	}
}
