// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/repositoriesread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
)

// k8sLiveSeed names the v0.9.14 live Kubernetes bridge one run seeds:
// one cluster scope, a GitOps application that deploys the services
// seed repository and syncs one workload, and a Service exposed via
// the impact seed's CloudResource. Each node's (cluster_id, uid) has
// a kubernetes_live_objects_current row, so every enrichment binds.
type k8sLiveSeed struct {
	scope, cluster          string
	appUID, workloadUID     string
	serviceUID, resourceUID string
	bindRepo                string
}

// TestV0914LiveKubernetesEnrichmentCombinedLive is the dual-store
// live proof that the v0.9.14 live Kubernetes enrichment answers
// status "attached" through the real binary boot, each lane over a
// role holding ONLY its own grants.go census, on PostgreSQL 18 and
// Community Neo4j:
//
//   - investigate_resource  POST /api/v0/impact/resource-investigation (impactread)
//   - trace_resource_to_code POST /api/v0/impact/trace-resource-to-code (impactread)
//   - trace_repo_to_infrastructure GET /api/v0/repositories/{repo_id}/deployed-infrastructure (repositoriesread)
//   - get_service_story GET /api/v0/services/{service_name}/story (servicesread)
//
// "attached" needs both the graph binding and the keyed live-object
// lookup to succeed, so a missing kubernetes_live_objects_current
// column grant on any lane reads back as "read_failed" here. Each
// answer is also byte-compared to a reference coreserve mux over the
// same role and graph. get_entity_context is not a leg: core's
// GetEntityContext attaches no live section at this pin.
func TestV0914LiveKubernetesEnrichmentCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the live kubernetes enrichment proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the live kubernetes enrichment proof needs a live graph")
	}
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	db := newRetireLiveDB(t, base)
	impactRole := db.createLoginRole(t, "k8i", slices.Concat(impactread.Grants(), coreserve.AdminMutationSchemaProbeGrants()))
	reposRole := db.createLoginRole(t, "k8r", slices.Concat(repositoriesread.Grants(), coreserve.AdminMutationSchemaProbeGrants()))
	svcRole := db.createLoginRole(t, "k8s", servicesread.Grants())
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	_, coreHits := countingCore(t)

	impactSeed := newImpactLiveSeed()
	seedImpactContentLive(t, db, impactSeed)
	seedImpactGraphLive(t, neoURI, user, pass, impactSeed)
	suffix := liveHex(t, 4)
	svcSeed := servicesLiveSeed{
		suffix:       suffix,
		repoID:       "k8s-live-repo-" + suffix,
		consumerRepo: "k8s-live-consumer-" + suffix,
		serviceName:  "k8s-checkout-" + suffix,
		workloadID:   "workload:k8s-live-repo-" + suffix + ":k8s-checkout-" + suffix,
	}
	seedServicesLivePG(t, db, svcSeed)
	seedServicesLiveGraph(ctx, t, raw, svcSeed)
	k8s := k8sLiveSeed{
		scope: "k8s-live-scope-" + suffix, cluster: "k8s-live-cluster-" + suffix,
		appUID: "k8s-app-" + suffix, workloadUID: "k8s-deploy-" + suffix,
		serviceUID: "k8s-svc-" + suffix, resourceUID: impactSeed.resID,
		bindRepo: svcSeed.repoID,
	}
	seedK8sLivePG(t, db, k8s)
	seedK8sLiveGraph(ctx, t, raw, k8s)

	env := impactLiveEnv(db.roleDSN(impactRole, "auto"), neoURI, user, pass, true)
	env[api.RepositoriesComputeEnvVar] = "true"
	env[repositoriesread.DSNEnv] = db.roleDSN(reposRole, "auto")
	env[api.ServicesComputeEnvVar] = "true"
	env[servicesread.DSNEnv] = db.roleDSN(svcRole, "auto")
	b, logs := bootRetireLane(t, env)

	cases := []struct {
		tool, method, path, body string
		ref                      http.Handler
		wantObjects              []string
	}{
		{
			"investigate_resource", http.MethodPost, "/api/v0/impact/resource-investigation",
			fmt.Sprintf(`{"resource_id":%q}`, impactSeed.resID),
			k8sReferenceMux(t, db.roleDSN(impactRole, "auto"), neoURI, user, pass),
			[]string{k8s.serviceUID},
		},
		{
			"trace_resource_to_code", http.MethodPost, "/api/v0/impact/trace-resource-to-code",
			fmt.Sprintf(`{"start":%q}`, impactSeed.resID),
			k8sReferenceMux(t, db.roleDSN(impactRole, "auto"), neoURI, user, pass),
			[]string{k8s.serviceUID},
		},
		{
			"trace_repo_to_infrastructure", http.MethodGet, "/api/v0/repositories/" + svcSeed.repoID + "/deployed-infrastructure", "",
			k8sReferenceMux(t, db.roleDSN(reposRole, "auto"), neoURI, user, pass),
			[]string{k8s.appUID, k8s.workloadUID},
		},
		{
			"get_service_story", http.MethodGet, "/api/v0/services/" + svcSeed.serviceName + "/story", "",
			k8sReferenceMux(t, db.roleDSN(svcRole, "auto"), neoURI, user, pass),
			[]string{k8s.appUID, k8s.workloadUID},
		},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			got := k8sLiveServe(b.handler, tc.method, tc.path, tc.body)
			if got.Code != http.StatusOK {
				t.Fatalf("%s %s = %d %s; boot logs:\n%s", tc.method, tc.path, got.Code, got.Body.String(), logs.String())
			}
			section := findLiveKubernetes(t, got.Body.Bytes())
			if section == nil {
				t.Fatalf("%s: no live_kubernetes section in %s", tc.tool, got.Body.String())
			}
			if section["status"] != "attached" {
				t.Fatalf("%s: live_kubernetes.status = %v, want attached; section=%v", tc.tool, section["status"], section)
			}
			ids := liveObjectIDs(section)
			for _, want := range tc.wantObjects {
				if !slices.Contains(ids, want) {
					t.Errorf("%s: live objects %v lack %q", tc.tool, ids, want)
				}
			}
			want := k8sLiveServe(tc.ref, tc.method, tc.path, tc.body)
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s: differential mismatch:\ngot  (%d): %s\nwant (%d): %s", tc.tool, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
		})
	}
	if got := coreHits.Load(); got != 0 {
		t.Errorf("core hits = %d, want 0 (every leg served locally)", got)
	}
}

