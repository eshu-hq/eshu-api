// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/iac"
)

// Cross-endpoint consistency for eshu-hq/eshu#13595 item 1:
// POST /api/v0/cloud/runtime-drift/findings with provider=aws and an account
// ID returned 0 findings while POST /api/v0/aws/runtime-drift/findings
// returned thousands for the same account. The cloud readback collapsed
// account_id into the exact-match scope_id, but AWS scopes are shaped
// aws:<account>:<region>[:<service>], so the exact match could never hit.
// The cloud filter must carry the AWS account separately so the aggregate
// store fans out with the same LIKE-prefix scan the AWS surface uses.

func TestNormalizeCloudRuntimeDriftRequestPreservesAWSAccountID(t *testing.T) {
	t.Parallel()

	filter, err := normalizeCloudRuntimeDriftRequest(cloudRuntimeDriftRequest{
		AccountID: "123456789012",
		Provider:  "aws",
	})
	if err != nil {
		t.Fatalf("normalize error = %v, want nil", err)
	}
	if filter.AccountID != "123456789012" {
		t.Errorf("filter.AccountID = %q, want %q", filter.AccountID, "123456789012")
	}
	if filter.ScopeID != "" {
		t.Errorf("filter.ScopeID = %q, want empty (account must not collapse into the exact-match scope)", filter.ScopeID)
	}
	if filter.Provider != "aws" {
		t.Errorf("filter.Provider = %q, want aws", filter.Provider)
	}
}

func TestNormalizeCloudRuntimeDriftRequestAWSProviderWidensDefaultKinds(t *testing.T) {
	t.Parallel()

	filter, err := normalizeCloudRuntimeDriftRequest(cloudRuntimeDriftRequest{
		AccountID: "123456789012",
		Provider:  "aws",
	})
	if err != nil {
		t.Fatalf("normalize error = %v, want nil", err)
	}
	want := []string{
		"ambiguous_cloud_resource",
		"image_version_drift",
		"orphaned_cloud_resource",
		"unknown_cloud_resource",
		"unmanaged_cloud_resource",
		"value_comparison_inconclusive",
	}
	if !reflect.DeepEqual(filter.FindingKinds, want) {
		t.Errorf("filter.FindingKinds = %#v, want the AWS surface default %#v", filter.FindingKinds, want)
	}
}

func TestNormalizeCloudRuntimeDriftRequestScopeIDStillExact(t *testing.T) {
	t.Parallel()

	filter, err := normalizeCloudRuntimeDriftRequest(cloudRuntimeDriftRequest{
		ScopeID:  "aws:123456789012:us-east-1",
		Provider: "aws",
	})
	if err != nil {
		t.Fatalf("normalize error = %v, want nil", err)
	}
	if filter.ScopeID != "aws:123456789012:us-east-1" {
		t.Errorf("filter.ScopeID = %q, want the exact scope", filter.ScopeID)
	}
	if filter.AccountID != "" {
		t.Errorf("filter.AccountID = %q, want empty when scope_id is explicit", filter.AccountID)
	}
}

func TestCloudRuntimeDriftAggregateFilterToStoreCarriesAccountID(t *testing.T) {
	t.Parallel()

	storeFilter := cloudRuntimeDriftAggregateFilterToStore(MultiCloudRuntimeDriftFilter{
		AccountID: "123456789012",
		Provider:  "aws",
		Limit:     10,
	})
	if storeFilter.AccountID != "123456789012" {
		t.Errorf("storeFilter.AccountID = %q, want %q", storeFilter.AccountID, "123456789012")
	}
	if storeFilter.ScopeID != "" {
		t.Errorf("storeFilter.ScopeID = %q, want empty", storeFilter.ScopeID)
	}
}

type stubAWSRuntimeDriftManagementStore struct {
	observed iac.ManagementFilter
	rows     []iac.ManagementFindingRow
}

func (s *stubAWSRuntimeDriftManagementStore) ListUnmanagedCloudResources(
	_ context.Context,
	filter iac.ManagementFilter,
) ([]iac.ManagementFindingRow, error) {
	s.observed = filter
	return s.rows, nil
}

func (s *stubAWSRuntimeDriftManagementStore) CountUnmanagedCloudResources(
	_ context.Context,
	filter iac.ManagementFilter,
) (int, error) {
	s.observed = filter
	return len(s.rows), nil
}

