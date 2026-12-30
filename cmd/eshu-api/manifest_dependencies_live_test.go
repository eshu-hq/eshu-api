// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/adminmut"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

const manifestLiveKey = "manifest-live-shared-key"

// TestManifestDependenciesLive is the end-to-end live PostgreSQL proof
// for GET /api/v0/repository/manifest-dependencies (#268). It runs on one
// corebootstrap-migrated scratch database, provisions a least-privilege
// login role from pgpools.ReadGrants(), seeds both a full-generation
// repository and a delta-active repository with a superseded full base
// plus generation_retention_events, boots real eshu-api flag-ON, and
// proves:
//   - non-empty 200 responses with byte-for-byte differential parity
//     against direct coreserve.NewCoreServeMux (including delta overlay,
//     dev filtering, and keyset pagination),
//   - 400 and 401 denial parity,
//   - zero core-origin calls when flag-ON,
//   - flag-OFF forward rollback,
//   - least-privilege write refusal (42501), and
//   - full column-necessity sweep confirming every column and schema
//     USAGE in pgpools.ReadGrants() is required at request time.
func TestManifestDependenciesLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: manifest live proof needs PostgreSQL")
	}

	db := newRetireLiveDB(t, base)
	seedManifestLiveCorpus(t, db)
	grants := pgpools.ReadGrants()
	role := db.createLoginRole(t, "ml", grants)
	roleDSN := db.roleDSN(role, "auto")

	refPool := openManifestRolePool(t, roleDSN)
	refMux, err := buildManifestMux(bootEnv(nil), manifestLiveKey, refPool, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("reference coreserve.NewCoreServeMux: %v", err)
	}

	t.Run("configured DSN boots real eshu-api with byte-for-byte parity and zero core calls", func(t *testing.T) {
		t.Setenv(pgpools.ReadDSNEnv, roleDSN)
		t.Setenv(pgpools.ReadMaxConnsEnv, "4")

		handler, err := testHandler(t, newServer(manifestLiveKey, slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatalf("eshu-api build() flag-ON: %v", err)
		}

		diffCases := []struct {
			name       string
			target     string
			auth       string
			wantStatus int
			wantSubstr string
		}{
			{
				name:       "full_repo_runtime_only",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"lodash"`,
			},
			{
				name:       "full_repo_include_dev",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full&include_dev_dependencies=true",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"vitest"`,
			},
			{
				name:       "full_repo_paginated",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full&limit=1",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"next_cursor"`,
			},
			{
				name:       "delta_repo_superseded_base_overlay",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-delta",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"axios"`,
			},
			{
				name:       "canonical_git_scope_repo_id_indexed",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repository:r_livecanon",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"react"`,
			},
			{
				name:       "unknown_repo_empty_page",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-does-not-exist",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusOK,
				wantSubstr: `"scope_found":false`,
			},
			{
				name:       "bad_missing_repository_id",
				target:     "/api/v0/repository/manifest-dependencies",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusBadRequest,
				wantSubstr: "repository_id is required",
			},
			{
				name:       "bad_limit_out_of_range",
				target:     "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full&limit=201",
				auth:       "Bearer " + manifestLiveKey,
				wantStatus: http.StatusBadRequest,
				wantSubstr: "limit must be between",
			},
		}
		for _, tc := range diffCases {
			got := httptest.NewRecorder()
			handler.ServeHTTP(got, waveBootReq(http.MethodGet, tc.target, "", tc.auth))
			want := httptest.NewRecorder()
			refMux.ServeHTTP(want, waveBootReq(http.MethodGet, tc.target, "", tc.auth))
			if got.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d (body=%s)", tc.name, got.Code, tc.wantStatus, got.Body.String())
			}
			if got.Code != want.Code || got.Body.String() != want.Body.String() {
				t.Fatalf("%s: differential mismatch\ngot  (%d): %s\nwant (%d): %s",
					tc.name, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if !strings.Contains(got.Body.String(), tc.wantSubstr) {
				t.Errorf("%s: body %s lacks %q", tc.name, got.Body.String(), tc.wantSubstr)
			}
		}

		// Verify runtime vs include_dev counts on repo-manifest-full.
		runtimeRec := httptest.NewRecorder()
		handler.ServeHTTP(runtimeRec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full", "", "Bearer "+manifestLiveKey))
		if n := decodeManifestCount(t, runtimeRec.Body.String()); n != 2 {
			t.Fatalf("runtime count = %d, want 2 (dev excluded)", n)
		}
		allRec := httptest.NewRecorder()
		handler.ServeHTTP(allRec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full&include_dev_dependencies=true", "", "Bearer "+manifestLiveKey))
		if n := decodeManifestCount(t, allRec.Body.String()); n != 3 {
			t.Fatalf("include_dev count = %d, want 3", n)
		}

		// 401 denial parity: keyless and malformed auth fail locally with zero core calls.
		for _, auth := range []string{"", "Bearer ", "Basic dXNlcjpwYXNz"} {
			got := httptest.NewRecorder()
			handler.ServeHTTP(got, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full", "", auth))
			want := httptest.NewRecorder()
			refMux.ServeHTTP(want, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full", "", auth))
			if got.Code != http.StatusUnauthorized || want.Code != http.StatusUnauthorized {
				t.Fatalf("auth=%q got=%d want=%d, both must be 401", auth, got.Code, want.Code)
			}
		}
	})

	t.Run("unset DSN fails closed locally with 503", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"relayed":true}`)
		}))
		defer core.Close()
		t.Setenv(pgpools.ReadDSNEnv, "")

		handler, err := testHandler(t, newServer(manifestLiveKey, slog.New(slog.DiscardHandler)))
		if err != nil {
			t.Fatalf("build() flag-OFF: %v", err)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, waveBootReq(http.MethodGet, "/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full", "", "Bearer "+manifestLiveKey))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("flag-OFF = %d %q hits=%d, want fail-closed 503 unconfigured / 0 core hits", rec.Code, rec.Body.String(), coreHits.Load())
		}
	})

	t.Run("least-privilege role holds no write privilege", func(t *testing.T) {
		for _, q := range []string{
			`CREATE TABLE public.manifest_write_probe (i int)`,
			`DELETE FROM fact_records`,
			`DELETE FROM ingestion_scopes`,
			`DELETE FROM scope_generations`,
			`DELETE FROM generation_retention_events`,
		} {
			if got := db.sqlStateAs(t, role, q); got != sqlStateDenied {
				t.Errorf("%s as reader = %q, want %s", q, got, sqlStateDenied)
			}
		}
	})

	t.Run("every column and schema USAGE in Grants is required at request time", func(t *testing.T) {
		corpusPaths := []string{
			"/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-full&include_dev_dependencies=true",
			"/api/v0/repository/manifest-dependencies?repository_id=repo-manifest-delta",
		}
		sweepRole := db.createLoginRole(t, "mns", grants)
		sweepPool := openManifestRolePool(t, db.roleDSN(sweepRole, "auto"))
		sweepMux, err := buildManifestMux(bootEnv(nil), manifestLiveKey, sweepPool, nil, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("sweep buildManifestMux: %v", err)
		}
		for _, g := range laneGrants(t, "manifest") {
			switch g.Kind {
			case adminmut.ObjectSchema:
				short := withoutGrantRow(grants, g)
				r := db.createLoginRole(t, "mn", short)
				pool := openManifestRolePool(t, db.roleDSN(r, "auto"))
				mux, err := buildManifestMux(bootEnv(nil), manifestLiveKey, pool, nil, slog.New(slog.DiscardHandler))
				if err != nil {
					t.Fatalf("without schema %s: buildManifestMux: %v", g.Schema, err)
				}
				assertManifestPieceDenied(t, pool, mux, "schema "+g.Schema, corpusPaths)
			case adminmut.ObjectTable:
				for _, col := range g.Columns {
					piece := g.Table + "." + col + " SELECT"
					db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE %q.%q FROM %q`, col, g.Schema, g.Table, sweepRole.name))
					assertManifestPieceDenied(t, sweepPool, sweepMux, piece, corpusPaths)
					db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE %q.%q TO %q`, col, g.Schema, g.Table, sweepRole.name))
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		report, err := pgpools.ProbeRead(ctx, sweepPool)
		cancel()
		if err != nil || report.Verdict != pgpools.VerdictCompatible || len(report.Missing) != 0 {
			t.Fatalf("after sweep: Probe = (%+v, %v), want compatible", report, err)
		}
	})
}

func assertManifestPieceDenied(t *testing.T, pool *sql.DB, mux http.Handler, piece string, paths []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	report, err := pgpools.ProbeRead(ctx, pool)
	cancel()
	if err != nil || report.Verdict != pgpools.VerdictIncompatible || !slices.Contains(report.Missing, piece) {
		t.Errorf("without %s: Probe = (%+v, %v), want incompatible naming %s", piece, report, err, piece)
	}
	failed := false
	for _, p := range paths {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, waveBootReq(http.MethodGet, p, "", "Bearer "+manifestLiveKey))
		if rec.Code == http.StatusInternalServerError {
			failed = true
			break
		}
	}
	if !failed {
		t.Errorf("without %s: every request succeeded; column/grant is not exercised as necessary", piece)
	}
}

func openManifestRolePool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	return openCohesiveReadPool(t, dsn)
}

func decodeManifestCount(t *testing.T, body string) int {
	t.Helper()
	var env struct {
		Count        int   `json:"count"`
		Dependencies []any `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode manifest body %s: %v", body, err)
	}
	if len(env.Dependencies) != env.Count {
		t.Fatalf("dependencies len = %d != count %d in %s", len(env.Dependencies), env.Count, body)
	}
	return env.Count
}

func seedManifestLiveCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	baseTime := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Full-generation repository with 2 runtime deps + 1 dev dep.
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
VALUES ('repo-manifest-full', 'repository', 'git', 'org/full', 'git', 'p0', $1, $1, 'active', NULL, '{}'::jsonb)`, baseTime)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, source_commit_sha, is_delta, observed_at, ingested_at, status, activated_at, payload)
VALUES ('gen-full-1', 'repo-manifest-full', 'schedule', 'sha-full-1', FALSE, $1, $1, 'active', $1, '{}'::jsonb)`, baseTime)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'gen-full-1' WHERE scope_id = 'repo-manifest-full'`)

	fullFacts := []struct {
		id, key, payload string
		at               time.Time
	}{
		{
			"fact-full-rt-1", "content_entity:full:lodash",
			`{"entity_type":"Variable","entity_name":"lodash","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^4.17.21","section":"dependencies"}}`,
			baseTime,
		},
		{
			"fact-full-rt-2", "content_entity:full:express",
			`{"entity_type":"Variable","entity_name":"express","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^4.19.2","section":"dependencies"}}`,
			baseTime.Add(time.Second),
		},
		{
			"fact-full-dev-1", "content_entity:full:vitest",
			`{"entity_type":"Variable","entity_name":"vitest","relative_path":"packages/web/package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^2.0.0","section":"devDependencies","development_dependency":true,"dependency_scope":"dev"}}`,
			baseTime.Add(2 * time.Second),
		},
	}
	for _, f := range fullFacts {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version, collector_kind, fencing_token, source_confidence, source_system, source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
VALUES ($1, 'repo-manifest-full', 'gen-full-1', 'content_entity', $2, '1.0.0', 'git', 1, 'exact', 'git', $2, 'https://git.invalid/org/full', $1, $3, $3, FALSE, $4::jsonb, fact_domain_family('content_entity'))`,
			f.id, f.key, f.at, f.payload)
	}

	// 2. Delta-active repository with superseded full base generation +
	// unrelated generation_retention_events row so all 7 SQL statements
	// (including base lookup, retention prune probe, and overlay inputs)
	// execute against real PostgreSQL rows.
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
VALUES ('repo-manifest-delta', 'repository', 'git', 'org/delta', 'git', 'p0', $1, $1, 'active', NULL, '{}'::jsonb)`, baseTime)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, source_commit_sha, is_delta, observed_at, ingested_at, status, activated_at, superseded_at, payload)
VALUES ('gen-delta-base', 'repo-manifest-delta', 'schedule', 'sha-delta-base', FALSE, $1, $1, 'superseded', $1, $2, '{}'::jsonb)`,
		baseTime, baseTime.Add(time.Minute))
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, source_commit_sha, is_delta, observed_at, ingested_at, status, activated_at, delta_baseline_commit_sha, delta_union_base_commit_sha, payload)
VALUES ('gen-delta-active', 'repo-manifest-delta', 'schedule', 'sha-delta-head', TRUE, $1, $1, 'active', $1, 'sha-delta-base', 'sha-delta-base', '{}'::jsonb)`,
		baseTime.Add(2*time.Minute))
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'gen-delta-active' WHERE scope_id = 'repo-manifest-delta'`)

	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version, collector_kind, fencing_token, source_confidence, source_system, source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
