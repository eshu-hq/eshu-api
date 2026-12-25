// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudposture

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestPartialIndexPredicatesInAllListBuilders(t *testing.T) {
	t.Parallel()

	pSQL, _ := buildPostureListSQL(PostureFilter{
		Platform: "AMAZON_LINUX_2023", ImageDigest: "sha256:abc", ExposureTier: "internet_exposed",
	})
	for _, want := range []string{
		"AND platform <> '' AND platform = $",
		"AND image_digest <> '' AND image_digest = $",
		"AND exposure_tier <> '' AND exposure_tier = $",
	} {
		if !strings.Contains(pSQL, want) {
			t.Errorf("posture SQL missing partial-index guard %q:\n%s", want, pSQL)
		}
	}

	sSQL, _ := buildSnapshotListSQL(SnapshotFilter{CVEID: "CVE-2026-0001"})
	if !strings.Contains(sSQL, "AND cve_id <> '' AND cve_id = $") {
		t.Errorf("snapshot SQL missing partial-index guard:\n%s", sSQL)
	}

	fSQL, _ := buildFindingListSQL(FindingFilter{
		ResourceID: "i-1", ImageDigest: "sha256:abc", CVEID: "CVE-2026-0001", PackageName: "openssl",
	})
	for _, want := range []string{
		"AND resource_id <> '' AND resource_id = $",
		"AND image_digest <> '' AND image_digest = $",
		"AND cve_id <> '' AND cve_id = $",
		"AND package_name <> '' AND package_name = $",
	} {
		if !strings.Contains(fSQL, want) {
			t.Errorf("finding SQL missing partial-index guard %q:\n%s", want, fSQL)
		}
	}

	cSQL, _ := buildTACheckListSQL(TrustedAdvisorCheckFilter{AWSService: "s3"})
	if !strings.Contains(cSQL, "AND aws_service <> '' AND aws_service = $") {
		t.Errorf("TA check SQL missing partial-index guard:\n%s", cSQL)
	}

	rSQL, _ := buildTAResourceListSQL(TrustedAdvisorResourceFilter{
		TargetResourceID: "bucket-1", ResourceARN: "arn:aws:s3:::bucket-1",
	})
	for _, want := range []string{
		"AND target_resource_id <> '' AND target_resource_id = $",
		"AND resource_arn <> '' AND resource_arn = $",
	} {
		if !strings.Contains(rSQL, want) {
			t.Errorf("TA resource SQL missing partial-index guard %q:\n%s", want, rSQL)
		}
	}

	aSQL, _ := buildAccountMetadataListSQL(AccountMetadataFilter{OrgUnitID: "ou-1234"})
	if !strings.Contains(aSQL, "AND org_unit_id <> '' AND org_unit_id = $") {
		t.Errorf("account SQL missing partial-index guard:\n%s", aSQL)
	}
}

func TestAccountMetadataGetByAccountIDGuardsAndOrder(t *testing.T) {
	t.Parallel()

	t.Run("empty account_id returns not found without querying DB", func(t *testing.T) {
		t.Parallel()
		fdb := &fakeDB{}
		store := NewAccountMetadataStore(fdb)
		for _, id := range []string{"", "   ", "\t\n"} {
			row, found, err := store.GetByAccountID(context.Background(), []string{"s-1"}, "aws", id)
			if err != nil || found || row.AccountID != "" {
				t.Fatalf("GetByAccountID(%q) = (%+v, %v, %v), want (zero, false, nil)", id, row, found, err)
			}
		}
		if len(fdb.queryCalls) != 0 {
			t.Fatalf("empty accountID must not query DB; got %d queries", len(fdb.queryCalls))
		}
	})

	t.Run("non-empty account_id orders by freshness", func(t *testing.T) {
		t.Parallel()
		fdb := &fakeDB{}
		store := NewAccountMetadataStore(fdb)
		_, found, err := store.GetByAccountID(context.Background(), []string{"s-1", "s-2"}, "aws", "123456789012")
		if err != nil || found {
			t.Fatalf("GetByAccountID() = (%v, %v), want (false, nil)", found, err)
		}
		if len(fdb.queryCalls) != 1 {
			t.Fatalf("expected 1 query, got %d", len(fdb.queryCalls))
		}
		q := fdb.queryCalls[0]
		if !strings.Contains(q, "WHERE account_id = $1") ||
			!strings.Contains(q, "ORDER BY fencing_token DESC, observed_at DESC, scope_id ASC") ||
			!strings.Contains(q, "LIMIT 1") {
			t.Fatalf("unexpected GetByAccountID SQL:\n%s", q)
		}
	})
}

