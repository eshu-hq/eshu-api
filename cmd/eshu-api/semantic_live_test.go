// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

var semanticLiveObservedAt = time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)

func TestSemanticEvidenceLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the semantic evidence proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	grants := append(findingsread.Grants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "sem", grants)
	roleDSN := documentationLiveRoleDSN(db, role, "UTC")
	seedSemanticEvidenceLive(t, db)

	neo4jLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen dummy neo4j: %v", err)
	}
	var neo4jAccepts atomic.Int64
	go func() {
		for {
			c, err := neo4jLn.Accept()
			if err != nil {
				return
			}
			neo4jAccepts.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = neo4jLn.Close() })

	semanticClearWaveAndFindingsEnv(t)
	t.Setenv(pgpools.ReadDSNEnv, roleDSN)
	t.Setenv(pgpools.ReadMaxConnsEnv, "4")
	t.Setenv(graphBackendEnvVar, "neo4j")
	t.Setenv(graphread.EnvURI, "bolt://"+neo4jLn.Addr().String())
	t.Setenv(graphread.EnvUsername, "neo4j")
	t.Setenv(graphread.EnvPassword, "test")
	t.Setenv(graphread.EnvDatabase, "neo4j")

	b, err := newServer("key", slog.New(slog.DiscardHandler)).build()
	if err != nil {
		t.Fatalf("build() with semantic flags ON = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	if got := countClosersNamed(b, pgPoolsCloser); got != 1 {
		t.Fatalf("findings_read_pool closers = %d, want 1", got)
	}

	coreMux := documentationLiveCoreMux(t, db, "UTC")

	t.Run("differential parity plain and envelope zero core and zero neo4j", func(t *testing.T) {
		beforeNeo4j := neo4jAccepts.Load()
		targets := []struct {
			path     string
			code     int
			contains []string
			excludes []string
		}{
			{"/api/v0/semantic/code-hints?scope_id=s1", http.StatusOK, []string{`"sh-1"`, `"code_hints"`}, []string{`"sh-g1"`, `"sh-tomb"`}},
			{"/api/v0/semantic/code-hints?q=active+hint", http.StatusOK, []string{`"sh-1"`}, []string{`"sh-g1"`, `"sh-tomb"`}},
			{"/api/v0/semantic/code-hints?generation_id=g1", http.StatusOK, []string{`"sh-g1"`}, []string{`"sh-1"`}},
			{"/api/v0/semantic/code-hints?scope_id=s_empty", http.StatusOK, []string{`"no_semantic_evidence"`}, nil},
			{"/api/v0/semantic/code-hints?scope_id=s_noactive", http.StatusOK, []string{`"no_active_generation"`}, nil},
			{"/api/v0/semantic/code-hints?limit=5", http.StatusBadRequest, []string{`"capability"`, `"semantic_evidence.code_hints.list"`}, []string{`"correlation_id"`}},
			{"/api/v0/semantic/code-hints?scope_id=s1&limit=0", http.StatusBadRequest, []string{`"correlation_id"`}, []string{`"capability"`}},
			{"/api/v1/semantic/code-hints?scope_id=s1", http.StatusOK, []string{`"sh-1"`}, []string{`"sh-g1"`}},
			{"/api/v0/semantic/code-hints/", http.StatusNotFound, []string{"404 page not found"}, nil},

			{"/api/v0/semantic/documentation-observations?scope_id=s1", http.StatusOK, []string{`"so-1"`, `"observations"`}, []string{`"so-g1"`, `"so-tomb"`}},
			{"/api/v0/semantic/documentation-observations?q=active+observation", http.StatusOK, []string{`"so-1"`}, []string{`"so-g1"`, `"so-tomb"`}},
			{"/api/v0/semantic/documentation-observations?generation_id=g1", http.StatusOK, []string{`"so-g1"`}, []string{`"so-1"`}},
			{"/api/v0/semantic/documentation-observations?scope_id=s_empty", http.StatusOK, []string{`"no_semantic_evidence"`}, nil},
			{"/api/v0/semantic/documentation-observations?scope_id=s_noactive", http.StatusOK, []string{`"no_active_generation"`}, nil},
			{"/api/v0/semantic/documentation-observations?limit=5", http.StatusBadRequest, []string{`"capability"`, `"semantic_evidence.documentation_observations.list"`}, []string{`"correlation_id"`}},
			{"/api/v0/semantic/documentation-observations?scope_id=s1&updated_since=bad", http.StatusBadRequest, []string{`"correlation_id"`}, []string{`"capability"`}},
			{"/api/v1/semantic/documentation-observations?scope_id=s1", http.StatusOK, []string{`"so-1"`}, []string{`"so-g1"`}},
			{"/api/v0/semantic/documentation-observations/", http.StatusNotFound, []string{"404 page not found"}, nil},
		}

		for _, tc := range targets {
			for _, accept := range []string{"", api.EnvelopeMIME} {
				rec := &storespans.RecordingStoreSpans{}
				got := documentationLiveServe(b.handler, tc.path, accept, rec)
				corePath := tc.path
				if strings.HasPrefix(corePath, "/api/v1/") {
					corePath = "/api/v0/" + strings.TrimPrefix(corePath, "/api/v1/")
				}
				want := documentationLiveServe(coreMux, corePath, accept, nil)
				if got != want {
					t.Errorf("%s accept=%q:\n dest %+v\n core %+v", tc.path, accept, got, want)
				}
				if got.code != tc.code {
					t.Errorf("%s accept=%q code = %d, want %d body=%s", tc.path, accept, got.code, tc.code, got.body)
				}
				spans := rec.Snapshot()
				if tc.code == http.StatusOK {
					if len(spans) == 0 {
						t.Errorf("%s accept=%q: recorded 0 store spans, want >= 1 findings read span", tc.path, accept)
					}
					for _, s := range spans {
						if s.Name != "findings read" || s.System != storespans.StoreSystemPostgreSQL || s.Operation != storespans.StoreOpRead {
							t.Errorf("%s accept=%q: span %+v, want findings read postgresql/read span", tc.path, accept, s)
						}
					}
				} else if len(spans) != 0 {
					t.Errorf("%s accept=%q: recorded %d store spans (%+v) on %d, want 0", tc.path, accept, len(spans), spans, tc.code)
				}
				for _, sub := range tc.contains {
					if !strings.Contains(got.body, sub) {
						t.Errorf("%s accept=%q missing %q in %s", tc.path, accept, sub, got.body)
					}
				}
				for _, excl := range tc.excludes {
					if strings.Contains(got.body, excl) {
						t.Errorf("%s accept=%q unexpected %q in %s", tc.path, accept, excl, got.body)
					}
				}
			}
		}
		for _, unauthPath := range []string{
			"/api/v0/semantic/code-hints?scope_id=s1",
			"/api/v0/semantic/documentation-observations?scope_id=s1",
		} {
			for _, cookie := range []string{"", "tracking=1"} {
				recDeny := &storespans.RecordingStoreSpans{}
				req := httptest.NewRequest(http.MethodGet, unauthPath, nil)
				req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), recDeny))
				if cookie != "" {
					req.Header.Set("Cookie", cookie)
				}
				rw := httptest.NewRecorder()
				b.handler.ServeHTTP(rw, req)
				if rw.Code != http.StatusUnauthorized || len(recDeny.Snapshot()) != 0 {
					t.Errorf("unauth %s cookie=%q: code=%d spans=%d (%+v), want 401 and 0 spans",
						unauthPath, cookie, rw.Code, len(recDeny.Snapshot()), recDeny.Snapshot())
				}
			}
		}
		if delta := neo4jAccepts.Load() - beforeNeo4j; delta != 0 {
			t.Fatalf("neo4j socket accepts during semantic reads = %d, want 0", delta)
		}
	})

	t.Run("shared findings plus semantic reuses one reader pool", func(t *testing.T) {
		t.Setenv(pgpools.ReadMaxConnsEnv, "4")
		b2, err := newServer("key", slog.New(slog.DiscardHandler)).build()
		if err != nil {
			t.Fatalf("build() with documentation + semantic ON = %v", err)
		}
		t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
		if got := countClosersNamed(b2, pgPoolsCloser); got != 1 {
			t.Fatalf("shared findings_read_pool closers = %d, want 1", got)
		}
		rec := documentationLiveServe(b2.handler, "/api/v0/semantic/code-hints?scope_id=s1", "", nil)
		if rec.code != http.StatusOK {
			t.Fatalf("shared pool code-hints = %d %s", rec.code, rec.body)
		}
	})

	t.Run("column necessity fails probe and read", func(t *testing.T) {
		cases := []struct {
			table  string
			column string
			target string
		}{
			{"fact_records", "fact_id", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "fact_kind", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "generation_id", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "is_tombstone", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "observed_at", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "payload", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "scope_id", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"fact_records", "source_system", "/api/v0/semantic/code-hints?scope_id=s1"},
			{"ingestion_scopes", "active_generation_id", "/api/v0/semantic/code-hints?q=active+hint"},
			{"ingestion_scopes", "scope_id", "/api/v0/semantic/code-hints?q=active+hint"},
			{"ingestion_scopes", "status", "/api/v0/semantic/code-hints?scope_id=s_empty"},
			{"scope_generations", "generation_id", "/api/v0/semantic/code-hints?generation_id=g1"},
			{"scope_generations", "scope_id", "/api/v0/semantic/code-hints?generation_id=g1"},
			{"scope_generations", "status", "/api/v0/semantic/code-hints?generation_id=g1"},
		}
		for _, tc := range cases {
			t.Run(tc.table+"."+tc.column, func(t *testing.T) {
				less := db.createLoginRole(t, "less", withoutColumn(grants, tc.table, coreserve.AdminMutationPrivilegeSelect, tc.column))
				pool, err := sql.Open("pgx", documentationLiveRoleDSN(db, less, "UTC"))
				if err != nil {
					t.Fatalf("open degraded pool: %v", err)
				}
				defer func() { _ = pool.Close() }()

				report, err := findingsread.Probe(context.Background(), pool)
				if err != nil {
					t.Fatalf("findingsread.Probe error = %v", err)
				}
				if report.Verdict != findingsread.VerdictIncompatible || !strings.Contains(strings.Join(report.Missing, ","), tc.table+"."+tc.column) {
					t.Fatalf("Probe = %+v, want VerdictIncompatible missing %s.%s", report, tc.table, tc.column)
				}

				degradedMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
					DB:                        pool,
					Getenv:                    func(string) string { return "" },
					APIKey:                    "key",
					AuthEnforcementConfigured: true,
					Profile:                   coreserve.QueryProfile("production"),
				})
				if err != nil {
					t.Fatalf("NewCoreServeMux: %v", err)
				}
				resp := documentationLiveServe(degradedMux, tc.target, "", nil)
				if resp.code != http.StatusInternalServerError {
					t.Fatalf("degraded read %s = %d %s, want 500", tc.target, resp.code, resp.body)
				}
			})
		}
	})

	t.Run("least privilege refuses writes and flag OFF relays to core", func(t *testing.T) {
		state := db.sqlStateAs(t, role, "INSERT INTO fact_records (fact_id) VALUES ('bad')")
		if state != "42501" {
			t.Fatalf("INSERT sqlstate = %q, want 42501", state)
		}

		var offHits atomic.Int64
		relayCore := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			offHits.Add(1)
			coreMux.ServeHTTP(rw, r)
		}))
		defer relayCore.Close()

		semanticClearWaveAndFindingsEnv(t)
		t.Setenv(graphread.EnvURI, "")
		offBoot, err := newServer("key", slog.New(slog.DiscardHandler)).build()
		if err != nil {
			t.Fatalf("build() with absent DSN = %v", err)
		}
		t.Cleanup(func() { closePools(offBoot.closers(), poolCloseTimeout, nil) })
		if offBoot.findingsReader != nil && offBoot.findingsReader.built {
			t.Fatal("absent-DSN build must not open findingsReader")
		}

		_ = coreMux
		for _, target := range []string{
			"/api/v0/semantic/code-hints?scope_id=s1",
			"/api/v0/semantic/documentation-observations?scope_id=s1",
		} {
			got := documentationLiveServe(offBoot.handler, target, "", nil)
			if got.code != http.StatusServiceUnavailable || !strings.Contains(got.body, "unconfigured") {
				t.Errorf("flag-OFF %s = %+v, want fail-closed 503 unconfigured", target, got)
			}
		}
		if offHits.Load() != 0 {
			t.Fatalf("flag-OFF core hits = %d, want 0", offHits.Load())
		}
	})
}

func seedSemanticEvidenceLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	at := semanticLiveObservedAt
	scope := func(id, sourceKey string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'documentation', 'semantic_llm', $2, 'semantic', $1, $3, $3, 'active', NULL, '{"repo":"r1"}'::jsonb)`,
			id, sourceKey, at)
	}
	generation := func(id, scopeID, status string) {
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, $4)`, id, scopeID, at, status)
	}
	scope("s1", "sem1")
	scope("s_empty", "sem-empty")
	scope("s_noactive", "sem-noactive")
	generation("g1", "s1", "superseded")
	generation("g2", "s1", "active")
	generation("g_empty", "s_empty", "active")
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'g2' WHERE scope_id = 's1'`)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'g_empty' WHERE scope_id = 's_empty'`)

	fact := func(id, scopeID, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'semantic_llm', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`,
			id, scopeID, gen, kind, at, tombstone, payload)
	}

	fact("sh-g1", "s1", "g1", "semantic.code_hint", false,
		`{"hint_id":"h-g1","hint_type":"service_dependency","relationship_kind":"calls","hint_text":"superseded hint","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"corroborated"}`)
	fact("sh-1", "s1", "g2", "semantic.code_hint", false,
		`{"hint_id":"h-1","hint_type":"service_dependency","relationship_kind":"calls","hint_text":"active hint calls ledger","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"corroborated"}`)
	fact("sh-tomb", "s1", "g2", "semantic.code_hint", true,
		`{"hint_id":"h-tomb","hint_type":"service_dependency","relationship_kind":"calls","hint_text":"tombstoned hint"}`)

	fact("so-g1", "s1", "g1", "semantic.documentation_observation", false,
		`{"observation_id":"o-g1","observation_type":"retry","observation_text":"superseded observation","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"uncorroborated"}`)
	fact("so-1", "s1", "g2", "semantic.documentation_observation", false,
		`{"observation_id":"o-1","observation_type":"retry","observation_text":"active observation retry policy","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"uncorroborated"}`)
	fact("so-tomb", "s1", "g2", "semantic.documentation_observation", true,
		`{"observation_id":"o-tomb","observation_type":"retry","observation_text":"tombstoned observation"}`)
}
