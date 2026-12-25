// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

const (
	wave3SSMHostSummaryPath      = "/api/v0/cloud/ssm-host-inventory/summary"
	wave3ComputePostureSummary   = "/api/v0/security/compute-posture/summary"
	wave3ComputePostureList      = "/api/v0/security/compute-posture"
	wave3RemediationProgressPath = "/api/v0/security/remediation/progress"
	wave3TAChecksSummaryPath     = "/api/v0/security/trusted-advisor/checks/summary"
	wave3TAChecksListPath        = "/api/v0/security/trusted-advisor/checks"
	wave3TAResourcesListPath     = "/api/v0/security/trusted-advisor/resources"
	wave3PrimaryScopeID          = "aws:123456789012:us-east-1"
	wave3IsolatedScopeID         = "aws:222222222222:us-west-2"
	wave3AccountID               = "123456789012"
)

// v0920Wave3ReadSpecKeys claims the seven new GET paths mounted in Wave 3
// (eshu#12458, parent 764a2ee1976d) for TestD5Wiring_NoUndocumentedGETs.
var v0920Wave3ReadSpecKeys = []string{
	wave3SSMHostSummaryPath,
	wave3ComputePostureSummary,
	wave3ComputePostureList,
	wave3RemediationProgressPath,
	wave3TAChecksSummaryPath,
	wave3TAChecksListPath,
	wave3TAResourcesListPath,
}

type wave3FakeDB struct {
	queries atomic.Int64
	tsOnce  sync.Once
	ts      time.Time
}

func (f *wave3FakeDB) scanTime() time.Time {
	f.tsOnce.Do(func() {
		f.ts = time.Now().UTC().Add(-1 * time.Hour).Truncate(time.Second)
	})
	return f.ts
}

func (f *wave3FakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f *wave3FakeDB) Driver() driver.Driver                        { return f }
func (f *wave3FakeDB) Open(string) (driver.Conn, error)             { return f, nil }
func (f *wave3FakeDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (f *wave3FakeDB) Close() error                                 { return nil }
func (f *wave3FakeDB) Begin() (driver.Tx, error)                    { return v0914FakeTx{}, nil }
func (f *wave3FakeDB) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return v0914FakeTx{}, nil
}

func wave3AllowsPrimaryScope(args []driver.NamedValue) bool {
	for _, arg := range args {
		s := fmt.Sprint(arg.Value)
		if strings.Contains(s, wave3IsolatedScopeID) && !strings.Contains(s, wave3PrimaryScopeID) {
			return false
		}
	}
	return true
}

func (f *wave3FakeDB) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	f.queries.Add(1)
	allowed := wave3AllowsPrimaryScope(args)
	ts := f.scanTime()
	snapDate := ts.Add(-10 * 24 * time.Hour).Truncate(24 * time.Hour)

	switch {
	case strings.Contains(query, "FROM cloud_vulnerability_posture_current"):
		return wave3PostureRows(query, allowed, ts), nil
	case strings.Contains(query, "FROM cloud_account_metadata_current"):
		return wave3AccountRows(allowed, ts), nil
	case strings.Contains(query, "FROM cloud_vulnerability_snapshots"):
		return wave3SnapshotRows(query, allowed, snapDate, ts), nil
	case strings.Contains(query, "FROM cloud_vulnerability_findings"):
		return wave3FindingRows(allowed, ts), nil
	case strings.Contains(query, "FROM cloud_trusted_advisor_checks_current"):
		return wave3TACheckRows(query, allowed, ts), nil
	case strings.Contains(query, "FROM cloud_trusted_advisor_resources_current"):
		return wave3TAResourceRows(query, allowed, ts), nil
	case strings.Contains(query, "FROM fact_records"):
		return wave3FactRows(query, allowed, ts), nil
	default:
		return &v0914FakeRows{cols: []string{"empty"}}, nil
	}
}

