// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/findingsread"
)

// Seeded identifiers for TestIaCResourcesCombinedLive. The content scope
// has an active generation (served) and a superseded one (never
// served); the AWS scope carries drift findings for one account; a
// second AWS scope belongs to another account.
const (
	iacLiveContentScope = "iac-live-content-scope"
	iacLiveAWSScope     = "aws:123456789012:us-east-1:s3"
	iacLiveOtherScope   = "aws:210987654321:us-east-1:s3"
	iacLiveMarker       = "infra_resource_entities_v2"
	iacLiveDriftKind    = "reducer_aws_cloud_runtime_drift_finding"
	iacLiveReadModel    = "read model"
	iacLiveCTE          = "active-generation CTE"
	iacLiveDirty        = "dirty repository"
)

// iacLiveNode is one seeded graph projection.
type iacLiveNode struct{ label, name, gen string }

// iacLiveNodes are the graph projections the resources hydration reads:
// the CTE candidates carry their active generation (the handler checks
// it), the read-model candidates carry none. Every node carries the
// graph-only values resource_service "graph-svc" and line_number 7, so
// a served row proves the graph leg ran.
var iacLiveNodes = map[string]iacLiveNode{
	"tf-live-a":   {"TerraformResource", "aws_s3_bucket.a", "gen-iac-active"},
	"tf-live-mod": {"TerraformModule", "module.network", "gen-iac-active"},
	"tf-rm-a":     {"TerraformResource", "aws_s3_bucket.rm_a", ""},
	"tf-rm-mod":   {"TerraformModule", "module.rm", ""},
	"tf-rm-data":  {"TerraformDataSource", "data.aws_caller_identity.rm", ""},
}

// seedIaCLiveGraph plants iacLiveNodes on the harness graph (uid is the
// hydration key) and registers their cleanup.
func seedIaCLiveGraph(t *testing.T, h *findingsCombinedLive) {
	t.Helper()
	var ids []string
	for id := range iacLiveNodes {
		ids = append(ids, id)
	}
	for id, n := range iacLiveNodes {
		statusGraphExec(h.ctx, t, h.raw, `CREATE (n:`+n.label+` {uid: $id, id: $id, name: $name, generation_id: $gen,
			resource_type: 'aws_s3_bucket', provider: 'aws', resource_service: 'graph-svc', repo_id: 'repo-live',
			relative_path: 'main.tf', line_number: 7})`,
			map[string]any{"id": id, "name": n.name, "gen": n.gen})
	}
	t.Cleanup(func() {
		statusGraphExec(h.ctx, t, h.raw, `MATCH (n) WHERE n.uid IN $ids DETACH DELETE n`, map[string]any{"ids": ids})
	})
}

