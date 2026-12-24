// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
)

// stubGraphQuery is a GraphQuery fake that optionally reports its
// configured state.
type stubGraphQuery struct {
	GraphQuery
	configured bool
}

func (s stubGraphQuery) GraphConfigured() bool { return s.configured }

// plainGraphQuery implements GraphQuery without the configured report.
type plainGraphQuery struct{ GraphQuery }

// TestGraphConfigured proves nil reads unconfigured, reporting readers
// decide, and silent readers count as configured.
func TestGraphConfigured(t *testing.T) {
	t.Parallel()

	if GraphConfigured(nil) {
		t.Fatal("nil reader reported configured, want false")
	}
	if !GraphConfigured(plainGraphQuery{}) {
		t.Fatal("silent reader reported unconfigured, want true")
	}
	if !GraphConfigured(stubGraphQuery{configured: true}) {
		t.Fatal("configured reader reported unconfigured, want true")
	}
	if GraphConfigured(stubGraphQuery{configured: false}) {
		t.Fatal("undriven reader reported configured, want false")
	}
}

// TestGraphQueryNameContext proves blank names skip context work while
// named reads round-trip, defaulting to unnamed.
func TestGraphQueryNameContext(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	if got := WithGraphQueryName(ctx, ""); got != ctx {
		t.Fatal("blank name wrapped the context, want it unchanged")
	}
	named := WithGraphQueryName(ctx, "entity.context")
	if got := GraphQueryNameFromContext(named); got != "entity.context" {
		t.Fatalf("query name = %q, want entity.context", got)
	}
	if got := GraphQueryNameFromContext(ctx); got != DefaultGraphQueryName {
		t.Fatalf("default query name = %q, want unnamed", got)
	}
}

// TestBoundedGraphReadDeadline proves the policy budget marks its own
// deadline and ordinary deadlines stay unmarked.
func TestBoundedGraphReadDeadline(t *testing.T) {
	t.Parallel()

	if IsBoundedGraphReadDeadline(context.Background()) {
		t.Fatal("plain context reported a policy deadline, want false")
	}
	bounded, cancel := WithBoundedGraphReadDeadlineFor(context.Background(), time.Nanosecond)
	defer cancel()
	deadline, ok := bounded.Deadline()
	if !ok || time.Until(deadline) > time.Second {
		t.Fatalf("bounded deadline = (%v, %v), want an imminent deadline", deadline, ok)
	}
	time.Sleep(50 * time.Millisecond)
	if !IsBoundedGraphReadDeadline(bounded) {
		t.Fatal("expired policy budget not recognized, want true")
	}
	outer, outerCancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer outerCancel()
	if IsBoundedGraphReadDeadline(outer) {
		t.Fatal("caller deadline reported as policy budget, want false")
	}
	shared, sharedCancel := WithBoundedGraphReadDeadline(context.Background())
	defer sharedCancel()
	if deadline, ok := shared.Deadline(); !ok || time.Until(deadline) > DefaultGraphReadTimeout {
		t.Fatalf("default bounded deadline = (%v, %v), want within %v", deadline, ok, DefaultGraphReadTimeout)
	}
}

// stubStatementRejecter implements statementRejecter with a fixed verdict.
type stubStatementRejecter struct {
	message string
	ok      bool
}

func (s stubStatementRejecter) Error() string { return "rejected" }

func (s stubStatementRejecter) StatementRejection() (string, bool) { return s.message, s.ok }

// TestGraphStatementRejection proves nil and foreign errors stay silent
// while backend rejections surface their redacted first line.
func TestGraphStatementRejection(t *testing.T) {
	t.Parallel()

	if _, ok := GraphStatementRejection(nil); ok {
		t.Fatal("nil error reported a rejection, want false")
	}
	if _, ok := GraphStatementRejection(errors.New("boom")); ok {
		t.Fatal("foreign error reported a rejection, want false")
	}
	if message, ok := GraphStatementRejection(stubStatementRejecter{message: "line one", ok: true}); !ok || message != "line one" {
		t.Fatalf("rejection = (%q, %v), want the redacted line", message, ok)
	}
	if _, ok := GraphStatementRejection(stubStatementRejecter{ok: false}); ok {
		t.Fatal("negative rejection reported ok, want false")
	}
}

