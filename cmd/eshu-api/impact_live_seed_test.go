// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Seed and harness helpers for TestImpactCombinedLive (census L8
// local version): the counting core origin, the flag-ON boot
// environment, the disposable-graph seed, and the content seed.
// The live env names themselves stay inside the Test function
// (the lane census requires that), so this file names none.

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
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// The core origin is the package's countingCore stub
// (supplychain_boot_test.go): it counts every hit and answers
// {"relayed":true}, so flag-ON legs prove hits stay at zero and
// the flag-OFF control proves the forward still reaches it.

// impactLiveEnv is the boot environment for one combined-proof
// boot: the impact flag in the given state, the impact reader
// DSN, the shared graph-read set, and every sibling lane blanked
// so only the impact lane wires.
func impactLiveEnv(dsn, uri, user, pass string, on bool) map[string]string {
	flag := ""
	if on {
		flag = "true"
	}
	env := map[string]string{
		api.ImpactComputeEnvVar:      flag,
		impactread.DSNEnv:            dsn,
		impactread.MaxConnsEnv:       "",
		api.StatusComputeEnvVar:      "",
		statusread.DSNEnv:            "",
		api.SupplyChainComputeEnvVar: "",
		supplyread.DSNEnv:            "",
		api.DeltaUnionComputeEnvVar:  "",
		"ESHU_API_AUTH_COMPUTE":      "",
		"ESHU_LOCAL_AUTH":            "",
		"ESHU_API_ADMIN_READ_DSN":    "",
		"ESHU_API_AUTH_READ_DSN":     "",
		ackFlag:                      "",
		retireFlag:                   "",
		scopedTokensFileEnv:          "",
	}
	for k, v := range statusGraphGates(uri, user, pass) {
		env[k] = v
	}
	return env
}

// impactLiveSeed names every seeded row and node of one combined
// proof run. The suffix keeps concurrent or repeated runs on a
// shared disposable graph from colliding.
type impactLiveSeed struct {
	repoA, repoB, repoC, repoD             string // Repository ids
	nameA, nameB, nameC, nameD             string // Repository names
	svc, workloadID, workloadBareID        string
	endpointID, endpointPath               string
	resID, resName                         string
	fileID, entityID, entityName, funcName string
	tableID, tableName                     string
	topic                                  string
}

func newImpactLiveSeed() *impactLiveSeed {
	sfx := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	s := &impactLiveSeed{
		repoA: "impactlive-repo-a-" + sfx, repoB: "impactlive-repo-b-" + sfx,
		repoC: "impactlive-repo-c-" + sfx, repoD: "impactlive-repo-d-" + sfx,
		nameA: "impactlive-payments-" + sfx, nameB: "impactlive-checkout-" + sfx,
		nameC: "impactlive-orders-" + sfx, nameD: "impactlive-ledger-" + sfx,
		svc:          "impactlive-svc-" + sfx,
		endpointID:   "impactlive-ep-" + sfx,
		endpointPath: "/impactlive/" + sfx,
		resID:        "impactlive-res-" + sfx, resName: "impactlive-bucket-" + sfx,
		fileID:  "impactlive-file-" + sfx,
		tableID: "impactlive-tbl-" + sfx, tableName: "impactlive_orders_" + strings.ReplaceAll(sfx, "-", "_"),
		entityID:   "impactlive-ent-" + sfx,
		entityName: "impactLiveHandler" + strings.ReplaceAll(sfx, "-", ""),
		funcName:   "impactLiveFunc" + strings.ReplaceAll(sfx, "-", ""),
		topic:      "impactliveauth" + strings.ReplaceAll(sfx, "-", ""),
	}
	s.workloadID = "workload:" + s.repoA + ":" + s.svc
	s.workloadBareID = "workload:" + s.svc
	return s
}

