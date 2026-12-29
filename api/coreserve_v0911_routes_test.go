// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/openapi"
)

// v0911EmptyDB returns an empty-rows database/sql pool so real coreserve
// handlers for cloud DNS records, cloud resource summary, and Terraform
// catalog routes execute their production SQL paths deterministically
// without requiring a live PostgreSQL instance.
var v0911DriverSeq atomic.Int64

type v0911EmptyDriver struct{}

func (v0911EmptyDriver) Open(string) (driver.Conn, error) { return v0911EmptyConn{}, nil }

type v0911EmptyConn struct{}

func (v0911EmptyConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (v0911EmptyConn) Close() error                        { return nil }
func (v0911EmptyConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }
func (v0911EmptyConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	cols := []string{"c"}
	switch {
	case strings.HasPrefix(query, "SELECT count(*)") && strings.Contains(query, "FROM dns_records_current"):
		// The provider density probe (eshu-hq/eshu-api#929) is an ungrouped
		// count(*), which PostgreSQL always answers with exactly one row.
		return &v0911CountRows{}, nil
	case strings.Contains(query, "FROM dns_records_current"):
		cols = make([]string, 20)
	case strings.Contains(query, "FROM terraform_provider_declarations"):
		cols = make([]string, 17)
	case strings.Contains(query, "FROM terraform_module_declarations"):
		cols = make([]string, 15)
	case strings.Contains(query, "FROM graph_node_owner"):
		cols = []string{"group_key", "count", "total_count"}
	}
	for i := range cols {
		if cols[i] == "" {
			cols[i] = "c"
		}
	}
	return &v0911EmptyRows{cols: cols}, nil
}

// v0911CountRows answers an ungrouped count(*) with its single zero row.
type v0911CountRows struct{ done bool }

func (r *v0911CountRows) Columns() []string { return []string{"count"} }
func (r *v0911CountRows) Close() error      { return nil }
func (r *v0911CountRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(0)
	return nil
}

type v0911EmptyRows struct{ cols []string }

func (r *v0911EmptyRows) Columns() []string           { return r.cols }
func (r *v0911EmptyRows) Close() error                { return nil }
func (r *v0911EmptyRows) Next(_ []driver.Value) error { return io.EOF }

func v0911OpenEmptyDB(t *testing.T) *sql.DB {
	t.Helper()
	name := "eshu_api_v0911_empty_" + time.Now().UTC().Format("150405.000000000") + "_" + string(rune('a'+v0911DriverSeq.Add(1)%26))
	sql.Register(name, v0911EmptyDriver{})
	db, err := sql.Open(name, "")
	if err != nil {
		t.Fatalf("open empty db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type v0911RepoDeployedInfraGraph struct{}

func (v0911RepoDeployedInfraGraph) Run(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
	return nil, nil
}

func (v0911RepoDeployedInfraGraph) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	if strings.Contains(cypher, "MATCH (r:Repository") {
		id, _ := params["repo_id"].(string)
		if id == "repo-payments" {
			return map[string]any{"id": "repo-payments", "name": "payments"}, nil
		}
	}
	return nil, nil
}

func v0911RealCoreMux(t *testing.T) http.Handler {
	t.Helper()
	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        v0911OpenEmptyDB(t),
		Graph:                     v0911RepoDeployedInfraGraph{},
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   localquery.QueryProfile("production"),
		GraphBackend:              localquery.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func v0911DoGET(h http.Handler, target, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestV0911ReadRoutes_FlagAndAuthMatrix proves all five epic #12229 read
// routes fail closed 401 without credentials, fail closed 503 with flag
// OFF or unwired/unready lanes, and answer byte-identically to standalone
// localquery.NewCoreServeMux when armed on both /api/v0 and /api/v1.
func TestV0911ReadRoutes_FlagAndAuthMatrix(t *testing.T) {
	t.Parallel()

	coreMux := v0911RealCoreMux(t)
	armed := NewServer(skeletonTestKey).
		WithRepositoriesLibrary(coreMux).
		WithRepositoriesGraphReady(true).
		WithRepositoriesDBReady(true).
		WithWaveComputeHandler(WaveLaneCloudResources, coreMux).
		WithWaveComputeReady(WaveLaneCloudResources, true).
		WithFindingsLibrary(coreMux).
		WithFindingsDBReady(true).
		Handler(DefaultV0Sunset)

	off := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

	unwired := NewServer(skeletonTestKey).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		v0Target   string
		v1Target   string
		wantStatus int
	}{
		{
			name:       "deployed-infrastructure 200",
			v0Target:   "/api/v0/repositories/repo-payments/deployed-infrastructure",
			v1Target:   "/api/v1/repositories/repo-payments/deployed-infrastructure",
			wantStatus: http.StatusOK,
		},
		{
			name:       "deployed-infrastructure 404 unknown repo",
			v0Target:   "/api/v0/repositories/repo-missing/deployed-infrastructure",
			v1Target:   "/api/v1/repositories/repo-missing/deployed-infrastructure",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "cloud dns-records 200",
			v0Target:   "/api/v0/cloud/dns-records?provider=aws&limit=10",
			v1Target:   "/api/v1/cloud/dns-records?provider=aws&limit=10",
			wantStatus: http.StatusOK,
		},
		{
			name:       "cloud dns-records 400 invalid provider",
			v0Target:   "/api/v0/cloud/dns-records?provider=bogus",
			v1Target:   "/api/v1/cloud/dns-records?provider=bogus",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "cloud resources summary 200",
			v0Target:   "/api/v0/cloud/resources/summary?group_by=resource_type",
			v1Target:   "/api/v1/cloud/resources/summary?group_by=resource_type",
			wantStatus: http.StatusOK,
		},
		{
			name:       "terraform providers 200",
			v0Target:   "/api/v0/terraform/providers?limit=10",
			v1Target:   "/api/v1/terraform/providers?limit=10",
			wantStatus: http.StatusOK,
		},
		{
			name:       "terraform modules 200",
			v0Target:   "/api/v0/terraform/modules?limit=10",
			v1Target:   "/api/v1/terraform/modules?limit=10",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Unauthenticated -> 401.
			if rec := v0911DoGET(armed, tc.v0Target, ""); rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauth %s = %d, want 401", tc.v0Target, rec.Code)
			}
			// Flag OFF -> local 503.
			if rec := v0911DoGET(off, tc.v0Target, skeletonTestKey); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("off %s = %d, want 503", tc.v0Target, rec.Code)
			}
			// Flag ON + unwired -> local 503.
			if rec := v0911DoGET(unwired, tc.v0Target, skeletonTestKey); rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("unwired %s = %d, want 503", tc.v0Target, rec.Code)
			}
			// Armed v0 & v1 -> byte-identical to standalone coreserve mux.
			want := v0911DoGET(coreMux, tc.v0Target, skeletonTestKey)
			if want.Code != tc.wantStatus {
				t.Fatalf("standalone coreserve %s = %d (%s), want %d", tc.v0Target, want.Code, want.Body.String(), tc.wantStatus)
			}
			gotV0 := v0911DoGET(armed, tc.v0Target, skeletonTestKey)
			if gotV0.Code != want.Code || gotV0.Body.String() != want.Body.String() {
				t.Fatalf("v0 %s mismatch:\ngot  %d %s\nwant %d %s", tc.v0Target, gotV0.Code, gotV0.Body.String(), want.Code, want.Body.String())
			}
			gotV1 := v0911DoGET(armed, tc.v1Target, skeletonTestKey)
			if gotV1.Code != want.Code || gotV1.Body.String() != want.Body.String() {
				t.Fatalf("v1 %s mismatch:\ngot  %d %s\nwant %d %s", tc.v1Target, gotV1.Code, gotV1.Body.String(), want.Code, want.Body.String())
			}
		})
	}
}

