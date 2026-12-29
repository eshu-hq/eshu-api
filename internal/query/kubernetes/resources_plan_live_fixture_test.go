// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package kubernetes

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
)

// Fixture shape. The ratios follow the QA fleet the issue measured: the
// ownership table covers well under half of the objects, one hot repository
// owns thousands of them, and most repositories own a few hundred.
const (
	planObjects     = 52000
	planOwned       = 20000
	planHotOwned    = 3000
	planSparseOwned = 5
	planClusters    = 4
	planBoundKeys   = RepoBindingMaxObjects
	planLookupKeys  = RepoBindingMaxObjects + 1
	planHotRepo     = "repo-hot"
	planSparseRepo  = "repo-sparse"
	planOtherRepo   = "repo-07"
)

// planSchema is the objects table and indexes exactly as eshu migrations 466
// and 471 create them, the ownership table and indexes exactly as migration
// 558 creates them, and the ingestion_scopes key both reference. Keeping the
// indexes verbatim is what makes the plans below the plans production gets.
const planSchema = `
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE TABLE ingestion_scopes (scope_id TEXT PRIMARY KEY);
CREATE TABLE kubernetes_live_objects_current (
    cluster_id TEXT NOT NULL,
    object_id TEXT NOT NULL,
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL,
    fencing_token BIGINT NOT NULL DEFAULT 0,
    namespace TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL DEFAULT '',
    api_version TEXT NOT NULL DEFAULT '',
    group_version_resource TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    uid TEXT NOT NULL DEFAULT '',
    service_account TEXT NOT NULL DEFAULT '',
    node_name TEXT NOT NULL DEFAULT '',
    pod_phase TEXT NOT NULL DEFAULT '',
    desired_replicas INTEGER NULL,
    ready_replicas INTEGER NULL,
    available_replicas INTEGER NULL,
    labels JSONB NOT NULL DEFAULT '{}'::jsonb,
    image_refs TEXT[] NOT NULL DEFAULT '{}'::text[],
    hostnames TEXT[] NOT NULL DEFAULT '{}'::text[],
    lb_hostnames TEXT[] NOT NULL DEFAULT '{}'::text[],
    argocd_app TEXT NOT NULL DEFAULT '',
    owning_repo_id TEXT NOT NULL DEFAULT '',
    workload_id TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT '',
    node_instance_type TEXT NOT NULL DEFAULT '',
    observation_source TEXT NOT NULL DEFAULT '',
    metadata_summary JSONB NOT NULL DEFAULT '{}'::jsonb,
    observed_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (cluster_id, object_id)
);
CREATE INDEX kubernetes_live_objects_current_browse_idx ON kubernetes_live_objects_current (cluster_id, namespace, kind, name, object_id);
CREATE INDEX kubernetes_live_objects_current_scope_idx ON kubernetes_live_objects_current (scope_id, cluster_id, object_id);
CREATE INDEX kubernetes_live_objects_current_kind_name_idx ON kubernetes_live_objects_current (kind, name, object_id);
CREATE INDEX kubernetes_live_objects_current_service_account_idx ON kubernetes_live_objects_current (service_account) WHERE service_account <> '';
CREATE INDEX kubernetes_live_objects_current_node_name_idx ON kubernetes_live_objects_current (node_name) WHERE node_name <> '';
CREATE INDEX kubernetes_live_objects_current_owning_repo_idx ON kubernetes_live_objects_current (owning_repo_id) WHERE owning_repo_id <> '';
CREATE INDEX kubernetes_live_objects_current_workload_idx ON kubernetes_live_objects_current (workload_id) WHERE workload_id <> '';
CREATE INDEX kubernetes_live_objects_current_argocd_app_idx ON kubernetes_live_objects_current (argocd_app) WHERE argocd_app <> '';
CREATE INDEX kubernetes_live_objects_current_labels_gin_idx ON kubernetes_live_objects_current USING GIN (labels jsonb_path_ops);
CREATE INDEX kubernetes_live_objects_current_image_refs_gin_idx ON kubernetes_live_objects_current USING GIN (image_refs);
CREATE INDEX kubernetes_live_objects_current_hostnames_gin_idx ON kubernetes_live_objects_current USING GIN (hostnames);
CREATE INDEX kubernetes_live_objects_current_lb_hostnames_gin_idx ON kubernetes_live_objects_current USING GIN (lb_hostnames);
CREATE INDEX kubernetes_live_objects_current_environment_browse_idx ON kubernetes_live_objects_current (environment, cluster_id, namespace, kind, name, object_id) WHERE environment <> '';
CREATE INDEX kubernetes_live_objects_current_node_instance_type_idx ON kubernetes_live_objects_current (node_instance_type) WHERE node_instance_type <> '';
CREATE INDEX kubernetes_live_objects_current_cluster_observed_idx ON kubernetes_live_objects_current (cluster_id, observed_at DESC);
CREATE INDEX kubernetes_live_objects_current_object_idx ON kubernetes_live_objects_current (object_id);
CREATE INDEX kubernetes_live_objects_current_name_trgm_idx ON kubernetes_live_objects_current USING gin (name gin_trgm_ops);

CREATE TABLE IF NOT EXISTS kubernetes_live_object_ownership_current (
    cluster_id TEXT NOT NULL,
    object_id TEXT NOT NULL,
    scope_id TEXT NOT NULL REFERENCES ingestion_scopes(scope_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL,
    owning_repo_id TEXT NOT NULL CHECK (owning_repo_id <> ''),
    ownership_source TEXT NOT NULL CHECK (ownership_source IN ('binds_live_workload', 'gitops_deploys_from', 'deploys_from')),
    gitops_application_uid TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (cluster_id, object_id)
);
CREATE INDEX IF NOT EXISTS kubernetes_live_object_ownership_current_owning_repo_idx
    ON kubernetes_live_object_ownership_current (owning_repo_id, cluster_id, object_id);
CREATE INDEX IF NOT EXISTS kubernetes_live_object_ownership_current_scope_idx
    ON kubernetes_live_object_ownership_current (scope_id, cluster_id, object_id);
`

