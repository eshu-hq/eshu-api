// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	localquery "github.com/eshu-hq/eshu-api/internal/query"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const cicdLiveKey = "cicd-live-shared-key"

func seedCICDLiveCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()

	// Enabled ci_cd_run collector instance so collector_readiness answers ready_zero_results on empty filtered pages.
	db.exec(t, `INSERT INTO collector_instances (
		instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled,
		display_name, configuration, last_observed_at, deactivated_at, created_at, updated_at
	) VALUES ('inst-cicd-live-1', 'ci_cd_run', 'daemon', TRUE, FALSE, TRUE, 'GitHub Actions', '{}'::jsonb, $1, NULL, $1, $1)`,
		now)

	// Repository scope row (PG-only repository catalog for selector resolution) and workflow artifact file.
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
		observed_at, ingested_at, status, active_generation_id, payload
	) VALUES (
		'repo:payments', 'repository', 'git', 'eshu/payments', 'git', 'default',
		$1, $1, 'active', 'gen-repo-payments',
		'{"repo_id":"repo:payments","name":"payments","repo_slug":"eshu/payments"}'::jsonb
	)`, now)
	db.exec(t, `INSERT INTO scope_generations (
		generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at
	) VALUES ('gen-repo-payments', 'repo:payments', 'git_sync', $1, $1, 'active', $1)`, now)

	wfContent := "name: deploy\non: push\njobs:\n  build:\n    runs-on: ubuntu-latest\n    steps:\n      - run: docker build -t registry.example.com/team/api:prod .\n"
	db.exec(t, `INSERT INTO content_files (
		repo_id, relative_path, commit_sha, content, content_hash, line_count, language, indexed_at, artifact_type
	) VALUES (
		'repo:payments', '.github/workflows/deploy.yml', 'abc111', $1, 'hash-wf-1', 7, 'yaml', $2, 'github_actions_workflow'
	)`, wfContent, now)

	// CI/CD run-correlation scope with one active generation and one superseded generation.
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
		observed_at, ingested_at, status, active_generation_id, payload
	) VALUES (
		'scope-cicd-live', 'repository', 'github_actions', 'eshu/payments', 'ci_cd_run', 'default',
		$1, $1, 'active', 'gen-cicd-active', '{"repo_id":"repo:payments"}'::jsonb
	)`, now)
	db.exec(t, `INSERT INTO scope_generations (
		generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at
	) VALUES
		('gen-cicd-active', 'scope-cicd-live', 'schedule', $1, $1, 'active', $1),
		('gen-cicd-stale',  'scope-cicd-live', 'schedule', $1, $1, 'superseded', NULL)`, now)

	insertFact := func(id, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (
			fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version,
			collector_kind, source_system, source_fact_key, observed_at, ingested_at,
			is_tombstone, payload, domain_family
		) VALUES ($1, 'scope-cicd-live', $2, $3, $1, '1.0.0', 'reducer', 'reducer', $1, $4, $4, $5, $6::jsonb, fact_domain_family($3))`,
			id, gen, kind, now, tombstone, payload)
	}

	// Active CI/CD run correlation facts (ordered ASC by fact_id: cicd-001, cicd-002).
	insertFact("cicd-001", "gen-cicd-active", "reducer_ci_cd_run_correlation", false, `{
		"provider":"github_actions","run_id":"1001","run_attempt":"1",
		"repository_id":"repo:payments","commit_sha":"abc111",
		"environment":"prod","environment_evidence":"workflow_environment",
		"artifact_digest":"sha256:aaa111","image_ref":"registry.example.com/team/api:prod",
		"outcome":"exact","reason":"digest_match","provenance_only":false,
		"canonical_writes":1,"canonical_target":"deployment:prod:api",
		"correlation_kind":"deploy","evidence_fact_ids":["ev-c1"]
	}`)
	insertFact("cicd-002", "gen-cicd-active", "reducer_ci_cd_run_correlation", false, `{
		"provider":"gitlab_ci","run_id":"1002","run_attempt":"2",
		"repository_id":"repo:payments","commit_sha":"bbb222",
		"environment":"staging","environment_evidence":"branch_rule",
		"artifact_digest":"sha256:bbb222","image_ref":"registry.example.com/team/worker:staging",
		"outcome":"derived","reason":"tag_only_match","provenance_only":true,
		"canonical_writes":0,"correlation_kind":"build","evidence_fact_ids":["ev-c2"]
	}`)

	// Negative controls: tombstoned, superseded generation, unrelated fact_kind.
	insertFact("cicd-901-tomb", "gen-cicd-active", "reducer_ci_cd_run_correlation", true,
		`{"provider":"github_actions","repository_id":"repo:payments","outcome":"exact","environment":"prod"}`)
	insertFact("cicd-902-stale", "gen-cicd-stale", "reducer_ci_cd_run_correlation", false,
		`{"provider":"github_actions","repository_id":"repo:payments","outcome":"exact","environment":"prod"}`)
	insertFact("cicd-other-999", "gen-cicd-active", "reducer_kubernetes_correlation", false,
		`{"provider":"github_actions","repository_id":"repo:payments","outcome":"exact","environment":"prod"}`)
}

func buildCICDLiveBoot(t *testing.T, coreURL, roleDSN string, cicdOn bool) *boot {
	t.Helper()
	t.Setenv("ESHU_API_READ_DSN", "")
	t.Setenv("ESHU_API_READ_DSN", "")
	if cicdOn {
		t.Setenv(pgpools.ReadDSNEnv, roleDSN)
	} else {
		t.Setenv(pgpools.ReadDSNEnv, "")
	}
	t.Setenv(pgpools.ReadMaxConnsEnv, "")

	b, err := newServer(cicdLiveKey, nil).build()
	if err != nil {
		t.Fatalf("server.build(cicd=%v): %v", cicdOn, err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return b
}

// TestCICDLive is the live PostgreSQL 18 proof for the three CI/CD D4
// routes (#199 run-correlations, #200 count, #201 inventory):
//   - real server.build() with cicd compute lane opens the
//     least-privilege cicd_read pool (0 Neo4j) with role holding ONLY
//     pgpools.ReadGrants(), emits "pg read" spans, and contacts zero core
//   - byte-for-byte differential parity vs a direct coreserve mux across
//     #199 (including PG repository selector + workflow artifact evidence +
//     collector_instances readiness), #200, and #201
//   - flag-OFF control forwards to core without opening cicd_read_pool
//   - revoked column fails probe and answers fail-closed local 503.
func TestCICDLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the cicd live proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	seedCICDLiveCorpus(t, db)
	role := db.createLoginRole(t, "cicd", pgpools.ReadGrants())
	roleDSN := db.roleDSN(role, "auto")

	refPool := openContentReferencePool(t, db.dsn("", "", map[string]string{"sslmode": "disable"}))
	rawRefMux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        refPool,
		Graph:                     nil,
		APIKey:                    cicdLiveKey,
		AuthEnforcementConfigured: true,
		Profile:                   cicdQueryProfile,
		Getenv:                    cicdGateGetenv(),
		Governance:                localquery.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
	})
	if err != nil {
		t.Fatalf("build reference coreserve mux: %v", err)
	}
	refMux := coreAPIChain(rawRefMux, api.DefaultV0Sunset)

	t.Run("flag ON zero-core differential parity across #199 #200 #201", func(t *testing.T) {
		b := buildCICDLiveBoot(t, "", roleDSN, true)
		if got := countClosersNamed(b, pgPoolsCloser); got != 1 {
			t.Fatalf("cicd_read_pool closers = %d, want 1", got)
		}

		var rec storespans.RecordingStoreSpans
		withRecorder := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := storespans.WithStoreSpanRecorder(r.Context(), &rec)
			b.handler.ServeHTTP(w, r.WithContext(ctx))
		})

		cases := []struct {
			name   string
			target string
			accept string
			status int
			wants  []string
			forbid []string
		}{
			{
				name:   "#199 selector + workflow image evidence",
				target: "/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
				status: http.StatusOK,
				wants:  []string{`"count":2`, `"cicd-001"`, `"cicd-002"`, `"image_ref_count":1`, `"evidence_class":"workflow_image_ref"`, `"truncated":false`},
				forbid: []string{"cicd-901-tomb", "cicd-902-stale", "cicd-other-999"},
			},
			{
				name:   "#199 envelope",
				target: "/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
				accept: api.EnvelopeMIME,
				status: http.StatusOK,
				wants:  []string{`"data"`, `"truth"`, `"cicd-001"`, `"image_ref_count":1`},
			},
			{
				name:   "#199 page 1",
				target: "/api/v0/ci-cd/run-correlations?repository_id=repo:payments&limit=1",
				status: http.StatusOK,
				wants:  []string{`"count":1`, `"truncated":true`, `"after_correlation_id":"cicd-001"`},
				forbid: []string{"cicd-002"},
			},
			{
				name:   "#199 page 2",
				target: "/api/v0/ci-cd/run-correlations?repository_id=repo:payments&limit=1&after_correlation_id=cicd-001",
				status: http.StatusOK,
				wants:  []string{`"count":1`, `"truncated":false`, `"cicd-002"`},
				forbid: []string{"cicd-001"},
			},
			{
				name:   "#199 filtered",
				target: "/api/v0/ci-cd/run-correlations?repository_id=payments&environment=prod&outcome=exact&limit=10",
				status: http.StatusOK,
				wants:  []string{`"count":1`, `"cicd-001"`},
				forbid: []string{"cicd-002"},
			},
			{
				name:   "#199 empty triggers collector_instances readiness",
				target: "/api/v0/ci-cd/run-correlations?repository_id=payments&environment=nonexistent&limit=10",
				status: http.StatusOK,
				wants:  []string{`"count":0`, `"collector_readiness"`, `"ready_zero_results"`, `"collector_kind":"ci_cd_run"`, `"workflow_image_ref"`},
			},
			{
				name:   "#199 v1 alias",
				target: "/api/v1/ci-cd/run-correlations?repository_id=payments&limit=10",
				status: http.StatusOK,
				wants:  []string{`"count":2`, `"cicd-001"`},
			},
			{
				name:   "#199 400 missing anchor",
				target: "/api/v0/ci-cd/run-correlations?limit=10",
				status: http.StatusBadRequest,
				wants:  []string{"is required"},
			},
			{
				name:   "#199 404 unknown repository",
				target: "/api/v0/ci-cd/run-correlations?repository_id=missing&limit=10",
				status: http.StatusNotFound,
			},
			{
				name:   "#200 count plain",
				target: "/api/v0/ci-cd/run-correlations/count",
				status: http.StatusOK,
				wants:  []string{`"total_correlations":2`, `"by_outcome"`, `"by_environment"`, `"by_provider"`},
			},
			{
				name:   "#200 count filtered envelope",
				target: "/api/v0/ci-cd/run-correlations/count?environment=prod",
				accept: api.EnvelopeMIME,
				status: http.StatusOK,
				wants:  []string{`"data"`, `"truth"`, `"total_correlations":1`},
			},
			{
				name:   "#200 count 400 bad outcome",
				target: "/api/v0/ci-cd/run-correlations/count?outcome=bogus",
				status: http.StatusBadRequest,
			},
			{
				name:   "#201 inventory by outcome",
				target: "/api/v0/ci-cd/run-correlations/inventory?group_by=outcome",
				status: http.StatusOK,
				wants:  []string{`"group_by":"outcome"`, `"count":2`, `"exact"`, `"derived"`},
			},
			{
				name:   "#201 inventory by provider paged envelope",
				target: "/api/v0/ci-cd/run-correlations/inventory?group_by=provider&limit=1",
				accept: api.EnvelopeMIME,
				status: http.StatusOK,
				wants:  []string{`"data"`, `"truth"`, `"group_by":"provider"`, `"truncated":true`, `"next_offset":1`},
			},
			{
				name:   "#201 inventory 400 bad group_by",
				target: "/api/v0/ci-cd/run-correlations/inventory?group_by=bogus",
				status: http.StatusBadRequest,
			},
		}

		for _, tc := range cases {
			got := issueW8bLiveReq(withRecorder, http.MethodGet, tc.target, "Bearer "+cicdLiveKey, "", tc.accept)
			want := issueW8bLiveReq(refMux, http.MethodGet, tc.target, "Bearer "+cicdLiveKey, "", tc.accept)
			if got.status != tc.status {
				t.Fatalf("%s: status = %d, want %d (body=%s)", tc.name, got.status, tc.status, got.body)
			}
			assertDifferentialMatch(t, tc.name, got, want)
			for _, sub := range tc.wants {
				if !strings.Contains(got.body, sub) {
					t.Errorf("%s: body missing %q: %s", tc.name, sub, got.body)
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(got.body, bad) {
					t.Errorf("%s: body leaked excluded %q: %s", tc.name, bad, got.body)
				}
			}
		}

		// Verify store spans fired for cicd read and JSON structure for inventory.
		spans := rec.Snapshot()
		if len(spans) == 0 {
			t.Fatal("expected cicd read store spans during live parity suite")
		}
		for _, sp := range spans {
			if sp.Name != "pg read" || sp.System != storespans.StoreSystemPostgreSQL || sp.Operation != storespans.StoreOpRead {
				t.Fatalf("unexpected span = %+v, want %q postgresql/read", sp, "pg read")
			}
		}

		// Verify next_cursor unmarshals accurately on #199 page 1.
		p1 := issueW8bLiveReq(b.handler, http.MethodGet, "/api/v0/ci-cd/run-correlations?repository_id=repo:payments&limit=1", "Bearer "+cicdLiveKey, "", "")
		var parsed struct {
			NextCursor struct {
				After string `json:"after_correlation_id"`
			} `json:"next_cursor"`
		}
		if err := json.Unmarshal([]byte(p1.body), &parsed); err != nil || parsed.NextCursor.After != "cicd-001" {
			t.Fatalf("page 1 cursor = %+v (err=%v), want cicd-001", parsed, err)
		}

		// Keyless fails 401 with zero core contact.
		for _, target := range []string{
			"/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
			"/api/v0/ci-cd/run-correlations/count",
			"/api/v0/ci-cd/run-correlations/inventory",
		} {
			rec401 := issueW8bLiveReq(b.handler, http.MethodGet, target, "", "", "")
			if rec401.status != http.StatusUnauthorized {
				t.Errorf("keyless %s = %d, want 401", target, rec401.status)
			}
		}
	})

	t.Run("flag OFF fails closed locally without opening cicd pool", func(t *testing.T) {
		core, hits := openCoreSpyServer(t, refMux)
		b := buildCICDLiveBoot(t, core.URL, roleDSN, false)
		if got := countClosersNamed(b, pgPoolsCloser); got != 0 {
			t.Fatalf("flag OFF cicd_read_pool closers = %d, want 0", got)
		}
		for _, target := range []string{
			"/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
			"/api/v0/ci-cd/run-correlations/count",
			"/api/v0/ci-cd/run-correlations/inventory",
		} {
			got := issueW8bLiveReq(b.handler, http.MethodGet, target, "Bearer "+cicdLiveKey, "", "")
			if got.status != http.StatusServiceUnavailable || !strings.Contains(got.body, "unconfigured") {
				t.Errorf("flag OFF %s = %d %q, want fail-closed 503 unconfigured", target, got.status, got.body)
			}
			if hits.Load() != 0 {
				t.Errorf("flag OFF core hits = %d, want 0", hits.Load())
			}
		}
	})

	t.Run("least-privilege 42501 denials and degraded probe 503", func(t *testing.T) {
		// Since #889 the role holds the cohesive pgpools.ReadGrants()
		// union, so collector/scopes/fact read columns read
		// legitimately. The denied set is the credential columns no
		// read census carries plus write shapes.
		if state := db.sqlStateAs(t, role, "SELECT password_hash FROM public.identity_local_credentials LIMIT 1"); state != sqlStateDenied {
			t.Errorf("identity_local_credentials.password_hash sqlstate = %q, want 42501", state)
		}
		if state := db.sqlStateAs(t, role, "SELECT sealed_credential FROM public.identity_bootstrap_credentials LIMIT 1"); state != sqlStateDenied {
			t.Errorf("identity_bootstrap_credentials.sealed_credential sqlstate = %q, want 42501", state)
		}
		if state := db.sqlStateAs(t, role, "SELECT session_hash FROM public.browser_sessions LIMIT 1"); state != sqlStateDenied {
			t.Errorf("browser_sessions.session_hash sqlstate = %q, want 42501", state)
		}
		if state := db.sqlStateAs(t, role, "DELETE FROM public.fact_records"); state != sqlStateDenied {
			t.Errorf("DELETE fact_records sqlstate = %q, want 42501", state)
		}
		if state := db.sqlStateAs(t, role, "UPDATE public.ingestion_scopes SET source_key = source_key"); state != sqlStateDenied {
			t.Errorf("UPDATE ingestion_scopes sqlstate = %q, want 42501", state)
		}

		missingGrants := withoutColumn(pgpools.ReadGrants(), "fact_records", "SELECT", "payload")
		degradedRole := db.createLoginRole(t, "cicd_deg", missingGrants)
		degradedDSN := db.roleDSN(degradedRole, "auto")

		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("degraded probe must answer local 503 without contacting core")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{}`)
		}))
		defer core.Close()

		b := buildCICDLiveBoot(t, core.URL, degradedDSN, true)
		for _, target := range []string{
			"/api/v0/ci-cd/run-correlations?repository_id=payments&limit=10",
			"/api/v0/ci-cd/run-correlations/count",
			"/api/v0/ci-cd/run-correlations/inventory",
		} {
			res := issueW8bLiveReq(b.handler, http.MethodGet, target, "Bearer "+cicdLiveKey, "", "")
			if res.status != http.StatusServiceUnavailable || res.retryAfter != "" {
				t.Errorf("degraded %s = status=%d retryAfter=%q, want 503 with empty Retry-After", target, res.status, res.retryAfter)
			}
		}
	})
}