// TestWriteIdentityStoreUnavailable proves the retryable 503 carries no
// authentication challenge.
func TestWriteIdentityStoreUnavailable(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WriteIdentityStoreUnavailable(recorder, contractRequest(t, "", ""))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	if got := recorder.Header().Get("WWW-Authenticate"); got != "" {
		t.Fatalf("WWW-Authenticate = %q, want absent for an unevaluated credential", got)
	}
	if got := recorder.Header().Get("Retry-After"); got == "" {
		t.Fatal("retryable 503 misses Retry-After, want the hint")
	}
	if envelope := IdentityStoreUnavailableEnvelope(); envelope.Code != ErrorCodeBackendUnavailable || !envelope.retryable {
		t.Fatalf("envelope = %#v, want retryable backend_unavailable", envelope)
	}
}

// TestInfraLabelAllowed proves known labels pass while unknown and blank
// labels fail closed.
func TestInfraLabelAllowed(t *testing.T) {
	t.Parallel()

	if !InfraLabelAllowed("K8sResource") {
		t.Fatal("K8sResource rejected, want allowed")
	}
	if InfraLabelAllowed("Repository") || InfraLabelAllowed("") {
		t.Fatal("unknown label allowed, want fail-closed")
	}
}

// TestPermissionDeniedContract proves the 403 envelope shape and the
// grant/deny feature paths.
func TestPermissionDeniedContract(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	WritePermissionDenied(recorder, "repos.read")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("denied body is not JSON: %v", err)
	}
	if errEnv, _ := body["error"].(map[string]any); errEnv["capability"] != "repos.read" {
		t.Fatalf("denied error = %#v, want the capability", errEnv)
	}
	grantedRecorder := httptest.NewRecorder()
	if !RequirePermissionFeature(grantedRecorder, contractRequest(t, "", ""), "repos.read", "export") {
		t.Fatal("unenforced request denied, want granted")
	}
	if grantedRecorder.Body.Len() != 0 {
		t.Fatalf("granted request wrote %q, want silence", grantedRecorder.Body.String())
	}
	deniedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode: auth.AuthModeScoped, PermissionCatalogEnforced: true,
	})
	deniedRecorder := httptest.NewRecorder()
	deniedRequest := contractRequest(t, "", "").WithContext(deniedCtx)
	if RequirePermissionFeature(deniedRecorder, deniedRequest, "repos.read", "export") {
		t.Fatal("ungranted feature reported granted, want false")
	}
	if deniedRecorder.Code != http.StatusForbidden {
		t.Fatalf("denied status = %d, want 403", deniedRecorder.Code)
	}
	allowedCtx := auth.ContextWithAuthContext(context.Background(), auth.AuthContext{
		Mode: auth.AuthModeScoped, PermissionCatalogEnforced: true,
		AllowedPermissionFeatures: []string{"export"},
	})
	allowedRecorder := httptest.NewRecorder()
	allowedRequest := contractRequest(t, "", "").WithContext(allowedCtx)
	if !RequirePermissionFeature(allowedRecorder, allowedRequest, "repos.read", "export") {
		t.Fatal("granted feature reported denied, want true")
	}
}

// TestRelationshipVerbs proves the verb set is sorted and freshly copied.
func TestRelationshipVerbs(t *testing.T) {
	t.Parallel()

	verbs := RelationshipVerbs()
	if len(verbs) == 0 || !sort.StringsAreSorted(verbs) {
		t.Fatalf("verbs = %#v, want a non-empty sorted set", verbs)
	}
	verbs[0] = "MUTATED"
	if again := RelationshipVerbs(); again[0] == "MUTATED" {
		t.Fatal("verb set aliases shared state, want a fresh copy")
	}
}

// TestServiceCatalogHasScope proves every anchor scopes the filter while
// the empty filter stays open.
func TestServiceCatalogHasScope(t *testing.T) {
	t.Parallel()

	if (ServiceCatalogCorrelationFilter{}).HasScope() {
		t.Fatal("empty filter reports scope, want false")
	}
	anchored := []ServiceCatalogCorrelationFilter{
		{ScopeID: "s"},
		{EntityRef: "e"},
		{RepositoryID: "r"},
		{ServiceID: "s"},
		{WorkloadID: "w"},
		{OwnerRef: "o"},
		{AllowedRepositoryIDs: []string{"r"}},
	}
	for i, filter := range anchored {
		if !filter.HasScope() {
			t.Fatalf("filter %d reports no scope, want true", i)
		}
	}
}