// planSeed plants planObjects live objects over planClusters clusters (one
// ingestion scope each) and planOwned ownership rows: planHotOwned for the hot
// repository, planSparseOwned for the sparse one, and the rest spread over 60
// repositories (repo-07 among them). Objects keep the legacy owning_repo_id
// column empty, as the writer will after migration 558.
const planSeed = `
INSERT INTO ingestion_scopes (scope_id)
SELECT 'scope-c' || lpad(c::text, 2, '0') FROM generate_series(0, %[3]d - 1) c;

INSERT INTO kubernetes_live_objects_current (
    cluster_id, object_id, scope_id, generation_id, namespace, kind, api_version, name, uid,
    labels, image_refs, workload_id, environment, observed_at)
SELECT 'c' || lpad((i %% %[3]d)::text, 2, '0'),
       'obj-' || lpad(i::text, 6, '0'),
       'scope-c' || lpad((i %% %[3]d)::text, 2, '0'),
       'gen-1',
       'ns-' || lpad(((i / %[3]d) %% 40)::text, 2, '0'),
       (ARRAY['Deployment','Service','Pod','ConfigMap','Ingress','StatefulSet','Job','HorizontalPodAutoscaler'])[1 + ((i / 160) %% 8)],
       'v1',
       'name-' || lpad(i::text, 6, '0'),
       'obj-' || lpad(i::text, 6, '0'),
       jsonb_build_object('app', 'app-' || (i %% 97)),
       ARRAY['img:' || (i %% 50)],
       'wl-' || (i %% 500),
       CASE WHEN i %% 3 = 0 THEN 'prod' ELSE '' END,
       now() - (i %% 1000) * interval '1 second'
FROM generate_series(0, %[1]d - 1) i;

INSERT INTO kubernetes_live_object_ownership_current (
    cluster_id, object_id, scope_id, generation_id, owning_repo_id, ownership_source)
SELECT o.cluster_id, o.object_id, o.scope_id, o.generation_id,
       CASE WHEN o.n > %[2]d - %[5]d THEN '%[6]s'
            WHEN o.n <= %[4]d THEN '%[7]s'
            ELSE 'repo-' || lpad((o.n %% 60)::text, 2, '0') END,
       'gitops_deploys_from'
FROM (
    SELECT cluster_id, object_id, scope_id, generation_id,
           row_number() OVER (ORDER BY object_id) AS n
    FROM kubernetes_live_objects_current
    WHERE (substr(object_id, 5)::int %% 13) < 5
) o
WHERE o.n <= %[2]d;
`

// planDB is one seeded scratch database and the production read path over it.
type planDB struct {
	pool  *pgxpool.Pool
	sqlDB *sql.DB
	store PostgresLiveObjectStore
}

// openPlanDB creates a scratch database on the ESHU_TEST_PG_DSN server, loads
// the fixture, runs ANALYZE, and returns the production store over a
// database/sql handle on the same pgx driver production uses. It skips when no
// server is configured, like every live test in this module.
func openPlanDB(t *testing.T) *planDB {
	t.Helper()
	dsn := os.Getenv("ESHU_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN not set; the PG 18 plan proof needs a disposable Postgres")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	base, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse ESHU_TEST_PG_DSN: %v", err)
	}
	server, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect fixture server: %v", err)
	}
	defer func() { _ = server.Close(ctx) }()
	name := fmt.Sprintf("k8s_plan_%d", time.Now().UnixNano())
	if _, err := server.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), dsn)
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
	})
	scratch := *base
	scratch.Path = "/" + name
	pool, err := pgxpool.New(ctx, scratch.String())
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	t.Cleanup(pool.Close)
	seed := fmt.Sprintf(planSeed, planObjects, planOwned, planClusters, planHotOwned, planSparseOwned, planSparseRepo, planHotRepo)
	for _, stmt := range []string{planSchema, seed, "ANALYZE kubernetes_live_objects_current", "ANALYZE kubernetes_live_object_ownership_current"} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("load fixture: %v", err)
		}
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &planDB{pool: pool, sqlDB: sqlDB, store: NewPostgresLiveObjectStoreWithReadStore(pgutil.SQLDB{DB: sqlDB})}
}

// scopeID names the ingestion scope of planned cluster c.
func scopeID(c int) string { return fmt.Sprintf("scope-c%02d", c) }

// boundKeys returns n graph-bound keys spread over every cluster, none of
// which the hot repository owns by construction of the stride.
func boundKeys(n, stride, offset int) []ObjectKey {
	keys := make([]ObjectKey, 0, n)
	for i := offset; len(keys) < n && i < planObjects; i += stride {
		keys = append(keys, ObjectKey{ClusterID: fmt.Sprintf("c%02d", i%planClusters), ObjectID: fmt.Sprintf("obj-%06d", i)})
	}
	return keys
}
