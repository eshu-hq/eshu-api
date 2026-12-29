// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// runV0914KubernetesRoutesCombinedLive is the dual-store live proof
// for the three v0.9.14 Kubernetes routes behind
// kubernetes compute lane, served through the real binary boot
// over a role holding ONLY pgpools.ReadGrants() against the
// bootstrapped migration-466 schema, on PostgreSQL 18 and Community
// Neo4j (invoked as a subtest of TestImpactCombinedLive):
//
//   - GET /api/v0/kubernetes/resources, plain and with the repo_id
//     filter (kubernetes_live_object_ownership_current in Postgres)
//   - GET /api/v0/kubernetes/resources/summary, grouped by the two
//     columns only the summary reads (environment, node_instance_type)
//   - GET /api/v0/kubernetes/topology/{object_id} with an escaped
//     slash in the object id, on /api/v0 and /api/v1
//
// Every answer must be 200, name the seeded objects, and match a
// reference coreserve mux over the same role and graph byte for byte.
// A missing column grant reads back as a 5xx here, and a broken graph
// wire leaves topology on the 503 instead of naming the namespace
// neighbor.
func runV0914KubernetesRoutesCombinedLive(t *testing.T, base, neoURI, user, pass string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "k8c", pgpools.ReadGrants())
	roleDSN := db.roleDSN(role, "auto")
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })

	suffix := liveHex(t, 4)
	scope, cluster := "k8c-scope-"+suffix, "k8c-cluster-"+suffix
	repo := "k8c-repo-" + suffix
	deployID := "apps/v1/Deployment/payments/api-" + suffix
	nsUID := "k8c-ns-" + suffix
	seedK8sRoutesPG(t, db, scope, cluster, repo, deployID)
	params := map[string]any{"cluster": cluster, "wl": deployID, "ns": nsUID}
	statusGraphExec(ctx, t, raw, `
CREATE (:KubernetesWorkload {uid: $wl, cluster_id: $cluster, namespace: 'payments', name: 'api'})
CREATE (:KubernetesNamespace {uid: $ns, cluster_id: $cluster, namespace: 'payments', name: 'payments'})`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw, `MATCH (n) WHERE n.uid IN [$wl, $ns] DETACH DELETE n`, params)
	})

	for k, v := range statusGraphGates(neoURI, user, pass) {
		t.Setenv(k, v)
	}
	_, coreHits := countingCore(t)
	b := buildCorrelationsLiveBoot(t, "", roleDSN, true, false)

	refMux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        openLiveRolePool(t, roleDSN),
		Graph:                     openLiveGraphRunner(t, neoURI, user, pass),
		GraphBackend:              localquery.GraphBackendNeo4j,
		Getenv:                    correlationsGateGetenv,
		APIKey:                    corrLiveKey,
		AuthEnforcementConfigured: true,
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Profile:                   correlationsQueryProfile,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}

	escaped := url.PathEscape(deployID)
	cases := []struct {
		name, target string
		wants        []string
	}{
		{"resources", "/api/v0/kubernetes/resources?limit=10&cluster_id=" + cluster, []string{deployID, "k8c-svc-" + suffix}},
		{"resources repo_id", "/api/v0/kubernetes/resources?limit=10&repo_id=" + repo, []string{deployID}},
		{"summary environment", "/api/v0/kubernetes/resources/summary?limit=10&group_by=environment&cluster_id=" + cluster, []string{`"prod"`}},
		{"summary node_instance_type", "/api/v0/kubernetes/resources/summary?limit=10&group_by=node_instance_type&cluster_id=" + cluster, []string{`"m7g.large"`}},
		{"topology v0 escaped slash", "/api/v0/kubernetes/topology/" + escaped + "?cluster_id=" + cluster, []string{deployID, nsUID}},
		{"topology v1 escaped slash", "/api/v1/kubernetes/topology/" + escaped + "?cluster_id=" + cluster, []string{deployID, nsUID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := corrLiveGet(b.handler, tc.target, "Bearer "+corrLiveKey, "")
			if got.Code != http.StatusOK {
				t.Fatalf("GET %s = %d %s", tc.target, got.Code, got.Body.String())
			}
			for _, want := range tc.wants {
				if !strings.Contains(got.Body.String(), want) {
					t.Errorf("GET %s lacks %q: %s", tc.target, want, got.Body.String())
				}
			}
			// The reference mux serves /api/v0 only; the dest v1 alias
			// must answer exactly what core answers on v0.
			ref := corrLiveGet(refMux, strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1), "Bearer "+corrLiveKey, "")
			if got.Body.String() != ref.Body.String() || got.Code != ref.Code {
				t.Errorf("differential mismatch for %s:\ngot  (%d): %s\nwant (%d): %s", tc.target, got.Code, got.Body.String(), ref.Code, ref.Body.String())
			}
		})
	}
	if got := coreHits.Load(); got != 0 {
		t.Errorf("core hits = %d, want 0 (every route served locally)", got)
	}
}

func seedK8sRoutesPG(t *testing.T, db *retireLiveDB, scope, cluster, repo, deployID string) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, payload
	) VALUES ($1, 'kubernetes_cluster', 'kubernetes', $2, 'kubernetes_live', $2, $3, $3, 'active', '{}'::jsonb)`,
		scope, cluster, now)
	for _, row := range []struct{ id, kind, name, repo string }{
		{deployID, "Deployment", "api", repo},
		{strings.Replace(scope, "k8c-scope-", "k8c-svc-", 1), "Service", "api-svc", ""},
	} {
		db.exec(t, `INSERT INTO kubernetes_live_objects_current (
			cluster_id, object_id, scope_id, generation_id, namespace, kind, api_version,
			name, uid, environment, node_instance_type, observed_at
		) VALUES ($1, $2, $3, 'gen-k8c', 'payments', $4, 'apps/v1', $5, $2, 'prod', 'm7g.large', $6)`,
			cluster, row.id, scope, row.kind, row.name, now)
		if row.repo == "" {
			continue
		}
		// owning_repo_id lives in the ownership read model (eshu migration 558).
		db.exec(t, `INSERT INTO kubernetes_live_object_ownership_current (
			cluster_id, object_id, scope_id, generation_id, owning_repo_id, ownership_source
		) VALUES ($1, $2, $3, 'gen-k8c', $4, 'gitops_deploys_from')`,
			cluster, row.id, scope, row.repo)
	}
}
