// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

type servicesLiveSeed struct {
	suffix       string
	repoID       string
	consumerRepo string
	serviceName  string
	workloadID   string
}

func seedServicesLivePG(t *testing.T, db *retireLiveDB, s servicesLiveSeed) {
	t.Helper()
	now := time.Now().UTC()
	host := s.serviceName + ".prod.example.com"

	// Repository scope + active generation for service repo.
	genID := "gen-" + s.suffix
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id, payload
	) VALUES ($1, 'repository', 'git', $1, 'git', $1, $2, $2, 'active', NULL, $3::jsonb)`,
		s.repoID, now,
		fmt.Sprintf(`{"repo_id":%q,"name":%q,"repo_slug":"org/%s"}`, s.repoID, s.serviceName, s.serviceName))
	db.exec(t, `INSERT INTO scope_generations (
		scope_id, generation_id, status, trigger_kind, observed_at, ingested_at
	) VALUES ($1, $2, 'active', 'snapshot', $3, $3)`,
		s.repoID, genID, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`,
		genID, s.repoID)

	// Service config file carrying hostname + deployment image ref (exercises content_files + supply-chain story).
	cfgContent := fmt.Sprintf("service: %s\nhost: %s\nimage: ghcr.io/example/%s:v1.0.0\n", s.serviceName, host, s.serviceName)
	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash,
		line_count, language, indexed_at, artifact_type
	) VALUES ($1, 'deploy/prod.yaml', 'sha-svc-1', $2, 'hash-svc-1', 3, 'yaml', $3, 'config')`,
		s.repoID, cfgContent, now)

	// Consumer repository referencing the service hostname (exercises content_file_references + content_files).
	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash,
		line_count, language, indexed_at, artifact_type
	) VALUES ($1, 'clients/checkout.yaml', 'sha-cons-1', $2, 'hash-cons-1', 1, 'yaml', $3, 'config')`,
		s.consumerRepo, "upstream: "+host+"\n", now)
	db.exec(t, `INSERT INTO content_file_references (
		repo_id, relative_path, reference_kind, reference_value, indexed_at
	) VALUES ($1, 'clients/checkout.yaml', 'hostname', $2, $3)`,
		s.consumerRepo, host, now)
}

func seedServicesLiveGraph(ctx context.Context, t *testing.T, raw neo4j.DriverWithContext, s servicesLiveSeed) {
	t.Helper()
	epID := "ep:live:" + s.suffix
	instID := "wi:live:" + s.suffix
	params := map[string]any{
		"repoID":       s.repoID,
		"consumerRepo": s.consumerRepo,
		"serviceName":  s.serviceName,
		"workloadID":   s.workloadID,
		"epID":         epID,
		"instID":       instID,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (r:Repository {id: $repoID, name: $serviceName})
CREATE (cr:Repository {id: $consumerRepo, name: $consumerRepo})
CREATE (w:Workload {id: $workloadID, name: $serviceName, kind: 'service', repo_id: $repoID})
CREATE (i:WorkloadInstance {id: $instID, name: $serviceName + '-prod', kind: 'deployment', environment: 'prod', workload_id: $workloadID})
CREATE (ep:Endpoint {
    id: $epID, path: '/v1/orders', methods: ['post'], operation_ids: ['createOrder'],
    source_kinds: ['openapi'], source_paths: ['openapi.yaml'],
    spec_versions: ['3.0.3'], api_versions: ['v1'],
    evidence_source: 'openapi', workload_id: $workloadID, workload_name: $serviceName
})
CREATE (r)-[:DEFINES]->(w)
CREATE (r)-[:EXPOSES_ENDPOINT]->(ep)
CREATE (cr)-[:DEPENDS_ON]->(r)`, params)
	t.Cleanup(func() {
		statusGraphExec(context.Background(), t, raw,
			`MATCH (n) WHERE n.id IN [$repoID, $consumerRepo, $workloadID, $epID, $instID] DETACH DELETE n`, params)
	})
}

func verifyServicesLivePrivilegeChecks(ctx context.Context, t *testing.T, db *retireLiveDB, role liveRole, pool *sql.DB) {
	t.Helper()
	// 1. Full least-privilege role probes compatible.
	rep, err := pgpools.ProbeRead(ctx, pool)
	if err != nil || rep.Verdict != pgpools.VerdictCompatible || len(rep.Missing) != 0 {
		t.Fatalf("Probe(least-privilege) = (%+v, %v), want compatible", rep, err)
	}
	// 2. SECURITY INVOKER view query succeeds as least-privilege role.
	var viewCount int
	if err := pool.QueryRowContext(ctx, `SELECT COUNT(*) FROM container_image_identity_current_supports`).Scan(&viewCount); err != nil {
		t.Fatalf("SELECT container_image_identity_current_supports failed: %v", err)
	}
	// 3. Ungranted columns and writes are refused. Since #889 the
	// role holds the cohesive pgpools.ReadGrants() union, so
	// content_lower and schema_version read legitimately; the
	// denied set is the credential columns no read census carries
	// plus writes.
	var dummy string
	if err := pool.QueryRowContext(ctx, `SELECT password_hash FROM identity_local_credentials LIMIT 1`).Scan(&dummy); err == nil {
		t.Error("SELECT identity_local_credentials.password_hash succeeded, want permission refusal")
	}
	if err := pool.QueryRowContext(ctx, `SELECT sealed_credential FROM identity_bootstrap_credentials LIMIT 1`).Scan(&dummy); err == nil {
		t.Error("SELECT identity_bootstrap_credentials.sealed_credential succeeded, want permission refusal")
	}
	if err := pool.QueryRowContext(ctx, `SELECT session_hash FROM browser_sessions LIMIT 1`).Scan(&dummy); err == nil {
		t.Error("SELECT browser_sessions.session_hash succeeded, want permission refusal")
	}
	if _, err := pool.ExecContext(ctx, `DELETE FROM content_files`); err == nil {
		t.Error("DELETE content_files succeeded, want permission refusal")
	}
	// 4. Per-column necessity spot-checks across view + underlying table + fact_records + workflow_work_items:
	//    revoking a single granted column makes Probe report VerdictIncompatible naming exactly that column,
	//    and revoking an underlying SECURITY INVOKER column makes SELECT on the view fail with permission denied.
	for _, check := range []struct {
		table, col string
		viewQuery  bool
	}{
		{"container_image_identity_current_supports", "digest", true},
		{"container_image_identity_supports", "digest", true},
		{"fact_records", "source_uri", false},
		{"fact_records", "stable_fact_key", false},
		{"workflow_work_items", "last_failure_class", false},
	} {
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (%s) ON public.%s FROM %s`, check.col, check.table, role.name))
		rep, err := pgpools.ProbeRead(ctx, pool)
		wantMissing := []string{check.table + "." + check.col + " SELECT"}
		if err != nil || rep.Verdict != pgpools.VerdictIncompatible || !slices.Equal(rep.Missing, wantMissing) {
			t.Errorf("revoked %s.%s: Probe = (%+v, %v), want incompatible missing %v", check.table, check.col, rep, err, wantMissing)
		}
		if check.viewQuery {
			var n int
			if err := pool.QueryRowContext(ctx, `SELECT COUNT(digest) FROM container_image_identity_current_supports`).Scan(&n); err == nil {
				t.Errorf("revoked %s.%s: SELECT view succeeded, want PG18 security-invoker permission error", check.table, check.col)
			}
		}
		db.exec(t, fmt.Sprintf(`GRANT SELECT (%s) ON public.%s TO %s`, check.col, check.table, role.name))
	}
}