func wave3PostureRows(query string, allowed bool, ts time.Time) driver.Rows {
	if strings.Contains(query, "GROUP BY 1") {
		cols := []string{
			"group_key", "resource_count", "eol_count", "pub_exp_res", "fix_avail_res",
			"critical_count", "high_count", "medium_count", "low_count", "total_findings",
			"public_exploit_count", "fix_os_update", "fix_kernel_reboot", "fix_app_dep", "no_fix_yet",
		}
		if !allowed {
			return &v0914FakeRows{cols: cols}
		}
		return &v0914FakeRows{
			cols: cols,
			rows: [][]driver.Value{{
				"UBUNTU_18_04", int64(1), int64(1), int64(1), int64(1),
				int64(2), int64(3), int64(1), int64(0), int64(6),
				int64(1), int64(4), int64(1), int64(1), int64(0),
			}},
		}
	}
	if strings.Contains(query, "COUNT(*)::bigint") {
		cols := []string{
			"total_resources", "eol_resources", "with_public_exploit", "with_fix_available",
			"critical_count", "high_count", "medium_count", "low_count", "informational_count",
			"total_findings_count", "public_exploit_count", "critical_with_exploit_and_fix_count",
			"fix_os_update", "fix_kernel_reboot", "fix_app_dep", "no_fix_yet",
		}
		if !allowed {
			return &v0914FakeRows{
				cols: cols,
				rows: [][]driver.Value{{
					int64(0), int64(0), int64(0), int64(0),
					int64(0), int64(0), int64(0), int64(0), int64(0),
					int64(0), int64(0), int64(0),
					int64(0), int64(0), int64(0), int64(0),
				}},
			}
		}
		return &v0914FakeRows{
			cols: cols,
			rows: [][]driver.Value{{
				int64(1), int64(1), int64(1), int64(1),
				int64(2), int64(3), int64(1), int64(0), int64(0),
				int64(6), int64(1), int64(1),
				int64(4), int64(1), int64(1), int64(0),
			}},
		}
	}
	cols := []string{
		"scope_id", "provider", "source_service", "account_id", "region",
		"resource_type", "resource_id", "generation_id", "fencing_token", "resource_arn",
		"image_digest", "image_tags", "repository_name", "platform", "eol_status",
		"exposure_tier", "open_internet_ports", "scan_status", "scan_status_reason", "truncated",
		"critical_count", "high_count", "medium_count", "low_count", "informational_count",
		"total_findings_count", "public_exploit_count", "critical_with_exploit_and_fix_count",
		"fix_os_update", "fix_kernel_reboot", "fix_app_dep", "no_fix_yet",
		"last_scanned_at", "observed_at", "updated_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", "inspector2", wave3AccountID, "us-east-1",
			"AWS_EC2_INSTANCE", "i-0wave3prod01", "gen-1", int64(10), "arn:aws:ec2:us-east-1:123456789012:instance/i-0wave3prod01",
			"", []byte(`[]`), "", "UBUNTU_18_04", "EOL",
			"PUBLIC_DIRECT", []byte(`[443]`), "ACTIVE", "", false,
			int64(2), int64(3), int64(1), int64(0), int64(0),
			int64(6), int64(1), int64(1),
			int64(4), int64(1), int64(1), int64(0),
			ts, ts, ts,
		}},
	}
}

func wave3AccountRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "account_id", "alias", "environment",
		"org_unit_id", "org_unit_path", "status", "tags", "generation_id",
		"fencing_token", "observed_at", "updated_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", wave3AccountID, "prod-app", "PROD",
			"ou-1234", "/root/prod", "ACTIVE", []byte(`{"env":"prod"}`), "gen-1",
			int64(10), ts, ts,
		}},
	}
}