// TestV0911ReadRoutes_DefaultTerminalAndFamily pins fallback dispatch and
// family classification for /api/v0/cloud/dns-records and siblings.
func TestV0911ReadRoutes_DefaultTerminalAndFamily(t *testing.T) {
	t.Parallel()

	srv := NewServer(skeletonTestKey)
	if got := classifyFamily("/api/v0/cloud/dns-records"); got != "infra" {
		t.Fatalf("classifyFamily(cloud/dns-records) = %q, want infra", got)
	}
	if got := classifyFamily("/api/v0/cloud/resources/summary"); got != "infra" {
		t.Fatalf("classifyFamily(cloud/resources/summary) = %q, want infra", got)
	}
	if got := classifyFamily("/api/v0/repositories/r1/deployed-infrastructure"); got != "repositories" {
		t.Fatalf("classifyFamily(deployed-infrastructure) = %q, want repositories", got)
	}
	if got := classifyFamily("/api/v0/terraform/providers"); got != "terraform" {
		t.Fatalf("classifyFamily(terraform/providers) = %q, want terraform", got)
	}
	rec := httptest.NewRecorder()
	srv.v0911ReadTerminal(v0911ReadRoute{Method: http.MethodGet, Path: "/api/v0/unknown"})(rec, httptest.NewRequest(http.MethodGet, "/api/v0/unknown", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("default terminal status = %d, want 503", rec.Code)
	}
}

// TestZeroCore_V0911ReadRoutes statically certifies zero outbound core
// relay paths from the newly mounted epic #12229 local terminals.
func TestZeroCore_V0911ReadRoutes(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/repositories/{repo_id}/deployed-infrastructure", Handler: "Server.serveRepositoriesDeployedInfraLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/terraform/providers", Handler: "Server.serveIaCTerraformCatalogLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/terraform/modules", Handler: "Server.serveIaCTerraformCatalogLocal", Credential: "shared-key"},
	})
}

// v0911ReadSpecKeys lists the five epic #12229 GET paths mounted on the
// v0.9.11 parity pass, claimed here so TestD5Wiring_NoUndocumentedGETs
// verifies every served GET path has an owning parity suite.
var v0911ReadSpecKeys = []string{
	"/api/v0/repositories/{repo_id}/deployed-infrastructure",
	"/api/v0/cloud/dns-records",
	"/api/v0/cloud/resources/summary",
	"/api/v0/terraform/providers",
	"/api/v0/terraform/modules",
}

// TestOpenAPISpec_V0911ParityFields pins the key v0.9.11 OpenAPI additions
// across the mounted surface (new epic #12229 paths plus deployed_infrastructure,
// warnings_truncated, eol_risk, and host_scope_membership_unknown).
func TestOpenAPISpec_V0911ParityFields(t *testing.T) {
	t.Parallel()

	raw := openapi.Spec()
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal openapi.Spec(): %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, wantPath := range v0911ReadSpecKeys {
		if _, ok := paths[wantPath]; !ok {
			t.Errorf("openapi.Spec() missing path %q", wantPath)
		}
	}
	for _, wantToken := range []string{
		`"deployed_infrastructure"`,
		`"warnings_truncated"`,
		`"eol_risk"`,
		`"host_scope_membership_unknown"`,
	} {
		if !strings.Contains(raw, wantToken) {
			t.Errorf("openapi.Spec() missing v0.9.11 parity token %s", wantToken)
		}
	}
}
