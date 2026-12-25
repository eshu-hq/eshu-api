// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-sdk/wirecontract/httpwire"
)

// contractRequest builds a GET request carrying the given query and Accept
// header.
func contractRequest(t *testing.T, query, accept string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/x?"+query, nil)
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	return r
}

// TestWriteContractError proves envelope negotiation for capability
// errors with the plain JSON fallback.
func TestWriteContractError(t *testing.T) {
	t.Parallel()

	envelope := httptest.NewRecorder()
	WriteContractError(envelope, contractRequest(t, "", EnvelopeMIMEType),
		http.StatusNotImplemented, "needs production", "unsupported_capability",
		"platform_impact.context_overview", ProfileLocalLightweight, ProfileProduction)
	if envelope.Code != http.StatusNotImplemented {
		t.Fatalf("envelope status = %d, want 501", envelope.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(envelope.Body.Bytes(), &body); err != nil {
		t.Fatalf("envelope body is not JSON: %v", err)
	}
	errEnv, _ := body["error"].(map[string]any)
	if errEnv["code"] != "unsupported_capability" || errEnv["capability"] != "platform_impact.context_overview" {
		t.Fatalf("envelope error = %#v, want the capability contract", errEnv)
	}
	plain := httptest.NewRecorder()
	WriteContractError(plain, contractRequest(t, "", ""), http.StatusNotImplemented,
		"needs production", "unsupported_capability", "c", ProfileLocalLightweight, ProfileProduction)
	var plainBody map[string]any
	if err := json.Unmarshal(plain.Body.Bytes(), &plainBody); err != nil {
		t.Fatalf("plain body is not JSON: %v", err)
	}
	if plainBody["detail"] != "needs production" {
		t.Fatalf("plain body = %#v, want the message as detail", plainBody)
	}
}

// TestReadJSON proves valid bodies decode while nil and malformed bodies
// fail closed.
func TestReadJSON(t *testing.T) {
	t.Parallel()

	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"limit":5}`))
	var value struct {
		Limit int `json:"limit"`
	}
	if err := ReadJSON(r, &value); err != nil || value.Limit != 5 {
		t.Fatalf("ReadJSON = (%#v, %v), want limit 5", value, err)
	}
	bad := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{oops`))
	if err := ReadJSON(bad, &value); err == nil {
		t.Fatal("malformed JSON decoded without error, want a failure")
	}
	empty, _ := http.NewRequest(http.MethodPost, "/x", nil)
	if err := ReadJSON(empty, &value); err == nil {
		t.Fatal("nil body decoded without error, want a failure")
	}
}

// TestReadJSONRejectsUnknownFieldAndTrailingData proves strict decoding:
// an undeclared field and a second JSON value both fail closed with the
// offending input named, mirroring the reindex precedent (#11766).
func TestReadJSONRejectsUnknownFieldAndTrailingData(t *testing.T) {
	t.Parallel()

	typo := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"limit":5,"limt":5}`))
	var value struct {
		Limit int `json:"limit"`
	}
	if err := ReadJSON(typo, &value); err == nil {
		t.Fatal("unknown field decoded without error, want a failure")
	} else if !strings.Contains(err.Error(), "limt") {
		t.Fatalf("unknown-field error = %q, want it to name limt", err.Error())
	}

	trailing := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"limit":5} {}`))
	if err := ReadJSON(trailing, &value); err == nil {
		t.Fatal("trailing data decoded without error, want a failure")
	}
}

// TestQueryParamHelpers proves trimming with the int default fallback.
func TestQueryParamHelpers(t *testing.T) {
	t.Parallel()

	r := contractRequest(t, "q=%20hi%20&n=7&bad=x", "")
	if got := QueryParam(r, "q"); got != "hi" {
		t.Fatalf("QueryParam = %q, want hi", got)
	}
	if got := QueryParam(r, "missing"); got != "" {
		t.Fatalf("missing QueryParam = %q, want empty", got)
	}
	if got := QueryParamInt(r, "n", 3); got != 7 {
		t.Fatalf("QueryParamInt = %d, want 7", got)
	}
	if got := QueryParamInt(r, "bad", 3); got != 3 {
		t.Fatalf("non-numeric QueryParamInt = %d, want the default", got)
	}
	if got := QueryParamInt(r, "missing", 3); got != 3 {
		t.Fatalf("missing QueryParamInt = %d, want the default", got)
	}
}

