// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract/packet"
	"github.com/eshu-hq/eshu-api/internal/query/supply/chain/impact"
)

type recordingSupplyChainImpactFindingStore struct {
	rows       []impact.FindingRow
	lastFilter impact.FindingFilter
}

func (s *recordingSupplyChainImpactFindingStore) ListSupplyChainImpactFindings(
	_ context.Context,
	filter impact.FindingFilter,
) ([]impact.FindingRow, error) {
	s.lastFilter = filter
	return append([]impact.FindingRow(nil), s.rows...), nil
}

type unusedSupplyChainImpactFindingQueryer struct{}

func (unusedSupplyChainImpactFindingQueryer) QueryContext(
	context.Context,
	string,
	...any,
) (*sql.Rows, error) {
	return nil, fmt.Errorf("query must not run for invalid filters")
}

func TestSupplyChainListImpactFindingsRequiresScopeAndLimit(t *testing.T) {
	t.Parallel()

	handler := &SupplyChainHandler{ImpactFindings: &recordingSupplyChainImpactFindingStore{}}
	mux := http.NewServeMux()
	handler.Mount(mux)

	for _, target := range []string{
		"/api/v0/supply-chain/impact/findings?limit=10",
		"/api/v0/supply-chain/impact/findings?cve_id=CVE-2026-0001",
	} {
		target := target
		t.Run(target, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if got, want := w.Code, http.StatusBadRequest; got != want {
				t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
			}
		})
	}
}

func TestPostgresSupplyChainImpactFindingStoreReportsPaginationLimit(t *testing.T) {
	t.Parallel()

	store := impact.NewPostgresFindingStore(unusedSupplyChainImpactFindingQueryer{})

	_, err := store.ListSupplyChainImpactFindings(context.Background(), impact.FindingFilter{
		CVEID: "CVE-2026-0001",
		Limit: supplyChainImpactFindingMaxLimit + 2,
	})
	if err == nil {
		t.Fatal("ListSupplyChainImpactFindings() error = nil, want limit error")
	}
	want := fmt.Sprintf("limit must be between 1 and %d for internal pagination", supplyChainImpactFindingMaxLimit+1)
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want %q", err.Error(), want)
	}
}

func TestPostgresSupplyChainImpactFindingStoreRequiresPositivePriorityScope(t *testing.T) {
	t.Parallel()

	store := impact.NewPostgresFindingStore(unusedSupplyChainImpactFindingQueryer{})

	_, err := store.ListSupplyChainImpactFindings(context.Background(), impact.FindingFilter{
		MinPriorityScore: 0,
		Limit:            10,
	})
	if err == nil {
		t.Fatal("ListSupplyChainImpactFindings() error = nil, want scope error")
	}
	if !strings.Contains(err.Error(), "min_priority_score > 0") {
		t.Fatalf("error = %q, want min_priority_score > 0 scope guidance", err.Error())
	}
}

