// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudposture

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type livePostureTxQueryer struct {
	tx *sql.Tx
}

func (q livePostureTxQueryer) QueryContext(ctx context.Context, query string, args ...any) (db.Rows, error) {
	return q.tx.QueryContext(ctx, query, args...)
}

// TestPostureStoreCountRollupGroupsLive exercises CountRollupGroups against
// live PostgreSQL across all six groupBy dimensions (including the lateral
// account-environment join with and without scope filters) and an empty set.
func TestPostureStoreCountRollupGroupsLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("ESHU_POSTGRES_TEST_DSN"))
	}
	if dsn == "" {
		t.Skip("set ESHU_TEST_PG_DSN or ESHU_POSTGRES_TEST_DSN to run the live posture rollup count proof")
	}

	sqlDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open Postgres: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin isolated fixture: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
CREATE TEMP TABLE cloud_vulnerability_posture_current (
    scope_id text NOT NULL,
    provider text NOT NULL,
    source_service text NOT NULL,
    account_id text NOT NULL,
    region text NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    platform text NOT NULL DEFAULT '',
    eol_status text NOT NULL DEFAULT '',
    image_digest text NOT NULL DEFAULT '',
    exposure_tier text NOT NULL DEFAULT '',
    scan_status text NOT NULL DEFAULT 'ACTIVE',
    critical_count bigint NOT NULL DEFAULT 0,
    high_count bigint NOT NULL DEFAULT 0,
    medium_count bigint NOT NULL DEFAULT 0,
    low_count bigint NOT NULL DEFAULT 0,
    informational_count bigint NOT NULL DEFAULT 0,
    total_findings_count bigint NOT NULL DEFAULT 0,
    public_exploit_count bigint NOT NULL DEFAULT 0,
    critical_with_exploit_and_fix_count bigint NOT NULL DEFAULT 0,
    fix_os_update bigint NOT NULL DEFAULT 0,
    fix_kernel_reboot bigint NOT NULL DEFAULT 0,
    fix_app_dep bigint NOT NULL DEFAULT 0,
    no_fix_yet bigint NOT NULL DEFAULT 0
) ON COMMIT DROP;

CREATE TEMP TABLE cloud_account_metadata_current (
    scope_id text NOT NULL,
    provider text NOT NULL,
    account_id text NOT NULL,
    environment text NOT NULL,
    fencing_token bigint NOT NULL DEFAULT 0,
    observed_at timestamptz NOT NULL DEFAULT now()
) ON COMMIT DROP;

SET LOCAL search_path = pg_temp;

INSERT INTO cloud_account_metadata_current (scope_id, provider, account_id, environment, fencing_token, observed_at) VALUES
    ('scope-a', 'aws', '111111111111', 'PROD', 10, now()),
    ('scope-b', 'aws', '222222222222', 'NON-PROD', 10, now());

INSERT INTO cloud_vulnerability_posture_current (
    scope_id, provider, source_service, account_id, region, resource_type, resource_id,
    platform, eol_status, exposure_tier, scan_status, critical_count, high_count
) VALUES
    ('scope-a', 'aws', 'inspector2', '111111111111', 'us-east-1', 'aws_ec2_instance', 'i-1', 'AL2023', 'SUPPORTED', 'internet_exposed', 'ACTIVE', 2, 1),
    ('scope-a', 'aws', 'inspector2', '111111111111', 'us-east-1', 'aws_ec2_instance', 'i-2', 'UBUNTU_22_04', 'EOL', 'internal', 'ACTIVE', 1, 2),
    ('scope-b', 'aws', 'inspector2', '222222222222', 'us-west-2', 'aws_ecr_image', 'img-1', 'AL2023', 'SUPPORTED', 'public_via_lb', 'ACTIVE', 0, 3),
    ('scope-c', 'aws', 'inspector2', '333333333333', 'eu-west-1', 'aws_lambda_function', 'fn-1', '', '', '', 'ACTIVE', 0, 0);
`); err != nil {
		t.Fatalf("seed temp posture fixture: %v", err)
	}

	store := NewPostureReader(livePostureTxQueryer{tx: tx})

	wantUnfiltered := map[string]int{
		"platform":      3, // AL2023, UBUNTU_22_04, UNKNOWN
		"account_id":    3, // 111111111111, 222222222222, 333333333333
		"env":           3, // PROD, NON-PROD, UNKNOWN
		"resource_type": 3, // aws_ec2_instance, aws_ecr_image, aws_lambda_function
		"exposure_tier": 4, // internet_exposed, internal, public_via_lb, UNKNOWN
		"eol_status":    3, // SUPPORTED, EOL, UNKNOWN
	}
	for dim, wantCount := range wantUnfiltered {
		gotCount, err := store.CountRollupGroups(ctx, PostureFilter{}, dim)
		if err != nil {
			t.Fatalf("CountRollupGroups(%q) error = %v", dim, err)
		}
		groups, err := store.Rollup(ctx, PostureFilter{}, dim, 100)
		if err != nil {
			t.Fatalf("Rollup(%q) error = %v", dim, err)
		}
		if gotCount != wantCount || gotCount != len(groups) {
			t.Fatalf("dim=%q CountRollupGroups=%d len(Rollup)=%d, want %d", dim, gotCount, len(groups), wantCount)
		}
	}

	// Verify env join with scoped filter restricts account_metadata lookup to granted scopes.
	envScoped, err := store.CountRollupGroups(ctx, PostureFilter{ScopeIDs: []string{"scope-a", "scope-b"}}, "env")
	if err != nil {
		t.Fatalf("CountRollupGroups(env, scoped) error = %v", err)
	}
	if envScoped != 2 {
		t.Fatalf("CountRollupGroups(env, scoped) = %d, want 2 (PROD, NON-PROD)", envScoped)
	}

	// Verify env filter combined with non-env groupBy uses the lateral join cleanly.
	platProd, err := store.CountRollupGroups(ctx, PostureFilter{Environment: "prod"}, "platform")
	if err != nil {
		t.Fatalf("CountRollupGroups(platform, env=prod) error = %v", err)
	}
	if platProd != 2 {
		t.Fatalf("CountRollupGroups(platform, env=prod) = %d, want 2", platProd)
	}

	// Verify empty result set returns 0 across all 6 dimensions.
	emptyFilter := PostureFilter{AccountID: "999999999999"}
	for dim := range wantUnfiltered {
		gotCount, err := store.CountRollupGroups(ctx, emptyFilter, dim)
		if err != nil {
			t.Fatalf("CountRollupGroups(%q, empty) error = %v", dim, err)
		}
		if gotCount != 0 {
			t.Fatalf("CountRollupGroups(%q, empty) = %d, want 0", dim, gotCount)
		}
	}
}