// TestParseBoundedLimitAndOffset proves defaults pass while out-of-range
// and malformed values fail with 400.
func TestParseBoundedLimitAndOffset(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	limit, ok := ParseBoundedLimit(w, contractRequest(t, "", ""), 10, 50)
	if !ok || limit != 10 {
		t.Fatalf("default limit = (%d, %v), want (10, true)", limit, ok)
	}
	w = httptest.NewRecorder()
	limit, ok = ParseBoundedLimit(w, contractRequest(t, "limit=5", ""), 10, 50)
	if !ok || limit != 5 {
		t.Fatalf("explicit limit = (%d, %v), want (5, true)", limit, ok)
	}
	for _, query := range []string{"limit=0", "limit=51", "limit=many"} {
		w := httptest.NewRecorder()
		if _, ok := ParseBoundedLimit(w, contractRequest(t, query, ""), 10, 50); ok {
			t.Fatalf("limit %q parsed ok, want a 400 rejection", query)
		} else if w.Code != http.StatusBadRequest {
			t.Fatalf("limit %q status = %d, want 400", query, w.Code)
		}
	}
	w = httptest.NewRecorder()
	offset, ok := ParseOffset(w, contractRequest(t, "offset=4", ""))
	if !ok || offset != 4 {
		t.Fatalf("offset = (%d, %v), want (4, true)", offset, ok)
	}
	w = httptest.NewRecorder()
	if _, ok := ParseOffset(w, contractRequest(t, "offset=-1", "")); ok {
		t.Fatal("negative offset parsed ok, want a 400 rejection")
	}
	if got := NextOffset(0, 10, false); got != nil {
		t.Fatalf("untruncated NextOffset = %#v, want nil", got)
	}
	if got := NextOffset(20, 10, true); got != 30 {
		t.Fatalf("truncated NextOffset = %#v, want 30", got)
	}
}

// TestParseCatalogView proves compact/full selection with rejection of
// unknown views.
func TestParseCatalogView(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	full, ok := ParseCatalogView(w, contractRequest(t, "view=full", ""))
	if !ok || !full {
		t.Fatalf("full view = (%v, %v), want (true, true)", full, ok)
	}
	w = httptest.NewRecorder()
	full, ok = ParseCatalogView(w, contractRequest(t, "", ""))
	if !ok || full {
		t.Fatalf("blank view = (%v, %v), want (false, true)", full, ok)
	}
	w = httptest.NewRecorder()
	if _, ok := ParseCatalogView(w, contractRequest(t, "view=wide", "")); ok {
		t.Fatal("unknown view parsed ok, want a 400 rejection")
	} else if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown view status = %d, want 400", w.Code)
	}
}

// TestParseGraphBackendAndProfile proves backend and profile validation
// with documented defaults.
func TestParseGraphBackendAndProfile(t *testing.T) {
	t.Parallel()

	if backend, err := ParseGraphBackend(""); err != nil || backend != GraphBackendNornicDB {
		t.Fatalf("blank backend = (%q, %v), want the nornicdb default", backend, err)
	}
	if backend, err := ParseGraphBackend("neo4j"); err != nil || backend != GraphBackendNeo4j {
		t.Fatalf("neo4j backend = (%q, %v), want neo4j", backend, err)
	}
	if _, err := ParseGraphBackend("titan"); err == nil {
		t.Fatal("unknown backend parsed ok, want an error")
	}
	if got := NormalizeQueryProfile("production"); got != ProfileProduction {
		t.Fatalf("NormalizeQueryProfile = %q, want production", got)
	}
	if got := NormalizeQueryProfile("nope"); got != "" {
		t.Fatalf("unknown NormalizeQueryProfile = %q, want empty", got)
	}
	if profile, err := ParseQueryProfile(""); err != nil || profile != "" {
		t.Fatalf("blank profile = (%q, %v), want empty without error", profile, err)
	}
	if _, err := ParseQueryProfile("nope"); err == nil {
		t.Fatal("unknown profile parsed ok, want an error")
	}
}

// TestCapabilityMatrixExtras proves the compatibility matrix, the
// hardcoded-secret ceilings, and the context-overview gate.
func TestCapabilityMatrixExtras(t *testing.T) {
	isolateCapabilityRegistry(t)

	if matrix := CompatibilityCapabilityMatrix(); matrix == nil {
		t.Fatal("CompatibilityCapabilityMatrix is nil, want the live map")
	}
	support := HardcodedSecretSupport()
	for _, ceiling := range []*TruthLevel{
		support.LocalLightweightMax, support.LocalAuthoritativeMax,
		support.LocalFullStackMax, support.ProductionMax,
	} {
		if ceiling == nil || *ceiling != TruthLevelDerived {
			t.Fatalf("hardcoded-secret ceiling = %v, want derived", ceiling)
		}
	}
	pointers := map[*TruthLevel]bool{
		support.LocalLightweightMax: true, support.LocalAuthoritativeMax: true,
		support.LocalFullStackMax: true, support.ProductionMax: true,
	}
	if len(pointers) != 4 {
		t.Fatal("hardcoded-secret ceilings alias one variable, want four distinct pointers")
	}
	recorder := httptest.NewRecorder()
	if RequireContextOverview(recorder, contractRequest(t, "", ""), ProfileProduction, "needs production") {
		t.Fatal("unregistered capability reported servable, want false")
	}
	if recorder.Code != http.StatusNotImplemented {
		t.Fatalf("gate status = %d, want 501", recorder.Code)
	}
	ceiling := TruthLevelDerived
	RegisterCapabilities(CapabilityRegistration{
		Capability: "platform_impact.context_overview",
		Support: CapabilitySupport{
			LocalLightweightMax:   &ceiling,
			LocalAuthoritativeMax: &ceiling,
			LocalFullStackMax:     &ceiling,
			ProductionMax:         &ceiling,
			RequiredProfile:       ProfileProduction,
		},
	})
	recorder = httptest.NewRecorder()
	if !RequireContextOverview(recorder, contractRequest(t, "", ""), ProfileProduction, "needs production") {
		t.Fatal("registered capability reported unservable, want true")
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("servable gate wrote body %q, want silence", recorder.Body.String())
	}
}