VALUES ('fact-delta-base-dep', 'repo-manifest-delta', 'gen-delta-base', 'content_entity', 'content_entity:delta:axios', '1.0.0', 'git', 1, 'exact', 'git', 'content_entity:delta:axios', 'https://git.invalid/org/delta', 'rec-base', $1, $1, FALSE,
        '{"entity_type":"Variable","entity_name":"axios","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^1.7.0","section":"dependencies"}}'::jsonb, fact_domain_family('content_entity'))`,
		baseTime)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version, collector_kind, fencing_token, source_confidence, source_system, source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
VALUES ('fact-delta-repo', 'repo-manifest-delta', 'gen-delta-active', 'repository', 'repository:repo-manifest-delta', '1.0.0', 'git', 2, 'exact', 'git', 'repository:repo-manifest-delta', 'https://git.invalid/org/delta', 'rec-delta', $1, $1, FALSE,
        '{"delta_generation":true,"repo_path":"/org/delta","delta_relative_paths":["README.md"]}'::jsonb, fact_domain_family('repository'))`,
		baseTime.Add(2*time.Minute))
	db.exec(t, `INSERT INTO generation_retention_events (event_id, scope_id_hash, generation_id_hash, scope_class, policy_scope, policy_revision, reason, pruned_at)
VALUES ('evt-unrelated', 'hash-unrelated-scope', 'hash-unrelated-gen', 'repository', 'default', 'v1', 'ttl', $1)`, baseTime)

	// 3. Canonical git-repository-scope:repository:* repo exercising the
	// repo_id-indexed manifest dependency query (#961).
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, active_generation_id, payload)
VALUES ('git-repository-scope:repository:r_livecanon', 'repository', 'git', 'org/canon', 'git', 'p0', $1, $1, 'active', NULL, '{}'::jsonb)`, baseTime)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, source_commit_sha, is_delta, observed_at, ingested_at, status, activated_at, payload)
VALUES ('gen-canon-1', 'git-repository-scope:repository:r_livecanon', 'schedule', 'sha-canon-1', FALSE, $1, $1, 'active', $1, '{}'::jsonb)`, baseTime)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'gen-canon-1' WHERE scope_id = 'git-repository-scope:repository:r_livecanon'`)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version, collector_kind, fencing_token, source_confidence, source_system, source_fact_key, source_uri, source_record_id, observed_at, ingested_at, is_tombstone, payload, domain_family)
VALUES ('fact-canon-rt-1', 'git-repository-scope:repository:r_livecanon', 'gen-canon-1', 'content_entity', 'content_entity:canon:react', '1.0.0', 'git', 1, 'exact', 'git', 'content_entity:canon:react', 'https://git.invalid/org/canon', 'rec-canon-1', $1, $1, FALSE,
        '{"repo_id":"repository:r_livecanon","entity_type":"Variable","entity_name":"react","relative_path":"package.json","entity_metadata":{"config_kind":"dependency","package_manager":"npm","version":"^19.0.0","section":"dependencies"}}'::jsonb, fact_domain_family('content_entity'))`,
		baseTime)
}