func TestSupplyChainListImpactFindingsUsesBoundedStore(t *testing.T) {
	t.Parallel()

	store := &recordingSupplyChainImpactFindingStore{
		rows: []impact.FindingRow{
			{
				FindingID:           "finding-1",
				CVEID:               "CVE-2026-0001",
				PackageID:           "pkg:npm/example",
				PURL:                "pkg:npm/example@1.2.3",
				ProductCriteria:     "cpe:2.3:a:example:server:1.4.2:*:*:*:*:*:*:*",
				MatchCriteriaID:     "b5ec4c98-0000-4000-9000-000000000001",
				Status:              "affected_exact",
				Confidence:          "exact",
				CVSSScore:           9.8,
				EPSSProbability:     "0.71",
				KnownExploited:      true,
				RuntimeReachability: "package_manifest",
				RepositoryID:        "repo://example/api",
				DeploymentIDs:       []string{"deployment:example-api"},
				DependencyPath:      []string{"vite", "rollup", "example"},
				DependencyDepth:     3,
				DirectDependency:    boolPtr(false),
				MissingEvidence:     []string{"deployment evidence missing", "service/workload catalog anchor missing"},
				EvidencePath:        []string{"vulnerability.cve", "vulnerability.affected_package", "package_registry.package_version", "reducer_service_catalog_correlation"},
				EvidenceFactIDs:     []string{"cve-1", "affected-1", "version-1", "catalog-1"},
				SourceFreshness:     "active",
				SourceConfidence:    "inferred",
			},
			{FindingID: "finding-2", Status: "possibly_affected"},
		},
	}
	handler := &SupplyChainHandler{ImpactFindings: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v0/supply-chain/impact/findings?cve_id=CVE-2026-0001&limit=1",
		nil,
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	if got, want := store.lastFilter.CVEID, "CVE-2026-0001"; got != want {
		t.Fatalf("CVEID = %q, want %q", got, want)
	}
	if got, want := store.lastFilter.Limit, 2; got != want {
		t.Fatalf("Limit = %d, want %d", got, want)
	}

	var resp struct {
		Findings   []packet.FindingResult `json:"findings"`
		Count      int                    `json:"count"`
		Limit      int                    `json:"limit"`
		Truncated  bool                   `json:"truncated"`
		NextCursor map[string]string      `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got, want := len(resp.Findings), 1; got != want {
		t.Fatalf("len(findings) = %d, want %d", got, want)
	}
	if !resp.Findings[0].KnownExploited {
		t.Fatalf("KnownExploited = false, want true")
	}
	if got, want := resp.Findings[0].ProductCriteria, "cpe:2.3:a:example:server:1.4.2:*:*:*:*:*:*:*"; got != want {
		t.Fatalf("ProductCriteria = %q, want %q", got, want)
	}
	if got, want := resp.Findings[0].MatchCriteriaID, "b5ec4c98-0000-4000-9000-000000000001"; got != want {
		t.Fatalf("MatchCriteriaID = %q, want %q", got, want)
	}
	if got, want := resp.Findings[0].DependencyPath, []string{"vite", "rollup", "example"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("DependencyPath = %#v, want %#v", got, want)
	}
	if got, want := resp.Findings[0].DependencyDepth, 3; got != want {
		t.Fatalf("DependencyDepth = %d, want %d", got, want)
	}
	if resp.Findings[0].DirectDependency == nil || *resp.Findings[0].DirectDependency {
		t.Fatalf("DirectDependency = %#v, want false", resp.Findings[0].DirectDependency)
	}
	if got, want := resp.Findings[0].DeploymentIDs, []string{"deployment:example-api"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("DeploymentIDs = %#v, want %#v", got, want)
	}
	if got, want := resp.Findings[0].MissingEvidence, []string{"deployment evidence missing", "service/workload catalog anchor missing"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MissingEvidence = %#v, want %#v", got, want)
	}
	if got, want := resp.Findings[0].EvidencePath, []string{"vulnerability.cve", "vulnerability.affected_package", "package_registry.package_version", "reducer_service_catalog_correlation"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("EvidencePath = %#v, want %#v", got, want)
	}
	if !resp.Truncated {
		t.Fatal("truncated = false, want true")
	}
	if got, want := resp.NextCursor["after_finding_id"], "finding-1"; got != want {
		t.Fatalf("next_cursor.after_finding_id = %q, want %q", got, want)
	}
}

func TestSupplyChainListImpactFindingsDoesNotReportPresentCatalogCorrelationAsMissing(t *testing.T) {
	t.Parallel()

	store := &recordingSupplyChainImpactFindingStore{
		rows: []impact.FindingRow{{
			FindingID:    "finding-catalog-present",
			PackageID:    "pkg:npm/example",
			Status:       "affected_exact",
			RepositoryID: "repo://example/api",
			WorkloadIDs:  []string{"workload:example-api"},
			EvidencePath: []string{"content_entity", "reducer_service_catalog_correlation"},
			EvidenceFactIDs: []string{
				"content-1",
				"reducer_service_catalog_correlation:catalog-1",
			},
			MissingEvidence: []string{
				"environment evidence missing",
				"service catalog correlation evidence missing",
			},
		}},
	}
	handler := &SupplyChainHandler{ImpactFindings: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v0/supply-chain/impact/findings?repository_id=repo://example/api&limit=10",
		nil,
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}

	var resp struct {
		Findings []packet.FindingResult `json:"findings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if got, want := len(resp.Findings), 1; got != want {
		t.Fatalf("len(findings) = %d, want %d", got, want)
	}
	missing := resp.Findings[0].MissingEvidence
	if containsString(missing, "service catalog correlation evidence missing") {
		t.Fatalf("MissingEvidence = %#v, must not claim present catalog correlation is missing", missing)
	}
	if !containsString(missing, packet.ServiceCatalogAnchorMissingReason) {
		t.Fatalf("MissingEvidence = %#v, want %s", missing, packet.ServiceCatalogAnchorMissingReason)
	}
}

func TestSupplyChainListImpactFindingsUsesImageRefScope(t *testing.T) {
	t.Parallel()

	store := &recordingSupplyChainImpactFindingStore{}
	handler := &SupplyChainHandler{ImpactFindings: store}
	mux := http.NewServeMux()
	handler.Mount(mux)

	req := httptest.NewRequest(
		http.MethodGet,
		"/api/v0/supply-chain/impact/findings?image_ref=registry.example.com/team/api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&limit=10",
		nil,
	)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("status = %d, want %d; body = %s", got, want, w.Body.String())
	}
	if got, want := store.lastFilter.ImageRef, "registry.example.com/team/api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"; got != want {
		t.Fatalf("ImageRef = %q, want %q", got, want)
	}
}

