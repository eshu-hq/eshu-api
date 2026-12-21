// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestServicesReaderLive proves the dest-owned OID-based probe and the
// 14-relation / 156-column / 2-function least-privilege grant manifest
// against a real PostgreSQL 18 server: a role holding ONLY Grants()
// opens through Open(), probes VerdictCompatible (without
// eshu_schema_migrations), is refused on ungranted columns
// (content_files.content_lower, fact_records.schema_version) and writes,
// proves additive at-least rollback compatibility (136 cols satisfy a
// 135-col Wave 1 role while missing stable_fact_key fails closed),
// probes VerdictIncompatible when schema USAGE, a column SELECT (including
// fact_records.stable_fact_key), or
// function EXECUTE is revoked, probes VerdictIncompatible if the view
// drops security_invoker=true, and probes VerdictAbsent when a census
// table is dropped. Registered in .github/workflows/ci.yml's live-postgres job.
func TestServicesReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: services reader proof needs a live database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatalf("open admin pool: %v", err)
	}
	defer admin.Close()

	suffix := randomHex(t, 4)
	scratchDB := fmt.Sprintf("servicesread_live_%d_%s", os.Getpid(), suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+scratchDB); err != nil {
		t.Fatalf("create scratch database: %v", err)
	}
	defer func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+scratchDB+" WITH (FORCE)")
	}()

	scratchDSN := repointDatabase(t, base, scratchDB)
	scratchPool, err := pgxpool.New(ctx, scratchDSN)
	if err != nil {
		t.Fatalf("open scratch pool: %v", err)
	}
	defer scratchPool.Close()

	if _, err := scratchPool.Exec(ctx, liveSchemaDDL); err != nil {
		t.Fatalf("create census schema: %v", err)
	}
	if _, err := scratchPool.Exec(ctx, liveSupplyChainPostureDDL); err != nil {
		t.Fatalf("create supply-chain posture schema: %v", err)
	}

	roleName := fmt.Sprintf("services_live_%d_%s", os.Getpid(), suffix)
	rolePass := "livepw_" + randomHex(t, 8)
	if _, err := admin.Exec(ctx, fmt.Sprintf("CREATE ROLE %s WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '%s'", roleName, rolePass)); err != nil {
		t.Fatalf("create reader role: %v", err)
	}
	defer func() {
		_, _ = scratchPool.Exec(context.Background(), "REVOKE ALL PRIVILEGES ON ALL TABLES IN SCHEMA public FROM "+roleName)
		_, _ = scratchPool.Exec(context.Background(), "REVOKE ALL PRIVILEGES ON SCHEMA public FROM "+roleName)
		_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+roleName)
	}()

	if _, err := scratchPool.Exec(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatalf("revoke public schema from PUBLIC: %v", err)
	}
	for _, g := range Grants() {
		stmt, err := g.Statement(roleName)
		if err != nil {
			t.Fatalf("render grant %+v: %v", g, err)
		}
		if _, err := scratchPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	roleDSN := repointUser(t, scratchDSN, roleName, rolePass)
	cfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return roleDSN
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pool, err := Open(cfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pool.Close() }()

	// 0. Superuser DSN is refused at connect through Open().
	superCfg, err := LoadConfig(func(k string) string {
		if k == DSNEnv {
			return scratchDSN
		}
		return ""
	})
	if err != nil {
		t.Fatalf("LoadConfig(superuser): %v", err)
	}
	superPool, err := Open(superCfg, OpenOptions{})
	if err != nil {
		t.Fatalf("Open(superuser): %v", err)
	}
	defer func() { _ = superPool.Close() }()
	if err := superPool.PingContext(ctx); err == nil {
		t.Fatal("PingContext(superuser) succeeded, want superuser refusal")
	}

	// 1. Compatible probe without eshu_schema_migrations.
	report, err := Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe(least-privilege) = (%+v, %v), want compatible", report, err)
	}

	// 2. Ungranted columns and writes must be refused; SECURITY INVOKER view must succeed.
	var dummy string
	if err := pool.QueryRowContext(ctx, "SELECT content_lower FROM content_files LIMIT 1").Scan(&dummy); err == nil {
		t.Error("SELECT content_lower succeeded, want permission refusal")
	}
	if err := pool.QueryRowContext(ctx, "SELECT schema_version FROM fact_records LIMIT 1").Scan(&dummy); err == nil {
		t.Error("SELECT schema_version succeeded, want permission refusal")
	}
	if _, err := pool.ExecContext(ctx, "DELETE FROM content_files"); err == nil {
		t.Error("DELETE succeeded, want permission refusal")
	}
	var count int
	if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM container_image_identity_current_supports").Scan(&count); err != nil {
		t.Fatalf("SELECT from security-invoker view failed: %v", err)
	}
	// v0.9.14 live Kubernetes enrichment: the story's keyed lookup
	// columns read, while an unread migration-466 column stays denied.
	if err := pool.QueryRowContext(ctx, "SELECT COUNT(*) FROM kubernetes_live_objects_current WHERE owning_repo_id = 'r' AND object_id <> ''").Scan(&count); err != nil {
		t.Fatalf("SELECT granted kubernetes_live_objects_current columns failed: %v", err)
	}
	if err := pool.QueryRowContext(ctx, "SELECT uid FROM kubernetes_live_objects_current LIMIT 1").Scan(&dummy); err == nil {
		t.Error("SELECT kubernetes_live_objects_current.uid succeeded, want permission refusal")
	}
	// #12259 supply-chain posture: the retired CVE impact readiness
	// predicate (SupplyChainImpactSupportsReady, retired in #12921)
	// no longer serves on this role — the marker and dirty grants
	// left with it — while the posture tables refuse ungranted
	// columns as before.
	var supportsReady bool
	readinessErr := pool.QueryRowContext(ctx, liveSupportsReadySQL, "live_proof_marker", 1).Scan(&supportsReady)
	var pgErr *pgconn.PgError
	if !errors.As(readinessErr, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("retired supports readiness predicate err = %v, want SQLSTATE 42501 permission refusal", readinessErr)
	}
	for _, q := range []string{
		"SELECT COUNT(*) FROM sbom_components_current WHERE scope_id <> '' AND package_name <> ''",
		"SELECT COUNT(*) FROM security_scanning_alerts_current WHERE alert_kind <> '' AND state <> ''",
		"SELECT COUNT(*) FROM security_scanning_alert_coverage_current WHERE scope_id <> '' AND alert_kind <> '' AND provider <> '' AND generation_id <> '' AND coverage_state <> '' AND truncated IS NOT NULL AND incomplete_reasons IS NOT NULL AND observed_at IS NOT NULL",
		"SELECT COUNT(*) FROM supply_chain_impact_finding_supports WHERE canonical_key <> '' AND owner_scope_id <> '' AND known_exploited IS NOT NULL",
		"SELECT COUNT(*) FROM scanner_image_result_fact_classifications WHERE lifecycle <> '' AND source_class <> ''",
		"SELECT COUNT(*) FROM scanner_image_result_fact_associations WHERE finding_fact_id <> ''",
	} {
		if err := pool.QueryRowContext(ctx, q).Scan(&count); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, q := range []string{
		"SELECT component_id FROM sbom_components_current LIMIT 1",
		"SELECT file_path FROM security_scanning_alerts_current LIMIT 1",
		"SELECT fencing_token::text FROM security_scanning_alert_coverage_current LIMIT 1",
		"SELECT cve_id FROM supply_chain_impact_finding_supports LIMIT 1",
		"SELECT cursor_fact_id FROM supply_chain_impact_finding_supports_backfill LIMIT 1",
		"SELECT marked_at::text FROM supply_chain_impact_finding_supports_dirty LIMIT 1",
		"SELECT tenant_id FROM scanner_image_result_fact_associations LIMIT 1",
	} {
		err := pool.QueryRowContext(ctx, q).Scan(&dummy)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s err = %v, want SQLSTATE 42501 permission refusal", q, err)
		}
	}
	var ready bool
	if err := pool.QueryRowContext(ctx, "SELECT eshu_require_content_substring_indexes_ready()").Scan(&ready); err != nil || !ready {
		t.Fatalf("eshu_require_content_substring_indexes_ready() = (%v, %v), want (true, nil)", ready, err)
	}

	// 3. Revoking schema USAGE -> VerdictIncompatible naming "schema public" (OID-based, no PG 18 SQL error).
	if _, err := scratchPool.Exec(ctx, "REVOKE USAGE ON SCHEMA public FROM "+roleName); err != nil {
		t.Fatalf("revoke schema usage: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"schema public"}) {
		t.Fatalf("Probe(revoked USAGE) = (%+v, %v), want incompatible missing schema public", report, err)
	}
	if _, err := scratchPool.Exec(ctx, "GRANT USAGE ON SCHEMA public TO "+roleName); err != nil {
		t.Fatalf("restore schema usage: %v", err)
	}

	// 4. Revoking EXECUTE on readiness function -> VerdictIncompatible naming the function.
	if _, err := scratchPool.Exec(ctx, "REVOKE EXECUTE ON FUNCTION public.eshu_require_content_substring_indexes_ready() FROM PUBLIC"); err != nil {
		t.Fatalf("revoke function execute: %v", err)
	}
	report, err = Probe(ctx, pool)
	wantFn := []string{"function eshu_require_content_substring_indexes_ready()"}
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, wantFn) {
		t.Fatalf("Probe(revoked EXECUTE) = (%+v, %v), want incompatible missing %v", report, err, wantFn)
	}
	if _, err := scratchPool.Exec(ctx, "GRANT EXECUTE ON FUNCTION public.eshu_require_content_substring_indexes_ready() TO PUBLIC"); err != nil {
		t.Fatalf("restore function execute: %v", err)
	}

	// 5. Revoking one column SELECT -> VerdictIncompatible naming that column
	//    (including fact_records.stable_fact_key, proving a 135-col Wave 1 role
	//    cannot pass the 136-col #280 probe).
	for _, col := range []string{"source_uri", "stable_fact_key"} {
		if _, err := scratchPool.Exec(ctx, "REVOKE SELECT ("+col+") ON public.fact_records FROM "+roleName); err != nil {
			t.Fatalf("revoke column %s: %v", col, err)
		}
		report, err = Probe(ctx, pool)
		if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, []string{"fact_records." + col}) {
			t.Fatalf("Probe(revoked %s) = (%+v, %v), want incompatible missing fact_records.%s", col, report, err, col)
		}
		if _, err := scratchPool.Exec(ctx, "GRANT SELECT ("+col+") ON public.fact_records TO "+roleName); err != nil {
			t.Fatalf("restore column %s: %v", col, err)
		}
	}

	// 5b. Additive/at-least check (rollback safety): a role holding an extra
	//     column (just as a 136-col role has +1 column over a 135-col Wave 1
	//     build) still probes VerdictCompatible.
	if _, err := scratchPool.Exec(ctx, "GRANT SELECT (schema_version) ON public.fact_records TO "+roleName); err != nil {
		t.Fatalf("grant additive column: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictCompatible || len(report.Missing) != 0 {
		t.Fatalf("Probe(additive 136+1 rollback check) = (%+v, %v), want compatible", report, err)
	}
	if _, err := scratchPool.Exec(ctx, "REVOKE SELECT (schema_version) ON public.fact_records FROM "+roleName); err != nil {
		t.Fatalf("revoke additive column: %v", err)
	}

	// 6. Dropping security_invoker=true on the view -> VerdictIncompatible naming table container_image_identity_current_supports.
	if _, err := scratchPool.Exec(ctx, "ALTER VIEW public.container_image_identity_current_supports SET (security_invoker = false)"); err != nil {
		t.Fatalf("alter view: %v", err)
	}
	report, err = Probe(ctx, pool)
	wantView := []string{"table container_image_identity_current_supports"}
	if err != nil || report.Verdict != VerdictIncompatible || !slices.Equal(report.Missing, wantView) {
		t.Fatalf("Probe(security_definer view) = (%+v, %v), want incompatible missing %v", report, err, wantView)
	}

	// 7. Dropping a census table -> VerdictAbsent.
	if _, err := scratchPool.Exec(ctx, "DROP TABLE public.workflow_work_items"); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	report, err = Probe(ctx, pool)
	if err != nil || report.Verdict != VerdictAbsent || !slices.Contains(report.Missing, "table workflow_work_items") {
		t.Fatalf("Probe(dropped table) = (%+v, %v), want absent with table workflow_work_items", report, err)
	}
}

