// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestV0922Goal5Routes_FlagOffTerminates pins flag OFF: all four Goal 5
// routes and their trailing-slash twins answer the terminated local 503
// (reason=unconfigured) without touching any library, and an
// unauthenticated caller takes the gate 401.
func TestV0922Goal5Routes_FlagOffTerminates(t *testing.T) {
	t.Parallel()

	var hits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	})
	h := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{}).
		WithFindingsLibrary(lib).
		WithFindingsDBReady(true).
		WithWorkItemEvidenceCompute(false).
		WithWorkItemEvidenceHandler(lib).
		WithWorkItemEvidenceDBReady(true).
		Handler(DefaultV0Sunset)

	targets := []string{
		vaultInventoryPath,
		documentationSearchPath,
		workItemsListPath,
		workItemsListPath + "/PROJ-123",
	}
	for _, target := range targets {
		for _, suffix := range []string{"", "/"} {
			rec := v0912DoReq(h, http.MethodGet, target+suffix, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag-off GET %s%s = %d %s, want 503", target, suffix, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("flag-off GET %s%s body = %s, want reason=unconfigured", target, suffix, rec.Body.String())
			}
		}
		v1 := strings.Replace(target, "/api/v0/", "/api/v1/", 1)
		if rec := v0912DoReq(h, http.MethodGet, v1, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("flag-off GET %s = %d, want 503", v1, rec.Code)
		}
		if rec := v0912DoReq(h, http.MethodGet, target, "", "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unauth GET %s = %d, want 401", target, rec.Code)
		}
	}
	if hits != 0 {
		t.Fatalf("flag-off reached a library %d times, want 0", hits)
	}
}

// TestV0922Goal5Routes_FlagOnUnreadyLocal503 pins flag ON with the
// reader pool unready (or no library): each route answers its lane's
// local 503 without Retry-After and never reaches the library.
func TestV0922Goal5Routes_FlagOnUnreadyLocal503(t *testing.T) {
	t.Parallel()

	var hits int
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	})
	servers := map[string]http.Handler{
		"unready": NewServer(skeletonTestKey).
			WithFindingsFlags(FindingsFlags{SecretsIAM: true, Documentation: true}).
			WithFindingsLibrary(lib).WithFindingsDBReady(false).
			WithWorkItemEvidenceCompute(true).WithWorkItemEvidenceHandler(lib).WithWorkItemEvidenceDBReady(false).
			Handler(DefaultV0Sunset),
		"no library": NewServer(skeletonTestKey).
			WithFindingsFlags(FindingsFlags{SecretsIAM: true, Documentation: true}).
			WithFindingsDBReady(true).
			WithWorkItemEvidenceCompute(true).WithWorkItemEvidenceDBReady(true).
			Handler(DefaultV0Sunset),
	}
	targets := []string{
		vaultInventoryPath,
		documentationSearchPath,
		workItemsListPath,
		workItemsListPath + "/PROJ-123",
	}
	for name, h := range servers {
		for _, target := range targets {
			rec := v0912DoReq(h, http.MethodGet, target, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d %s, want local 503", name, target, rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "" {
				t.Fatalf("%s GET %s Retry-After = %q, want none (configuration state)", name, target, got)
			}
			if !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("%s GET %s body = %s, want reason=unconfigured", name, target, rec.Body.String())
			}
		}
	}
	if hits != 0 {
		t.Fatalf("unready lanes reached a library %d times, want 0", hits)
	}
}

