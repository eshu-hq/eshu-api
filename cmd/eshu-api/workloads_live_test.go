// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestWorkloadsCombinedLive is the dual-store live proof for the two Wave 2G
// workloads routes (#314 context, #315 story): boots real srv.build with
// ESHU_API_WORKLOADS_CONTEXT_COMPUTE=1 and ESHU_API_WORKLOADS_STORY_COMPUTE=1
// over a disposable PG18 database (least-privilege role holding ONLY
// servicesread.Grants()) and a disposable Community Neo4j graph, proves
// differential parity against a standalone coreserve reference mux across
// 200 (plain/envelope/handles/handle-lookup), 400, 404, /api/v1/, and trailing
// slashes, proves zero core-origin calls (screaming core), and proves flag-OFF
// forward control. Selected by live-impact via ^Test.*CombinedLive$.
func TestWorkloadsCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined workloads proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined workloads proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestWorkloadsCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "wkld", servicesread.Grants())
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })

	suffix := liveHex(t, 4)
	seed := servicesLiveSeed{
		suffix:       suffix,
		repoID:       "wkld-live-repo-" + suffix,
		consumerRepo: "wkld-live-consumer-" + suffix,
		serviceName:  "checkout-" + suffix,
		workloadID:   "workload:wkld-live-repo-" + suffix + ":checkout-" + suffix,
	}
	seedServicesLivePG(t, db, seed)
	seedWorkloadsLiveGraph(ctx, t, raw, seed)

	makeEnv := func(on bool) map[string]string {
		flagVal := ""
		if on {
			flagVal = "true"
		}
		env := map[string]string{
			api.ServicesComputeEnvVar:      "",
			servicesread.DSNEnv:            db.roleDSN(role, "auto"),
			servicesread.MaxConnsEnv:       "",
			api.CompareComputeEnvVar:       "",
			compareread.DSNEnv:             "",
			api.CodeownersComputeEnvVar:    "",
			codeownersread.DSNEnv:          "",
			api.DocumentationComputeEnvVar: "",
			api.SecretsIAMComputeEnvVar:    "",
			api.IaCComputeEnvVar:           "",
			api.IaCDeadComputeEnvVar:       "",
			findingsread.DSNEnv:            "",
			api.ImpactComputeEnvVar:        "",
			impactread.DSNEnv:              "",
			api.StatusComputeEnvVar:        "",
			statusread.DSNEnv:              "",
			api.SupplyChainComputeEnvVar:   "",
			supplyread.DSNEnv:              "",
			api.DeltaUnionComputeEnvVar:    "",
			"ESHU_API_AUTH_COMPUTE":        "",
			"ESHU_LOCAL_AUTH":              "",
			"ESHU_API_ADMIN_READ_DSN":      "",
			"ESHU_API_AUTH_READ_DSN":       "",
			ackFlag:                        "",
			retireFlag:                     "",
			scopedTokensFileEnv:            "",
		}
		for _, lane := range api.WaveComputeLanes() {
			env[api.WaveComputeEnvVar(lane)] = ""
		}
		env[api.WorkloadsContextComputeEnvVar] = flagVal
		env[api.WorkloadsStoryComputeEnvVar] = flagVal
		for k, v := range statusGraphGates(neoURI, user, pass) {
			env[k] = v
		}
		return env
	}

	refCfg, err := servicesread.LoadConfig(func(k string) string {
		if k == servicesread.DSNEnv {
			return db.roleDSN(role, "auto")
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ref servicesread.LoadConfig: %v", err)
	}
	refDB, err := servicesread.Open(refCfg, servicesread.OpenOptions{})
	if err != nil {
		t.Fatalf("ref servicesread.Open: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	refGraphCfg, refGraphEnabled, err := graphread.LoadConfig(func(k string) string { return statusGraphGates(neoURI, user, pass)[k] }, "neo4j")
	if err != nil || !refGraphEnabled {
		t.Fatalf("ref graphread.LoadConfig: enabled=%v err=%v", refGraphEnabled, err)
	}
	refGraph, err := graphread.OpenSource(refGraphCfg)
	if err != nil {
		t.Fatalf("ref graphread.OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = refGraph.Close(context.Background()) })
	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		Graph:                     refGraph.QueryRunner().WithCoreCallerDeadline(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    "key",
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}

	getReq := func(h http.Handler, target, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer key")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on differential parity across #314 and #315 with zero core calls", func(t *testing.T) {
		scream := screamingCore(t)
		t.Cleanup(scream.Close)
		b, logs := bootRetireLane(t, scream.URL, makeEnv(true))
		if !strings.Contains(logs.String(), `"lane":"workloads_context"`) ||
			!strings.Contains(logs.String(), `"lane":"workloads_story"`) ||
			!strings.Contains(logs.String(), `"msg":"wave compute lane wired"`) {
			t.Fatalf("workloads lanes did not wire cleanly; logs:\n%s", logs.String())
		}

		cases := []struct {
			name       string
			target     string
			accept     string
			wantStatus int
			wantSubstr string
		}{
			{"context 200 plain", "/api/v0/workloads/" + seed.workloadID + "/context", "", http.StatusOK, "eks-prod"},
			{"context 200 envelope", "/api/v0/workloads/" + seed.workloadID + "/context", api.EnvelopeMIME, http.StatusOK, "eks-prod"},
			{"context 200 handles", "/api/v0/workloads/" + seed.workloadID + "/context?evidence_detail=handles", api.EnvelopeMIME, http.StatusOK, "evidence_detail_drilldown"},
			{"context 200 handle lookup", "/api/v0/workloads/workload:" + seed.serviceName + "/context", "", http.StatusOK, seed.workloadID},
			{"context v1 alias", "/api/v1/workloads/" + seed.workloadID + "/context", api.EnvelopeMIME, http.StatusOK, "eks-prod"},
			{"context 400 bad evidence_detail", "/api/v0/workloads/" + seed.workloadID + "/context?evidence_detail=bogus", api.EnvelopeMIME, http.StatusBadRequest, "invalid_argument"},
			{"context 404 unknown", "/api/v0/workloads/no-such-" + suffix + "/context", "", http.StatusNotFound, ""},
			{"context trailing slash 404", "/api/v0/workloads/" + seed.workloadID + "/context/", "", http.StatusNotFound, ""},
			{"story 200 plain", "/api/v0/workloads/" + seed.workloadID + "/story", "", http.StatusOK, "eks-prod"},
			{"story 200 envelope", "/api/v0/workloads/" + seed.workloadID + "/story", api.EnvelopeMIME, http.StatusOK, "eks-prod"},
			{"story handle echoes resolved id", "/api/v0/workloads/workload:" + seed.serviceName + "/story", "", http.StatusOK, `"workload_id":"` + seed.workloadID + `"`},
			{"story v1 alias", "/api/v1/workloads/" + seed.workloadID + "/story", api.EnvelopeMIME, http.StatusOK, seed.workloadID},
			{"story 404 unknown", "/api/v0/workloads/no-such-" + suffix + "/story", "", http.StatusNotFound, ""},
			{"story trailing slash 404", "/api/v0/workloads/" + seed.workloadID + "/story/", "", http.StatusNotFound, ""},
		}

		for _, tc := range cases {
			got := getReq(b.handler, tc.target, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			want := getReq(refMux, directTarget, tc.accept)
			if got.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body=%s", tc.name, got.Code, tc.wantStatus, got.Body.String())
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Errorf("%s: differential mismatch:\ngot  (%d): %s\nwant (%d): %s", tc.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(got.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body missing %q: %s", tc.name, tc.wantSubstr, got.Body.String())
			}
		}
	})

	t.Run("least privilege probe and ungranted column refusal", func(t *testing.T) {
		rep, err := servicesread.Probe(ctx, refDB)
		if err != nil || rep.Verdict != servicesread.VerdictCompatible || len(rep.Missing) != 0 {
			t.Fatalf("Probe = (%+v, %v), want compatible", rep, err)
		}
		var dummy string
		if err := refDB.QueryRowContext(ctx, `SELECT content_lower FROM content_files LIMIT 1`).Scan(&dummy); err == nil {
			t.Error("SELECT content_files.content_lower succeeded, want permission refusal")
		}
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		core, coreHits := countingCore(t)
		b, _ := bootRetireLane(t, core.URL, makeEnv(false))
		for _, target := range []string{
			"/api/v0/workloads/" + seed.workloadID + "/context",
			"/api/v0/workloads/" + seed.workloadID + "/story",
		} {
			rec := getReq(b.handler, target, "")
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
				t.Errorf("flag OFF %s = %d %s, want core stub relay 200", target, rec.Code, rec.Body.String())
			}
		}
		if got := coreHits.Load(); got != 2 {
			t.Errorf("core hits = %d, want 2 forwards", got)
		}
	})
}

func seedWorkloadsLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, s servicesLiveSeed) {
	t.Helper()
	epID := "ep:wkld:" + s.suffix
	instID := "wi:wkld:" + s.suffix
	platID := "plat:wkld:" + s.suffix
	params := map[string]any{
		"repoID":       s.repoID,
		"consumerRepo": s.consumerRepo,
		"serviceName":  s.serviceName,
		"workloadID":   s.workloadID,
		"epID":         epID,
		"instID":       instID,
		"platID":       platID,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (r:Repository {id: $repoID, name: $serviceName})
CREATE (cr:Repository {id: $consumerRepo, name: $consumerRepo})
CREATE (w:Workload {id: $workloadID, name: $serviceName, kind: 'service', repo_id: $repoID})
CREATE (i:WorkloadInstance {
    id: $instID, name: $serviceName + '-prod', kind: 'deployment',
    environment: 'prod', workload_id: $workloadID,
    materialization_confidence: 0.95, materialization_provenance: ['kubernetes']
})
CREATE (p:Platform {id: $platID, name: 'eks-prod', kind: 'kubernetes'})
CREATE (ep:Endpoint {
    id: $epID, path: '/v1/orders', methods: ['post'], operation_ids: ['createOrder'],
    source_kinds: ['openapi'], source_paths: ['openapi.yaml'],
    spec_versions: ['3.0.3'], api_versions: ['v1'],
    evidence_source: 'openapi', workload_id: $workloadID, workload_name: $serviceName
})
CREATE (r)-[:DEFINES {confidence: 0.95, reason: 'service_manifest'}]->(w)
CREATE (i)-[:INSTANCE_OF {confidence: 0.95, reason: 'deployment_match'}]->(w)
CREATE (i)-[:RUNS_ON {confidence: 0.95, reason: 'cluster_binding'}]->(p)
CREATE (r)-[:EXPOSES_ENDPOINT]->(ep)
CREATE (cr)-[:DEPENDS_ON]->(r)`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (n) WHERE n.id IN [$repoID, $consumerRepo, $workloadID, $epID, $instID, $platID] DETACH DELETE n`, params)
	})
}
