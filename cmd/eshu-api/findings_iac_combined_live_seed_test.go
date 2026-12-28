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

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// Seeded identifiers for TestIaCResourcesCombinedLive. The content scope
// has an active generation (served) and a superseded one (never
// served); the AWS scope carries drift findings for one account; a
// second AWS scope belongs to another account.
const (
	iacLiveContentScope          = "iac-live-content-scope"
	iacLiveAWSScope              = "aws:123456789012:us-east-1:s3"
	iacLiveOtherScope            = "aws:210987654321:us-east-1:s3"
	iacLiveDeadMatRepo           = "repository:iac-dead-mat"
	iacLiveDeadMatSlug           = "iac-dead-mat-slug"
	iacLiveDeadFBRepo            = "repository:iac-dead-fb"
	iacLiveDeadFBSlug            = "iac-dead-fb-slug"
	iacLiveDeadGitOpsTargetRepo  = "repository:iac-dead-gitops-target"
	iacLiveDeadGitOpsTargetSlug  = "org/live-gitops-target"
	iacLiveDeadGitOpsControlRepo = "repository:iac-dead-gitops-control"
	iacLiveDeadGitOpsControlSlug = "org/live-gitops-control"
	iacLiveMarker                = "infra_resource_entities_v2"
	iacLiveDriftKind             = "reducer_aws_cloud_runtime_drift_finding"
	iacLiveReadModel             = "read model"
	iacLiveCTE                   = "active-generation CTE"
	iacLiveDirty                 = "dirty repository"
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
	// Seed GitOps control-repo + KustomizeOverlay reachability graph fixture
	// exercising both deadGitOpsControlReposCypher (comma-separated source_repos
	// string splitting + self-repo exclusion) and deadGitOpsKustomizeReachedCypher
	// (DEPLOYS_FROM + transitive EXTENDS_BASE + relative_path preference over
	// container-absolute path) against real Neo4j.
	gitOpsGraphIDs := []string{
		iacLiveDeadGitOpsTargetRepo,
		iacLiveDeadGitOpsControlRepo,
		"appset-iac-dead-live-control",
		"app-iac-dead-live-self",
		"app-iac-dead-live-graph-only",
		"ov-iac-dead-live-stage",
		"ov-iac-dead-live-base",
		"ov-iac-dead-live-orphan",
	}
	statusGraphExec(h.ctx, t, h.raw, `
CREATE (rt:Repository {
	id: $target, name: 'live-gitops-target', repo_slug: $target_slug,
	remote_url: 'https://github.com/org/live-gitops-target.git',
	normalized_remote_url: 'https://github.com/org/live-gitops-target'
})
CREATE (rc:Repository {
	id: $control, name: 'live-gitops-control', repo_slug: $control_slug,
	remote_url: 'https://github.com/org/live-gitops-control.git',
	normalized_remote_url: 'https://github.com/org/live-gitops-control'
})
CREATE (as:ArgoCDApplicationSet {
	id: 'appset-iac-dead-live-control', repo_id: $control,
	source_repos: 'https://github.com/org/unrelated-repo.git,https://github.com/org/live-gitops-target.git'
})
CREATE (self:ArgoCDApplication {
	id: 'app-iac-dead-live-self', repo_id: $target,
	source_repo: 'https://github.com/org/live-gitops-target.git'
})
CREATE (gapp:ArgoCDApplication {
	id: 'app-iac-dead-live-graph-only', repo_id: $control
})
CREATE (ovStage:KustomizeOverlay {
	id: 'ov-iac-dead-live-stage', repo_id: $target,
	path: '/data/repos/org/live-gitops-target/argocd/graph-only/overlays/stage/kustomization.yaml',
	relative_path: 'argocd/graph-only/overlays/stage/kustomization.yaml'
})
CREATE (ovBase:KustomizeOverlay {
	id: 'ov-iac-dead-live-base', repo_id: $target,
	path: '/data/repos/org/live-gitops-target/argocd/graph-only/base/kustomization.yaml',
	relative_path: 'argocd/graph-only/base/kustomization.yaml'
})
CREATE (ovOrphan:KustomizeOverlay {
	id: 'ov-iac-dead-live-orphan', repo_id: $target,
	path: '/data/repos/org/live-gitops-target/argocd/orphan/overlays/dev/kustomization.yaml',
	relative_path: 'argocd/orphan/overlays/dev/kustomization.yaml'
})
CREATE (gapp)-[:DEPLOYS_FROM]->(ovStage)
CREATE (ovStage)-[:EXTENDS_BASE]->(ovBase)`, map[string]any{
		"target":       iacLiveDeadGitOpsTargetRepo,
		"target_slug":  iacLiveDeadGitOpsTargetSlug,
		"control":      iacLiveDeadGitOpsControlRepo,
		"control_slug": iacLiveDeadGitOpsControlSlug,
	})
	t.Cleanup(func() {
		statusGraphExec(h.ctx, t, h.raw, `MATCH (n) WHERE n.uid IN $ids OR n.id IN $gids DETACH DELETE n`, map[string]any{
			"ids":  ids,
			"gids": gitOpsGraphIDs,
		})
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
	repoScope := func(id, name, slug, active, stale string) {
		payload := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":%q}`, id, name, slug)
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'repository', 'eshu', $1, 'repository', $1, $2, $2, 'active', NULL, $3::jsonb)`, id, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
	}
	repoScope(iacLiveDeadMatRepo, "IaC Dead Materialized Repo", iacLiveDeadMatSlug, "gen-dead-mat-active", "gen-dead-mat-stale")
	repoScope(iacLiveDeadFBRepo, "IaC Dead Fallback Repo", iacLiveDeadFBSlug, "gen-dead-fb-active", "")
	gitOpsRepoScope := func(id, name, slug, remoteURL, gen string) {
		payload := fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":%q,"remote_url":%q}`, id, name, slug, remoteURL)
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'repository', 'eshu', $1, 'repository', $1, $2, $2, 'active', NULL, $3::jsonb)`, id, now, payload)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, gen, id, now)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, gen, id)
	}
	gitOpsRepoScope(iacLiveDeadGitOpsTargetRepo, "live-gitops-target", iacLiveDeadGitOpsTargetSlug, "https://github.com/org/live-gitops-target.git", "gen-dead-gitops-target")
	gitOpsRepoScope(iacLiveDeadGitOpsControlRepo, "live-gitops-control", iacLiveDeadGitOpsControlSlug, "https://github.com/org/live-gitops-control.git", "gen-dead-gitops-control")
	insertFile := func(repoID, relPath, body string) {
		db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language, indexed_at, artifact_type)
			VALUES ($1, $2, 'abc123', $3, md5($3), 1, 'yaml', $4, 'kustomize')`, repoID, relPath, body, now)
	}
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/addons/base/kustomization.yaml", "resources:\n  - deployment.yaml\n")
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/addons/overlays/prod/kustomization.yaml", "resources:\n  - ../../base\n")
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/addons/overlays/prod/config.yaml", "environment: prod\n")
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/graph-only/base/kustomization.yaml", "resources:\n  - deployment.yaml\n")
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/graph-only/overlays/stage/kustomization.yaml", "resources:\n  - ../../base\n")
	insertFile(iacLiveDeadGitOpsTargetRepo, "argocd/orphan/overlays/dev/kustomization.yaml", "resources:\n  - deployment.yaml\n")
	insertFile(iacLiveDeadGitOpsControlRepo, "appsets/addons.yaml", `apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: live-addons
spec:
  goTemplate: true
  generators:
    - matrix:
        generators:
          - git:
              repoURL: https://github.com/org/live-gitops-target.git
              files:
                - path: argocd/addons/overlays/*/config.yaml
          - clusters: {}
  template:
    spec:
      source:
        repoURL: https://github.com/org/live-gitops-target.git
        path: argocd/addons/overlays/{{.environment}}
`)
	reachRow := func(gen, path, name, reach, finding string, conf float64) {
		db.exec(t, `INSERT INTO iac_reachability_rows (scope_id, generation_id, repo_id, family, artifact_path,
			artifact_name, reachability, finding, confidence, evidence, limitations, observed_at, updated_at)
			VALUES ($1, $2, $1, 'terraform', $3, $4, $5, $6, $7, '["no module ref"]'::jsonb, '[]'::jsonb, $8, $8)`,
			iacLiveDeadMatRepo, gen, path, name, reach, finding, conf, now)
	}
	reachRow("gen-dead-mat-active", "modules/dead-mod/main.tf", "dead-mod", "unused", "candidate_dead_iac", 0.91)
	reachRow("gen-dead-mat-active", "modules/dyn-mod/main.tf", "dyn-mod", "ambiguous", "ambiguous_dynamic_reference", 0.45)
	reachRow("gen-dead-mat-active", "modules/live-mod/main.tf", "live-mod", "used", "in_use", 0.99)
	reachRow("gen-dead-mat-stale", "modules/stale-mod/main.tf", "stale-mod", "unused", "candidate_dead_iac", 0.90)
	const tfBody = "resource \"aws_s3_bucket\" \"orphan\" { bucket = \"dead-fb-bucket\" }\n"
	db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language, indexed_at, artifact_type)
		VALUES ($1, 'modules/orphan-tf/main.tf', 'abc123', $2, md5($2), 1, 'hcl', $3, 'terraform')`,
		iacLiveDeadFBRepo, tfBody, now)
	fact := func(id, scope, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'aws', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`, id, scope, gen, kind, now, tombstone, payload)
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
	db.exec(t, `INSERT INTO terraform_provider_declarations (
		scope_id, generation_id, repo_id, relative_path, line_number, provider_name, provider_source,
		source_kind, raw_version, constraints, spec_kind, version_major, version_minor, version_patch,
		hash_count, provider_alias, updated_at
	) VALUES
		($1, 'gen-iac-active', 'repo-live', '.terraform.lock.hcl', 5, 'aws', 'hashicorp/aws', 'lockfile', '5.31.0', '~> 5.0', 'exact', 5, 31, 0, 2, '', $2),
		($1, 'gen-iac-stale', 'repo-live', '.terraform.lock.hcl', 5, 'stale', 'hashicorp/stale', 'lockfile', '4.0.0', '~> 4.0', 'exact', 4, 0, 0, 1, '', $2)`,
		iacLiveContentScope, now)
	db.exec(t, `INSERT INTO terraform_module_declarations (
		scope_id, generation_id, repo_id, relative_path, line_number, module_name, source,
		normalized_source, source_kind, raw_version, spec_kind, version_major, version_minor,
		version_patch, updated_at
	) VALUES
		($1, 'gen-iac-active', 'repo-live', 'main.tf', 12, 'vpc', 'git::https://github.com/eshu-hq/tf-vpc.git?ref=v1.2.3', 'github.com/eshu-hq/tf-vpc', 'git', 'v1.2.3', 'exact', 1, 2, 3, $2),
		($1, 'gen-iac-stale', 'repo-live', 'main.tf', 12, 'stale', 'git::https://github.com/eshu-hq/tf-stale.git?ref=v0.1.0', 'github.com/eshu-hq/tf-stale', 'git', 'v0.1.0', 'exact', 0, 1, 0, $2)`,
		iacLiveContentScope, now)
	db.exec(t, `INSERT INTO relationship_generations (generation_id, scope, run_id, status, created_at, activated_at)
		VALUES ('rel-gen-iac-live', 'global', 'run-iac-live', 'active', $1, $1)`, now)
	db.exec(t, `INSERT INTO resolved_relationships (
		resolved_id, generation_id, source_repo_id, target_repo_id, source_entity_id, target_entity_id,
		relationship_type, confidence, evidence_count, rationale, resolution_source, details
	) VALUES (
		'rr-iac-mod-1', 'rel-gen-iac-live', 'repo-live', 'repo-tf-vpc', NULL, NULL,
		'USES_MODULE', 0.95, 1, 'module ref', 'terraform',
		'{"source_ref":"git::https://github.com/eshu-hq/tf-vpc.git?ref=v1.2.3","module_name":"vpc","file_path":"main.tf"}'::jsonb
	)`)
}

