// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"fmt"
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

type serviceIntelLiveSeed struct {
	servicesLiveSeed
	ambigName        string
	catalogServiceID string
	providerSvcID    string
	incidentID       string
}

func seedServiceIntelLivePG(t *testing.T, db *retireLiveDB, s serviceIntelLiveSeed) {
	t.Helper()
	seedServicesLivePG(t, db, s.servicesLiveSeed)
	now := time.Now().UTC().Truncate(time.Second)

	scopes := []struct{ id, kind, sys string }{
		{"cat-intel-" + s.suffix, "service_catalog", "backstage"},
		{"pd-intel-" + s.suffix, "pagerduty_account", "pagerduty"},
		{"tf-intel-" + s.suffix, "terraform_state", "terraform"},
	}
	for _, sc := range scopes {
		gen := sc.id + "-gen"
		db.exec(t, `INSERT INTO ingestion_scopes (
			scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload
		) VALUES ($1, $2, $3, $1, $3, $1, $4, $4, 'active', NULL, '{}'::jsonb)`, sc.id, sc.kind, sc.sys, now)
		db.exec(t, `INSERT INTO scope_generations (
			scope_id, generation_id, status, trigger_kind, observed_at, ingested_at
		) VALUES ($1, $2, 'active', 'webhook', $3, $3)`, sc.id, gen, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, gen, sc.id)
	}

	insertFact := func(id, scopeID, kind, sys, uri, recID, payload string) {
		db.exec(t, `INSERT INTO fact_records (
			fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version,
			collector_kind, fencing_token, source_confidence, source_system, source_fact_key,
			source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family
		) VALUES ($1, $2, $3, $4, $1, '1.0.0', $5, 1, 'reported', $5, $1, $6, $7, $8, $8, FALSE, $9::jsonb, fact_domain_family($4))`,
			id, scopeID, scopeID+"-gen", kind, sys, uri, recID, now, payload)
	}

	catScope := "cat-intel-" + s.suffix
	pdScope := "pd-intel-" + s.suffix
	tfScope := "tf-intel-" + s.suffix

	insertFact("intel-cat-corr-"+s.suffix, catScope, "reducer_service_catalog_correlation", "backstage",
		"backstage://catalog", "intel-cat-corr-"+s.suffix,
		fmt.Sprintf(`{"provider":"backstage","entity_ref":"component:default/%s","display_name":%q,"repository_id":%q,"service_id":%q,"workload_id":%q,"outcome":"exact","provenance_only":"false","reason":"catalog workload match"}`,
			s.serviceName, s.serviceName, s.repoID, s.catalogServiceID, s.workloadID))

	insertFact("intel-inc-corr-"+s.suffix, pdScope, "reducer_incident_repository_correlation", "pagerduty",
		"https://example.pagerduty.com/services/"+s.providerSvcID, "intel-inc-corr-"+s.suffix,
		fmt.Sprintf(`{"provider":"pagerduty","repository_id":%q,"provider_service_id":%q,"outcome":"exact","provenance_only":"false"}`,
			s.repoID, s.providerSvcID))

	insertFact("intel-inc-"+s.suffix, pdScope, "incident.record", "pagerduty",
		"https://example.pagerduty.com/incidents/"+s.incidentID, s.incidentID,
		fmt.Sprintf(`{"provider":"pagerduty","provider_incident_id":%q,"status":"triggered","title":"live outage","service":{"id":%q,"summary":%q}}`,
			s.incidentID, s.providerSvcID, s.serviceName))

	insertFact("intel-app-rt-"+s.suffix, tfScope, "incident_routing.applied_pagerduty_resource", "terraform",
		"terraform://prod", "intel-app-rt-"+s.suffix,
		fmt.Sprintf(`{"source_class":"applied","source_kind":"terraform_state","outcome":"exact","resource_class":"service","terraform_state_address":"module.svc.pagerduty_service.main","resource_type":"pagerduty_service","resource_name":"main","module_address":"module.svc","provider_address":"registry.terraform.io/pagerduty/pagerduty","scope_id":%q,"state_generation_id":%q,"state_lineage":"lin-1","backend_kind":"s3","locator_hash":"loc-1","declared_match_state":"matched","redaction_state":"none","provider_object_id":%q}`,
			tfScope, tfScope+"-gen", s.providerSvcID))

	insertFact("intel-obs-rt-"+s.suffix, pdScope, "incident_routing.observed_pagerduty_service", "pagerduty",
		"https://example.pagerduty.com/services/"+s.providerSvcID, "intel-obs-rt-"+s.suffix,
		fmt.Sprintf(`{"provider":"pagerduty","source_class":"observed","source_kind":"pagerduty_api","outcome":"exact","resource_class":"service","provider_object_id":%q,"scope_id":%q,"declared_match_state":"matched","redaction_state":"none","service_id":%q,"status":"active"}`,
			s.providerSvcID, pdScope, s.providerSvcID))

	// Supply-chain findings: 1 shared (supports+winners) and 1 winners-only so ReadImpactFromWinners=true vs false differs in PG18.
	mkFinding := func(factID, cve, pkg string, score int, severity string) (string, string) {
		p, _ := json.Marshal(map[string]any{
			"finding_id": factID, "cve_id": cve, "package_id": pkg,
			"repository_id": s.repoID, "ecosystem": "npm",
			"impact_status": "affected_exact", "observed_version": "1.0.0",
			"match_reason": "npm_semver_affected_range", "priority_score": score,
			"priority_bucket": severity, "suppression_state": "active",
			"service_ids": []string{s.catalogServiceID}, "workload_ids": []string{s.workloadID},
		})
		ck := strings.Join([]string{cve, "", pkg, "", "", "", "1.0.0", "", "affected_exact", s.repoID, ""}, "|")
		return ck, string(p)
	}
	repoGen := "gen-" + s.suffix
	ck1, pay1 := mkFinding("intel-imp-1-"+s.suffix, "CVE-2025-1001", "npm:lodash", 90, "critical")
	ck2, pay2 := mkFinding("intel-imp-2-"+s.suffix, "CVE-2025-1002", "npm:axios", 75, "high")

	db.exec(t, `ALTER TABLE fact_records DISABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
		VALUES ($1, $2, $3, 'reducer_supply_chain_impact_finding', $1, 'test', $1, 'high', $4, $4, $5::jsonb, fact_domain_family('reducer_supply_chain_impact_finding'))`,
		"intel-imp-1-"+s.suffix, s.repoID, repoGen, now, pay1)
	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports (fact_id, canonical_key, scope_id, generation_id, finding_id, has_payload_finding_id, priority_score, source_confidence, suppression_state, impact_status, ecosystem, severity_bucket, repository_id, cve_id, package_id, subject_digest, image_ref, priority_bucket, observed_version, match_reason, payload)
		VALUES ($1, $2, $3, $4, $1, 1, 90, 'high', 'active', 'affected_exact', 'npm', 'critical', $3, 'CVE-2025-1001', 'npm:lodash', '', '', 'critical', '1.0.0', 'npm_semver_affected_range', $5::jsonb)`,
		"intel-imp-1-"+s.suffix, ck1, s.repoID, repoGen, pay1)
	for _, row := range []struct {
		id, ck, pay, cve, pkg, sev string
		score                      int
	}{
		{"intel-imp-1-" + s.suffix, ck1, pay1, "CVE-2025-1001", "npm:lodash", "critical", 90},
		{"intel-imp-2-" + s.suffix, ck2, pay2, "CVE-2025-1002", "npm:axios", "high", 75},
	} {
		db.exec(t, `INSERT INTO supply_chain_impact_canonical_winners (canonical_key, winner_fact_id, winner_scope_id, finding_id, priority_score, source_count, impact_status, ecosystem, severity_bucket, repository_id, cve_id, package_id, subject_digest, image_ref, priority_bucket, observed_version, match_reason, suppression_state, service_ids, workload_ids, environments, materialized_at, payload, source_confidence)
			VALUES ($1, $2, $3, $2, $4, 1, 'affected_exact', 'npm', $5, $3, $6, $7, '', '', $5, '1.0.0', 'npm_semver_affected_range', 'active', $8::jsonb, $9::jsonb, '[]'::jsonb, $10, $11::jsonb, 'high')`,
			row.ck, row.id, s.repoID, row.score, row.sev, row.cve, row.pkg,
			fmt.Sprintf("[%q]", s.catalogServiceID), fmt.Sprintf("[%q]", s.workloadID), now, row.pay)
	}
	db.exec(t, `ALTER TABLE fact_records ENABLE TRIGGER fact_records_reject_supply_chain_impact_finding`)
	db.exec(t, `DELETE FROM supply_chain_impact_finding_supports_dirty`)
	db.exec(t, `INSERT INTO supply_chain_impact_finding_supports_backfill (marker_name, contract_version, completed_at) VALUES ('supply_chain_impact_finding_supports_v1', 1, now())`)
	db.exec(t, `INSERT INTO supply_chain_impact_winners_materialization (singleton, shard_id, shard_count, materialized_at) VALUES (1, 0, 1, now())`)
}

func seedServiceIntelLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, s serviceIntelLiveSeed) {
	t.Helper()
	seedServicesLiveGraph(ctx, t, raw, s.servicesLiveSeed)
	ambA, ambB := "wi:amb-a:"+s.suffix, "wi:amb-b:"+s.suffix
	params := map[string]any{"ambName": s.ambigName, "ambA": ambA, "ambB": ambB}
	statusGraphExec(ctx, t, raw, `
CREATE (a:Workload {id: $ambA, name: $ambName, kind: 'service', repo_id: 'repo-amb-a'})
CREATE (b:Workload {id: $ambB, name: $ambName, kind: 'service', repo_id: 'repo-amb-b'})`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (n) WHERE n.id IN [$ambA, $ambB] DETACH DELETE n`, params)
	})
}

