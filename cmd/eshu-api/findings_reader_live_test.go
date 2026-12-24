// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestFindingsReaderLive is the findings reader lane's least-privilege
// live proof (findings drive PR1, secrets/IAM family): a scratch
// database bootstrapped by core at the pinned parent and one login role
// holding only findingsread.Grants (plus the schema probe rows every
// reader fixture grants). Through the real boot (applyFindingsLanes:
// reader runtime, probe, library mux, seam) the role serves all five
// flipped secrets/IAM routes over seeded facts, honoring the active
// generation, tombstones, filters, anchors, and paging; posture-summary
// runs its five GROUP BY statements as the role (its graph leg rides a
// fake graph session factory here; TestSecretsIAMSummaryCombinedLive
// runs it on a real Neo4j in the dual-store lane). The manifest is sufficient (every route 200s) and
// necessary (revoking any one census column turns a served route into
// the fixed 500), the answers are byte-equal to the pinned library mux
// over the same rows (secretsiam_reader_live_parity_test.go), and the role
// holds no write privilege and no column outside the census. A revoked
// column probes incompatible and a renamed table probes absent. It
// needs ESHU_TEST_PG_DSN naming a superuser on a throwaway cluster; the
// live-postgres CI job selects it by name and fails on a skip.
func TestFindingsReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the findings reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	grants := append(pgpools.ReadGrants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "fr", grants)
	seedFindingsLive(t, db)

	handler := findingsLiveServer(t, db, role)

	t.Run("boot probes compatible and serves every route as the role", func(t *testing.T) {
		for target, want := range findingsLiveTargets() {
			rec := findingsLiveServe(handler, target)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %q, want 200", target, rec.Code, rec.Body.String())
			}
			for _, w := range want.contains {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, want it to contain %q", target, rec.Body.String(), w)
				}
			}
			for _, w := range want.excludes {
				if strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, must not contain %q (superseded, tombstoned, or filtered)", target, rec.Body.String(), w)
				}
			}
		}
	})

	compared := 0
	t.Run("differential against the pinned library", func(t *testing.T) {
		compared = requireSecretsIAMParityLive(t, db, role)
	})

	t.Run("posture-summary without a graph answers the local 503", func(t *testing.T) {
		rec := findingsLiveServe(findingsLiveServerWithGraph(t, db, role, nil), findingsLiveSummaryTarget)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "findings compute is not configured") {
			t.Fatalf("summary without a graph = %d %q, want the local 503", rec.Code, rec.Body.String())
		}
	})

	t.Run("granted columns read and everything else is 42501", func(t *testing.T) {
		// The role holds the family union (secrets/IAM including Goal 5
		// vault_inventory_current, documentation, and IaC including #410
		// dead and #12225 Terraform catalog), so the granted set is the
		// union's 112 columns across 13 tables.
		granted := []string{
			`SELECT content, relative_path, repo_id FROM content_files`,
			`SELECT fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_record_id, source_system, source_uri FROM fact_records`,
			`SELECT artifact_name, artifact_path, confidence, evidence, family, finding, generation_id, limitations, observed_at, reachability, repo_id, scope_id, updated_at FROM iac_reachability_rows`,
			`SELECT active_generation_id, payload, scope_id, scope_kind, source_key, status FROM ingestion_scopes`,
			`SELECT generation_id, ingested_at, scope_id, status FROM scope_generations`,
			`SELECT alias_name, auth_method, bound_namespaces, bound_service_account_join_keys, capabilities, configured_roles, engine_type, entity_key, entity_kind, entity_name, fact_id, generation_id, group_name, kv_path, metadata, mount_path, namespace, observed_at, policy_name, policy_names, role_name, rule_count, rules, scope_id, vault_cluster_id FROM vault_inventory_current`,
			`SELECT * FROM iac_reachability_rows`,
		}
		// Since #889 the role holds the cohesive pgpools.ReadGrants()
		// union, so cross-domain read columns (fact_records stable
		// keys, content_files bodies, scope payloads) read
		// legitimately. The denied set is the genuinely ungranted
		// remainder: credential columns no read census carries, the
		// ungranted vault/scope columns, and every write shape.
		denied := []string{
			`SELECT password_hash FROM identity_local_credentials`,
			`SELECT sealed_credential FROM identity_bootstrap_credentials`,
			`SELECT session_hash FROM browser_sessions`,
			`SELECT partition_key FROM ingestion_scopes`,
			`SELECT fencing_token FROM vault_inventory_current`,
			`SELECT bound_service_accounts FROM vault_inventory_current`,
			`SELECT updated_at FROM vault_inventory_current`,
			`SELECT * FROM content_files`,
			`SELECT * FROM ingestion_scopes`,
			`SELECT * FROM scope_generations`,
			`SELECT * FROM vault_inventory_current`,
			`INSERT INTO identity_local_credentials DEFAULT VALUES`,
			`DELETE FROM identity_local_credentials`,
		}
		for table, column := range map[string]string{
			"fact_records": "payload", "ingestion_scopes": "scope_id", "scope_generations": "status", "vault_inventory_current": "role_name",
		} {
			// fact_records is fully SELECT-granted in the union, so
			// its star reads; only its writes deny (appended for
			// every table below).
			denied = append(denied,
				`INSERT INTO `+table+` DEFAULT VALUES`,
				`UPDATE `+table+` SET `+column+` = `+column,
				`DELETE FROM `+table,
				`TRUNCATE `+table)
		}
		for _, mode := range readerPlanCacheModes {
			for _, q := range granted {
				if got := db.sqlStateAsMode(t, role, mode, q); got != "" {
					t.Fatalf("[%s] granted read %.60q = %s, want success", mode, q, got)
				}
			}
			for _, q := range denied {
				if got := db.sqlStateAsMode(t, role, mode, q); got != sqlStateDenied {
					t.Errorf("[%s] %s as the reader = %q, want %s", mode, q, got, sqlStateDenied)
				}
			}
		}
	})

	t.Run("every census column is necessary", func(t *testing.T) {
		requireFindingsColumnNecessity(t, db, role, handler)
	})

	t.Run("revoked column probes incompatible", func(t *testing.T) {
		short := withoutColumn(grants, "scope_generations", coreserve.AdminMutationPrivilegeSelect, "status")
		weakRole := db.createLoginRole(t, "fv", short)
		roleDB, err := sql.Open("pgx", db.roleDSN(weakRole, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := pgpools.ProbeRead(ctx, roleDB)
		if err != nil || report.Verdict != pgpools.VerdictIncompatible {
			t.Fatalf("Probe = (%v, %v), want incompatible on the revoked column", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "scope_generations.status SELECT" {
			t.Fatalf("Missing = %v, want [scope_generations.status SELECT]", report.Missing)
		}
	})

	// Destructive: runs last. Renaming the table away turns the role's
	// probe absent (the pg_class join on the census name no longer
	// matches once the name is gone, so the rename still cannot fail
	// on OID-tracked dependents the full core schema adds).
	t.Run("renamed table probes absent", func(t *testing.T) {
		db.exec(t, `ALTER TABLE public.scope_generations RENAME TO scope_generations_absent_probe`)
		roleDB, err := sql.Open("pgx", db.roleDSN(role, "auto"))
		if err != nil {
			t.Fatalf("open role pool: %v", err)
		}
		t.Cleanup(func() { _ = roleDB.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := pgpools.ProbeRead(ctx, roleDB)
		if err != nil || report.Verdict != pgpools.VerdictAbsent {
			t.Fatalf("Probe = (%v, %v), want absent on the renamed table", report, err)
		}
		if len(report.Missing) != 1 || report.Missing[0] != "table scope_generations" {
			t.Fatalf("Missing = %v, want [table scope_generations]", report.Missing)
		}
	})

	requireSecretsIAMDifferentialRan(t, compared)
}

// findingsLiveServer boots the findings lanes as the real binary does,
// with the secrets/IAM flag on, the role's DSN, and a graph-read
// configuration whose sessions are an empty fake (the summary's grant
// section answers zero counts), and returns the server's full handler.
// It fails unless the probe passed and both stores are ready.
func findingsLiveServer(t *testing.T, db *retireLiveDB, role liveRole) http.Handler {
	t.Helper()
	return findingsLiveServerWithGraph(t, db, role, &fakeGraphFactory{})
}

// findingsLiveServerWithGraph is findingsLiveServer over graph; a nil
// graph boots with no graph configuration (graph not ready).
func findingsLiveServerWithGraph(t *testing.T, db *retireLiveDB, role liveRole, graph *fakeGraphFactory) http.Handler {
	t.Helper()
	return findingsLiveServerWithDSN(t, db.roleDSN(role, "auto"), role, graph)
}

// findingsLiveServerWithDSN is findingsLiveServerWithGraph with the
// reader DSN given, so a proof can set the reader's session parameters.
func findingsLiveServerWithDSN(t *testing.T, dsn string, role liveRole, graph *fakeGraphFactory) http.Handler {
	t.Helper()
	log, logs := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	vars := map[string]string{
		pgpools.ReadDSNEnv:      dsn,
		pgpools.ReadMaxConnsEnv: "4",
	}
	if graph != nil {
		vars = graphEnv(vars)
	}
	env := bootEnv(vars)
	stagePGPools(t, b, srv, env, log)
	runtime := newGraphReadRuntime(b, env)
	runtime.openSource = func(cfg graphread.Config) (*graphread.Source, error) { return graphread.NewSource(graph, cfg) }
	if err := applyFindingsLanes(b, srv, env, "key", runtime, &supplyChainChainSource{}, log); err != nil {
		t.Fatalf("applyFindingsLanes: %v", err)
	}
	wantGraph := fmt.Sprintf(`"graph_ready":%t`, graph != nil)
	if !strings.Contains(logs.String(), `"db_ready":true`) || !strings.Contains(logs.String(), "pg pool schema probe passed") || !strings.Contains(logs.String(), wantGraph) {
		t.Fatalf("boot logs = %s, want a passed probe, db_ready=true, and %s", logs.String(), wantGraph)
	}
	reader, missing, err := b.findingsReader.source()
	if err != nil || len(missing) != 0 || reader == nil {
		t.Fatalf("source = (%v, %v, %v), want the probed reader", reader, missing, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var user string
	var inRecovery bool
	if err := reader.DB.QueryRowContext(ctx, `SELECT current_user, pg_is_in_recovery()`).Scan(&user, &inRecovery); err != nil {
		t.Fatalf("identity query: %v", err)
	}
	if user != role.name || inRecovery {
		t.Fatalf("session = user %q in_recovery %v, want the reader role on the primary", user, inRecovery)
	}
	return srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
}

// findingsLiveServe issues one shared-key GET.
func findingsLiveServe(handler http.Handler, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// Seeded identifiers: scope S has an active generation (served) and a
// superseded one (never served); scope T is a second active scope that
// scope-anchored reads must not see.
const (
	findingsLiveScope      = "findings-live-scope-s"
	findingsLiveOtherScope = "findings-live-scope-t"
)

// findingsLiveSummaryTarget is the posture-summary GET for scope S.
const findingsLiveSummaryTarget = "/api/v0/secrets-iam/posture-summary?scope_id=" + findingsLiveScope

// seedFindingsLive plants the scopes, generations, and facts.
func seedFindingsLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedFindingsLiveScopes(t, db, findingsLiveScope, findingsLiveOtherScope)
}

// seedFindingsLiveScopes plants the seed under the given scope ids: in
// scope the active and superseded generations with every fact below,
// in other one active generation with one fact scope-anchored reads
// must not see. The dual-store proofs pass run-unique ids so their
// graph seed can share a disposable Neo4j without colliding.
func seedFindingsLiveScopes(t *testing.T, db *retireLiveDB, scope, other string) {
	t.Helper()
	now := time.Now().UTC()
	for _, s := range []struct{ scope, active, stale string }{
		{scope, "gen-s-active", "gen-s-stale"},
		{other, "gen-t-active", ""},
	} {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id)
			VALUES ($1, 'reducer', 'eshu', $1, 'reducer', $1, $2, $2, 'active', NULL)`, s.scope, now)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, s.active, s.scope, now)
		if s.stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, s.stale, s.scope, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, s.active, s.scope)
	}
	fact := func(id, scopeID, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'eshu', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`, id, scopeID, gen, kind, now, tombstone, payload)
	}
	const (
		chains = "reducer_secrets_iam_identity_trust_chain"
		obs    = "reducer_secrets_iam_privilege_posture_observation"
		paths  = "reducer_secrets_iam_secret_access_path"
		gaps   = "reducer_secrets_iam_posture_gap"
	)
	fact("fl-chain-a", scope, "gen-s-active", chains, false, `{"state":"exact","workload_object_id":"wl-1","service_account_join_key":"sa-1","iam_role_fingerprint":"role-1",
		"confidence":"high","workload_kind":"Déploiement","vault_role_join_key":"vr-1","vault_mount_join_key":"kv-1","vault_policy_join_keys":["pol-1","pol-2"],
		"evidence_fact_ids":["ev-1"],"missing_evidence":["trust_policy"],"source_scopes":["src-s"],"source_generations":["src-g"]}`)
	fact("fl-chain-b", scope, "gen-s-active", chains, false, `{"state":"partial","workload_object_id":"wl-2"}`)
	fact("fl-chain-stale", scope, "gen-s-stale", chains, false, `{"state":"exact"}`)
	fact("fl-chain-tomb", scope, "gen-s-active", chains, true, `{"state":"exact"}`)
	fact("fl-chain-other", other, "gen-t-active", chains, false, `{"state":"exact"}`)
	fact("fl-obs-a", scope, "gen-s-active", obs, false, `{"risk_type":"external_trust","severity":"high","state":"open",
		"confidence":"high","subject_fingerprint":"subj-1","reason":"rôle <wild> & open","evidence_fact_ids":["ev-2"]}`)
	fact("fl-obs-b", scope, "gen-s-active", obs, false, `{"risk_type":"wildcard","severity":"low","state":"open"}`)
	fact("fl-path-a", scope, "gen-s-active", paths, false, `{"chain_id":"fl-chain-a","vault_mount_join_key":"kv-1","state":"exact",
		"confidence":"high","kv_path_fingerprint":"kvp-1","vault_policy_join_key":"pol-1","capabilities":["read","écrire"],"evidence_fact_ids":["ev-3"]}`)
	fact("fl-path-b", scope, "gen-s-active", paths, false, `{"chain_id":"fl-chain-b","state":"partial"}`)
	fact("fl-gap-a", scope, "gen-s-active", gaps, false, `{"gap_type":"missing_binding","service_account_join_key":"sa-1","state":"open",
		"reason":"liaison manquée","evidence_fact_ids":["ev-4"],"missing_evidence":["binding"],"unsupported_layers":["vault"]}`)
	fact("fl-gap-b", scope, "gen-s-active", gaps, false, `{"gap_type":"stale_role","state":"open"}`)
	db.exec(t, `INSERT INTO vault_inventory_current (
		scope_id, entity_kind, entity_key, generation_id, fact_id,
		vault_cluster_id, namespace, mount_path, auth_method, engine_type,
		role_name, policy_name, kv_path, group_name, entity_name, alias_name,
		capabilities, policy_names, bound_service_account_join_keys,
		bound_service_accounts, bound_namespaces, configured_roles,
		rules, rule_count, metadata, observed_at
	) VALUES (
		$1, 'auth_role', 'vr-1', 'gen-s-active', 'fl-vault-1',
		'prod-vault', 'admin', 'auth/kubernetes/', 'kubernetes', '',
		'payments-role', '', '', '', '', '',
		ARRAY['read'], ARRAY['pol-1'], ARRAY['sa-1'],
		ARRAY['raw-sa-never-granted'], ARRAY['payments'], ARRAY[]::text[],
		'[]'::jsonb, 0, '{"mount_join_key":"kv-1"}'::jsonb, $2
	)`, scope, now)
}

// findingsLiveWant is what one served target must and must not carry.
type findingsLiveWant struct{ contains, excludes []string }

// findingsLiveTargets is the live serve set: every route scope-anchored,
// each with a payload filter or a non-scope anchor, and a truncated page.
func findingsLiveTargets() map[string]findingsLiveWant {
	const base = "/api/v0/secrets-iam/"
	s := "scope_id=" + findingsLiveScope
	return map[string]findingsLiveWant{
		base + "identity-trust-chains?" + s + "&limit=10":                        {[]string{"fl-chain-a", "fl-chain-b"}, []string{"fl-chain-stale", "fl-chain-tomb", "fl-chain-other"}},
		base + "identity-trust-chains?" + s + "&limit=1":                         {[]string{"fl-chain-a", `"truncated":true`, `"after_chain_id":"fl-chain-a"`}, []string{"fl-chain-b"}},
		base + "identity-trust-chains?workload_object_id=wl-2&limit=10":          {[]string{"fl-chain-b"}, []string{"fl-chain-a"}},
		base + "privilege-posture-observations?" + s + "&severity=low&limit=10":  {[]string{"fl-obs-b"}, []string{"fl-obs-a"}},
		base + "privilege-posture-observations?observation_id=fl-obs-a&limit=10": {[]string{"fl-obs-a"}, []string{"fl-obs-b"}},
		base + "secret-access-paths?" + s + "&limit=10":                          {[]string{"fl-path-a", "fl-path-b"}, nil},
		base + "secret-access-paths?vault_mount_join_key=kv-1&limit=10":          {[]string{"fl-path-a"}, []string{"fl-path-b"}},
		base + "posture-gaps?" + s + "&after_gap_id=fl-gap-a&limit=10":           {[]string{"fl-gap-b"}, []string{"fl-gap-a"}},
		base + "posture-gaps?service_account_join_key=sa-1&limit=10":             {[]string{"fl-gap-a"}, []string{"fl-gap-b"}},
		"/api/v0/vault/inventory?" + s + "&limit=10":                             {[]string{"payments-role", "prod-vault"}, []string{"raw-sa-never-granted"}},
		// Superseded, tombstoned, and other-scope facts would turn the
		// exact chain bucket into a count above 1.
		findingsLiveSummaryTarget: {[]string{
			`"identity_trust_chains_by_state":[{"bucket":"exact","count":1},{"bucket":"partial","count":1}]`,
			`"privilege_observations_by_risk_type":[{"bucket":"external_trust","count":1},{"bucket":"wildcard","count":1}]`,
			`"privilege_observations_by_severity":[{"bucket":"high","count":1},{"bucket":"low","count":1}]`,
			`"secret_access_paths_by_state":[{"bucket":"exact","count":1},{"bucket":"partial","count":1}]`,
			`"posture_gaps_by_gap_type":[{"bucket":"missing_binding","count":1},{"bucket":"stale_role","count":1}]`,
			`"total_grants":0`,
		}, nil},
	}
}

// requireFindingsColumnNecessity proves every census column of the
// secrets/IAM manifest is necessary, not merely granted: revoke one
// column from the reader role and the served routes must observably
// degrade (status or body differs from the unrevoked baseline). The
// assertion is serve-level, never probe-level, so a consistently
// widened census (manifest, pin, and fixture agreeing on a column
// nothing reads) fails here. Re-granting restores the baseline.
func requireFindingsColumnNecessity(t *testing.T, db *retireLiveDB, role liveRole, handler http.Handler) {
	t.Helper()
	targets := make([]string, 0)
	for target := range findingsLiveTargets() {
		targets = append(targets, target)
	}
	type outcome struct {
		code int
		body string
	}
	serve := func(target string) outcome {
		rec := findingsLiveServe(handler, target)
		return outcome{rec.Code, rec.Body.String()}
	}
	baseline := map[string]outcome{}
	for _, target := range targets {
		baseline[target] = serve(target)
		if baseline[target].code != http.StatusOK {
			t.Fatalf("baseline %s = %d %q, want 200 before sweeping", target, baseline[target].code, baseline[target].body)
		}
	}
	swept := 0
	for _, g := range laneGrants(t, "findings_secrets") {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, column := range g.Columns {
			swept++
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, column, g.Table, role.name))
			degraded := 0
			for _, target := range targets {
				if got := serve(target); got != baseline[target] {
					degraded++
					if got.code != http.StatusInternalServerError || !strings.Contains(got.body, "query failed") {
						t.Errorf("%s.%s revoked: %s = %d %q, want the fixed 500", g.Table, column, target, got.code, got.body)
					}
				}
			}
			db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, column, g.Table, role.name))
			if degraded == 0 {
				t.Errorf("%s.%s: every target served byte-identically without the grant; the census grants a column nothing reads", g.Table, column)
			}
			for _, target := range targets {
				if got := serve(target); got != baseline[target] {
					t.Fatalf("%s.%s: baseline not restored for %s: %d %q", g.Table, column, target, got.code, got.body)
				}
			}
		}
	}
	if swept != 37 {
		t.Fatalf("swept %d census columns, want the 37 of the secrets/IAM census", swept)
	}
	t.Logf("column necessity sweep: swept %d census columns over %d targets", swept, len(targets))
}