func TestSupplyChainImpactFindingQueryUsesActiveFactReadModel(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		"fact.fact_kind = $1",
		"scope.active_generation_id = fact.generation_id",
		"fact.is_tombstone = FALSE",
		"generation.status = 'active'",
		"fact.payload->>'cve_id' = $2",
		"fact.payload->>'package_id' = $3",
		"fact.payload->>'repository_id' = $4",
		"fact.payload->>'subject_digest' = $5",
		"fact.payload->>'impact_status' = $6",
		"fact.payload->>'image_ref' = $16",
	} {
		if !strings.Contains(impact.ListFindingsQuery, want) {
			t.Fatalf("impact.ListFindingsQuery missing %q:\n%s", want, impact.ListFindingsQuery)
		}
	}
}

func TestSupplyChainImpactFindingQueryUsesCanonicalFindingRows(t *testing.T) {
	t.Parallel()

	for _, want := range []string{
		"canonical_key",
		"canonical_facts AS",
		"source_winners AS",
		"paged_facts AS",
		"DISTINCT ON (canonical_key)",
		"payload->>'finding_id'",
		"scope_id = 'operator:vulnerability_suppressions'",
		"<> 'active'",
		"LEFT JOIN operator_overrides AS override",
		"override.canonical_key = source.canonical_key",
		"JOIN fact_records AS source",
		"LEFT JOIN fact_records AS override",
		"pg_input_is_valid",
		"THEN 'expired'",
		"has_payload_finding_id",
	} {
		if !strings.Contains(impact.ListFindingsQuery, want) {
			t.Fatalf("impact.ListFindingsQuery missing canonical dedupe marker %q:\n%s", want, impact.ListFindingsQuery)
		}
	}
}

func TestSupplyChainImpactCanonicalFindingKeySupportsRollingUpgrades(t *testing.T) {
	t.Parallel()

	if strings.Contains(impact.CanonicalFindingKeySQL, "finding_id") {
		t.Fatalf("canonical partition key must not depend on payload finding_id:\n%s", impact.CanonicalFindingKeySQL)
	}
	if strings.Contains(impact.ListFindingsQuery, "COALESCE(NULLIF(fact.payload->>'finding_id', ''), fact.fact_id) AS finding_id") {
		t.Fatalf("list query must not expose raw fact_id as legacy finding_id fallback:\n%s", impact.ListFindingsQuery)
	}
	for _, want := range []string{
		"NULLIF(fact.payload->>'finding_id', '')",
		") AS finding_id",
		"priority_score DESC",
		"has_payload_finding_id DESC",
		"fact_id ASC",
	} {
		if !strings.Contains(impact.ListFindingsQuery, want) {
			t.Fatalf("list query missing rolling-upgrade canonical finding marker %q:\n%s", want, impact.ListFindingsQuery)
		}
	}
}

func boolPtr(value bool) *bool {
	return &value
}

func TestDecodeSupplyChainImpactFindingRowPreservesCatalogAnchors(t *testing.T) {
	t.Parallel()

	payload := []byte(`{
		"cve_id": "CVE-2026-7788",
		"package_id": "pkg:npm/example",
		"impact_status": "affected_exact",
		"catalog_entity_refs": ["api:default/example-api"],
		"catalog_owner_refs": ["team:default/platform"],
		"missing_evidence": ["service/workload catalog anchor missing"]
	}`)

	row, err := impact.DecodeFindingRow("finding-1", "inferred", payload)
	if err != nil {
		t.Fatalf("impact.DecodeFindingRow() error = %v", err)
	}
	if got, want := row.CatalogEntityRefs, []string{"api:default/example-api"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CatalogEntityRefs = %#v, want %#v", got, want)
	}
	if got, want := row.CatalogOwnerRefs, []string{"team:default/platform"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CatalogOwnerRefs = %#v, want %#v", got, want)
	}
	if got, want := row.MissingEvidence, []string{"service/workload catalog anchor missing"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MissingEvidence = %#v, want %#v", got, want)
	}
}