// openLiveRolePool opens a plain pool as one lane role for the
// reference mux; the boot under test opens its own probed pools.
func openLiveRolePool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	pool, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open reference pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

// openLiveGraphRunner opens the reference graph source over the same
// ESHU_API_GRAPH_READ_* gates the boot reads.
func openLiveGraphRunner(t *testing.T, uri, user, pass string) coreserve.GraphQuery {
	t.Helper()
	gates := statusGraphGates(uri, user, pass)
	cfg, enabled, err := graphread.LoadConfig(func(k string) string { return gates[k] }, "neo4j")
	if err != nil || !enabled {
		t.Fatalf("reference graphread.LoadConfig: enabled=%v err=%v", enabled, err)
	}
	source, err := graphread.OpenSource(cfg)
	if err != nil {
		t.Fatalf("reference graphread.OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = source.Close(context.Background()) })
	return source.QueryRunner()
}

func seedK8sLivePG(t *testing.T, db *retireLiveDB, s k8sLiveSeed) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, payload
	) VALUES ($1, 'kubernetes_cluster', 'kubernetes', $2, 'kubernetes_live', $2, $3, $3, 'active', '{}'::jsonb)`,
		s.scope, s.cluster, now)
	for _, row := range []struct{ uid, kind, name string }{
		{s.appUID, "Application", "k8s-app"},
		{s.workloadUID, "Deployment", "k8s-deploy"},
		{s.serviceUID, "Service", "k8s-svc"},
	} {
		db.exec(t, `INSERT INTO kubernetes_live_objects_current (
			cluster_id, object_id, scope_id, generation_id, namespace, kind, api_version,
			name, uid, owning_repo_id, observed_at
		) VALUES ($1, $2, $3, 'gen-k8s', 'payments', $4, 'v1', $5, $2, $6, $7)`,
			s.cluster, row.uid, s.scope, row.kind, row.name, s.bindRepo, now)
	}
}

func seedK8sLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, s k8sLiveSeed) {
	t.Helper()
	params := map[string]any{
		"repo": s.bindRepo, "scope": s.scope, "cluster": s.cluster,
		"app": s.appUID, "wl": s.workloadUID, "svc": s.serviceUID, "res": s.resourceUID,
	}
	statusGraphExec(ctx, t, raw, `
MATCH (r:Repository {id: $repo})
MATCH (cr:CloudResource {id: $res})
SET cr.uid = $res
CREATE (app:KubernetesGitOpsApplication {uid: $app, cluster_id: $cluster, scope_id: $scope})
CREATE (w:KubernetesWorkload {uid: $wl, cluster_id: $cluster})
CREATE (s:KubernetesService {uid: $svc, cluster_id: $cluster, scope_id: $scope})
CREATE (app)-[:DEPLOYS_FROM]->(r)
CREATE (app)-[:SYNCS_RESOURCE {scope_id: $scope}]->(w)
CREATE (s)-[:EXPOSED_VIA]->(cr)`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (n) WHERE n.uid IN [$app, $wl, $svc] DETACH DELETE n`, params)
	})
}

// k8sReferenceMux is a standalone coreserve mux over one lane role and
// the live graph, the differential oracle for that lane's answer.
func k8sReferenceMux(t *testing.T, dsn, uri, user, pass string) http.Handler {
	t.Helper()
	pool := openLiveRolePool(t, dsn)
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        pool,
		Graph:                     openLiveGraphRunner(t, uri, user, pass),
		Getenv:                    impactGateGetenv(),
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}
	return mux
}

func k8sLiveServe(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// findLiveKubernetes returns the first live_kubernetes object anywhere
// in a JSON answer (top level, data, or a story's workload context).
func findLiveKubernetes(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode answer: %v", err)
	}
	var walk func(any) map[string]any
	walk = func(v any) map[string]any {
		switch n := v.(type) {
		case map[string]any:
			if section, ok := n["live_kubernetes"].(map[string]any); ok {
				return section
			}
			for _, child := range n {
				if found := walk(child); found != nil {
					return found
				}
			}
		case []any:
			for _, child := range n {
				if found := walk(child); found != nil {
					return found
				}
			}
		}
		return nil
	}
	return walk(doc)
}

func liveObjectIDs(section map[string]any) []string {
	items, _ := section["objects"].([]any)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if row, ok := item.(map[string]any); ok {
			if id, ok := row["object_id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}