func wave3SnapshotRows(query string, allowed bool, snapDate, ts time.Time) driver.Rows {
	if strings.Contains(query, "SELECT DISTINCT snapshot_date") {
		cols := []string{"snapshot_date"}
		if !allowed {
			return &v0914FakeRows{cols: cols}
		}
		return &v0914FakeRows{cols: cols, rows: [][]driver.Value{{snapDate}}}
	}
	cols := []string{
		"scope_id", "snapshot_date", "provider", "source_service", "account_id",
		"region", "resource_type", "resource_id", "cve_id", "package_name",
		"finding_key", "installed_version", "fixed_version", "scan_status", "truncated",
		"resource_active", "severity_label", "fix_available", "exploit_available", "platform",
		"image_digest", "generation_id", "last_scanned_at", "captured_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, snapDate, "aws", "inspector2", wave3AccountID,
			"us-east-1", "AWS_EC2_INSTANCE", "i-0wave3prod01", "CVE-2025-12345", "openssl",
			"fk-1", "3.0.10", "3.0.15", "ACTIVE", false,
			true, "CRITICAL", true, true, "UBUNTU_18_04",
			"", "gen-1", ts, ts,
		}},
	}
}

func wave3FindingRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "source_service", "dedup_key", "finding_id",
		"finding_type", "title", "account_id", "region", "resource_type",
		"resource_id", "resource_arn", "image_digest", "image_tags", "repository_name",
		"platform", "cve_id", "package_name", "installed_version", "fixed_version",
		"remediation_action", "severity_label", "severity_score", "fix_available", "exploit_available",
		"epss_score", "record_state", "archived_count", "first_seen_at", "last_seen_at",
		"generation_id", "fencing_token", "observed_at", "updated_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", "inspector2", "dk-1", "insp-finding-1",
			"PACKAGE_VULNERABILITY", "CVE-2025-99999 in curl", wave3AccountID, "us-east-1", "AWS_EC2_INSTANCE",
			"i-0wave3prod01", "arn:aws:ec2:us-east-1:123456789012:instance/i-0wave3prod01", "", []byte(`[]`), "",
			"UBUNTU_18_04", "CVE-2025-99999", "curl", "7.88.0", "8.4.0",
			"apt-get install curl", "HIGH", 8.2, true, false,
			0.12, "ACTIVE", int64(0), ts, ts,
			"gen-1", int64(10), ts, ts,
		}},
	}
}

func wave3TACheckRows(query string, allowed bool, ts time.Time) driver.Rows {
	if strings.Contains(query, "GROUP BY 1") {
		cols := []string{"group_key", "check_count", "error_count", "warning_count", "ok_count", "suppressed_count"}
		if !allowed {
			return &v0914FakeRows{cols: cols}
		}
		return &v0914FakeRows{
			cols: cols,
			rows: [][]driver.Value{{"ERROR", int64(1), int64(2), int64(0), int64(3), int64(0)}},
		}
	}
	if strings.Contains(query, "SUM(CASE WHEN status = 'ERROR'") {
		cols := []string{
			"total_checks", "error_checks", "warning_checks", "ok_checks",
			"total_error_resources", "total_warn_resources", "total_ok_resources", "total_suppressed",
		}
		if !allowed {
			return &v0914FakeRows{
				cols: cols,
				rows: [][]driver.Value{{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)}},
			}
		}
		return &v0914FakeRows{
			cols: cols,
			rows: [][]driver.Value{{int64(1), int64(1), int64(0), int64(0), int64(2), int64(0), int64(3), int64(0)}},
		}
	}
	cols := []string{
		"scope_id", "provider", "dedup_key", "account_id", "region",
		"check_id", "recommendation_arn", "name", "status", "source",
		"aws_service", "category", "pillars", "description", "recommended_action",
		"error_count", "warning_count", "ok_count", "suppressed_count", "console_url",
		"last_updated_at", "generation_id", "fencing_token", "observed_at", "updated_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", "ta-check-1", wave3AccountID, "us-east-1",
			"chk-sg-open", "arn:aws:trustedadvisor::123456789012:recommendation/chk-sg-open",
			"Security Groups - Unrestricted Access", "ERROR", "ta_check",
			"ec2", "security", []byte(`["security"]`), "Overly permissive ingress", "Restrict CIDR",
			int64(2), int64(0), int64(3), int64(0), "https://console.aws.amazon.com/trustedadvisor",
			ts, "gen-1", int64(10), ts, ts,
		}},
	}
}