// seedImpactGraphLive plants the combined-proof graph through a
// raw write driver (test-only) and registers its deletion:
// four repositories in a DEPENDS_ON chain (C->B->A->D), the
// service workloads defined by A, one exposed endpoint, one
// cloud resource, and the file/function pair the content rows
// mirror.
func seedImpactGraphLive(t *testing.T, uri, user, pass string, s *impactLiveSeed) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(ctx) })
	params := map[string]any{
		"repoA": s.repoA, "repoB": s.repoB, "repoC": s.repoC, "repoD": s.repoD,
		"nameA": s.nameA, "nameB": s.nameB, "nameC": s.nameC, "nameD": s.nameD,
		"svc": s.svc, "wl": s.workloadID, "wlBare": s.workloadBareID,
		"ep": s.endpointID, "epPath": s.endpointPath,
		"res": s.resID, "resName": s.resName,
		"file": s.fileID, "ent": s.entityID, "funcName": s.funcName,
		"tbl": s.tableID, "tblName": s.tableName,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (a:Repository {id: $repoA, name: $nameA, evidence_source: 'projector/canonical'})
CREATE (b:Repository {id: $repoB, name: $nameB, evidence_source: 'projector/canonical'})
CREATE (c:Repository {id: $repoC, name: $nameC, evidence_source: 'projector/canonical'})
CREATE (d:Repository {id: $repoD, name: $nameD, evidence_source: 'projector/canonical'})
CREATE (c)-[:DEPENDS_ON]->(b)
CREATE (b)-[:DEPENDS_ON]->(a)
CREATE (a)-[:DEPENDS_ON]->(d)
CREATE (w:Workload {id: $wl, name: $svc, repo_id: $repoA, generation_id: 'gen-1'})
CREATE (a)-[:DEFINES]->(w)
CREATE (w)-[:DEPLOYS_FROM]->(a)
CREATE (e:Endpoint {id: $ep, name: $epPath, path: $epPath, method: 'GET', repo_id: $repoA})
CREATE (a)-[:EXPOSES_ENDPOINT]->(e)
CREATE (r:CloudResource {id: $res, name: $resName, repo_id: $repoA, resource_id: $res, resource_type: 'aws_s3_bucket'})
CREATE (f:File {id: $file, path: 'src/alpha.go', name: 'alpha.go', repo_id: $repoA})
CREATE (a)-[:REPO_CONTAINS]->(f)
CREATE (fn:Function {id: $ent, name: $funcName, repo_id: $repoA})
CREATE (f)-[:CONTAINS]->(fn)
CREATE (fn)-[:CALLS]->(r)
CREATE (w)-[:USES]->(r)
CREATE (r)-[:DEPENDS_ON]->(w)
CREATE (w)-[:DEPENDS_ON]->(a)
CREATE (tbl:SqlTable {id: $tbl, name: $tblName, repo_id: $repoA})
CREATE (fn)-[:QUERIES_TABLE]->(tbl)`, params)
	t.Cleanup(func() {
		statusGraphExec(ctx, t, raw, `
MATCH (n) WHERE n.id IN [$repoA, $repoB, $repoC, $repoD, $wl, $wlBare, $ep, $res, $file, $ent, $tbl] DETACH DELETE n`, params)
	})
}

// seedImpactContentLive plants the smallest content rows the PG
// legs read: one file and its handler entity in repo A, the
// entity classified as an HTTP-handler taint source through the
// dead_code_root_kinds projection (the L6 corpus shape).
func seedImpactContentLive(t *testing.T, db *retireLiveDB, s *impactLiveSeed) {
	t.Helper()
	db.exec(t, `INSERT INTO content_files (repo_id, relative_path, content, content_hash, line_count, language, indexed_at)
VALUES ($1, 'src/alpha.go', $2, 'impactlivehash', 3, 'go', now())`,
		s.repoA, "package x // "+s.topic)
	db.exec(t, `INSERT INTO content_entities (entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, language, source_cache, metadata, indexed_at)
VALUES ($1, $2, 'src/alpha.go', 'Function', $3, 1, 3, 'go', $4, '{"dead_code_root_kinds":["go.net_http_handler_signature"]}'::jsonb, now())`,
		s.entityID, s.repoA, s.entityName, s.topic+" handler")
}

// impactPost sends one shared-key POST through h and returns the
// recorded answer.
func impactPost(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
