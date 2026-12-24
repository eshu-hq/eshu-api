// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestIaCManagementRoutesAccept3PartRegionalScopeGrantAndRejectTrailingColon(t *testing.T) {
	t.Parallel()

	const (
		granted3PartScope = "aws:111111111111:us-east-1"
		other3PartScope   = "aws:111111111111:us-west-2"
		trailingColon     = "aws:111111111111:us-east-1:"
	)
	findings := []ManagementFindingRow{
		{
			ID:               iacGrantTestGrantedARN,
			ARN:              iacGrantTestGrantedARN,
			ScopeID:          granted3PartScope,
			AccountID:        iacGrantTestAccountID,
			Region:           "us-east-1",
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ResourceType:     "lambda",
			ResourceID:       "tenant-a-fn",
		},
		{
			ID:               iacGrantTestOtherARN,
			ARN:              iacGrantTestOtherARN,
			ScopeID:          other3PartScope,
			AccountID:        iacGrantTestAccountID,
			Region:           "us-west-2",
			FindingKind:      FindingKindUnmanagedCloudResource,
			ManagementStatus: ManagementStatusCloudOnly,
			ResourceType:     "lambda",
			ResourceID:       "tenant-b-fn",
		},
	}

	for _, route := range iacManagementFamilyRoutes() {
		t.Run(route.name+"_3part_granted", func(t *testing.T) {
			t.Parallel()
			store := fakeIaCManagementStore{rows: findings}
			handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}
			mux := http.NewServeMux()
			handler.Mount(mux)

			authCtx := iacGrantScopedAuthContext([]string{granted3PartScope})
			req := newIaCManagementRouteRequest(t, route.path, route.body, &authCtx)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
			}
			if got, want := iacManagementFamilyTotalFindingsCount(t, rec.Body.Bytes()), 1; got != want {
				t.Fatalf("total_findings_count = %d, want %d: %s", got, want, rec.Body.String())
			}
			body := rec.Body.String()
			if route.includesRawARN && !strings.Contains(body, iacGrantTestGrantedARN) {
				t.Fatalf("response missing granted 3-part scope ARN %q: %s", iacGrantTestGrantedARN, body)
			}
			if strings.Contains(body, iacGrantTestOtherARN) {
				t.Fatalf("response leaked out-of-grant 3-part scope ARN %q: %s", iacGrantTestOtherARN, body)
			}
		})

		t.Run(route.name+"_trailing_colon_rejected", func(t *testing.T) {
			t.Parallel()
			var dbTouched bool
			store := fakeIaCManagementStore{rows: findings, dbTouched: &dbTouched}
			handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}
			mux := http.NewServeMux()
			handler.Mount(mux)

			authCtx := iacGrantScopedAuthContext([]string{trailingColon})
			req := newIaCManagementRouteRequest(t, route.path, route.body, &authCtx)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
			}
			if dbTouched {
				t.Fatal("dbTouched = true, want false for malformed trailing-colon grant")
			}
		})
	}

	for _, path := range []string{
		"/api/v0/iac/management-status",
		"/api/v0/iac/management-status/explain",
	} {
		t.Run(path+"_3part_granted", func(t *testing.T) {
			t.Parallel()
			store := fakeIaCManagementStore{rows: findings}
			handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}
			mux := http.NewServeMux()
			handler.Mount(mux)

			authCtx := iacGrantScopedAuthContext([]string{granted3PartScope})
			body := map[string]any{"account_id": iacGrantTestAccountID, "arn": iacGrantTestGrantedARN}
			req := newIaCManagementRouteRequest(t, path, body, &authCtx)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
			}
			var envelope querycontract.ResponseEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("json.Unmarshal() error = %v, want nil", err)
			}
			data := envelope.Data.(map[string]any)
			if data["finding"] == nil {
				t.Fatalf("finding = nil, want granted 3-part scope finding: %s", rec.Body.String())
			}
			if got, want := data["total_findings_count"], float64(1); got != want {
				t.Fatalf("total_findings_count = %#v, want %#v: %s", got, want, rec.Body.String())
			}
		})

		t.Run(path+"_trailing_colon_rejected", func(t *testing.T) {
			t.Parallel()
			var dbTouched bool
			store := fakeIaCManagementStore{rows: findings, dbTouched: &dbTouched}
			handler := &Handler{Profile: querycontract.ProfileLocalAuthoritative, Management: store}
			mux := http.NewServeMux()
			handler.Mount(mux)

			authCtx := iacGrantScopedAuthContext([]string{trailingColon})
			body := map[string]any{"account_id": iacGrantTestAccountID, "arn": iacGrantTestGrantedARN}
			req := newIaCManagementRouteRequest(t, path, body, &authCtx)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if got, want := rec.Code, http.StatusOK; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, rec.Body.String())
			}
			if dbTouched {
				t.Fatal("dbTouched = true, want false for malformed trailing-colon grant")
			}
		})
	}
}
