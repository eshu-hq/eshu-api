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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// v0914ReadSpecKeys claims the four new GET paths mounted in Wave 2A
// (go/coreserve v0.9.14) for TestD5Wiring_NoUndocumentedGETs.
var v0914ReadSpecKeys = []string{
	securityFindingsSummaryPath,
	securityCVECorrelationPath,
	securityPosturePath,
	securityRemediationTopPath,
}

type v0914FakeGraph struct{ calls atomic.Int64 }

func (g *v0914FakeGraph) Run(_ context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	g.calls.Add(1)
	if allowed, ok := params["allowed_scope_ids"].([]string); ok && !slices.Contains(allowed, "scope-prod") {
		return nil, nil
	}
	switch {
	case strings.Contains(cypher, "RETURN group_key AS key"):
		return []map[string]any{{
			"key": "HIGH", "count": int64(2), "critical_count": int64(0), "high_count": int64(2),
			"medium_count": int64(0), "low_count": int64(0), "info_count": int64(0),
			"exploit_available_count": int64(1), "fix_available_count": int64(1), "cross_tool_deduped_count": int64(0),
			"total_findings": int64(2), "total_groups": int64(1),
		}}, nil
	case strings.Contains(cypher, "AS cross_tool"):
		return []map[string]any{{
			"source_service": "inspector", "severity_label": "CRITICAL",
			"total": int64(1), "exploit_available": int64(1), "fix_available": int64(1), "cross_tool": int64(0),
		}}, nil
	case strings.Contains(cypher, "MATCH (f:CloudSecurityFinding)"):
		return []map[string]any{{
			"uid": "csf:aws:123456789012:us-east-1:insp-1", "provider": "aws",
			"source_service": "inspector", "source_services": []any{"inspector"},
			"account_id": "123456789012", "region": "us-east-1", "finding_id": "insp-1",
			"finding_type": "PACKAGE_VULNERABILITY", "severity_label": "CRITICAL", "severity_rank": int64(5),
			"record_state": "ACTIVE", "title": "CVE-2025-12345 in openssl", "cve_id": "CVE-2025-12345",
			"exploit_available": true, "fix_available": true, "affected_resources_json": `[]`,
		}}, nil
	case strings.Contains(cypher, "MATCH (f:ToxicCombinationFinding)"):
		return []map[string]any{{
			"uid": "tcf:ec2:i-0abc1234:public-imds", "rule_id": "ec2_public_imdsv1_broad_iam",
			"title": "Internet-exposed EC2 host", "severity": "critical", "risk_score": int64(90),
			"host_uid": "cr:ec2:i-0abc1234", "host_name": "payments-api-prod-1", "account_id": "123456789012",
		}}, nil
	default:
		return nil, nil
	}
}

func (g *v0914FakeGraph) RunSingle(_ context.Context, cypher string, params map[string]any) (map[string]any, error) {
	g.calls.Add(1)
	if allowed, ok := params["allowed_scope_ids"].([]string); ok && !slices.Contains(allowed, "scope-prod") {
		return nil, nil
	}
	switch {
	case strings.Contains(cypher, "AS total_findings"):
		return map[string]any{
			"total_findings": int64(2), "exploit_available_count": int64(1), "fix_available_count": int64(1),
			"cross_tool_deduped_count": int64(0), "exploit_populated_count": int64(2), "fix_populated_count": int64(2),
			"total_groups": int64(1),
		}, nil
	case strings.Contains(cypher, "unique_hosts"):
		return map[string]any{"total_findings": int64(1), "unique_hosts": int64(1), "critical": int64(1), "high": int64(0), "medium": int64(0), "low": int64(0)}, nil
	case strings.Contains(cypher, "total_workloads"):
		return map[string]any{"total_workloads": int64(4), "linked_workloads": int64(3)}, nil
	case strings.Contains(cypher, "total_cloud"):
		return map[string]any{"total_cloud": int64(10), "owned_cloud": int64(8)}, nil
	default:
		return nil, nil
	}
}

type v0914FakeDB struct{ queries atomic.Int64 }

func (f *v0914FakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f *v0914FakeDB) Driver() driver.Driver                        { return f }
func (f *v0914FakeDB) Open(string) (driver.Conn, error)             { return f, nil }
func (f *v0914FakeDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (f *v0914FakeDB) Close() error                                 { return nil }
func (f *v0914FakeDB) Begin() (driver.Tx, error)                    { return v0914FakeTx{}, nil }
func (f *v0914FakeDB) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return v0914FakeTx{}, nil
}