// TestServiceIntelligenceReportCombinedLive is the dual-store live proof for
// eshu-hq/eshu-api#280 (GET /api/v0/services/{service_name}/intelligence-report):
// boots the full eshu-api server over least-privilege servicesread.Grants() +
// supplyread.Grants() PG 18 roles and Community Neo4j, proves differential parity
// (populated incidents_support + supply_chain under both ReadImpactFromWinners=false
// and true, 404, 409, /api/v1/, envelope, trailing-slash 404), proves 135-col role
// rejection vs 136-col readiness, proves zero core calls when ON, and proves
// flag-OFF forward control. Selected by live-impact via ^Test.*CombinedLive$.
func TestServiceIntelligenceReportCombinedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the combined intelligence report proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the combined intelligence report proof needs a live graph")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestServiceIntelligenceReportCombinedLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	svcRole := db.createLoginRole(t, "svcintel", servicesread.Grants())
	scRole := db.createLoginRole(t, "scintel", supplyread.Grants())
	user, pass := statusNeoCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(neoURI, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })
	_, coreHits := countingCore(t)

	suffix := liveHex(t, 4)
	seed := serviceIntelLiveSeed{
		servicesLiveSeed: servicesLiveSeed{
			suffix: suffix, repoID: "intel-repo-" + suffix, consumerRepo: "intel-cons-" + suffix,
			serviceName: "intel-svc-" + suffix, workloadID: "workload:intel-repo-" + suffix + ":intel-svc-" + suffix,
		},
		ambigName:        "intel-ambig-" + suffix,
		catalogServiceID: "service:intel-" + suffix,
		providerSvcID:    "PSVC-INTEL-" + suffix,
		incidentID:       "PINC-INTEL-" + suffix,
	}
	seedServiceIntelLivePG(t, db, seed)
	seedServiceIntelLiveGraph(ctx, t, raw, seed)

	makeEnv := func(on, winners bool) map[string]string {
		flag, wflag := "", "false"
		if on {
			flag = "true"
		}
		if winners {
			wflag = "true"
		}
		return map[string]string{
			api.ServiceIntelligenceReportComputeEnvVar: flag,
			servicesread.DSNEnv:                        db.roleDSN(svcRole, "auto"),
			servicesread.MaxConnsEnv:                   "",
			supplyread.DSNEnv:                          db.roleDSN(scRole, "auto"),
			supplyread.MaxConnsEnv:                     "",
			supplyChainWinnersGateEnv:                  wflag,
			api.ServicesComputeEnvVar:                  "",
			api.SupplyChainComputeEnvVar:               "",
			api.CompareComputeEnvVar:                   "",
			compareread.DSNEnv:                         "",
			api.CodeownersComputeEnvVar:                "",
			codeownersread.DSNEnv:                      "",
			api.DocumentationComputeEnvVar:             "",
			api.SecretsIAMComputeEnvVar:                "",
			api.IaCComputeEnvVar:                       "",
			api.IaCDeadComputeEnvVar:                   "",
			findingsread.DSNEnv:                        "",
			api.ImpactComputeEnvVar:                    "",
			impactread.DSNEnv:                          "",
			api.StatusComputeEnvVar:                    "",
			statusread.DSNEnv:                          "",
			graphBackendEnvVar:                         "neo4j",
			graphread.EnvURI:                           neoURI,
			graphread.EnvUsername:                      user,
			graphread.EnvPassword:                      pass,
			graphread.EnvDatabase:                      "neo4j",
			"ESHU_API_AUTH_COMPUTE":                    "",
			"ESHU_API_ADMIN_READ_DSN":                  "",
			"ESHU_API_AUTH_READ_DSN":                   "",
			ackFlag:                                    "",
			retireFlag:                                 "",
		}
	}

	svcCfg, err := servicesread.LoadConfig(func(k string) string {
		if k == servicesread.DSNEnv {
			return db.roleDSN(svcRole, "auto")
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ref servicesread.LoadConfig: %v", err)
	}
	svcRefDB, err := servicesread.Open(svcCfg, servicesread.OpenOptions{})
	if err != nil {
		t.Fatalf("ref servicesread.Open: %v", err)
	}
	t.Cleanup(func() { _ = svcRefDB.Close() })

	scCfg, err := supplyread.LoadConfig(func(k string) string {
		if k == supplyread.DSNEnv {
			return db.roleDSN(scRole, "auto")
		}
		return ""
	})
	if err != nil {
		t.Fatalf("ref supplyread.LoadConfig: %v", err)
	}
	scRefDB, err := supplyread.Open(scCfg, supplyread.OpenOptions{})
	if err != nil {
		t.Fatalf("ref supplyread.Open: %v", err)
	}
	t.Cleanup(func() { _ = scRefDB.Close() })

	refGraphCfg, refGraphEnabled, err := graphread.LoadConfig(func(k string) string { return statusGraphGates(neoURI, user, pass)[k] }, "neo4j")
	if err != nil || !refGraphEnabled {
		t.Fatalf("ref graphread.LoadConfig: enabled=%v err=%v", refGraphEnabled, err)
	}
	refGraph, err := graphread.OpenSource(refGraphCfg)
	if err != nil {
		t.Fatalf("reference graph OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = refGraph.Close(context.Background()) })

	refFor := func(winners bool) http.Handler {
		mux := http.NewServeMux()
		if err := coreserve.MountServiceIntelligenceReport(mux, coreserve.ServiceIntelligenceReportDeps{
			DB: svcRefDB, SupplyChainDB: scRefDB,
			Graph: refGraph.QueryRunner(), GraphBackend: coreserve.GraphBackendNeo4j,
			ReadImpactFromWinners: winners, Profile: coreserve.QueryProfile("production"),
			Getenv: servicesGateGetenv(),
		}); err != nil {
			t.Fatalf("MountServiceIntelligenceReport(%v): %v", winners, err)
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mux.ServeHTTP(w, r.WithContext(coreserve.ContextWithSharedAuthContext(r.Context())))
		})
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

	for _, winners := range []bool{false, true} {
		label := fmt.Sprintf("winners=%v", winners)
		wantSC := "has 1 supply-chain impact finding(s)."
		if winners {
			wantSC = "has 2 supply-chain impact finding(s)."
		}
		t.Run(label, func(t *testing.T) {
			b, logs := bootRetireLane(t, makeEnv(true, winners))
			if !strings.Contains(logs.String(), `"library":true`) {
				t.Fatalf("%s: boot not library=true; logs:\n%s", label, logs.String())
			}
			refMux := refFor(winners)
			cases := []struct {
				name, target, accept string
				wantStatus           int
				wantSubstrs          []string
			}{
				{"200 plain", "/api/v0/services/" + seed.serviceName + "/intelligence-report", "", http.StatusOK, []string{seed.serviceName, seed.incidentID, "has 1 routed incident(s).", wantSC}},
				{"200 envelope", "/api/v0/services/" + seed.serviceName + "/intelligence-report", api.EnvelopeMIME, http.StatusOK, []string{seed.serviceName, seed.incidentID, "has 1 routed incident(s).", wantSC, `"data"`}},
				{"v1 alias", "/api/v1/services/" + seed.serviceName + "/intelligence-report", api.EnvelopeMIME, http.StatusOK, []string{seed.serviceName, seed.incidentID, "has 1 routed incident(s).", wantSC}},
				{"404 unknown", "/api/v0/services/no-such-" + suffix + "/intelligence-report", "", http.StatusNotFound, nil},
				{"409 ambiguous", "/api/v0/services/" + seed.ambigName + "/intelligence-report", "", http.StatusConflict, nil},
			}
			for _, tc := range cases {
				got := getReq(b.handler, tc.target, tc.accept)
				directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
				want := getReq(refMux, directTarget, tc.accept)
				if got.Code != tc.wantStatus {
					t.Fatalf("%s %s: status=%d, want %d; body=%s", label, tc.name, got.Code, tc.wantStatus, got.Body.String())
				}
				if got.Code != want.Code || normalizeIncidentLiveBody(got.Body.String()) != normalizeIncidentLiveBody(want.Body.String()) {
					t.Errorf("%s %s differential mismatch:\ngot  (%d): %s\nwant (%d): %s", label, tc.name, got.Code, got.Body.String(), want.Code, want.Body.String())
				}
				for _, sub := range tc.wantSubstrs {
					if !strings.Contains(got.Body.String(), sub) {
						t.Errorf("%s %s missing %q in %s", label, tc.name, sub, got.Body.String())
					}
				}
			}
			trail := getReq(b.handler, "/api/v0/services/"+seed.serviceName+"/intelligence-report/", "")
			if trail.Code != http.StatusNotFound {
				t.Errorf("%s trailing slash = %d, want 404", label, trail.Code)
			}
		})
	}
	if got := coreHits.Load(); got != 0 {
		t.Errorf("coreHits = %d on flag ON legs, want 0", got)
	}

	t.Run("135-col role fails probe while 136-col passes", func(t *testing.T) {
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (stable_fact_key) ON public.fact_records FROM "%s"`, svcRole.name))
		defer db.exec(t, fmt.Sprintf(`GRANT SELECT (stable_fact_key) ON public.fact_records TO "%s"`, svcRole.name))
		b, logs := bootRetireLane(t, makeEnv(true, false))
		if strings.Contains(logs.String(), `"library":true`) || !strings.Contains(logs.String(), "stable_fact_key") {
			t.Fatalf("135-col role should refuse library wiring naming stable_fact_key; logs:\n%s", logs.String())
		}
		if rec := getReq(b.handler, "/api/v0/services/"+seed.serviceName+"/intelligence-report", ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("135-col degraded status = %d, want 503", rec.Code)
		}
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		b, _ := bootRetireLane(t, makeEnv(false, false))
		rec := getReq(b.handler, "/api/v0/services/"+seed.serviceName+"/intelligence-report", "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") || coreHits.Load() != before {
			t.Fatalf("flag OFF = status %d body=%s hits delta %d, want fail-closed 503 unconfigured / 0 core hits", rec.Code, rec.Body.String(), coreHits.Load()-before)
		}
	})
}