func wave3TAResourceRows(query string, allowed bool, ts time.Time) driver.Rows {
	if strings.Contains(query, "SELECT COUNT(*)::bigint") {
		cols := []string{"count"}
		if !allowed {
			return &v0914FakeRows{cols: cols, rows: [][]driver.Value{{int64(0)}}}
		}
		return &v0914FakeRows{cols: cols, rows: [][]driver.Value{{int64(1)}}}
	}
	cols := []string{
		"scope_id", "provider", "dedup_key", "account_id", "region",
		"check_id", "recommendation_arn", "resource_id", "target_resource_id", "resource_type",
		"resource_arn", "status", "source", "aws_service", "exclusion_status",
		"is_excluded", "correlation_anchors", "metadata", "last_updated_at",
		"generation_id", "fencing_token", "observed_at", "updated_at",
	}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", "ta-res-1", wave3AccountID, "us-east-1",
			"chk-sg-open", "arn:aws:trustedadvisor::123456789012:recommendation/chk-sg-open",
			"res-1", "sg-0abc1234", "aws_security_group",
			"arn:aws:ec2:us-east-1:123456789012:security-group/sg-0abc1234",
			"ERROR", "ta_check", "ec2", "", false,
			[]byte(`["sg-0abc1234"]`), []byte(`{"port":"22"}`), ts,
			"gen-1", int64(10), ts, ts,
		}},
	}
}

func wave3FactRows(query string, allowed bool, ts time.Time) driver.Rows {
	if strings.Contains(query, "reducer_aws_cloud_runtime_drift_finding") {
		return &v0914FakeRows{cols: []string{"scope_id", "observed_at", "payload"}}
	}
	cols := []string{"fact_id", "scope_id", "schema_version", "payload"}
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	if strings.Contains(query, "work_item.record") {
		return &v0914FakeRows{
			cols: cols,
			rows: [][]driver.Value{{
				"fact-wi-1", wave3PrimaryScopeID, "work_item.record.v1",
				[]byte(`{"provider":"jira","provider_work_item_id":"10001","work_item_key":"SEC-42","project_key":"SEC","summary":"Patch CVE-2025-12345 on i-0wave3prod01","status_name":"Done","status_category":"done","updated_at":"2026-12-09T00:00:00Z"}`),
			}},
		}
	}
	return &v0914FakeRows{cols: cols}
}

func newWave3SecurityCoreMux(t *testing.T, db *wave3FakeDB, scoped localquery.ScopedTokenResolver) (http.Handler, localquery.CoreServeDeps) {
	t.Helper()
	sqlDB := sql.OpenDB(db)
	t.Cleanup(func() { _ = sqlDB.Close() })
	deps := localquery.CoreServeDeps{
		DB:                        sqlDB,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       scoped,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackendNeo4j,
	}
	mux, err := localquery.NewCoreServeMux(deps)
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux, deps
}

func newWave3SSMWorldWithEOL() *cloudPopulatedWorld {
	w := newCloudPopulatedWorld()
	recent := time.Now().UTC().Add(-1 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	w.ssmFacts = append(w.ssmFacts, cloudSSMFactRow{
		factID: "fact-ssm-plat-eol", factKind: "aws_ssm_host_platform",
		scopeID: "aws:123456789012", generationID: "gen-aws-1",
		payload: map[string]any{
			"partition": "aws", "account_id": "123456789012", "region": "us-east-1", "instance_id": "i-0eol3333",
			"resource_type": "AWS::EC2::Instance", "source_type": "describe_instance_information",
			"observation_time": recent,
			"platform_type":    "Linux", "platform_name": "Ubuntu", "platform_version": "18.04",
		},
	})
	w.ssmPlats = append(w.ssmPlats, map[string]any{
		"uid": "ssm-plat:i-0eol3333:dii", "partition": "aws", "account_id": "123456789012",
		"region": "us-east-1", "instance_id": "i-0eol3333", "scope_id": "aws:123456789012",
		"generation_id": "gen-aws-1", "source_type": "describe_instance_information",
		"platform_type": "Linux", "platform_name": "Ubuntu", "platform_version": "18.04",
		"observation_time": recent,
	})
	return w
}