// TestRequestChallengeAttachment proves nil policies skip context work
// while real policies attach retrievably.
func TestRequestChallengeAttachment(t *testing.T) {
	t.Parallel()

	r := contractRequest(t, "", "")
	if got := RequestWithOAuthChallenge(r, nil); got != r {
		t.Fatal("nil policy wrapped the request, want it unchanged")
	}
	policy := &fakeOAuthChallengePolicy{ok: true}
	wrapped := RequestWithOAuthChallenge(r, policy)
	if wrapped == r {
		t.Fatal("policy left the request unwrapped, want a derived context")
	}
	if got := OAuthWWWAuthenticateChallengeForRequest(wrapped.Context()); got != "Bearer" {
		t.Fatalf("attached empty-policy challenge = %q, want bare Bearer", got)
	}
	full := &fakeOAuthChallengePolicy{
		metadataURL: "https://eshu.example.test/.well-known/oauth-protected-resource",
		scope:       "openid",
		ok:          true,
	}
	withFull := RequestWithOAuthChallenge(r, full)
	gotChallenge := OAuthWWWAuthenticateChallengeForRequest(withFull.Context())
	if !strings.HasPrefix(gotChallenge, "Bearer ") ||
		!strings.Contains(gotChallenge, `"https://eshu.example.test/.well-known/oauth-protected-resource"`) ||
		!strings.Contains(gotChallenge, `scope="openid"`) {
		t.Fatalf("attached challenge = %q, want bearer challenge with metadata URL and scope", gotChallenge)
	}
	if got := OAuthWWWAuthenticateChallengeForRequest(context.Background()); got != "Bearer" {
		t.Fatalf("context-less challenge = %q, want bare Bearer", got)
	}
}

// TestDocumentationCorrelationID proves header passthrough with a random
// hex fallback.
func TestDocumentationCorrelationID(t *testing.T) {
	t.Parallel()

	r := contractRequest(t, "", "")
	r.Header.Set("X-Correlation-ID", "corr-1")
	if got := DocumentationCorrelationID(r); got != "corr-1" {
		t.Fatalf("correlation id = %q, want the header value", got)
	}
	r2 := contractRequest(t, "", "")
	r2.Header.Set("X-Request-ID", "req-9")
	if got := DocumentationCorrelationID(r2); got != "req-9" {
		t.Fatalf("correlation id = %q, want the request-id fallback", got)
	}
	generated := DocumentationCorrelationID(contractRequest(t, "", ""))
	if len(generated) != 32 {
		t.Fatalf("generated correlation id = %q, want 32 hex chars", generated)
	}
	if _, err := hex.DecodeString(generated); err != nil {
		t.Fatalf("generated correlation id is not hex: %v", err)
	}
}

// TestHTTPWireParity pins querycontract's wire helpers to httpwire.
func TestHTTPWireParity(t *testing.T) {
	t.Parallel()

	if EnvelopeMIMEType != httpwire.EnvelopeMIME {
		t.Fatalf("EnvelopeMIMEType = %q, want %q", EnvelopeMIMEType, httpwire.EnvelopeMIME)
	}

	payload := map[string]any{"expr": "a < b && c > d"}
	gotRec := httptest.NewRecorder()
	wantRec := httptest.NewRecorder()
	WriteJSON(gotRec, http.StatusOK, payload)
	httpwire.WriteJSON(wantRec, http.StatusOK, payload)
	if gotRec.Code != wantRec.Code ||
		gotRec.Header().Get("Content-Type") != wantRec.Header().Get("Content-Type") ||
		gotRec.Body.String() != wantRec.Body.String() {
		t.Fatalf("WriteJSON = (%d, %q, %q), want (%d, %q, %q)",
			gotRec.Code, gotRec.Header().Get("Content-Type"), gotRec.Body.String(),
			wantRec.Code, wantRec.Header().Get("Content-Type"), wantRec.Body.String())
	}

	req := contractRequest(t, "", httpwire.EnvelopeMIME)
	if AcceptsEnvelope(req) != httpwire.AcceptsEnvelope(req) || AcceptsEnvelope(nil) != httpwire.AcceptsEnvelope(nil) {
		t.Fatal("AcceptsEnvelope diverged from httpwire.AcceptsEnvelope")
	}
	req.Header.Set("X-Correlation-ID", "  qc-corr  ")
	if got, want := DocumentationCorrelationID(req), httpwire.CorrelationID(req); got != want {
		t.Fatalf("DocumentationCorrelationID = %q, want %q", got, want)
	}
}
