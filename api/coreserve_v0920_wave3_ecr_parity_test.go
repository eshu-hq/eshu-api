// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

type wave3ECRFakeDB struct{}

func (f *wave3ECRFakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f *wave3ECRFakeDB) Driver() driver.Driver                        { return f }
func (f *wave3ECRFakeDB) Open(string) (driver.Conn, error)             { return f, nil }
func (f *wave3ECRFakeDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (f *wave3ECRFakeDB) Close() error                                 { return nil }
func (f *wave3ECRFakeDB) Begin() (driver.Tx, error)                    { return v0914FakeTx{}, nil }
func (f *wave3ECRFakeDB) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return v0914FakeTx{}, nil
}

func (f *wave3ECRFakeDB) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	ts := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	if strings.Contains(query, "FROM cloud_account_metadata") {
		return wave3AccountRows(true, ts), nil
	}
	if strings.Contains(query, "COUNT(*)::bigint") {
		return wave3PostureRows(query, true, ts), nil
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
	return &v0914FakeRows{
		cols: cols,
		rows: [][]driver.Value{{
			wave3PrimaryScopeID, "aws", "inspector2", wave3AccountID, "us-east-1",
			"aws_ecr_image", "app@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"gen-1", int64(10), "arn:aws:ecr:us-east-1:123456789012:repository/app/sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			[]byte(`["v1"]`), "app", "DEBIAN_12", "",
			"", []byte(`[]`), "ACTIVE", "", false,
			int64(1), int64(0), int64(0), int64(0), int64(0),
			int64(1), int64(1), int64(1),
			int64(1), int64(0), int64(0), int64(0),
			ts, ts, ts,
		}},
	}, nil
}

type wave3ECRGraphStub struct {
	calls int
}

func (g *wave3ECRGraphStub) Run(_ context.Context, cypher string, _ map[string]any) ([]map[string]any, error) {
	g.calls++
	if strings.Contains(cypher, "KubernetesWorkload") {
		return nil, nil
	}
	return []map[string]any{{
		"image_digest":        "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"kind":                "aws_ecs_task",
		"workload_uid":        "cloud:ecs:task-1",
		"state":               "RUNNING",
		"exposure_tier":       "PUBLIC-DIRECT+REACHABLE",
		"open_internet_ports": []any{int64(443)},
	}}, nil
}

func (g *wave3ECRGraphStub) RunSingle(context.Context, string, map[string]any) (map[string]any, error) {
	return nil, nil
}

func TestV0920Wave3ComputePosture_ECRRuntimeGraphWiring(t *testing.T) {
	t.Parallel()

	sqlDB := sql.OpenDB(&wave3ECRFakeDB{})
	t.Cleanup(func() { _ = sqlDB.Close() })

	graph := &wave3ECRGraphStub{}
	coreMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        sqlDB,
		Graph:                     graph,
		GraphBackend:              coreserve.GraphBackendNeo4j,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}

	srv := NewServer(skeletonTestKey).
		WithSupplyChainCompute(true).
		WithSupplyChainLibrary(coreMux).
		WithSupplyChainStoreReady(true)
	handler := srv.Handler(DefaultV0Sunset)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/security/compute-posture?resource_type=aws_ecr_image", nil)
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("Accept", EnvelopeMIME)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET compute-posture = %d %s, want 200", rec.Code, body)
	}
	if graph.calls == 0 {
		t.Fatalf("expected GraphECRRuntimeReferenceReader to query Graph, got 0 calls")
	}
	if strings.Contains(body, "enrichment_unconfigured") {
		t.Fatalf("unexpected enrichment_unconfigured omission when Graph is wired: %s", body)
	}
	if !strings.Contains(body, `"PUBLIC-DIRECT+REACHABLE"`) {
		t.Fatalf("expected derived PUBLIC-DIRECT+REACHABLE exposure tier in %s", body)
	}
}
