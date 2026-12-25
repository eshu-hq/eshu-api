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
	readModelPrimaryRepoID  = "repository:r_readmodel_primary"
	readModelIsolatedRepoID = "repository:r_readmodel_isolated"
	readModelScopeID        = "git-repository-scope:readmodel-primary"
)

// v0920ReadModelReadSpecKeys claims the five migration 497 read-model GET
// paths (eshu#12257/#12258/#12259, parent 0b4b268b930b) for
// TestD5Wiring_NoUndocumentedGETs.
var v0920ReadModelReadSpecKeys = []string{
	supplyChainSBOMComponentsPath,
	supplyChainCodeScanningAlertsPath,
	supplyChainSecretScanningAlertsPath,
	cicdRunsPath,
	cicdDeploymentsPath,
}

// readModelForbiddenSecretColumns are column or field names that would carry
// raw secret material, matched snippets, SARIF messages, or free-text
// comments. The secret-scanning projection must never reference one.
var readModelForbiddenSecretColumns = []string{
	"secret_value", "raw_secret", "snippet", "message", "comment", "sarif",
}

// readModelFakeDB is a database/sql driver that answers the four migration
// 497 read-model tables with one primary-repository row each. It returns
// no rows when the bound arguments carry only the isolated repository
// grant, so scoped-token isolation is observable from the response.
type readModelFakeDB struct {
	queries atomic.Int64
	mu      sync.Mutex
	seen    []string
}

func (f *readModelFakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f *readModelFakeDB) Driver() driver.Driver                        { return f }
func (f *readModelFakeDB) Open(string) (driver.Conn, error)             { return f, nil }
func (f *readModelFakeDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (f *readModelFakeDB) Close() error                                 { return nil }
func (f *readModelFakeDB) Begin() (driver.Tx, error)                    { return v0914FakeTx{}, nil }

func (f *readModelFakeDB) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return v0914FakeTx{}, nil
}

// queriesWith returns the recorded statements that contain sub.
func (f *readModelFakeDB) queriesWith(sub string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, q := range f.seen {
		if strings.Contains(q, sub) {
			out = append(out, q)
		}
	}
	return out
}

func readModelAllowsPrimary(args []driver.NamedValue) bool {
	for _, arg := range args {
		s := fmt.Sprint(arg.Value)
		if strings.Contains(s, readModelIsolatedRepoID) && !strings.Contains(s, readModelPrimaryRepoID) {
			return false
		}
	}
	return true
}

func (f *readModelFakeDB) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	f.queries.Add(1)
	f.mu.Lock()
	f.seen = append(f.seen, query)
	f.mu.Unlock()
	allowed := readModelAllowsPrimary(args)
	ts := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	switch {
	case strings.Contains(query, "FROM security_scanning_alert_coverage_current"):
		// The v0.9.24 bounded-coverage omission read (migration 534)
		// embeds an EXISTS over security_scanning_alerts_current, so it
		// must dispatch before the alert cases below. Zero rows = the
		// latest generation collected completely, no omission.
		return &v0914FakeRows{cols: []string{
			"scope_id", "alert_kind", "provider", "generation_id",
			"coverage_state", "truncated", "incomplete_reasons", "observed_at",
		}}, nil
	case strings.Contains(query, "FROM sbom_components_current"):
		return readModelSBOMRows(allowed, ts), nil
	case strings.Contains(query, "FROM security_scanning_alerts_current") && strings.Contains(query, "secret_type_display_name"):
		return readModelSecretRows(allowed, ts), nil
	case strings.Contains(query, "FROM security_scanning_alerts_current"):
		return readModelCodeRows(allowed, ts), nil
	case strings.Contains(query, "FROM cicd_runs_current"):
		return readModelRunRows(allowed, ts), nil
	case strings.Contains(query, "FROM cicd_deployments_current"):
		return readModelDeploymentRows(allowed, ts), nil
	default:
		return &v0914FakeRows{cols: []string{"empty"}}, nil
	}
}

func readModelRowsOrEmpty(cols []string, allowed bool, row []driver.Value) driver.Rows {
	if !allowed {
		return &v0914FakeRows{cols: cols}
	}
	return &v0914FakeRows{cols: cols, rows: [][]driver.Value{row}}
}

func readModelSBOMRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "document_id", "component_key", "fact_id", "component_id",
		"purl", "package_name", "ecosystem", "version", "licenses",
		"package_id", "cpe", "component_type", "dependency_scope", "supplier_name",
		"subject_digest", "repository_ids", "workload_ids", "observed_at",
	}
	return readModelRowsOrEmpty(cols, allowed, []driver.Value{
		readModelScopeID, "doc-sbom-1", "comp-left-pad", "fact-sbom-1", "pkg:npm/left-pad@1.3.0",
		"pkg:npm/left-pad@1.3.0", "left-pad", "npm", "1.3.0", "{MIT}",
		"npm:left-pad", "", "library", "required", "left-pad maintainers",
		"sha256:readmodel", "{" + readModelPrimaryRepoID + "}", "{workload:readmodel-api}", ts,
	})
}

func readModelCodeRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "repository_id", "repository_name", "alert_key",
		"fact_id", "provider_repository_id", "provider_alert_id", "provider_alert_number",
		"state", "severity", "rule_id", "rule_name", "rule_severity",
		"cwes", "tool_name", "tool_version", "category", "dismissed_reason",
		"file_path", "start_line", "end_line", "commit_sha", "ref",
		"source_url", "provider_created_at", "provider_updated_at", "closed_at", "observed_at",
	}
	return readModelRowsOrEmpty(cols, allowed, []driver.Value{
		readModelScopeID, "github", readModelPrimaryRepoID, "readmodel-primary", "cs-101",
		"fact-cs-1", "gh-repo-1", "101", int64(101),
		"open", "high", "js/sql-injection", "SQL injection", "error",
		"{CWE-89}", "CodeQL", "2.19.0", "javascript", "",
		"src/db.js", int64(12), int64(14), "abc123", "refs/heads/main",
		"https://example.invalid/code-scanning/101", ts, ts, nil, ts,
	})
}

func readModelSecretRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "repository_id", "repository_name", "alert_key",
		"fact_id", "provider_repository_id", "provider_alert_id", "provider_alert_number",
		"state", "secret_type", "secret_type_display_name", "validity", "resolution",
		"push_protection_bypassed", "publicly_leaked", "multi_repo", "location_type",
		"file_path", "start_line", "end_line", "commit_sha", "ref",
		"source_url", "provider_created_at", "provider_updated_at", "closed_at", "observed_at",
	}
	return readModelRowsOrEmpty(cols, allowed, []driver.Value{
		readModelScopeID, "github", readModelPrimaryRepoID, "readmodel-primary", "ss-7",
		"fact-ss-1", "gh-repo-1", "7", int64(7),
		"open", "aws_access_key_id", "AWS Access Key ID", "active", "",
		false, false, nil, "commit",
		"config/settings.yml", int64(3), int64(3), "def456", "refs/heads/main",
		"https://example.invalid/secret-scanning/7", ts, ts, nil, ts,
	})
}

func readModelRunRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "run_id", "run_attempt", "fact_id",
		"run_number", "repository_id", "provider_repository_id", "workflow_name", "workflow_id",
		"workflow_path", "event", "status", "result", "branch",
		"commit_sha", "environment", "actor", "triggering_actor", "url",
		"started_at", "provider_updated_at", "observed_at",
	}
	return readModelRowsOrEmpty(cols, allowed, []driver.Value{
		readModelScopeID, "github_actions", "run-9001", "1", "fact-run-1",
		"42", readModelPrimaryRepoID, "gh-repo-1", "deploy", "wf-1",
		".github/workflows/deploy.yml", "push", "completed", "success", "main",
		"abc123", "production", "octo", "octo", "https://example.invalid/runs/9001",
		ts, ts, ts,
	})
}

func readModelDeploymentRows(allowed bool, ts time.Time) driver.Rows {
	cols := []string{
		"scope_id", "provider", "deployment_id", "fact_id", "repository_id",
		"environment", "original_environment", "commit_sha", "branch", "task",
		"status", "status_id", "production_environment", "transient_environment", "environment_url",
		"log_url", "provider_created_at", "provider_updated_at", "observed_at",
	}
	return readModelRowsOrEmpty(cols, allowed, []driver.Value{
		readModelScopeID, "github", "dep-77", "fact-dep-1", readModelPrimaryRepoID,
		"production", "production", "abc123", "main", "deploy",
		"success", "st-1", true, false, "https://example.invalid/app",
		"https://example.invalid/logs/77", ts, ts, ts,
	})
}

// newReadModelCoreMux builds the pinned coreserve library mux over the fake
// read-model database, exactly as the supply-chain and CI/CD boots build
// their library muxes over a probed reader pool.
func newReadModelCoreMux(t *testing.T, db *readModelFakeDB, scoped localquery.ScopedTokenResolver) (http.Handler, localquery.CoreServeDeps) {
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