// seedIaCLive plants the scopes, generations, content-entity facts,
// read-model rows, and AWS drift facts.
func seedIaCLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	scope := func(id, kind, active, stale string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id)
			VALUES ($1, $2, 'eshu', $1, $2, $1, $3, $3, 'active', NULL)`, id, kind, now)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
	}
	scope(iacLiveContentScope, "repository", "gen-iac-active", "gen-iac-stale")
	scope(iacLiveAWSScope, "aws", "gen-aws-active", "gen-aws-stale")
	scope(iacLiveOtherScope, "aws", "gen-other-active", "")
	fact := func(id, scope, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload)
			VALUES ($1, $2, $3, $4, $1, 'aws', $1, $5, $5, $6, $7::jsonb)`, id, scope, gen, kind, now, tombstone, payload)
	}
	entity := func(id, name, typ string) string {
		return fmt.Sprintf(`{"entity_id":%q,"entity_name":%q,"entity_type":%q,"relative_path":"main.tf","repo_id":"repo-live","entity_metadata":{"resource_type":"aws_s3_bucket","provider":"aws"}}`, id, name, typ)
	}
	fact("fi-ent-a", iacLiveContentScope, "gen-iac-active", "content_entity", false, entity("tf-live-a", "aws_s3_bucket.a", "TerraformResource"))
	fact("fi-ent-mod", iacLiveContentScope, "gen-iac-active", "content_entity", false, entity("tf-live-mod", "module.network", "TerraformModule"))
	fact("fi-ent-stale", iacLiveContentScope, "gen-iac-stale", "content_entity", false, entity("tf-live-stale", "aws_s3_bucket.stale", "TerraformResource"))
	fact("fi-ent-tomb", iacLiveContentScope, "gen-iac-active", "content_entity", true, entity("tf-live-tomb", "aws_s3_bucket.tomb", "TerraformResource"))
	drift := func(arn, kind string) string {
		return fmt.Sprintf(`{"arn":%q,"finding_kind":%q,"management_status":"unmanaged","candidate_kind":"s3_bucket","confidence":0.9}`, arn, kind)
	}
	fact("fi-drift-a", iacLiveAWSScope, "gen-aws-active", iacLiveDriftKind, false, drift("arn:aws:s3:::bucket-live-a", "unmanaged_cloud_resource"))
	fact("fi-drift-b", iacLiveAWSScope, "gen-aws-active", iacLiveDriftKind, false, drift("arn:aws:s3:::bucket-live-b", "orphaned_cloud_resource"))
	fact("fi-drift-stale", iacLiveAWSScope, "gen-aws-stale", iacLiveDriftKind, false, drift("arn:aws:s3:::bucket-live-stale", "unmanaged_cloud_resource"))
	fact("fi-drift-tomb", iacLiveAWSScope, "gen-aws-active", iacLiveDriftKind, true, drift("arn:aws:s3:::bucket-live-tomb", "unmanaged_cloud_resource"))
	fact("fi-drift-other", iacLiveOtherScope, "gen-other-active", iacLiveDriftKind, false, drift("arn:aws:s3:::bucket-other", "unmanaged_cloud_resource"))
	for _, e := range []struct{ id, name, label string }{
		{"tf-rm-a", "aws_s3_bucket.rm_a", "TerraformResource"},
		{"tf-rm-mod", "module.rm", "TerraformModule"},
		{"tf-rm-data", "data.aws_caller_identity.rm", "TerraformDataSource"},
	} {
		db.exec(t, `INSERT INTO infra_resource_entities (entity_id, repo_id, relative_path, label, entity_name, resource_type, provider, updated_at)
			VALUES ($1, 'repo-live', 'rm.tf', $2, $3, 'aws_s3_bucket', 'aws', $4)`, e.id, e.label, e.name, now)
	}
}

// iacLiveSetState puts the read model in one of the three states the
// resources targets read under (as the superuser).
func iacLiveSetState(t *testing.T, db *retireLiveDB, state string) {
	t.Helper()
	db.exec(t, `DELETE FROM infra_resource_entity_backfill_markers`)
	db.exec(t, `DELETE FROM infra_resource_entity_dirty_repos`)
	if state == iacLiveCTE {
		return
	}
	db.exec(t, `INSERT INTO infra_resource_entity_backfill_markers (marker_name, completed_at) VALUES ($1, now())`, iacLiveMarker)
	if state == iacLiveDirty {
		db.exec(t, `INSERT INTO infra_resource_entity_dirty_repos (repo_id, marked_at) VALUES ('repo-live', now())`)
	}
}

// iacLiveTarget is one live serve: the read-model state, the request,
// and what the answer must and must not carry.
type iacLiveTarget struct {
	name, state, method, target, body string
	contains, excludes                []string
}

