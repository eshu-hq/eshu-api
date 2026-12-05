// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// TestCompareCombinedLive is the dual-store live proof for
// POST /api/v0/compare/environments (#399): the real binary boot
// (srv.build) with ESHU_API_COMPARE_COMPUTE=true serves from a
// disposable PostgreSQL (a least-privilege role holding ONLY
// compareread.Grants()) and a disposable Neo4j (seeded Workload,
// WorkloadInstance, and CloudResource nodes), with zero core-origin
// hits. Selected by the dual-store live-impact CI job via
// ^Test.*CombinedLive$ and excluded by live-postgres.
func TestCompareCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined compare proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined compare proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestCompareCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "cmp", compareread.Grants())
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	core, coreHits := countingCore(t)

	suffix := liveHex(t, 4)
	repoID := "cmp-live-repo-" + suffix
	workloadName := "orders-" + suffix
	workloadID := "workload:" + repoID + ":" + workloadName
	seedCompareLivePG(t, db, repoID, workloadName)
	seedCompareLiveGraph(ctx, t, raw, repoID, workloadID, workloadName, suffix)

	makeEnv := func(on bool) map[string]string {
		flagVal := ""
		if on {
			flagVal = "true"
		}
		env := map[string]string{
			api.CompareComputeEnvVar:       flagVal,
			compareread.DSNEnv:             db.roleDSN(role, "auto"),
			compareread.MaxConnsEnv:        "",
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
		for k, v := range statusGraphGates(neoURI, user, pass) {
			env[k] = v
		}
		return env
	}

	postAccept := func(b *boot, body, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v0/compare/environments", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer key")
		req.Header.Set("Content-Type", "application/json")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		return rec
	}

	t.Run("flag on serves both stores locally with zero core hits", func(t *testing.T) {
		b, logs := bootRetireLane(t, core.URL, makeEnv(true))
		if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"db_ready":true`) ||
			!strings.Contains(logs.String(), `"library":true`) {
			t.Fatalf("compare boot is not ready; logs:\n%s", logs.String())
		}

		// 1) Materialized diff (qa vs prod) in plain and envelope shapes.
		diffReq := fmt.Sprintf(`{"workload_id":%q,"left":"qa","right":"prod"}`, workloadID)
		for _, accept := range []string{"", api.EnvelopeMIME} {
			rec := postAccept(b, diffReq, accept)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("diff accept=%q = %d %s, want 200", accept, rec.Code, body)
			}
			for _, want := range []string{`"status":"present"`, `"change":"added"`, `"change":"removed"`} {
				if !strings.Contains(body, want) {
					t.Errorf("diff accept=%q lacks %s: %s", accept, want, body)
				}
			}
		}

		// 2) Inferred environment (staging vs prod): proves least-privilege
		//    compareread.Grants() on public.content_files drives
		//    status="inferred" / confidence=0.35 end-to-end.
		inferredReq := fmt.Sprintf(`{"workload_id":%q,"left":"staging","right":"prod"}`, workloadID)
		recInf := postAccept(b, inferredReq, "")
		if recInf.Code != http.StatusOK || !strings.Contains(recInf.Body.String(), `"status":"inferred"`) ||
			!strings.Contains(recInf.Body.String(), `"confidence":0.35`) {
			t.Fatalf("inferred = %d %s, want 200 status=inferred confidence=0.35", recInf.Code, recInf.Body.String())
		}

		// 3) Handle ladder fallback (fetchWorkloadByName via workload:<name>).
		handleReq := fmt.Sprintf(`{"workload_id":%q,"left":"qa","right":"prod"}`, "workload:"+workloadName)
		recHandle := postAccept(b, handleReq, "")
		if recHandle.Code != http.StatusOK || !strings.Contains(recHandle.Body.String(), workloadID) {
			t.Fatalf("handle fallback = %d %s, want 200 resolving %s", recHandle.Code, recHandle.Body.String(), workloadID)
		}

		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits = %d after flag-ON legs, want 0", got)
		}
	})

	t.Run("flag off forwards to core", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, core.URL, makeEnv(false))
		diffReq := fmt.Sprintf(`{"workload_id":%q,"left":"qa","right":"prod"}`, workloadID)
		rec := postAccept(b, diffReq, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("flag OFF = %d %s, want core stub relay 200", rec.Code, rec.Body.String())
		}
		if got := coreHits.Load(); got != before+1 {
			t.Errorf("core hits = %d (was %d), want +1 forward", got, before)
		}
	})
}

func seedCompareLivePG(t *testing.T, db *retireLiveDB, repoID, workloadName string) {
	t.Helper()
	now := time.Now().UTC()
	relPath := fmt.Sprintf("deploy/%s/staging.yaml", workloadName)
	content := fmt.Sprintf("service: %s\nenvironment: staging\nhost: %s.staging.example.com\n", workloadName, workloadName)
	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash,
		line_count, language, indexed_at, artifact_type
	) VALUES ($1, $2, 'live-sha-1', $3, 'live-hash-1', 3, 'yaml', $4, 'config')`,
		repoID, relPath, content, now)
}

func seedCompareLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, repoID, workloadID, workloadName, suffix string) {
	t.Helper()
	instQA := "wi:live:qa:" + suffix
	instProd := "wi:live:prod:" + suffix
	crShared := "cr:live:shared:" + suffix
	crQA := "cr:live:qa:" + suffix
	crProd := "cr:live:prod:" + suffix
	params := map[string]any{
		"repoID": repoID, "workloadID": workloadID, "workloadName": workloadName,
		"instQA": instQA, "instProd": instProd,
		"crShared": crShared, "crQA": crQA, "crProd": crProd,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (w:Workload {id: $workloadID, name: $workloadName, kind: 'service', repo_id: $repoID})
CREATE (iqa:WorkloadInstance {id: $instQA, name: 'orders-qa', kind: 'deployment', environment: 'qa', workload_id: $workloadID})
CREATE (iprod:WorkloadInstance {id: $instProd, name: 'orders-prod', kind: 'deployment', environment: 'prod', workload_id: $workloadID})
CREATE (c1:CloudResource {id: $crShared, name: 'orders-db', kind: 'rds', provider: 'aws', environment: 'shared'})
CREATE (c2:CloudResource {id: $crQA, name: 'orders-qa-sqs', kind: 'sqs', provider: 'aws', environment: 'qa'})
CREATE (c3:CloudResource {id: $crProd, name: 'orders-prod-redis', kind: 'elasticache', provider: 'aws', environment: 'prod'})
CREATE (iqa)-[:USES {confidence: 0.9, reason: 'terraform', environment: 'qa'}]->(c1)
CREATE (iqa)-[:USES {confidence: 0.8, reason: 'terraform', environment: 'qa'}]->(c2)
CREATE (iprod)-[:USES {confidence: 0.9, reason: 'terraform', environment: 'prod'}]->(c1)
CREATE (iprod)-[:USES {confidence: 0.7, reason: 'helm', environment: 'prod'}]->(c3)`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (w:Workload {id: $workloadID}) DETACH DELETE w`, params)
		statusGraphExec(context.Background(), t, raw,
			`MATCH (i:WorkloadInstance) WHERE i.id IN [$instQA, $instProd] DETACH DELETE i`, params)
		statusGraphExec(context.Background(), t, raw,
			`MATCH (c:CloudResource) WHERE c.id IN [$crShared, $crQA, $crProd] DETACH DELETE c`, params)
	})
}