// TestV0922Goal5Routes_CoreserveParity pins flag ON with a ready
// library: all four Goal 5 routes serve locally through
// coreserve.NewCoreServeMux and answer byte-for-byte what the library
// answers directly.
func TestV0922Goal5Routes_CoreserveParity(t *testing.T) {
	t.Parallel()

	db := &goal5FakeDB{}
	coreMux, _ := newGoal5CoreMux(t, db, nil)
	handler := NewServer(skeletonTestKey).
		WithTelemetry(NewTelemetry(nil)).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true, Documentation: true}).
		WithFindingsLibrary(coreMux).WithFindingsDBReady(true).
		WithWorkItemEvidenceCompute(true).WithWorkItemEvidenceHandler(coreMux).WithWorkItemEvidenceDBReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubs   []string
	}{
		{name: "vault inventory", target: vaultInventoryPath + "?entity_kind=auth_role&role_name=payments-role", wantStatus: http.StatusOK, wantSubs: []string{`"payments-role"`, `"prod-cluster"`, `"count":1`}},
		{name: "vault inventory envelope v1", target: strings.Replace(vaultInventoryPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"payments-role"`, `"truth"`}},
		{name: "vault inventory bad entity_kind", target: vaultInventoryPath + "?entity_kind=bogus", wantStatus: http.StatusBadRequest},
		{name: "vault inventory bad limit", target: vaultInventoryPath + "?limit=0", wantStatus: http.StatusBadRequest},
		{name: "documentation search", target: documentationSearchPath + "?q=checkout&source_system=confluence&space_key=OPS&document_class=runbook", wantStatus: http.StatusOK, wantSubs: []string{`"Payments Runbook"`, `"count":1`}},
		{name: "documentation search envelope v1", target: strings.Replace(documentationSearchPath, "/api/v0/", "/api/v1/", 1) + "?q=checkout", accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"Payments Runbook"`, `"truth"`}},
		{name: "documentation search missing filter", target: documentationSearchPath, wantStatus: http.StatusBadRequest},
		{name: "work items list", target: workItemsListPath + "?project_key=PROJ&component=api", wantStatus: http.StatusOK, wantSubs: []string{`"PROJ-123"`, `"Fix checkout timeout"`, `"count":1`}},
		{name: "work items list envelope v1", target: strings.Replace(workItemsListPath, "/api/v0/", "/api/v1/", 1), accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"PROJ-123"`, `"truth"`}},
		{name: "work items list bad limit", target: workItemsListPath + "?limit=0", wantStatus: http.StatusBadRequest},
		{name: "work items list trailing slash", target: workItemsListPath + "/", wantStatus: http.StatusNotFound},
		{name: "work item detail", target: workItemsListPath + "/PROJ-123", wantStatus: http.StatusOK, wantSubs: []string{`"PROJ-123"`, `"Fix checkout timeout"`}},
		{name: "work item detail envelope v1", target: strings.Replace(workItemsListPath, "/api/v0/", "/api/v1/", 1) + "/PROJ-123", accept: EnvelopeMIME, wantStatus: http.StatusOK, wantSubs: []string{`"PROJ-123"`, `"truth"`}},
		{name: "work item detail missing", target: workItemsListPath + "/MISSING-999", wantStatus: http.StatusNotFound},
		{name: "work item detail trailing slash", target: workItemsListPath + "/PROJ-123/", wantStatus: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := v0919DoReq(handler, http.MethodGet, tc.target, "", skeletonTestKey, "", tc.accept)
			direct := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := v0919DoReq(coreMux, http.MethodGet, direct, "", skeletonTestKey, "", tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("GET %s = %d %s, want %d", tc.target, got.Code, got.Body.String(), tc.wantStatus)
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("GET %s ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", tc.target, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(got.Body.String(), sub) {
					t.Fatalf("GET %s missing %q in %s", tc.target, sub, got.Body.String())
				}
			}
		})
	}

	// Subpath beyond /api/v0/work-items/{work_item_key}/ answers 404 locally
	// without touching the library or database.
	before := db.queries.Load()
	extra := v0919DoReq(handler, http.MethodGet, workItemsListPath+"/PROJ-123/extra", "", skeletonTestKey, "", "")
	if extra.Code != http.StatusNotFound || db.queries.Load() != before {
		t.Fatalf("GET /work-items/PROJ-123/extra = %d (queries %d->%d), want 404/0", extra.Code, before, db.queries.Load())
	}
}

// TestV0922Goal5Routes_VaultInventoryNonSecretContract pins the non-secret
// structural invariant end to end: vault/inventory never returns raw secret,
// token, lease, credential, or raw ServiceAccount fields, and its SQL never
// references bound_service_accounts, fencing_token, or updated_at.
func TestV0922Goal5Routes_VaultInventoryNonSecretContract(t *testing.T) {
	t.Parallel()

	db := &goal5FakeDB{}
	coreMux, _ := newGoal5CoreMux(t, db, nil)
	handler := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).
		WithFindingsLibrary(coreMux).WithFindingsDBReady(true).
		Handler(DefaultV0Sunset)

	rec := v0912DoReq(handler, http.MethodGet, vaultInventoryPath, "", skeletonTestKey, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET vault inventory = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode vault inventory body: %v", err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d, want 1: %s", len(body.Items), rec.Body.String())
	}
	for key := range body.Items[0] {
		for _, bad := range goal5ForbiddenVaultColumns {
			if strings.Contains(strings.ToLower(key), bad) {
				t.Fatalf("vault inventory field %q matches forbidden %q", key, bad)
			}
		}
	}
	stmts := db.queriesWith("FROM vault_inventory_current")
	if len(stmts) != 1 {
		t.Fatalf("vault inventory statements = %d, want 1", len(stmts))
	}
	for _, bad := range goal5ForbiddenVaultColumns {
		if strings.Contains(strings.ToLower(stmts[0]), bad) {
			t.Fatalf("vault inventory SQL references forbidden %q:\n%s", bad, stmts[0])
		}
	}
}

// TestV0922Goal5Routes_ScopedTokenIsolation pins scoped-token isolation
// through unified auth across all four Goal 5 routes: empty grants fail
// closed with zero database reads, isolated grants never observe primary
// rows (with byte-identical 404 on work-item detail), and primary grants
// see primary rows with ungranted sibling links stripped.
func TestV0922Goal5Routes_ScopedTokenIsolation(t *testing.T) {
	t.Parallel()

	db := &goal5FakeDB{}
	scoped := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		"tok-empty": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-empty",
		},
		"tok-isolated": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-iso",
			AllowedRepositoryIDs: []string{goal5IsolatedRepoID},
			AllowedScopeIDs:      []string{goal5IsolatedScopeID},
		},
		"tok-primary": {
			Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1",
			SubjectClass: "service_principal", SubjectIDHash: "sub-primary",
			AllowedRepositoryIDs: []string{goal5PrimaryRepoID},
			AllowedScopeIDs:      []string{goal5PrimaryScopeID},
		},
	}}
	coreMux, authDeps := newGoal5CoreMux(t, db, scoped)
	handler := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).
		WithUnifiedAuthDeps(authDeps).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true, Documentation: true}).
		WithFindingsLibrary(coreMux).WithFindingsDBReady(true).
		WithWorkItemEvidenceCompute(true).WithWorkItemEvidenceHandler(coreMux).WithWorkItemEvidenceDBReady(true).
		Handler(DefaultV0Sunset)

	before := db.queries.Load()
	if rec := v0912DoReq(handler, http.MethodGet, vaultInventoryPath+"?scope_id="+goal5PrimaryScopeID, "", "tok-empty", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("empty-grant vault inventory = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := v0919DoReq(handler, http.MethodGet, documentationSearchPath+"?q=checkout", "", "tok-empty", "", EnvelopeMIME); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"count":0`) {
		t.Fatalf("empty-grant doc search = %d %s, want 200 count:0", rec.Code, rec.Body.String())
	}
	if rec := v0919DoReq(handler, http.MethodGet, workItemsListPath, "", "tok-empty", "", EnvelopeMIME); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"count":0`) {
		t.Fatalf("empty-grant work-items = %d %s, want 200 count:0", rec.Code, rec.Body.String())
	}
	emptyDetail := v0912DoReq(handler, http.MethodGet, workItemsListPath+"/PROJ-123", "", "tok-empty", "")
	if emptyDetail.Code != http.StatusNotFound {
		t.Fatalf("empty-grant work-item detail = %d %s, want 404", emptyDetail.Code, emptyDetail.Body.String())
	}
	if delta := db.queries.Load() - before; delta != 0 {
		t.Fatalf("empty-grant executed %d database reads, want 0", delta)
	}

	// Isolated grant sees zero primary rows and byte-identical 404 on detail.
	isoDetail := v0912DoReq(handler, http.MethodGet, workItemsListPath+"/PROJ-123", "", "tok-isolated", "")
	if isoDetail.Code != http.StatusNotFound || isoDetail.Body.String() != emptyDetail.Body.String() {
		t.Fatalf("isolated detail = %d %q, want byte-identical 404 %q", isoDetail.Code, isoDetail.Body.String(), emptyDetail.Body.String())
	}
	if rec := v0912DoReq(handler, http.MethodGet, vaultInventoryPath+"?scope_id="+goal5IsolatedScopeID, "", "tok-isolated", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "payments-role") {
		t.Fatalf("isolated vault inventory = %d %s, want 200 without primary role", rec.Code, rec.Body.String())
	}

	// Primary grant sees primary rows; scoped work-item detail strips
	// issue_links and ungranted sibling external_links.
	if rec := v0912DoReq(handler, http.MethodGet, vaultInventoryPath+"?scope_id="+goal5PrimaryScopeID, "", "tok-primary", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "payments-role") {
		t.Fatalf("primary vault inventory = %d %s, want 200 with payments-role", rec.Code, rec.Body.String())
	}
	if rec := v0912DoReq(handler, http.MethodGet, documentationSearchPath+"?q=checkout", "", "tok-primary", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Payments Runbook") {
		t.Fatalf("primary doc search = %d %s, want 200 with Payments Runbook", rec.Code, rec.Body.String())
	}
	primaryDetail := v0912DoReq(handler, http.MethodGet, workItemsListPath+"/PROJ-123", "", "tok-primary", "")
	if primaryDetail.Code != http.StatusOK || !strings.Contains(primaryDetail.Body.String(), `"PROJ-123"`) {
		t.Fatalf("primary work-item detail = %d %s, want 200 with PROJ-123", primaryDetail.Code, primaryDetail.Body.String())
	}
	if strings.Contains(primaryDetail.Body.String(), "PROJ-124") || strings.Contains(primaryDetail.Body.String(), goal5IsolatedRepoID) {
		t.Fatalf("primary scoped work-item detail leaked ungranted links: %s", primaryDetail.Body.String())
	}
}

// TestZeroCore_V0922Goal5Claim is the static zero-core proof for all four
// Goal 5 local route handlers.
func TestZeroCore_V0922Goal5Claim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + vaultInventoryPath, Handler: "Server.serveVaultInventoryLocal", Credential: "shared-key"},
		{Pattern: "GET " + documentationSearchPath, Handler: "Server.serveDocumentationSearchLocal", Credential: "shared-key"},
		{Pattern: "GET " + workItemsListPath, Handler: "Server.serveWorkItemsListLocal", Credential: "shared-key"},
		{Pattern: "GET " + workItemDetailPath, Handler: "Server.serveWorkItemDetailLocal", Credential: "shared-key"},
	})
}