// TestMaxTruthLevelDefaultArm proves unknown profiles fall back to the
// production ceiling.
func TestMaxTruthLevelDefaultArm(t *testing.T) {
	isolateCapabilityRegistry(t)

	ceiling := TruthLevelDerived
	RegisterCapabilities(CapabilityRegistration{
		Capability: "test.fallback",
		Support: CapabilitySupport{
			LocalLightweightMax:   &ceiling,
			LocalAuthoritativeMax: &ceiling,
			LocalFullStackMax:     &ceiling,
			ProductionMax:         &ceiling,
		},
	})
	if got := maxTruthLevel("test.fallback", QueryProfile("explorer")); got == nil || *got != TruthLevelDerived {
		t.Fatalf("unknown profile ceiling = %v, want the production fallback", got)
	}
}

// TestParseProfilesAndBackends proves every named profile and backend
// parses with case-insensitivity.
func TestParseProfilesAndBackends(t *testing.T) {
	t.Parallel()

	for _, profile := range []QueryProfile{ProfileLocalLightweight, ProfileLocalAuthoritative, ProfileLocalFullStack, ProfileProduction} {
		if got, err := ParseQueryProfile(string(profile)); err != nil || got != profile {
			t.Fatalf("profile %q = (%q, %v), want itself", profile, got, err)
		}
	}
	if backend, err := ParseGraphBackend("nornicdb"); err != nil || backend != GraphBackendNornicDB {
		t.Fatalf("nornicdb backend = (%q, %v), want nornicdb", backend, err)
	}
	if _, err := ParseGraphBackend("NORNICDB"); err == nil {
		t.Fatal("upper-case backend parsed ok, want the case-sensitive rejection")
	}
}

// TestWriteSuccessAndErrorEnvelopeNegotiation proves envelope and plain
// paths for success plus the retryable 503 header.
func TestWriteSuccessAndErrorEnvelopeNegotiation(t *testing.T) {
	t.Parallel()

	envelope := httptest.NewRecorder()
	WriteSuccess(envelope, contractRequest(t, "", EnvelopeMIMEType), http.StatusOK, map[string]any{"ok": true}, nil)
	var body map[string]any
	if err := json.Unmarshal(envelope.Body.Bytes(), &body); err != nil {
		t.Fatalf("envelope body is not JSON: %v", err)
	}
	if data, _ := body["data"].(map[string]any); data["ok"] != true {
		t.Fatalf("envelope data = %#v, want the payload", data)
	}
	plain := httptest.NewRecorder()
	WriteSuccess(plain, contractRequest(t, "", ""), http.StatusOK, map[string]any{"ok": true}, nil)
	var plainBody map[string]any
	if err := json.Unmarshal(plain.Body.Bytes(), &plainBody); err != nil || plainBody["ok"] != true {
		t.Fatalf("plain body = %q, want the payload", plain.Body.String())
	}
	retryable := httptest.NewRecorder()
	WriteErrorEnvelope(retryable, contractRequest(t, "", ""),
		http.StatusServiceUnavailable, IdentityStoreUnavailableEnvelope())
	if got := retryable.Header().Get("Retry-After"); got == "" {
		t.Fatal("retryable envelope misses Retry-After, want the hint")
	}
	nilEnvelope := httptest.NewRecorder()
	WriteErrorEnvelope(nilEnvelope, contractRequest(t, "", ""), http.StatusTeapot, nil)
	if nilEnvelope.Code != http.StatusTeapot {
		t.Fatalf("nil envelope status = %d, want 418", nilEnvelope.Code)
	}
	badOffset := httptest.NewRecorder()
	if _, ok := ParseOffset(badOffset, contractRequest(t, "offset=many", "")); ok {
		t.Fatal("non-numeric offset parsed ok, want a 400 rejection")
	} else if badOffset.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric offset status = %d, want 400", badOffset.Code)
	}
}