func TestResolvePruneFenceMissingWatermarkAndQuerySummary(t *testing.T) {
	t.Parallel()

	t.Run("missing watermark skips prune across all fence sources", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name        string
			hasToken    bool
			token       int64
			commitFence sql.NullInt64
			isActive    bool
		}{
			{name: "batch_source", hasToken: true, token: 10, isActive: true},
			{name: "commit_fence_source", hasToken: false, commitFence: sql.NullInt64{Int64: 20, Valid: true}, isActive: true},
			{name: "generation_watermark_source", hasToken: false, isActive: true},
		}
		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				tx := &fakeTx{commitFence: tc.commitFence, watermark: sql.NullTime{Valid: false}}
				fence, err := resolvePruneFence(context.Background(), tx, "scope-1", "gen-1", tc.hasToken, tc.token, time.Time{}, tc.isActive)
				if err != nil {
					t.Fatalf("resolvePruneFence() error = %v", err)
				}
				if !fence.skip {
					t.Fatalf("resolvePruneFence() = %+v, want skip=true when watermark is zero", fence)
				}
			})
		}
	})

	t.Run("query summary propagates to upsert fence lookup and prune", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		tx := &fakeTx{
			activeGen:  sql.NullString{String: "gen-1", Valid: true},
			watermark:  sql.NullTime{Time: now, Valid: true},
			insertRows: 1,
			pruneRows:  1,
		}
		store := NewPostureStore(&fakeDB{tx: tx})
		_, err := store.ReplaceScopeGeneration(context.Background(), PostureGenerationWrite{
			ScopeID: "aws:123456789012:us-east-1", GenerationID: "gen-1", Complete: true,
			Rows: []PostureRow{{
				Provider: "aws", SourceService: "inspector2", AccountID: "123456789012",
				Region: "us-east-1", ResourceType: "aws_ec2_instance", ResourceID: "i-1",
				ScanStatus: "ACTIVE", ObservedAt: now,
			}},
		})
		if err != nil {
			t.Fatalf("ReplaceScopeGeneration() error = %v", err)
		}
		const wantSummary = "cloud_vulnerability_posture.replace_scope_generation"
		for i, s := range tx.execSummaries {
			if s != wantSummary {
				t.Errorf("execSummaries[%d] = %q, want %q", i, s, wantSummary)
			}
		}
		for i, s := range tx.querySummaries {
			if s != wantSummary {
				t.Errorf("querySummaries[%d] = %q, want %q", i, s, wantSummary)
			}
		}
	})

	t.Run("nullableFloat64String preserves full precision", func(t *testing.T) {
		t.Parallel()
		v := 0.123456789
		if got := nullableFloat64String(&v); got != "0.123456789" {
			t.Fatalf("nullableFloat64String(%v) = %q, want %q", v, got, "0.123456789")
		}
	})
}

func TestNormalizeSnapshotRowsTrimmingAndPKDistinction(t *testing.T) {
	t.Parallel()
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	scanned := time.Date(2026, 12, 10, 11, 30, 0, 0, time.UTC)
	rows, err := normalizeSnapshotRows([]SnapshotRow{
		{
			ScopeID: " scope-1 ", SnapshotDate: day,
			Provider: " aws ", SourceService: " inspector2 ",
			AccountID: " 123456789012 ", Region: " us-east-1 ",
			ResourceType: " aws_ec2_instance ", ResourceID: " i-1 ",
			CVEID: " CVE-2026-0001 ", PackageName: " openssl ", FindingKey: " fk-1 ",
			ScanStatus: " ACTIVE ", Truncated: true, LastScannedAt: &scanned,
		},
		// Same identity after trimming -> deduplicated
		{
			ScopeID: "scope-1", SnapshotDate: day,
			Provider: "aws", SourceService: "inspector2",
			AccountID: "123456789012", Region: "us-east-1",
			ResourceType: "aws_ec2_instance", ResourceID: "i-1",
			CVEID: "CVE-2026-0001", PackageName: "openssl", FindingKey: "fk-1",
			ScanStatus: "INACTIVE",
		},
		// Distinct finding_key -> kept
		{
			ScopeID: "scope-1", SnapshotDate: day,
			Provider: "aws", SourceService: "inspector2",
			AccountID: "123456789012", Region: "us-east-1",
			ResourceType: "aws_ec2_instance", ResourceID: "i-1",
			CVEID: "CVE-2026-0001", PackageName: "openssl", FindingKey: "fk-2",
			ScanStatus: "ACTIVE",
		},
		// Distinct source_service -> kept
		{
			ScopeID: "scope-1", SnapshotDate: day,
			Provider: "aws", SourceService: "securityhub",
			AccountID: "123456789012", Region: "us-east-1",
			ResourceType: "aws_ec2_instance", ResourceID: "i-1",
			CVEID: "CVE-2026-0001", PackageName: "openssl", FindingKey: "fk-1",
			ScanStatus: "ACTIVE",
		},
	})
	if err != nil {
		t.Fatalf("normalizeSnapshotRows() error = %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("len(rows) = %d, want 3 (dedup trimmed duplicate, keep distinct finding_key and source_service)", len(rows))
	}
	if rows[0].Provider != "aws" || rows[0].SourceService != "inspector2" ||
		rows[0].CVEID != "CVE-2026-0001" || rows[0].PackageName != "openssl" ||
		rows[0].FindingKey != "fk-1" || rows[0].ScanStatus != "ACTIVE" ||
		!rows[0].Truncated || rows[0].LastScannedAt == nil || !rows[0].LastScannedAt.Equal(scanned) {
		t.Fatalf("unexpected normalized row[0]: %+v", rows[0])
	}
}