func TestCloudAndAWSRuntimeDriftEndpointsMatchForAccountID(t *testing.T) {
	t.Parallel()

	const accountID = "123456789012"
	var cloudObserved MultiCloudRuntimeDriftFilter
	cloudRows := []MultiCloudRuntimeDriftFindingRow{
		{
			FactID:           "fact:aws-1",
			ScopeID:          "aws:123456789012:us-east-1:rds",
			GenerationID:     "gen-1",
			SourceSystem:     "aws_cloud_inventory",
			Provider:         "aws",
			CloudResourceUID: "aws:123456789012:us-east-1:rds:db:orders",
			FindingKind:      "unmanaged_cloud_resource",
			ManagementStatus: "cloud_only",
			Confidence:       0.95,
		},
		{
			FactID:           "fact:aws-2",
			ScopeID:          "aws:123456789012:us-east-1:ecs",
			GenerationID:     "gen-1",
			SourceSystem:     "aws_cloud_inventory",
			Provider:         "aws",
			CloudResourceUID: "aws:123456789012:us-east-1:ecs:service:api",
			FindingKind:      "image_version_drift",
			ManagementStatus: "managed_by_terraform",
			Confidence:       0.9,
		},
	}
	awsStore := &stubAWSRuntimeDriftManagementStore{
		rows: []iac.ManagementFindingRow{
			{
				ID:               "fact:aws-1",
				ScopeID:          "aws:123456789012:us-east-1:rds",
				GenerationID:     "gen-1",
				SourceSystem:     "aws_cloud_inventory",
				ARN:              "arn:aws:rds:us-east-1:123456789012:db:orders",
				FindingKind:      "unmanaged_cloud_resource",
				ManagementStatus: "cloud_only",
				Confidence:       0.95,
			},
			{
				ID:               "fact:aws-2",
				ScopeID:          "aws:123456789012:us-east-1:ecs",
				GenerationID:     "gen-1",
				SourceSystem:     "aws_cloud_inventory",
				ARN:              "arn:aws:ecs:us-east-1:123456789012:service/prod/api",
				FindingKind:      "image_version_drift",
				ManagementStatus: "managed_by_terraform",
				Confidence:       0.9,
			},
		},
	}

	cloudHandler := &CloudRuntimeDriftHandler{
		Profile: ProfileLocalAuthoritative,
		Store: fakeMultiCloudRuntimeDriftStore{
			observedFilter: &cloudObserved,
			rows:           cloudRows,
			total:          len(cloudRows),
		},
	}
	awsHandler := &iac.Handler{
		Profile:    ProfileLocalAuthoritative,
		Management: awsStore,
	}
	mux := http.NewServeMux()
	cloudHandler.Mount(mux)
	awsHandler.Mount(mux)

	post := func(target, body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(body))
		req.Header.Set("Accept", EnvelopeMIMEType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s status = %d, want 200 (body=%s)", target, rec.Code, rec.Body.String())
		}
		var env ResponseEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("POST %s decode: %v", target, err)
		}
		return env.Data.(map[string]any)
	}

	cloudData := post("/api/v0/cloud/runtime-drift/findings", `{"account_id":"`+accountID+`","provider":"aws"}`)
	awsData := post("/api/v0/aws/runtime-drift/findings", `{"account_id":"`+accountID+`"}`)

	if cloudObserved.AccountID != awsStore.observed.AccountID || cloudObserved.AccountID != accountID {
		t.Fatalf("account_id mismatch: cloud=%q aws=%q want %q", cloudObserved.AccountID, awsStore.observed.AccountID, accountID)
	}
	if cloudObserved.ScopeID != "" || awsStore.observed.ScopeID != "" {
		t.Fatalf("scope_id should remain empty for account fan-out: cloud=%q aws=%q", cloudObserved.ScopeID, awsStore.observed.ScopeID)
	}
	if !reflect.DeepEqual(cloudObserved.FindingKinds, awsStore.observed.FindingKinds) {
		t.Fatalf("default finding_kinds mismatch: cloud=%#v aws=%#v", cloudObserved.FindingKinds, awsStore.observed.FindingKinds)
	}
	if cloudData["total_findings_count"] != awsData["total_findings_count"] {
		t.Fatalf("total_findings_count mismatch: cloud=%v aws=%v", cloudData["total_findings_count"], awsData["total_findings_count"])
	}
	if cloudData["findings_count"] != awsData["findings_count"] {
		t.Fatalf("findings_count mismatch: cloud=%v aws=%v", cloudData["findings_count"], awsData["findings_count"])
	}
	if got := cloudData["account_id"]; got != accountID {
		t.Fatalf("cloud response account_id = %#v, want %q", got, accountID)
	}
	scopeOnlyData := post("/api/v0/cloud/runtime-drift/findings", `{"scope_id":"aws:123456789012:us-east-1","provider":"aws"}`)
	if _, present := scopeOnlyData["account_id"]; present {
		t.Fatalf("scope_id-only response unexpectedly echoed account_id: %#v", scopeOnlyData["account_id"])
	}
}

func TestHandleCloudRuntimeDriftFindingsScopedAccountIDOnlyDenied(t *testing.T) {
	t.Parallel()

	var observed MultiCloudRuntimeDriftFilter
	handler := &CloudRuntimeDriftHandler{
		Profile: ProfileLocalAuthoritative,
		Store: fakeMultiCloudRuntimeDriftStore{
			observedFilter: &observed,
			rows:           multiCloudRuntimeDriftFixtureRows(),
			total:          2,
		},
	}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(http.MethodPost, "/api/v0/cloud/runtime-drift/findings", bytes.NewBufferString(`{
		"account_id": "123456789012",
		"provider": "aws"
	}`))
	req.Header.Set("Accept", EnvelopeMIMEType)
	req = req.WithContext(ContextWithAuthContext(req.Context(), AuthContext{
		Mode:            AuthModeScoped,
		TenantID:        "tenant-a",
		AllowedScopeIDs: []string{"aws:123456789012:us-east-1"},
	}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if observed.AccountID != "" || observed.ScopeID != "" {
		t.Fatalf("scoped account_id-only request reached store: %#v", observed)
	}
}