func (f *v0914FakeDB) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	f.queries.Add(1)
	switch {
	case strings.Contains(query, "FROM collector_instances AS ci"):
		return &v0914FakeRows{
			cols: []string{"total", "disabled", "degraded", "live", "zero_observations"},
			rows: [][]driver.Value{{int64(5), int64(0), int64(1), int64(4), int64(0)}},
		}, nil
	case strings.Contains(query, "content_file_secret_lines_state"):
		return &v0914FakeRows{cols: []string{"exists"}, rows: [][]driver.Value{{true}}}, nil
	case strings.Contains(query, "supply_chain_impact_finding_supports_backfill"):
		return &v0914FakeRows{cols: []string{"ready"}, rows: [][]driver.Value{{true}}}, nil
	case strings.Contains(query, "supply_chain_impact_winners_materialization"):
		return &v0914FakeRows{cols: []string{"min"}, rows: [][]driver.Value{{time.Now().UTC()}}}, nil
	default:
		return &v0914FakeRows{}, nil
	}
}

type v0914FakeTx struct{}

func (v0914FakeTx) Commit() error   { return nil }
func (v0914FakeTx) Rollback() error { return nil }

type v0914FakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *v0914FakeRows) Columns() []string { return r.cols }
func (r *v0914FakeRows) Close() error      { return nil }
func (r *v0914FakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func v0914OpenFakeDB(t *testing.T) (*sql.DB, *v0914FakeDB) {
	t.Helper()
	fake := &v0914FakeDB{}
	db := sql.OpenDB(fake)
	t.Cleanup(func() { _ = db.Close() })
	return db, fake
}

// TestV0914ReadRoutes_FlagReadinessAndAuthMatrix pins flag OFF/ON,
// trailing-slash twins, lane-specific readiness (graph-only
// needsDB=false on findings/summary; store-ready on the three
// supply-chain DevSecOps routes), auth denials, and bad-method
// isolation across all four v0.9.14 routes.
func TestV0914ReadRoutes_FlagReadinessAndAuthMatrix(t *testing.T) {
	t.Parallel()

	db, _ := v0914OpenFakeDB(t)
	graph := &v0914FakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) { d.DB = db })
	var libCalls atomic.Int64
	countedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libCalls.Add(1)
		coreMux.ServeHTTP(w, r)
	})

	armed := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(true).WithImpactDBReady(false).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(countedLib).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)
	off := NewServer(skeletonTestKey).
		WithImpactCompute(false).WithImpactLibrary(countedLib).WithImpactGraphReady(true).
		WithSupplyChainCompute(false).WithSupplyChainLibrary(countedLib).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)
	unready := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(countedLib).WithImpactGraphReady(false).WithImpactDBReady(true).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(countedLib).WithSupplyChainStoreReady(false).
		Handler(DefaultV0Sunset)
	unwired := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactGraphReady(true).
		WithSupplyChainCompute(true).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)

	targets := []string{
		securityFindingsSummaryPath,
		"/api/v0/security/cve/CVE-2025-12345/correlation",
		securityPosturePath,
		securityRemediationTopPath,
	}

	for _, authCase := range []struct{ label, bearer, cookie string }{
		{"keyless", "", ""},
		{"wrong-key", "wrong-key", ""},
		{"foreign-token", "scoped-without-unified-auth", ""},
		{"junk-cookie", "", "junk=1"},
	} {
		for _, target := range targets {
			for _, p := range []string{target, target + "/"} {
				if rec := v0912DoReq(armed, http.MethodGet, p, "", authCase.bearer, authCase.cookie); rec.Code != http.StatusUnauthorized {
					t.Fatalf("GET %s (%s) = %d, want 401", p, authCase.label, rec.Code)
				}
			}
		}
	}

	for _, target := range targets {
		for _, p := range []string{target, target + "/"} {
			rec := v0912DoReq(off, http.MethodGet, p, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("flag OFF GET %s = %d, want 503", p, rec.Code)
			}
			assertBackendUnavailable(t, rec)
		}
		for _, tc := range []struct {
			label string
			h     http.Handler
		}{{"unready", unready}, {"unwired", unwired}} {
			rec := v0912DoReq(tc.h, http.MethodGet, target, "", skeletonTestKey, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s GET %s = %d, want 503", tc.label, target, rec.Code)
			}
			assertBackendUnavailable(t, rec)
		}
		if rec := v0912DoReq(armed, http.MethodPost, target, "", "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad method unauth POST %s = %d, want 401", target, rec.Code)
		}
		if rec := v0912DoReq(armed, http.MethodPost, target, "", skeletonTestKey, ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("bad method authed POST %s = %d, want 503", target, rec.Code)
		}
	}

	if got := libCalls.Load(); got != 0 {
		t.Fatalf("library was invoked %d times by unauth/off/unready/bad-method probes, want 0", got)
	}

	for _, target := range targets {
		rec := v0912DoReq(armed, http.MethodGet, target, "", skeletonTestKey, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("armed GET %s = %d (%s), want 200", target, rec.Code, rec.Body.String())
		}
		slashRec := v0912DoReq(armed, http.MethodGet, target+"/", "", skeletonTestKey, "")
		wantSlash := v0912DoReq(coreMux, http.MethodGet, target+"/", "", skeletonTestKey, "")
		if slashRec.Code != wantSlash.Code {
			t.Fatalf("trailing-slash GET %s/ = %d, want coreserve %d", target, slashRec.Code, wantSlash.Code)
		}
	}
}