// iacLiveSetState puts the read model in one of the three states the
// resources targets read under (as the superuser). Since coreserve
// v0.9.25 the readiness gate is the dirty fence alone (migration 540;
// the backfill-markers half retired in #12922), so both fallback
// states seed a dirty row while the read-model state leaves the fence
// empty. The marker insert stays as the legacy setup for the dirty
// and read-model states but no longer gates anything.
func iacLiveSetState(t *testing.T, db *retireLiveDB, state string) {
	t.Helper()
	db.exec(t, `DELETE FROM infra_resource_entity_backfill_markers`)
	db.exec(t, `DELETE FROM infra_resource_entity_dirty_repos`)
	if state == iacLiveCTE {
		db.exec(t, `INSERT INTO infra_resource_entity_dirty_repos (repo_id, marked_at) VALUES ('repo-live', now())`)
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
		{"dead materialized slug", iacLiveReadModel, http.MethodPost, "/api/v0/iac/dead", `{"repo_id":"` + iacLiveDeadMatSlug + `","include_ambiguous":true,"limit":10}`, []string{"modules/dead-mod/main.tf", "modules/dyn-mod/main.tf", "IaC Dead Materialized Repo", `"materialized_reachability"`}, []string{"modules/live-mod/main.tf", "modules/stale-mod/main.tf"}},
		{"dead fallback", iacLiveReadModel, http.MethodPost, "/api/v0/iac/dead", `{"repo_id":"` + iacLiveDeadFBSlug + `","limit":10}`, []string{"modules/orphan-tf", "IaC Dead Fallback Repo", `"derived_candidate_analysis"`}, []string{"modules/dead-mod/main.tf"}},
		{"terraform providers", iacLiveReadModel, http.MethodGet, "/api/v0/terraform/providers?limit=10", "", []string{"hashicorp/aws", "5.31.0"}, []string{"hashicorp/stale"}},
		{"terraform modules", iacLiveReadModel, http.MethodGet, "/api/v0/terraform/modules?limit=10", "", []string{"github.com/eshu-hq/tf-vpc", `"resolved_repo_id":"repo-tf-vpc"`}, []string{"github.com/eshu-hq/tf-stale", "terraform_module_relationships_unavailable"}},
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
	for _, g := range laneGrants(t, "findings_iac") {
		if g.Kind != adminmut.ObjectTable {
			continue
		}
		for _, column := range g.Columns {
			swept++
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, column, g.Table, role.name))
			// The dirty-repos readiness gate is a no-column NOT
			// EXISTS: since #889 the union also grants marked_at
			// on that table, and any one column grant serves the
			// gate. Revoking the census column alone cannot
			// degrade it, so the sweep revokes the union's other
			// column alongside and restores both.
			dirtyGate := g.Table == "infra_resource_entity_dirty_repos"
			if dirtyGate {
				db.exec(t, fmt.Sprintf(`REVOKE SELECT ("marked_at") ON TABLE "public".%q FROM %q`, g.Table, role.name))
			}
			degraded := 0
			for _, tc := range targets {
				if got := serve(tc); got != baseline[tc.name] {
					degraded++
					if g.Table == "relationship_generations" || g.Table == "resolved_relationships" {
						if got.code != http.StatusOK || !strings.Contains(got.body, "terraform_module_relationships_unavailable") {
							t.Errorf("%s.%s revoked: %s = %d %q, want degraded 200 with terraform_module_relationships_unavailable", g.Table, column, tc.name, got.code, got.body)
						}
						continue
					}
					if got.code != http.StatusInternalServerError || !strings.Contains(got.body, "failed") {
						t.Errorf("%s.%s revoked: %s = %d %q, want the fixed 500", g.Table, column, tc.name, got.code, got.body)
					}
				}
			}
			if dirtyGate {
				db.exec(t, fmt.Sprintf(`GRANT SELECT ("marked_at") ON TABLE "public".%q TO %q`, g.Table, role.name))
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
	if swept != 83 {
		t.Fatalf("swept %d census columns, want the 83 of the IaC census", swept)
	}
	t.Logf("column necessity sweep: swept %d IaC census columns over %d targets", swept, len(targets))
}
