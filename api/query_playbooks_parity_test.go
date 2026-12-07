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

const queryPlaybooksParityCorrID = "query-playbooks-parity-corr"

var queryPlaybooksParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

type discoveredPlaybook struct {
	ID             string
	RequiredInputs []string
}

func discoverRealPlaybook(t testing.TB, handler http.Handler) discoveredPlaybook {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, queryPlaybooksParityReq(http.MethodGet, queryPlaybooksPath+"?view=full&limit=20&offset=0", "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("discover playbooks GET = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var payload struct {
		SchemaVersion string `json:"schema_version"`
		Playbooks     []struct {
			ID             string `json:"id"`
			RequiredInputs []struct {
				Name     string `json:"name"`
				Required bool   `json:"required"`
			} `json:"required_inputs"`
		} `json:"playbooks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode playbooks list: %v", err)
	}
	if payload.SchemaVersion != "query-playbooks.v1" || len(payload.Playbooks) == 0 {
		t.Fatalf("unexpected catalog response: schema=%q len=%d", payload.SchemaVersion, len(payload.Playbooks))
	}
	for _, pb := range payload.Playbooks {
		var reqNames []string
		for _, in := range pb.RequiredInputs {
			if in.Required {
				reqNames = append(reqNames, in.Name)
			}
		}
		if len(reqNames) > 0 {
			return discoveredPlaybook{ID: pb.ID, RequiredInputs: reqNames}
		}
	}
	t.Fatal("no playbook with at least one required input found in catalog")
	return discoveredPlaybook{}
}

func (p discoveredPlaybook) validResolveBody(t testing.TB, withUnknownField bool) string {
	t.Helper()
	inputs := make(map[string]string, len(p.RequiredInputs))
	for _, name := range p.RequiredInputs {
		inputs[name] = "billing-api"
	}
	payload := map[string]any{
		"playbook_id": p.ID,
		"inputs":      inputs,
	}
	if withUnknownField {
		payload["unknown_extra_field"] = map[string]any{"ignored": true}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal resolve request: %v", err)
	}
	return string(raw)
}

func queryPlaybooksParityReq(method, target, body, accept string) *http.Request {
	req := waveReq(method, target, body, "Bearer "+skeletonTestKey, accept)
	req.Header.Set(correlationHeader, queryPlaybooksParityCorrID)
	return req
}

func assertQueryPlaybooksParity(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", label, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", label, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	seen := map[string]bool{}
	for _, hdr := range []http.Header{got.Header(), want.Header()} {
		for k := range hdr {
			if seen[k] || queryPlaybooksParitySkipHeaders[k] {
				continue
			}
			seen[k] = true
			if gv, wv := got.Header().Values(k), want.Header().Values(k); !slices.Equal(gv, wv) {
				t.Errorf("%s: header %s = %q, want %q", label, k, gv, wv)
			}
		}
	}
}

func assertPlainErrorJSON(t *testing.T, label string, body []byte) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("%s: decode plain error JSON: %v (body=%q)", label, err, string(body))
	}
	if _, hasData := decoded["data"]; hasData {
		t.Errorf("%s: expected plain WriteError JSON without envelope data key, got %q", label, string(body))
	}
	if msg, ok := decoded["error"].(string); !ok || msg == "" {
		t.Errorf("%s: expected plain string error field, got %q", label, string(body))
	}
}

func assertEnvelopeErrorJSON(t *testing.T, label string, body []byte, wantCode string) {
	t.Helper()
	var decoded struct {
		Data  any `json:"data"`
		Error *struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			Capability string `json:"capability"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("%s: decode envelope error JSON: %v (body=%q)", label, err, string(body))
	}
	if decoded.Data != nil || decoded.Error == nil {
		t.Fatalf("%s: expected envelope error object with nil data, got %q", label, string(body))
	}
	if decoded.Error.Code != wantCode || decoded.Error.Capability != "query.playbooks" || decoded.Error.Message == "" {
		t.Errorf("%s: envelope error = %+v, want code=%q capability=query.playbooks", label, decoded.Error, wantCode)
	}
}

func TestQueryPlaybooksListDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := newQueryPlaybooksCoreMux(t)
	directMux := newQueryPlaybooksCoreMux(t)
	relayCore := newLingerServer(t, newQueryPlaybooksCoreMux(t))
	t.Cleanup(relayCore.Close)

	localSrv := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, true, localMux, nil)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)
	offHandler := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, false, nil, nil).Handler(DefaultV0Sunset)

	cases := []struct {
		name     string
		target   string
		wantCode int
		check    func(t *testing.T, accept string, rec *httptest.ResponseRecorder)
	}{
		{
			name:     "default compact",
			target:   queryPlaybooksPath,
			wantCode: http.StatusOK,
			check: func(t *testing.T, accept string, rec *httptest.ResponseRecorder) {
				if accept == "" {
					if !strings.Contains(rec.Body.String(), `"schema_version":"query-playbooks.v1"`) || strings.Contains(rec.Body.String(), `"steps"`) {
						t.Errorf("default compact response unexpected: %q", rec.Body.String())
					}
				} else if !strings.Contains(rec.Body.String(), `"truth"`) {
					t.Errorf("envelope response missing truth: %q", rec.Body.String())
				}
			},
		},
		{
			name:     "explicit compact paging",
			target:   queryPlaybooksPath + "?limit=5&offset=0&view=compact",
			wantCode: http.StatusOK,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				if strings.Contains(rec.Body.String(), `"steps"`) {
					t.Errorf("compact view unexpectedly serialized steps")
				}
			},
		},
		{
			name:     "full view",
			target:   queryPlaybooksPath + "?limit=5&offset=0&view=full",
			wantCode: http.StatusOK,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				if !strings.Contains(rec.Body.String(), `"steps"`) {
					t.Errorf("full view missing steps: %q", rec.Body.String())
				}
			},
		},
		{
			name:     "v1 alias",
			target:   queryPlaybooksV1Path + "?limit=5&offset=0&view=compact",
			wantCode: http.StatusOK,
		},
		{
			name:     "trailing slash 404",
			target:   queryPlaybooksPath + "/",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "v1 trailing slash 404",
			target:   queryPlaybooksV1Path + "/",
			wantCode: http.StatusNotFound,
		},
		{
			name:     "400 limit zero",
			target:   queryPlaybooksPath + "?limit=0",
			wantCode: http.StatusBadRequest,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				// Upstream #255 uses WriteError: plain JSON even with Accept: envelope.
				assertPlainErrorJSON(t, "limit=0", rec.Body.Bytes())
			},
		},
		{
			name:     "400 limit above max",
			target:   queryPlaybooksPath + "?limit=201",
			wantCode: http.StatusBadRequest,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				assertPlainErrorJSON(t, "limit=201", rec.Body.Bytes())
			},
		},
		{
			name:     "400 invalid limit non-int",
			target:   queryPlaybooksPath + "?limit=abc",
			wantCode: http.StatusBadRequest,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				assertPlainErrorJSON(t, "limit=abc", rec.Body.Bytes())
			},
		},
		{
			name:     "400 negative offset",
			target:   queryPlaybooksPath + "?offset=-1",
			wantCode: http.StatusBadRequest,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				assertPlainErrorJSON(t, "offset=-1", rec.Body.Bytes())
			},
		},
		{
			name:     "400 invalid view",
			target:   queryPlaybooksPath + "?view=xml",
			wantCode: http.StatusBadRequest,
			check: func(t *testing.T, _ string, rec *httptest.ResponseRecorder) {
				assertPlainErrorJSON(t, "view=xml", rec.Body.Bytes())
			},
		},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, queryPlaybooksParityReq(http.MethodGet, tc.target, "", accept))
			standalone.ServeHTTP(wantDirect, queryPlaybooksParityReq(http.MethodGet, tc.target, "", accept))
			offHandler.ServeHTTP(wantRelay, queryPlaybooksParityReq(http.MethodGet, tc.target, "", accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d (body=%q)", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if wantRelay.Code != http.StatusServiceUnavailable || !strings.Contains(wantRelay.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("%s off: status = %d %q, want local 503 unconfigured", label, wantRelay.Code, wantRelay.Body.String())
			}
			assertQueryPlaybooksParity(t, label+" vs direct", gotLocal, wantDirect)
			if tc.check != nil {
				tc.check(t, accept, gotLocal)
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 missing Deprecation header", label)
			}
		}
	}
}

func TestQueryPlaybooksResolveDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := newQueryPlaybooksCoreMux(t)
	directMux := newQueryPlaybooksCoreMux(t)
	relayCore := newLingerServer(t, newQueryPlaybooksCoreMux(t))
	t.Cleanup(relayCore.Close)

	localSrv := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, true, localMux, nil)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)
	offHandler := newQueryPlaybooksServer(relayCore.URL, skeletonTestKey, false, nil, nil).Handler(DefaultV0Sunset)

	pb := discoverRealPlaybook(t, localHandler)
	validBody := pb.validResolveBody(t, false)
	unknownFieldBody := pb.validResolveBody(t, true)
	missingInputBody := `{"playbook_id":"` + pb.ID + `","inputs":{}}`

	cases := []struct {
		name         string
		target       string
		body         string
		wantCode     int
		wantEnvError string
	}{
		{"200 valid resolution", queryPlaybooksResolvePath, validBody, http.StatusOK, ""},
		{"400 unknown json fields rejected", queryPlaybooksResolvePath, unknownFieldBody, http.StatusBadRequest, "invalid_argument"},
		{"200 v1 alias", queryPlaybooksResolveV1Path, validBody, http.StatusOK, ""},
		{"400 invalid json", queryPlaybooksResolvePath, `{`, http.StatusBadRequest, "invalid_argument"},
		{"400 blank playbook_id", queryPlaybooksResolvePath, `{"playbook_id":"   "}`, http.StatusBadRequest, "invalid_argument"},
		{"400 missing required input", queryPlaybooksResolvePath, missingInputBody, http.StatusBadRequest, "invalid_argument"},
		{"404 unknown playbook_id", queryPlaybooksResolvePath, `{"playbook_id":"no_such_playbook_xyz"}`, http.StatusNotFound, "not_found"},
		{"404 trailing slash", queryPlaybooksResolvePath + "/", validBody, http.StatusNotFound, ""},
		{"404 v1 trailing slash", queryPlaybooksResolveV1Path + "/", validBody, http.StatusNotFound, ""},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, queryPlaybooksParityReq(http.MethodPost, tc.target, tc.body, accept))
			standalone.ServeHTTP(wantDirect, queryPlaybooksParityReq(http.MethodPost, tc.target, tc.body, accept))
			offHandler.ServeHTTP(wantRelay, queryPlaybooksParityReq(http.MethodPost, tc.target, tc.body, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d (body=%q)", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if wantRelay.Code != http.StatusServiceUnavailable || !strings.Contains(wantRelay.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("%s off: status = %d %q, want local 503 unconfigured", label, wantRelay.Code, wantRelay.Body.String())
			}
			assertQueryPlaybooksParity(t, label+" vs direct", gotLocal, wantDirect)

			if tc.wantCode == http.StatusOK {
				if !strings.Contains(gotLocal.Body.String(), `"schema_version":"query-playbooks.v1"`) || !strings.Contains(gotLocal.Body.String(), pb.ID) {
					t.Errorf("%s: 200 body missing expected playbook payload: %q", label, gotLocal.Body.String())
				}
			}
			if tc.wantEnvError != "" {
				// Upstream #432 uses h.writeError: honors Accept envelope on 400/404, plain JSON otherwise.
				if accept == EnvelopeMIME {
					assertEnvelopeErrorJSON(t, label, gotLocal.Body.Bytes(), tc.wantEnvError)
				} else {
					assertPlainErrorJSON(t, label, gotLocal.Body.Bytes())
				}
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 missing Deprecation header", label)
			}
		}
	}
}