// TestV0914ReadRoutes_CoreserveParity proves byte-for-byte parity
// against standalone coreserve.NewCoreServeMux across /api/v0 and
// /api/v1 for all four v0.9.14 DevSecOps routes with zero outbound
// HTTP transport calls. Not parallel: swaps http.DefaultTransport.
func TestV0914ReadRoutes_CoreserveParity(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	db, _ := v0914OpenFakeDB(t)
	graph := &v0914FakeGraph{}
	coreMux, _ := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) { d.DB = db })
	armed := NewServer(skeletonTestKey).
		WithImpactCompute(true).WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(coreMux).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)

	cases := []struct {
		name, v0Target, v1Target string
		wantStatus               int
		wantTokens               []string
	}{
		{"findings-summary 200", "/api/v0/security/findings/summary?group_by=severity", "/api/v1/security/findings/summary?group_by=severity", http.StatusOK, []string{`"groups"`, `"HIGH"`, `"total_findings":2`}},
		{"findings-summary 400", "/api/v0/security/findings/summary?group_by=bogus", "/api/v1/security/findings/summary?group_by=bogus", http.StatusBadRequest, nil},
		{"cve-correlation 200", "/api/v0/security/cve/CVE-2025-12345/correlation", "/api/v1/security/cve/CVE-2025-12345/correlation", http.StatusOK, []string{`"CVE-2025-12345"`, `"insp-1"`, `"cloud_findings_count":1`}},
		{"cve-correlation 400", "/api/v0/security/cve/not-a-cve/correlation", "/api/v1/security/cve/not-a-cve/correlation", http.StatusBadRequest, nil},
		{"posture 200", "/api/v0/security/posture", "/api/v1/security/posture", http.StatusOK, []string{`"cloud_findings"`, `"toxic_hosts"`, `"collector_readiness"`, `"correlation_coverage"`}},
		{"remediation 200", "/api/v0/security/remediation/top-actions?limit=5", "/api/v1/security/remediation/top-actions?limit=5", http.StatusOK, []string{`"actions"`, `"CVE-2025-12345"`, `"score_breakdown"`}},
		{"remediation 400", "/api/v0/security/remediation/top-actions?limit=9999", "/api/v1/security/remediation/top-actions?limit=9999", http.StatusBadRequest, nil},
	}

	for _, tc := range cases {
		want := v0912DoReq(coreMux, http.MethodGet, tc.v0Target, "", skeletonTestKey, "")
		if want.Code != tc.wantStatus {
			t.Fatalf("%s: standalone coreserve = %d (%s), want %d", tc.name, want.Code, want.Body.String(), tc.wantStatus)
		}
		for _, tok := range tc.wantTokens {
			if !strings.Contains(want.Body.String(), tok) {
				t.Fatalf("%s: standalone coreserve body missing %s: %s", tc.name, tok, want.Body.String())
			}
		}
		for _, pair := range []struct{ label, target string }{{"v0", tc.v0Target}, {"v1", tc.v1Target}} {
			got := v0912DoReq(armed, http.MethodGet, pair.target, "", skeletonTestKey, "")
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("%s %s mismatch:\ngot  %d %s\nwant %d %s", tc.name, pair.label, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}

	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport received %d outbound calls, want 0", tripwire.calls.Load())
	}
}