// iacLiveTargets is the live serve set: resources in every read-model
// state, kind, facets, and filters; and each management POST.
func iacLiveTargets() []iacLiveTarget {
	const res = "/api/v0/iac/resources"
	const acct = `"account_id":"123456789012"`
	const arnA = "arn:aws:s3:::bucket-live-a"
	notCTE := []string{"tf-live-a", "tf-live-mod"}
	return []iacLiveTarget{
		{"cte resources", iacLiveCTE, http.MethodGet, res + "?limit=10", "", []string{"tf-live-a", "graph-svc", `"line_number":7`}, []string{"tf-live-stale", "tf-live-tomb", "tf-live-mod", "tf-rm-a"}},
		{"cte modules", iacLiveCTE, http.MethodGet, res + "?kind=module&limit=10", "", []string{"tf-live-mod"}, []string{"tf-live-a"}},
		{"cte facets", iacLiveCTE, http.MethodGet, res + "?include_facets=true&limit=10", "", []string{"tf-live-a", `"summary"`, "aws_s3_bucket"}, nil},
		{"model resources", iacLiveReadModel, http.MethodGet, res + "?limit=10", "", []string{"tf-rm-a", "graph-svc", `"line_number":7`}, notCTE},
		{"model data sources", iacLiveReadModel, http.MethodGet, res + "?kind=data-source&limit=10", "", []string{"tf-rm-data", "graph-svc"}, []string{"tf-rm-a"}},
		{"model filters", iacLiveReadModel, http.MethodGet, res + "?q=rm_a&type=aws_s3_bucket&provider=aws&repository=repo-live&limit=10", "", []string{"tf-rm-a"}, notCTE},
		{"model modules facets", iacLiveReadModel, http.MethodGet, res + "?kind=module&include_facets=true&limit=10", "", []string{"tf-rm-mod", `"summary"`}, notCTE},
		{"dirty falls back", iacLiveDirty, http.MethodGet, res + "?limit=10", "", []string{"tf-live-a"}, []string{"tf-rm-a"}},
		{"unmanaged account", iacLiveReadModel, http.MethodPost, "/api/v0/iac/unmanaged-resources", `{` + acct + `,"limit":10}`, []string{"bucket-live-a", "bucket-live-b"}, []string{"bucket-live-stale", "bucket-live-tomb", "bucket-other"}},
		{"unmanaged scope kinds", iacLiveReadModel, http.MethodPost, "/api/v0/iac/unmanaged-resources", `{"scope_id":"` + iacLiveAWSScope + `","finding_kinds":["orphaned_cloud_resource"]}`, []string{"bucket-live-b"}, []string{"bucket-live-a"}},
		{"status", iacLiveReadModel, http.MethodPost, "/api/v0/iac/management-status", `{` + acct + `,"arn":"` + arnA + `"}`, []string{"bucket-live-a"}, []string{"bucket-live-b"}},
		{"explain", iacLiveReadModel, http.MethodPost, "/api/v0/iac/management-status/explain", `{` + acct + `,"arn":"` + arnA + `"}`, []string{"bucket-live-a"}, []string{"bucket-live-b"}},
		{"tfplan", iacLiveReadModel, http.MethodPost, "/api/v0/iac/terraform-import-plan/candidates", `{` + acct + `,"resource_id":"` + arnA + `"}`, []string{"bucket-live-a"}, nil},
	}
}

// iacLiveServe sets the target's read-model state and issues one
// shared-key call.
func iacLiveServe(t *testing.T, db *retireLiveDB, handler http.Handler, tc iacLiveTarget) *httptest.ResponseRecorder {
	t.Helper()
	iacLiveSetState(t, db, tc.state)
	req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
	req.Header.Set("Authorization", "Bearer key")
	if tc.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// requireIaCColumnNecessity proves every IaC census column is
// necessary, not merely granted: revoke one column from the reader role
// and at least one served target must observably degrade, to the fixed
// 500; re-granting restores the baseline. The assertion is serve-level,
// so a consistently widened census (manifest, pin, and fixture agreeing
// on a column nothing reads) fails here.
func requireIaCColumnNecessity(t *testing.T, db *retireLiveDB, role liveRole, handler http.Handler) {
	t.Helper()
	type outcome struct {
		code int
		body string
	}
	targets := iacLiveTargets()
	serve := func(tc iacLiveTarget) outcome {
		rec := iacLiveServe(t, db, handler, tc)
		return outcome{rec.Code, rec.Body.String()}
	}
	baseline := map[string]outcome{}
	for _, tc := range targets {
		baseline[tc.name] = serve(tc)
		if baseline[tc.name].code != http.StatusOK {
			t.Fatalf("baseline %s = %d %q, want 200 before sweeping", tc.name, baseline[tc.name].code, baseline[tc.name].body)
		}
	}
	swept := 0
	for _, g := range findingsread.IaCGrants() {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, column := range g.Columns {
			swept++
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, column, g.Table, role.name))
			degraded := 0
			for _, tc := range targets {
				if got := serve(tc); got != baseline[tc.name] {
					degraded++
					if got.code != http.StatusInternalServerError || !strings.Contains(got.body, "failed") {
						t.Errorf("%s.%s revoked: %s = %d %q, want the fixed 500", g.Table, column, tc.name, got.code, got.body)
					}
				}
			}
			db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, column, g.Table, role.name))
			if degraded == 0 {
				t.Errorf("%s.%s: every target served byte-identically without the grant; the census grants a column nothing reads", g.Table, column)
			}
			for _, tc := range targets {
				if got := serve(tc); got != baseline[tc.name] {
					t.Fatalf("%s.%s: baseline not restored for %s: %d %q", g.Table, column, tc.name, got.code, got.body)
				}
			}
		}
	}
	if swept != 25 {
		t.Fatalf("swept %d census columns, want the 25 of the IaC census", swept)
	}
	t.Logf("column necessity sweep: swept %d IaC census columns over %d targets", swept, len(targets))
}
