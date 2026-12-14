// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	workloadsTestID     = "workload:repo-pay:payments"
	workloadsTestHandle = "workload:payments"
)

type workloadsFakeWorld struct {
	mu                  sync.Mutex
	stmts               []string
	emptyCloudResources bool
	overflowCandidates  bool
	failGraphSubstr     string
	failGraphErr        error
	failPGSubstr        string
	failPGErr           error
}

func (w *workloadsFakeWorld) NewReadSession(context.Context) graphread.Session {
	return &workloadsFakeSession{w: w}
}
func (*workloadsFakeWorld) Close(context.Context) error { return nil }

func (w *workloadsFakeWorld) snapshotStmts() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.stmts...)
}

type workloadsFakeSession struct{ w *workloadsFakeWorld }

func (*workloadsFakeSession) Close(context.Context) error { return nil }
func (s *workloadsFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.w.mu.Lock()
	s.w.stmts = append(s.w.stmts, cypher)
	s.w.mu.Unlock()

	if s.w.failGraphErr != nil && strings.Contains(cypher, s.w.failGraphSubstr) {
		return nil, s.w.failGraphErr
	}

	wid, _ := params["workload_id"].(string)
	repoID, _ := params["repo_id"].(string)
	switch {
	case strings.Contains(cypher, "collect(DISTINCT dr.id) as defining"):
		if s.w.overflowCandidates && wid == "payments" {
			rows := make([]map[string]any, 51)
			for i := range rows {
				id := fmt.Sprintf("workload:repo-%02d:payments", i)
				rows[i] = map[string]any{
					"id": id, "name": "payments", "kind": "service",
					"repo_id": fmt.Sprintf("repo-%02d", i), "defining": []any{fmt.Sprintf("repo-%02d", i)},
				}
			}
			return rows, nil
		}
		if wid == "payments" {
			return []map[string]any{{
				"id": workloadsTestID, "name": "payments", "kind": "service",
				"repo_id": "repo-pay", "defining": []any{"repo-pay"},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"):
		if wid == workloadsTestID {
			return []map[string]any{{"repo_id": "repo-pay", "repo_name": "payments-repo"}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "-[runsOn:RUNS_ON]->(p:Platform)"):
		if wid == workloadsTestID && repoID == "repo-pay" {
			return []map[string]any{{
				"instance_id": "inst-1", "platform_id": "plat-1",
				"platform_name": "eks-prod", "platform_kind": "kubernetes",
				"platform_edges": []any{map[string]any{"confidence": float64(0.95), "reason": "cluster"}},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "-[rel:USES]->(c:CloudResource)"):
		if !s.w.emptyCloudResources && wid == workloadsTestID && repoID == "repo-pay" {
			return []map[string]any{{
				"id": "cr-alb-1", "name": "payments-alb", "kind": "aws_elbv2_load_balancer",
				"resource_type": "aws_elbv2_load_balancer", "provider": "aws",
				"environment": "prod", "resource_id": "alb-1",
				"arn":                "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/payments-alb/1",
				"account_id":         "123456789012",
				"region":             "us-east-1",
				"relationship_basis": "materialized_workload_cloud_relationship",
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "INSTANCE_OF"):
		if wid == workloadsTestID {
			return []map[string]any{{
				"repo_id": "repo-pay", "repo_name": "payments-repo",
				"workload_id": workloadsTestID, "workload_name": "payments",
				"instance_id": "inst-1", "environment": "prod",
				"materialization_confidence": float64(0.95),
				"materialization_provenance": []any{"kubernetes"},
				"defines_edge":               map[string]any{"confidence": float64(0.95), "reason": "manifest"},
				"instance_edge":              map[string]any{"confidence": float64(0.95), "reason": "deployment"},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "MATCH (w:Workload)"):
		if wid == workloadsTestID {
			return []map[string]any{{
				"id": workloadsTestID, "name": "payments", "kind": "service", "repo_id": "repo-pay",
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "EXPOSES_ENDPOINT") && repoID == "repo-pay":
		if strings.Contains(cypher, "count(endpoint)") {
			return []map[string]any{{"endpoint_count": int64(1)}}, nil
		}
		return []map[string]any{{
			"endpoint_id": "ep-1", "path": "/v1/charges", "methods": []any{"post"},
			"operation_ids": []any{"createCharge"}, "source_kinds": []any{"openapi"},
			"source_paths": []any{"openapi.yaml"}, "spec_versions": []any{"3.0.3"},
			"api_versions": []any{"v1"}, "evidence_source": "openapi",
			"workload_id": workloadsTestID, "workload_name": "payments",
		}}, nil
	case strings.Contains(cypher, "MATCH (r:Repository)") && strings.Contains(cypher, "r.id IN $repo_ids"):
		var rows []map[string]any
		ids, _ := params["repo_ids"].([]string)
		if len(ids) == 0 || slices.Contains(ids, "repo-consumer") {
			rows = append(rows, map[string]any{"repo_id": "repo-consumer", "repo_name": "checkout-consumer"})
		}
		if len(ids) == 0 || slices.Contains(ids, "repo-pay") {
			rows = append(rows, map[string]any{"repo_id": "repo-pay", "repo_name": "payments-repo"})
		}
		return rows, nil
	case strings.Contains(cypher, "MATCH (n:CloudResource)"):
		if s.w.emptyCloudResources {
			return []map[string]any{{
				"id": "cr-cand-1", "name": "payments-cache", "kind": "aws_elasticache_cluster",
				"resource_type": "aws_elasticache_cluster", "provider": "aws",
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "CloudResource") && strings.Contains(cypher, "$edge_ids"):
		if !s.w.emptyCloudResources {
			return []map[string]any{{"edge_id": "cr-alb-1"}}, nil
		}
		return nil, nil
	default:
		return nil, nil
	}
}

func (w *workloadsFakeWorld) Connect(context.Context) (driver.Conn, error) {
	return workloadsPGConn{w: w}, nil
}
func (w *workloadsFakeWorld) Driver() driver.Driver { return workloadsPGDriver{w: w} }

type workloadsPGDriver struct{ w *workloadsFakeWorld }

func (d workloadsPGDriver) Open(string) (driver.Conn, error) { return workloadsPGConn(d), nil }

type workloadsPGConn struct{ w *workloadsFakeWorld }

func (workloadsPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (workloadsPGConn) Close() error                        { return nil }
func (workloadsPGConn) Begin() (driver.Tx, error)           { return workloadsPGTx{}, nil }
func (workloadsPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return workloadsPGTx{}, nil
}
func (workloadsPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (c workloadsPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if c.w != nil && c.w.failPGErr != nil && strings.Contains(query, c.w.failPGSubstr) {
		return nil, c.w.failPGErr
	}
	switch {
	case strings.Contains(query, "SELECT EXISTS"):
		return &workloadsPGRows{mode: workloadsPGRowBool}, nil
	case strings.Contains(query, "eshu_require_content_substring_indexes_ready()"):
		return &workloadsPGRows{mode: workloadsPGRowConsumer}, nil
	default:
		return &workloadsPGRows{}, nil
	}
}

type workloadsPGTx struct{}

func (workloadsPGTx) Commit() error   { return nil }
func (workloadsPGTx) Rollback() error { return nil }

const (
	workloadsPGRowEmpty = iota
	workloadsPGRowBool
	workloadsPGRowConsumer
)

type workloadsPGRows struct {
	mode int
	done bool
}

func (r workloadsPGRows) Columns() []string {
	switch r.mode {
	case workloadsPGRowBool:
		return []string{"exists"}
	case workloadsPGRowConsumer:
		return []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
	default:
		return []string{"col"}
	}
}
func (workloadsPGRows) Close() error { return nil }
func (r *workloadsPGRows) Next(dest []driver.Value) error {
	if r.mode == workloadsPGRowEmpty || r.done {
		return io.EOF
	}
	r.done = true
	if r.mode == workloadsPGRowBool {
		dest[0] = false
		return nil
	}
	dest[0] = "repo-consumer"
	dest[1] = "clients/pay.yaml"
	dest[2] = "sha-cons-1"
	dest[3] = ""
	dest[4] = "hash-cons-1"
	dest[5] = int64(1)
	dest[6] = "yaml"
	dest[7] = "config"
	return nil
}

func newWorkloadsMux(t testing.TB, world *workloadsFakeWorld) http.Handler {
	t.Helper()
	cfg := graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw", Database: "neo4j",
		PoolSize: 2, ConcurrencyCap: 2,
	}
	gSrc, err := graphread.NewSource(world, cfg)
	if err != nil {
		t.Fatalf("graphread.NewSource: %v", err)
	}
	t.Cleanup(func() { _ = gSrc.Close(context.Background()) })

	db := sql.OpenDB(codeflowread.WrapConnectorWithName(world, servicesread.ReadSpanName))
	t.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     gSrc.QueryRunner(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func newWorkloadsOnServer(t testing.TB, upstreamURL string, library http.Handler) *Server {
	t.Helper()
	return NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, library).
		WithWaveComputeReady(WaveLaneWorkloadsContext, true).
		WithWaveCompute(WaveLaneWorkloadsStory, true).
		WithWaveComputeHandler(WaveLaneWorkloadsStory, library).
		WithWaveComputeReady(WaveLaneWorkloadsStory, true)
}

// TestZeroCore_WorkloadsClaims is the AST zero-core claim for #314 and #315.
func TestZeroCore_WorkloadsClaims(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/workloads/{workload_id}/context", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/workloads/{workload_id}/story", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestWorkloadsDifferentialParity(t *testing.T) {
	t.Parallel()
	library := newWorkloadsMux(t, &workloadsFakeWorld{})
	direct := newWorkloadsMux(t, &workloadsFakeWorld{})
	upstream := newLingerServer(t, newWorkloadsMux(t, &workloadsFakeWorld{}))

	onSrv := newWorkloadsOnServer(t, upstream.URL, library)
	onHandler := onSrv.Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubstr string
	}{
		{"context 200 plain", "/api/v0/workloads/" + workloadsTestID + "/context", "", http.StatusOK, `"eks-prod"`},
		{"context 200 envelope", "/api/v0/workloads/" + workloadsTestID + "/context", EnvelopeMIME, http.StatusOK, `"payments-alb"`},
		{"context full plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=full", "", http.StatusOK, `"evidence_detail":"full"`},
		{"context full envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=full", EnvelopeMIME, http.StatusOK, `"checkout-consumer"`},
		{"context handles plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=handles", "", http.StatusOK, `"evidence_detail_drilldown"`},
		{"context handles envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=handles", EnvelopeMIME, http.StatusOK, `"omissions"`},
		{"context handle lookup", "/api/v0/workloads/" + workloadsTestHandle + "/context", "", http.StatusOK, workloadsTestID},
		{"context 400 invalid evidence_detail plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=bogus", "", http.StatusBadRequest, `invalid context evidence_detail`},
		{"context 400 invalid evidence_detail envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=bogus", EnvelopeMIME, http.StatusBadRequest, `"invalid_argument"`},
		{"context 404 unknown", "/api/v0/workloads/no-such-workload/context", "", http.StatusNotFound, ""},
		{"context v1 alias", "/api/v1/workloads/" + workloadsTestID + "/context", EnvelopeMIME, http.StatusOK, `"protected"`},
		{"context trailing slash 404", "/api/v0/workloads/" + workloadsTestID + "/context/", "", http.StatusNotFound, ""},
		{"story 200 plain", "/api/v0/workloads/" + workloadsTestID + "/story", "", http.StatusOK, `eks-prod`},
		{"story 200 envelope", "/api/v0/workloads/" + workloadsTestID + "/story", EnvelopeMIME, http.StatusOK, `eks-prod`},
		{"story handle echoes resolved id", "/api/v0/workloads/" + workloadsTestHandle + "/story", "", http.StatusOK, `"workload_id":"` + workloadsTestID + `"`},
		{"story 404 unknown", "/api/v0/workloads/no-such-workload/story", "", http.StatusNotFound, ""},
		{"story v1 alias", "/api/v1/workloads/" + workloadsTestID + "/story", EnvelopeMIME, http.StatusOK, `"workload_id":"` + workloadsTestID + `"`},
		{"story trailing slash 404", "/api/v0/workloads/" + workloadsTestID + "/story/", "", http.StatusNotFound, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serveWorkloadsParityReq(onHandler, tc.target, tc.accept)
			gotOff := serveWorkloadsParityReq(offHandler, tc.target, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serveWorkloadsParityReq(direct, directTarget, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("OFF status = %d %s, want local 503 unconfigured", gotOff.Code, gotOff.Body.String())
			}
			assertWorkloadsParityMatch(t, "ON vs direct", gotOn, gotDirect)
			if tc.wantSubstr != "" && !strings.Contains(gotOn.Body.String(), tc.wantSubstr) {
				t.Errorf("body missing %q: %s", tc.wantSubstr, gotOn.Body.String())
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotOn.Header().Get("Deprecation") != "" {
				t.Errorf("v1 response carried Deprecation=%q", gotOn.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotOn.Header().Get("Deprecation") == "" {
				t.Errorf("v0 response missing Deprecation header")
			}
		})
	}
}

func TestWorkloadsCypherCorpusAndSpans(t *testing.T) {
	t.Parallel()
	world := &workloadsFakeWorld{}
	emptyCloudWorld := &workloadsFakeWorld{emptyCloudResources: true}
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)

	runTargets := func(w *workloadsFakeWorld, targetSubstrs map[string][]string) {
		h := newWorkloadsOnServer(t, core.URL, newWorkloadsMux(t, w)).Handler(DefaultV0Sunset)
		for target, wantSubstrs := range targetSubstrs {
			rec := &storespans.RecordingStoreSpans{}
			req := authedRequest(http.MethodGet, target)
			req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), rec))
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != http.StatusOK {
				t.Fatalf("%s = %d %s, want 200", target, res.Code, res.Body.String())
			}
			for _, sub := range wantSubstrs {
				if !strings.Contains(res.Body.String(), sub) {
					t.Errorf("%s missing %q in %s", target, sub, res.Body.String())
				}
			}
			var sawPG, sawNeo bool
			for _, sp := range rec.Snapshot() {
				if sp.System == storespans.StoreSystemPostgreSQL && sp.Name == servicesread.ReadSpanName && sp.Operation == storespans.StoreOpRead {
					sawPG = true
				}
				if sp.System == storespans.StoreSystemNeo4j && sp.Name == graphread.ImpactSpanName && sp.Operation == storespans.StoreOpRead {
					sawNeo = true
				}
			}
			if !sawPG || !sawNeo {
				t.Errorf("%s store spans sawPG=%v sawNeo=%v, spans=%+v", target, sawPG, sawNeo, rec.Snapshot())
			}
		}
	}

	runTargets(world, map[string][]string{
		"/api/v0/workloads/" + workloadsTestID + "/context":                             {`"checkout-consumer"`, `"protected"`, `"terminated"`},
		"/api/v0/workloads/" + workloadsTestHandle + "/context?evidence_detail=handles": {`"evidence_detail_drilldown"`},
		"/api/v0/workloads/" + workloadsTestHandle + "/story":                           {`"consumer_count":1`, `"workload_id":"` + workloadsTestID + `"`},
	})
	runTargets(emptyCloudWorld, map[string][]string{
		"/api/v0/workloads/" + workloadsTestID + "/context": {`"payments-cache"`},
	})

	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	var allStmts []string
	allStmts = append(allStmts, world.snapshotStmts()...)
	allStmts = append(allStmts, emptyCloudWorld.snapshotStmts()...)
	distinct := make(map[string]struct{}, 20)
	for i, stmt := range allStmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("stmt[%d] failed write-token scan: findings=%v\n%s", i, findings, stmt)
		}
		distinct[stmt] = struct{}{}
	}

	requiredTemplates := []struct {
		name    string
		substrs []string
	}{
		{"lookupWorkloadRows(id)", []string{"MATCH (w:Workload) WHERE w.id"}},
		{"lookupWorkloadRows(handle)", []string{"collect(DISTINCT dr.id) as defining"}},
		{"FetchWorkloadRepositoryForAccess", []string{"MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"}},
		{"FetchWorkloadRuntimeTopology", []string{"MATCH (i:WorkloadInstance)-[instanceOf:INSTANCE_OF]->(w:Workload)"}},
		{"FetchWorkloadPlatformResult", []string{"-[runsOn:RUNS_ON]->(p:Platform)"}},
		{"QueryRepoDependencies", []string{"->(target:Repository)"}},
		{"QueryRepoInfrastructureFromGraph", []string{"-[:REPO_CONTAINS]->(f:File)-[:CONTAINS]->(infra)"}},
		{"QueryRepoAPISurface(count)", []string{"EXPOSES_ENDPOINT", "count(endpoint)"}},
		{"QueryRepoAPISurface(detail)", []string{"EXPOSES_ENDPOINT", "endpoint.id AS endpoint_id"}},
		{"QueryRepoDeploymentEvidence(outgoing)", []string{"HAS_DEPLOYMENT_EVIDENCE]->(artifact:EvidenceArtifact)"}},
		{"QueryRepoDeploymentEvidence(incoming)", []string{"<-[:HAS_DEPLOYMENT_EVIDENCE]-(source:Repository)"}},
		{"QueryProvisioningRepositoryCandidates", []string{"MATCH (target:Repository {id: $repo_id})<-[rel:PROVISIONS_DEPENDENCY_FOR"}},
		{"QueryRepositoryNamesByID", []string{"MATCH (r:Repository) WHERE r.id IN $repo_ids"}},
		{"LoadMaterializedServiceCloudResourceDependencies", []string{"-[rel:USES]->(c:CloudResource)"}},
		{"LoadUncorrelatedCloudResourceCandidatesBounded", []string{"MATCH (n:CloudResource)"}},
		{"ingressPostureBaseCypher", []string{"MATCH (edge:CloudResource)"}},
		{"ingressPostureWafCypher", []string{"AWS_wafv2_web_acl_protects_resource"}},
		{"ingressPostureTLSCypher", []string{"AWS_acm_certificate_used_by_resource"}},
		{"loadServiceVaultAccessPaths", []string{"SECRETS_IAM_AUTHENTICATES_TO_VAULT_ROLE", "SECRETS_IAM_GRANTS_SECRET_READ"}},
		{"loadServiceWorkItems", []string{"LINKED_TO_REPO", "WorkItem", "CHILD_OF"}},
		{"loadServiceDocumentationDocuments", []string{"DOCUMENTS_REPO", "DocumentationDocument", "REFERENCES_WORK_ITEM"}},
		{"buildServiceDocumentationOverview", []string{"MATCH (r:Repository {id: $repo_id}) RETURN r.id as id"}},
		{"QueryRelatedRepositoryArtifactSources", []string{"->(related:Repository)", "UNION"}},
	}

	containsAll := func(stmt string, substrs []string) bool {
		for _, sub := range substrs {
			if !strings.Contains(stmt, sub) {
				return false
			}
		}
		return true
	}
	for _, tmpl := range requiredTemplates {
		matched := false
		for stmt := range distinct {
			if containsAll(stmt, tmpl.substrs) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("Cypher corpus missing reachable template %s", tmpl.name)
		}
	}
	if len(distinct) != len(requiredTemplates) {
		t.Fatalf("captured %d distinct Cypher templates, want %d", len(distinct), len(requiredTemplates))
	}
}