// TestV0914ReadRoutes_ScopedTokenAndSharedKeyParity pins scoped-token
// isolation (empty grant short-circuits with zero graph and zero PG
// reads; granted scope returns scoped results matching standalone
// coreserve) alongside shared-key parity under unified auth.
func TestV0914ReadRoutes_ScopedTokenAndSharedKeyParity(t *testing.T) {
	t.Parallel()

	const (
		emptyToken   = "v0914-scoped-empty"
		grantedToken = "v0914-scoped-prod"
	)
	resolver := standaloneScopedResolver{tokens: map[string]coreserve.AuthContext{
		emptyToken:   {Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-empty"},
		grantedToken: {Mode: coreserve.AuthModeScoped, TenantID: "t-1", WorkspaceID: "w-1", SubjectClass: "service_principal", SubjectIDHash: "sub-prod", AllowedRepositoryIDs: []string{"scope-prod", "repo-payments"}},
	}}

	db, fakeDB := v0914OpenFakeDB(t)
	graph := &v0914FakeGraph{}
	coreMux, authDeps := v0912RealCoreMux(t, graph, func(d *coreserve.CoreServeDeps) {
		d.DB = db
		d.ScopedTokenResolver = resolver
	})
	armed := NewServer(skeletonTestKey).
		WithUnifiedAuth(true).WithUnifiedAuthDeps(authDeps).
		WithImpactCompute(true).WithImpactLibrary(coreMux).WithImpactGraphReady(true).
		WithSupplyChainCompute(true).WithSupplyChainLibrary(coreMux).WithSupplyChainStoreReady(true).
		Handler(DefaultV0Sunset)

	paths := []string{
		securityFindingsSummaryPath,
		"/api/v0/security/cve/CVE-2025-12345/correlation",
		securityPosturePath,
		securityRemediationTopPath,
	}

	beforeGraph, beforeDB := graph.calls.Load(), fakeDB.queries.Load()
	for _, p := range paths {
		rec := v0912DoReq(armed, http.MethodGet, p, "", emptyToken, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scoped":true`) {
			t.Fatalf("empty-grant GET %s = %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if delta := graph.calls.Load() - beforeGraph; delta != 0 {
		t.Fatalf("empty-grant scoped token executed %d graph queries, want 0", delta)
	}
	if delta := fakeDB.queries.Load() - beforeDB; delta != 0 {
		t.Fatalf("empty-grant scoped token executed %d postgres queries, want 0", delta)
	}

	for _, token := range []string{grantedToken, skeletonTestKey} {
		for _, p := range paths {
			want := v0912DoReq(coreMux, http.MethodGet, p, "", token, "")
			got := v0912DoReq(armed, http.MethodGet, p, "", token, "")
			if got.Code != http.StatusOK || got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("token %q GET %s mismatch:\ngot  %d %s\nwant %d %s", token, p, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		}
	}
}

// TestV0914ReadRoutes_DefaultTerminalFamilyAndZeroCore pins family
// classification, the default fallback terminal, and static zero-core
// certification for the v0.9.14 local terminals.
func TestV0914ReadRoutes_DefaultTerminalFamilyAndZeroCore(t *testing.T) {
	t.Parallel()

	for _, p := range []string{
		securityFindingsSummaryPath,
		"/api/v1/security/findings/summary",
		"/api/v0/security/cve/CVE-2025-12345/correlation",
		securityPosturePath,
		securityRemediationTopPath,
	} {
		if got := classifyFamily(p); got != "security" {
			t.Fatalf("classifyFamily(%q) = %q, want security", p, got)
		}
	}

	srv := NewServer(skeletonTestKey)
	rec := httptest.NewRecorder()
	srv.v0914ReadTerminal(v0914ReadRoute{Method: http.MethodGet, Path: "/api/v0/unknown"})(rec, httptest.NewRequest(http.MethodGet, "/api/v0/unknown", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("default terminal status = %d, want 503", rec.Code)
	}

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + securityFindingsSummaryPath, Handler: "Server.serveSecurityFindingsSummaryLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityCVECorrelationPath, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityPosturePath, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
		{Pattern: "GET " + securityRemediationTopPath, Handler: "Server.serveSecuritySupplyChainLocal", Credential: "shared-key"},
	})
}

// TestOpenAPISpec_V0914RoutesServed proves GET /api/v0/openapi.json
// serves all four v0.9.14 security operations and PaginationMetadata.
func TestOpenAPISpec_V0914RoutesServed(t *testing.T) {
	t.Parallel()

	handler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
	rec := v0912DoReq(handler, http.MethodGet, "/api/v0/openapi.json", "", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/openapi.json = %d, want 200", rec.Code)
	}
	var doc map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshal openapi.json: %v", err)
	}
	paths, _ := doc["paths"].(map[string]any)
	for path, wantOpID := range map[string]string{
		securityFindingsSummaryPath: "summarizeCloudSecurityFindings",
		securityCVECorrelationPath:  "correlateSecurityCVE",
		securityPosturePath:         "getSecurityPosture",
		securityRemediationTopPath:  "getTopSecurityRemediationActions",
	} {
		item, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("openapi.json missing path %q", path)
		}
		op, ok := item["get"].(map[string]any)
		if !ok {
			t.Fatalf("openapi.json missing get under %q", path)
		}
		if got, _ := op["operationId"].(string); got != wantOpID {
			t.Fatalf("GET %s operationId = %q, want %q", path, got, wantOpID)
		}
		if scoped, ok := op["x-scoped-token-support"].(bool); !ok || !scoped {
			t.Fatalf("GET %s x-scoped-token-support = %v, want true", path, op["x-scoped-token-support"])
		}
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	if _, ok := schemas["PaginationMetadata"]; !ok {
		t.Fatal("openapi.json missing components.schemas.PaginationMetadata")
	}
}