const liveSchemaDDL = `
CREATE TABLE public.kubernetes_live_objects_current (
    cluster_id TEXT NOT NULL, object_id TEXT NOT NULL, scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL, fencing_token BIGINT NOT NULL DEFAULT 0,
    namespace TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT '',
    api_version TEXT NOT NULL DEFAULT '', group_version_resource TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '', uid TEXT NOT NULL DEFAULT '',
    service_account TEXT NOT NULL DEFAULT '', node_name TEXT NOT NULL DEFAULT '',
    pod_phase TEXT NOT NULL DEFAULT '', desired_replicas INTEGER NULL,
    ready_replicas INTEGER NULL, available_replicas INTEGER NULL,
    labels JSONB NOT NULL DEFAULT '{}'::jsonb, image_refs TEXT[] NOT NULL DEFAULT '{}'::text[],
    hostnames TEXT[] NOT NULL DEFAULT '{}'::text[], lb_hostnames TEXT[] NOT NULL DEFAULT '{}'::text[],
    argocd_app TEXT NOT NULL DEFAULT '', owning_repo_id TEXT NOT NULL DEFAULT '',
    workload_id TEXT NOT NULL DEFAULT '', environment TEXT NOT NULL DEFAULT '',
    node_instance_type TEXT NOT NULL DEFAULT '', observation_source TEXT NOT NULL DEFAULT '',
    metadata_summary JSONB NOT NULL DEFAULT '{}'::jsonb, observed_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), PRIMARY KEY (cluster_id, object_id)
);
CREATE TABLE public.observability_assets_current (
    scope_id TEXT NOT NULL, asset_id TEXT NOT NULL, generation_id TEXT NOT NULL DEFAULT '',
    fencing_token BIGINT NOT NULL DEFAULT 0, asset_kind TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '', source_class TEXT NOT NULL DEFAULT '',
    source_instance_id TEXT NOT NULL DEFAULT '', provider_object_uid TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '',
    folder_title TEXT NOT NULL DEFAULT '', service_name TEXT NOT NULL DEFAULT '',
    namespace TEXT NOT NULL DEFAULT '', environment TEXT NOT NULL DEFAULT '',
    cluster_name TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT '',
    severity TEXT NOT NULL DEFAULT '', sanitized_url TEXT NOT NULL DEFAULT '',
    tags TEXT[] NOT NULL DEFAULT '{}'::text[], datasource_uids TEXT[] NOT NULL DEFAULT '{}'::text[],
    referenced_metrics TEXT[] NOT NULL DEFAULT '{}'::text[], labels JSONB NOT NULL DEFAULT '{}'::jsonb,
    metadata_summary JSONB NOT NULL DEFAULT '{}'::jsonb, observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope_id, asset_id)
);
CREATE TABLE public.pagerduty_entities_current (
    scope_id TEXT NOT NULL, entity_kind TEXT NOT NULL, entity_id TEXT NOT NULL,
    generation_id TEXT NOT NULL DEFAULT '', fencing_token BIGINT NOT NULL DEFAULT 0,
    provider TEXT NOT NULL DEFAULT 'pagerduty', name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '', service_id TEXT NOT NULL DEFAULT '',
    service_name TEXT NOT NULL DEFAULT '', escalation_policy_id TEXT NOT NULL DEFAULT '',
    escalation_policy_name TEXT NOT NULL DEFAULT '', vendor_id TEXT NOT NULL DEFAULT '',
    vendor_name TEXT NOT NULL DEFAULT '', service_type TEXT NOT NULL DEFAULT '',
    supporting_service_id TEXT NOT NULL DEFAULT '', team_ids TEXT[] NOT NULL DEFAULT '{}'::text[],
    team_names TEXT[] NOT NULL DEFAULT '{}'::text[], sanitized_html_url TEXT NOT NULL DEFAULT '',
    metadata_summary JSONB NOT NULL DEFAULT '{}'::jsonb, observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope_id, entity_kind, entity_id)
);
CREATE TABLE public.incidents_current (
    scope_id TEXT NOT NULL, provider TEXT NOT NULL, incident_id TEXT NOT NULL,
    generation_id TEXT NOT NULL DEFAULT '', fencing_token BIGINT NOT NULL DEFAULT 0,
    incident_number TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '', severity TEXT NOT NULL DEFAULT '',
    urgency TEXT NOT NULL DEFAULT '', service_id TEXT NOT NULL DEFAULT '',
    service_name TEXT NOT NULL DEFAULT '', escalation_policy_id TEXT NOT NULL DEFAULT '',
    escalation_policy_name TEXT NOT NULL DEFAULT '', team_ids TEXT[] NOT NULL DEFAULT '{}'::text[],
    team_names TEXT[] NOT NULL DEFAULT '{}'::text[], alert_count INTEGER NOT NULL DEFAULT 0,
    triggered_by_rule TEXT NOT NULL DEFAULT '', sanitized_html_url TEXT NOT NULL DEFAULT '',
    triggering_alerts JSONB NOT NULL DEFAULT '[]'::jsonb, created_at TIMESTAMPTZ NULL,
    incident_updated_at TIMESTAMPTZ NULL, resolved_at TIMESTAMPTZ NULL,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), PRIMARY KEY (scope_id, provider, incident_id)
);
CREATE TABLE public.content_files (
    repo_id TEXT NOT NULL, relative_path TEXT NOT NULL, commit_sha TEXT NULL,
    content TEXT NOT NULL, content_lower TEXT NULL, content_hash TEXT NOT NULL,
    line_count INTEGER NOT NULL, language TEXT NULL, artifact_type TEXT NULL
);
CREATE TABLE public.content_file_references (
    repo_id TEXT NOT NULL, relative_path TEXT NOT NULL,
    reference_kind TEXT NOT NULL, reference_value TEXT NOT NULL
);
CREATE TABLE public.content_entities (
    entity_id TEXT NOT NULL, repo_id TEXT NOT NULL, relative_path TEXT NOT NULL,
    entity_type TEXT NOT NULL, entity_name TEXT NOT NULL, start_line INTEGER NOT NULL,
    end_line INTEGER NOT NULL, language TEXT NULL, source_cache TEXT NULL, metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.content_substring_index_state (
    singleton BOOLEAN PRIMARY KEY DEFAULT TRUE, state TEXT NOT NULL
);
INSERT INTO public.content_substring_index_state (singleton, state) VALUES (TRUE, 'ready');
CREATE FUNCTION public.eshu_content_substring_indexes_valid() RETURNS BOOLEAN LANGUAGE sql STABLE AS $$ SELECT TRUE $$;
CREATE FUNCTION public.eshu_require_content_substring_indexes_ready() RETURNS BOOLEAN LANGUAGE plpgsql STABLE AS $$
DECLARE s TEXT;
BEGIN
    SELECT state INTO s FROM public.content_substring_index_state WHERE singleton = TRUE;
    IF s IS DISTINCT FROM 'ready' OR NOT public.eshu_content_substring_indexes_valid() THEN
        RAISE EXCEPTION 'not ready';
    END IF;
    RETURN TRUE;
END;
$$;
CREATE TABLE public.ingestion_scopes (
    scope_id TEXT NOT NULL, scope_kind TEXT NOT NULL, source_key TEXT NOT NULL,
    collector_kind TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'active',
    active_generation_id TEXT NULL, observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.scope_generations (
    scope_id TEXT NOT NULL, generation_id TEXT NOT NULL, status TEXT NOT NULL
);
CREATE TABLE public.fact_records (
    fact_id TEXT NOT NULL, scope_id TEXT NOT NULL, generation_id TEXT NOT NULL,
    fact_kind TEXT NOT NULL, domain_family TEXT NOT NULL DEFAULT 'reducer_derived', is_tombstone BOOLEAN NOT NULL DEFAULT FALSE,
    collector_kind TEXT NOT NULL DEFAULT '', source_system TEXT NOT NULL DEFAULT '',
    source_uri TEXT NOT NULL DEFAULT '', source_record_id TEXT NOT NULL DEFAULT '',
    source_fact_key TEXT NOT NULL DEFAULT '', stable_fact_key TEXT NOT NULL DEFAULT '', source_confidence TEXT NOT NULL DEFAULT '',
    schema_version TEXT NOT NULL DEFAULT '', fencing_token BIGINT NOT NULL DEFAULT 0,
    observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.relationship_generations (
    generation_id TEXT NOT NULL, scope TEXT NOT NULL, status TEXT NOT NULL
);
CREATE TABLE public.resolved_relationships (
    resolved_id TEXT NOT NULL, generation_id TEXT NOT NULL, relationship_type TEXT NOT NULL,
    source_repo_id TEXT NULL, source_entity_id TEXT NULL, target_repo_id TEXT NULL,
    target_entity_id TEXT NULL, confidence DOUBLE PRECISION NOT NULL DEFAULT 0,
    evidence_count INTEGER NOT NULL DEFAULT 0, rationale TEXT NOT NULL DEFAULT '',
    resolution_source TEXT NOT NULL DEFAULT '', details JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE public.workflow_work_items (
    scope_id TEXT NOT NULL, collector_kind TEXT NOT NULL, status TEXT NOT NULL,
    last_failure_class TEXT NOT NULL DEFAULT '', updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE public.container_image_identity_scope_state (
    scope_id TEXT NOT NULL, active_generation_id TEXT NOT NULL, active_set_id BYTEA NULL,
    activation_epoch BIGINT NOT NULL DEFAULT 0, published_claim_epoch BIGINT NOT NULL DEFAULT 0,
    source_system TEXT NOT NULL DEFAULT '', collector_kind TEXT NOT NULL DEFAULT '',
    source_confidence TEXT NOT NULL DEFAULT '', source_fact_key TEXT NOT NULL DEFAULT '',
    cause TEXT NOT NULL DEFAULT '', observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ingested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), fencing_token BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE public.container_image_identity_supports (
    set_id BYTEA NOT NULL, digest TEXT NOT NULL, support_id BYTEA NOT NULL,
    image_ref TEXT NOT NULL DEFAULT '', repository_id TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL DEFAULT '', identity_strength TEXT NOT NULL DEFAULT '',
    source_revision TEXT NOT NULL DEFAULT '', source_revision_provenance TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '', canonical_writes INTEGER NOT NULL DEFAULT 0,
    source_repository_ids TEXT[] NOT NULL DEFAULT '{}', build_provenance_repository_ids TEXT[] NOT NULL DEFAULT '{}',
    base_image_for_repository_ids TEXT[] NOT NULL DEFAULT '{}', workload_ids TEXT[] NOT NULL DEFAULT '{}',
    service_ids TEXT[] NOT NULL DEFAULT '{}', source_layers TEXT[] NOT NULL DEFAULT '{}',
    evidence_fact_ids TEXT[] NOT NULL DEFAULT '{}', missing_evidence TEXT[] NOT NULL DEFAULT '{}'
);
CREATE VIEW public.container_image_identity_current_supports WITH (security_invoker = true) AS
SELECT
    'id' AS identity_id, 'cid' AS canonical_id,
    s.set_id, s.digest, s.support_id, s.image_ref, s.repository_id, s.outcome,
    s.identity_strength, s.source_revision, s.source_revision_provenance, s.reason,
    s.canonical_writes, s.source_repository_ids, s.build_provenance_repository_ids,
    s.base_image_for_repository_ids, s.workload_ids, s.service_ids, s.source_layers,
    s.evidence_fact_ids, s.missing_evidence,
    st.scope_id, st.active_generation_id AS generation_id, st.activation_epoch,
    st.published_claim_epoch, st.source_system, st.collector_kind, st.source_confidence,
    st.source_fact_key, st.cause, st.observed_at, st.ingested_at, st.fencing_token
FROM public.container_image_identity_scope_state AS st
JOIN public.container_image_identity_supports AS s ON s.set_id = st.active_set_id;
`

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func repointDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("fixture DSN is not a postgres URL: %v", err)
	}
	u.Path = "/" + database
	return u.String()
}

func repointUser(t *testing.T, dsn, user, pass string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(user, pass)
	return u.String()
}
