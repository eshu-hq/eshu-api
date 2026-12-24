// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package registry

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// TestPackageRegistryPackagesByNameNeverLeaksDeniedPackageInCursorOrTruncation
// proves that pushing `p.uid IN $allowed_package_ids` into Cypher before
// ORDER BY / LIMIT prevents denied siblings from advancing cursorRow, setting
// truncated=true, or appearing in base64-decoded next_cursor / next_args.
func TestPackageRegistryPackagesByNameNeverLeaksDeniedPackageInCursorOrTruncation(t *testing.T) {
	t.Parallel()

	const (
		pkgA  = "pkg:npm:alpha-granted"
		pkgH1 = "pkg:npm:hidden-denied-1"
		pkgH2 = "pkg:npm:hidden-denied-2"
		pkgZ  = "pkg:npm:zeta-granted"
	)

	t.Run("one granted and two denied with limit=2 emits no cursor and truncated=false", func(t *testing.T) {
		t.Parallel()
		graph := &packageRegistryScopedGraphFake{
			t: t,
			nameAnchorByKey: map[string][]map[string]any{
				"npm\x00shared": {
					{"package_id": pkgA, "visibility": "private"},
					{"package_id": pkgH1, "visibility": "private"},
					{"package_id": pkgH2, "visibility": "private"},
				},
			},
			rows: []map[string]any{
				{"package_id": pkgA, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
				{"package_id": pkgH1, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
				{"package_id": pkgH2, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
			},
		}
		correlations := &keyedPackageRegistryCorrelationStore{grantedPackageIDs: map[string]bool{pkgA: true}}
		handler := &Handler{Neo4j: graph, Correlations: correlations, Profile: querycontract.ProfileProduction}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&name=shared&limit=2", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), tenantAScopedAuthContext()))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Packages   []PackageResult `json:"packages"`
			Count      int             `json:"count"`
			Truncated  bool            `json:"truncated"`
			NextCursor string          `json:"next_cursor"`
			Pagination struct {
				HasMore  bool           `json:"has_more"`
				NextArgs map[string]any `json:"next_args"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if body.Count != 1 || len(body.Packages) != 1 || body.Packages[0].PackageID != pkgA {
			t.Fatalf("packages = %#v, want [%s]", body.Packages, pkgA)
		}
		if body.Truncated || body.Pagination.HasMore {
			t.Fatalf("truncated=%v has_more=%v, want both false when only 1 granted row exists", body.Truncated, body.Pagination.HasMore)
		}
		if body.NextCursor != "" || body.Pagination.NextArgs != nil {
			t.Fatalf("next_cursor=%q next_args=%#v, want empty/nil", body.NextCursor, body.Pagination.NextArgs)
		}
		if !strings.Contains(graph.calls[1], "p.uid IN $allowed_package_ids") {
			t.Fatalf("expected main Cypher query to push p.uid IN $allowed_package_ids before ORDER BY/LIMIT, got:\n%s", graph.calls[1])
		}
	})

	t.Run("paginated granted rows interleaved with denied rows never encode denied ID in cursor", func(t *testing.T) {
		t.Parallel()
		graph := &packageRegistryScopedGraphFake{
			t: t,
			nameAnchorByKey: map[string][]map[string]any{
				"npm\x00shared": {
					{"package_id": pkgA, "visibility": "private"},
					{"package_id": pkgH1, "visibility": "private"},
					{"package_id": pkgH2, "visibility": "private"},
					{"package_id": pkgZ, "visibility": "private"},
				},
			},
			rows: []map[string]any{
				{"package_id": pkgA, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
				{"package_id": pkgH1, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
				{"package_id": pkgH2, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
				{"package_id": pkgZ, "ecosystem": "npm", "normalized_name": "shared", "visibility": "private"},
			},
		}
		correlations := &keyedPackageRegistryCorrelationStore{grantedPackageIDs: map[string]bool{pkgA: true, pkgZ: true}}
		handler := &Handler{Neo4j: graph, Correlations: correlations, Profile: querycontract.ProfileProduction}
		mux := http.NewServeMux()
		handler.Mount(mux)

		req := httptest.NewRequest(http.MethodGet, "/api/v0/package-registry/packages?ecosystem=npm&name=shared&limit=1", nil)
		req = req.WithContext(auth.ContextWithAuthContext(req.Context(), tenantAScopedAuthContext()))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Packages   []PackageResult `json:"packages"`
			Truncated  bool            `json:"truncated"`
			NextCursor string          `json:"next_cursor"`
			Pagination struct {
				HasMore  bool           `json:"has_more"`
				NextArgs map[string]any `json:"next_args"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !body.Truncated || body.NextCursor == "" {
			t.Fatalf("expected truncated=true and non-empty next_cursor, got %+v", body)
		}
		decodedBytes, err := base64.RawURLEncoding.DecodeString(body.NextCursor)
		if err != nil {
			t.Fatalf("base64 decode next_cursor: %v", err)
		}
		decodedStr := string(decodedBytes)
		for _, denied := range []string{pkgH1, pkgH2, "hidden-denied"} {
			if strings.Contains(decodedStr, denied) || strings.Contains(rec.Body.String(), denied) {
				t.Fatalf("denied identifier %q leaked in cursor (%s) or response (%s)", denied, decodedStr, rec.Body.String())
			}
		}
		if !strings.Contains(decodedStr, pkgA) {
			t.Fatalf("decoded cursor = %s, want package_id %s", decodedStr, pkgA)
		}
	})
}
