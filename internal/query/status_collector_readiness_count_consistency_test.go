// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	statuspkg "github.com/eshu-hq/eshu-sdk/runtimecontract/status"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/cloud"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status/collector"
)

// Cross-endpoint consistency for eshu-hq/eshu#13595 item 4:
// GET /api/v0/collectors (/api/v0/status/collectors) reports runtime instances
// from collector.RuntimeStatuses while GET /api/v0/collector-readiness
// (/api/v0/status/collector-readiness) reports promotion proofs from
// collector.PromotionProofs (which folds retired disabled siblings under active
// families into retired_disabled_instances, suppresses unregistered evidence
// under all-disabled families, and adds unsupported rows for unconfigured
// catalog families). Both surfaces must emit identical collector_counts
// reconciliation fields whose arithmetic identity connects both totals exactly.

type collectorCountsPayload struct {
	CollectorCounts *collectorCountReconciliation `json:"collector_counts"`
	Count           int                           `json:"count"`
	Pagination      struct {
		TotalCount int `json:"total_count"`
	} `json:"pagination"`
}

func fetchCollectorCountsPayload(t *testing.T, handler *StatusHandler, path string, scoped bool) (collectorCountsPayload, string) {
	t.Helper()

	mux := http.NewServeMux()
	handler.Mount(mux)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if scoped {
		req = req.WithContext(ContextWithAuthContext(req.Context(), AuthContext{
			Mode:        AuthModeScoped,
			TenantID:    "tenant-a",
			WorkspaceID: "workspace-a",
		}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200 (body=%s)", path, rec.Code, rec.Body.String())
	}
	var payload collectorCountsPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("GET %s decode error = %v", path, err)
	}
	return payload, rec.Body.String()
}

func assertCollectorReconciliationInvariant(t *testing.T, label string, c *collectorCountReconciliation) {
	t.Helper()
	if c == nil {
		t.Fatalf("%s: collector_counts is nil", label)
	}
	gotReadiness := c.RuntimeInstanceCount + c.UnconfiguredFamilyCount - c.RetiredDisabledSiblingCount - c.SuppressedUnregisteredCount
	if gotReadiness != c.ReadinessEntryCount {
		t.Fatalf("%s: reconciliation identity broken: runtime(%d) + unconfigured(%d) - retired(%d) - suppressed(%d) = %d, want readiness(%d)",
			label,
			c.RuntimeInstanceCount,
			c.UnconfiguredFamilyCount,
			c.RetiredDisabledSiblingCount,
			c.SuppressedUnregisteredCount,
			gotReadiness,
			c.ReadinessEntryCount,
		)
	}
}

// TestCollectorsAndReadinessReconcile99Vs98Discrepancy models the live #13595
// 99-vs-98 discrepancy: every catalog family has active configured instances
// (98 total active instances) plus 1 retired disabled sibling instance folded
// into retired_disabled_instances on /collector-readiness (99 runtime instances
// vs 98 readiness entries). All four routes (/collectors, /status/collectors,
// /collector-readiness, /status/collector-readiness) must agree on the exact
// collector_counts reconciliation.
func TestCollectorsAndReadinessReconcile99Vs98Discrepancy(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	retiredAt := now.Add(-24 * time.Hour)
	kinds := collector.KnownKinds()
	if len(kinds) == 0 {
		t.Fatal("collector.KnownKinds() returned empty catalog")
	}

	instances := make([]collector.InstanceSummary, 0, 99)
	for i, kind := range kinds {
		instances = append(instances, collector.InstanceSummary{
			InstanceID:     fmt.Sprintf("ext-%s-%02d", kind, i),
			CollectorKind:  kind,
			Mode:           "claim",
			Enabled:        true,
			ClaimsEnabled:  true,
			LastObservedAt: now,
			UpdatedAt:      now,
		})
	}
	for len(instances) < 98 {
		instances = append(instances, collector.InstanceSummary{
			InstanceID:     fmt.Sprintf("ext-aws-acct-%02d", len(instances)),
			CollectorKind:  "aws",
			Mode:           "claim",
			Enabled:        true,
			ClaimsEnabled:  true,
			LastObservedAt: now,
			UpdatedAt:      now,
		})
	}
	// 99th runtime instance: a retired disabled sibling in an active family
	// (aws). PromotionProofs folds it into retired_disabled_instances on the
	// active aws proofs rather than emitting a 99th top-level readiness row.
	instances = append(instances, collector.InstanceSummary{
		InstanceID:     "collector-aws-retired-legacy",
		CollectorKind:  "aws",
		Mode:           "claim",
		Enabled:        false,
		ClaimsEnabled:  false,
		DeactivatedAt:  retiredAt,
		LastObservedAt: retiredAt,
		UpdatedAt:      retiredAt,
	})

	handler := &StatusHandler{
		StatusReader: fakeStatusReader{
			snapshot: statuspkg.RawSnapshot{
				AsOf: now,
				Coordinator: &statuspkg.CoordinatorSnapshot{
					CollectorInstances: instances,
				},
			},
		},
	}

	collectorsResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/collectors", false)
	statusCollectorsResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collectors", false)
	readinessResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/collector-readiness", false)
	statusReadinessResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collector-readiness", false)

	if collectorsResp.Pagination.TotalCount != 99 {
		t.Fatalf("/collectors total_count = %d, want 99", collectorsResp.Pagination.TotalCount)
	}
	if readinessResp.Pagination.TotalCount != 98 {
		t.Fatalf("/collector-readiness total_count = %d, want 98", readinessResp.Pagination.TotalCount)
	}

	want := collectorCountReconciliation{
		RuntimeInstanceCount:        99,
		ReadinessEntryCount:         98,
		RetiredDisabledSiblingCount: 1,
		UnconfiguredFamilyCount:     0,
		SuppressedUnregisteredCount: 0,
	}
	for name, resp := range map[string]collectorCountsPayload{
		"/api/v0/collectors":                 collectorsResp,
		"/api/v0/status/collectors":          statusCollectorsResp,
		"/api/v0/collector-readiness":        readinessResp,
		"/api/v0/status/collector-readiness": statusReadinessResp,
	} {
		assertCollectorReconciliationInvariant(t, name, resp.CollectorCounts)
		if *resp.CollectorCounts != want {
			t.Errorf("%s collector_counts = %+v, want %+v", name, *resp.CollectorCounts, want)
		}
	}

	// Scoped callers get the identical aggregate counts without leaking
	// instance IDs.
	scopedCollectors, scopedCollectorsBody := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collectors", true)
	scopedReadiness, scopedReadinessBody := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collector-readiness", true)
	for name, resp := range map[string]collectorCountsPayload{
		"scoped /status/collectors":          scopedCollectors,
		"scoped /status/collector-readiness": scopedReadiness,
	} {
		assertCollectorReconciliationInvariant(t, name, resp.CollectorCounts)
		if *resp.CollectorCounts != want {
			t.Errorf("%s collector_counts = %+v, want %+v", name, *resp.CollectorCounts, want)
		}
	}
	for name, body := range map[string]string{
		"scoped /status/collectors":          scopedCollectorsBody,
		"scoped /status/collector-readiness": scopedReadinessBody,
	} {
		if strings.Contains(body, "collector-aws-retired-legacy") {
			t.Errorf("%s leaked retired instance id", name)
		}
	}
}

// TestCollectorsAndReadinessReconcileEdgeCases pins the reconciliation identity
// across empty fleets, multi-active families with retired siblings (verifying
// retired siblings are not double-counted across multiple active proofs),
// unconfigured catalog families, uncataloged custom kinds, and unregistered
// evidence suppressed on an all-disabled family.
func TestCollectorsAndReadinessReconcileEdgeCases(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	retiredAt := now.Add(-48 * time.Hour)
	catalogCount := len(collector.KnownKinds())

	cases := []struct {
		name     string
		snapshot statuspkg.RawSnapshot
		want     collectorCountReconciliation
	}{
		{
			name:     "empty fleet",
			snapshot: statuspkg.RawSnapshot{AsOf: now},
			want: collectorCountReconciliation{
				RuntimeInstanceCount:        0,
				ReadinessEntryCount:         catalogCount,
				UnconfiguredFamilyCount:     catalogCount,
				RetiredDisabledSiblingCount: 0,
				SuppressedUnregisteredCount: 0,
			},
		},
		{
			name: "multi-active with retired sibling plus all-disabled with unregistered evidence plus custom kind",
			snapshot: statuspkg.RawSnapshot{
				AsOf: now,
				Coordinator: &statuspkg.CoordinatorSnapshot{
					CollectorInstances: []collector.InstanceSummary{
						// 2 active + 1 retired disabled sibling in jira: retired must count ONCE, not twice.
						{InstanceID: "jira-a", CollectorKind: "jira", Enabled: true, ClaimsEnabled: true, LastObservedAt: now, UpdatedAt: now},
						{InstanceID: "jira-b", CollectorKind: "jira", Enabled: true, ClaimsEnabled: true, LastObservedAt: now, UpdatedAt: now},
						{InstanceID: "jira-retired", CollectorKind: "jira", Enabled: false, DeactivatedAt: retiredAt, LastObservedAt: retiredAt, UpdatedAt: retiredAt},
						// All-disabled aws family with an unregistered scan row below.
						{InstanceID: "aws-disabled", CollectorKind: "aws", Enabled: false, DeactivatedAt: retiredAt, LastObservedAt: retiredAt, UpdatedAt: retiredAt},
						// Uncataloged extension kind: 1 active + 1 retired disabled.
						{InstanceID: "ext-custom-1", CollectorKind: "custom_ext", Enabled: true, ClaimsEnabled: true, LastObservedAt: now, UpdatedAt: now},
						{InstanceID: "ext-custom-old", CollectorKind: "custom_ext", Enabled: false, DeactivatedAt: retiredAt, LastObservedAt: retiredAt, UpdatedAt: retiredAt},
					},
				},
				AWSCloudScans: []cloud.AWSScanStatus{{
					CollectorInstanceID: "aws-unregistered-scan",
					AccountID:           "123456789012",
					Region:              "us-east-1",
					ServiceKind:         "ec2",
					Status:              "succeeded",
					CommitStatus:        "committed",
					LastObservedAt:      now,
					UpdatedAt:           now,
				}},
			},
			want: collectorCountReconciliation{
				RuntimeInstanceCount:        7,
				ReadinessEntryCount:         catalogCount + 2, // (catalogCount-2 unconfigured) + 2 jira + 1 aws + 1 custom_ext
				UnconfiguredFamilyCount:     catalogCount - 2,
				RetiredDisabledSiblingCount: 2, // jira-retired + ext-custom-old
				SuppressedUnregisteredCount: 1, // aws-unregistered-scan suppressed on all-disabled aws
			},
		},
		{
			name: "mixed coordinator-registered and unregistered active rows with disabled siblings",
			snapshot: statuspkg.RawSnapshot{
				AsOf: now,
				Coordinator: &statuspkg.CoordinatorSnapshot{
					CollectorInstances: []collector.InstanceSummary{
						{InstanceID: "aws-active-reg", CollectorKind: "aws", Enabled: true, ClaimsEnabled: true, LastObservedAt: now, UpdatedAt: now},
						{InstanceID: "aws-disabled-sib", CollectorKind: "aws", Enabled: false, DeactivatedAt: retiredAt, LastObservedAt: retiredAt, UpdatedAt: retiredAt},
					},
				},
				AWSCloudScans: []cloud.AWSScanStatus{{
					CollectorInstanceID: "aws-active-unreg",
					AccountID:           "123456789012",
					Region:              "us-east-1",
					ServiceKind:         "ec2",
					Status:              "succeeded",
					CommitStatus:        "committed",
					LastObservedAt:      now,
					UpdatedAt:           now,
				}},
			},
			want: collectorCountReconciliation{
				RuntimeInstanceCount:        3,
				ReadinessEntryCount:         catalogCount + 1, // (catalogCount-1 unconfigured) + 2 active aws (reg + unreg)
				UnconfiguredFamilyCount:     catalogCount - 1,
				RetiredDisabledSiblingCount: 1, // aws-disabled-sib folded into active aws proofs
				SuppressedUnregisteredCount: 0, // unregistered active row stays authoritative alongside configured active row
			},
		},
		{
			name: "non-canonical collector_kind casing treated consistently across collectors and readiness",
			snapshot: statuspkg.RawSnapshot{
				AsOf: now,
				Coordinator: &statuspkg.CoordinatorSnapshot{
					CollectorInstances: []collector.InstanceSummary{
						{InstanceID: "aws-upper-active", CollectorKind: "AWS", Enabled: true, ClaimsEnabled: true, LastObservedAt: now, UpdatedAt: now},
						{InstanceID: "aws-upper-disabled", CollectorKind: "AWS", Enabled: false, DeactivatedAt: retiredAt, LastObservedAt: retiredAt, UpdatedAt: retiredAt},
					},
				},
			},
			want: collectorCountReconciliation{
				RuntimeInstanceCount:        2,
				ReadinessEntryCount:         catalogCount + 1, // all catalog families unconfigured (including "aws") + 1 active "AWS"
				UnconfiguredFamilyCount:     catalogCount,
				RetiredDisabledSiblingCount: 1,
				SuppressedUnregisteredCount: 0,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			handler := &StatusHandler{StatusReader: fakeStatusReader{snapshot: tc.snapshot}}
			collectorsResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collectors", false)
			readinessResp, _ := fetchCollectorCountsPayload(t, handler, "/api/v0/status/collector-readiness", false)

			assertCollectorReconciliationInvariant(t, "collectors", collectorsResp.CollectorCounts)
			assertCollectorReconciliationInvariant(t, "readiness", readinessResp.CollectorCounts)
			if *collectorsResp.CollectorCounts != tc.want {
				t.Errorf("collectors collector_counts = %+v, want %+v", *collectorsResp.CollectorCounts, tc.want)
			}
			if *readinessResp.CollectorCounts != tc.want {
				t.Errorf("readiness collector_counts = %+v, want %+v", *readinessResp.CollectorCounts, tc.want)
			}
			if collectorsResp.Pagination.TotalCount != tc.want.RuntimeInstanceCount {
				t.Errorf("collectors pagination.total_count = %d, want %d", collectorsResp.Pagination.TotalCount, tc.want.RuntimeInstanceCount)
			}
			if readinessResp.Pagination.TotalCount != tc.want.ReadinessEntryCount {
				t.Errorf("readiness pagination.total_count = %d, want %d", readinessResp.Pagination.TotalCount, tc.want.ReadinessEntryCount)
			}
		})
	}
}

func TestCollectorInventoryCountsSkipsDuplicateCatalogEntriesAndReconcilesEntries(t *testing.T) {
	t.Parallel()

	catalog := []collector.CatalogEntry{
		{CollectorKind: "aws"},
		{CollectorKind: "aws"}, // duplicate kind must not double-count
		{CollectorKind: "jira"},
	}
	runtimes := []collector.RuntimeStatus{
		{InstanceID: "aws-1", CollectorKind: "aws", CoordinatorRegistered: true, Enabled: true, StatusCategory: collector.RuntimeCoordinatorManaged, Health: "observed"},
	}
	got := collectorInventoryCountsWithCatalog(runtimes, catalog)
	want := collectorCountReconciliation{
		RuntimeInstanceCount:    1,
		ReadinessEntryCount:     2, // 1 active aws + 1 unconfigured jira
		UnconfiguredFamilyCount: 1,
	}
	if got != want {
		t.Fatalf("collectorInventoryCountsWithCatalog = %+v, want %+v", got, want)
	}

	reconciled := reconcileCollectorCountsWithEntries(context.Background(), got, 5)
	if reconciled.ReadinessEntryCount != 5 {
		t.Fatalf("reconciled ReadinessEntryCount = %d, want 5", reconciled.ReadinessEntryCount)
	}
}
