// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/replatformingread"
)

const (
	replatformingLiveScopeEast     = "aws:123456789012:us-east-1:s3"
	replatformingLiveScopeWest     = "aws:123456789012:us-west-2:eks"
	replatformingLiveScopeOther    = "aws:999999999999:eu-west-1:rds"
	replatformingLiveScopeDisabled = "aws:123456789012:ap-south-1:lambda"
	replatformingLiveFactKind      = "reducer_aws_cloud_runtime_drift_finding"
)

// TestReplatformingLive is the live PostgreSQL 18 proof for the Wave 2B
// replatforming lane (#256 selectors, #435 ownership-packets, #436 plans,
// #437 rollups). It boots the real server via boot() with an exact
// 14-column least-privilege role, asserts PG-only isolation (0 Neo4j
// even with bogus graph URIs), verifies differential parity vs a direct
// coreserve mux across all four routes, tests foreign relay vs denied
// 401 vs missing-column fail-closed 503, and verifies SQLSTATE 42501 on
// ungranted columns and tables.
func TestReplatformingLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: replatforming live proof needs a live PostgreSQL cluster")
	}
	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "repl", replatformingread.Grants())
	seedReplatformingLive(t, db)

	coreOrigin, coreHits := countingCore(t)
	defer coreOrigin.Close()

	roleDSN := db.roleDSN(role, "auto")
	b, logs := bootRetireLane(t, map[string]string{
		api.ReplatformingComputeEnvVar: "1",
		replatformingread.DSNEnv:       roleDSN,
		g2PureQueryProfileEnv:          "production",
		"ESHU_GRAPH_READ_URI":          "bolt://127.0.0.1:1",
		"ESHU_NEO4J_URI":               "bolt://127.0.0.1:1",
	})
	if b.graphRead != nil && (b.graphRead.loadBuilt || b.graphRead.openBuilt || b.graphRead.source != nil) {
		t.Fatalf("boot touched graphRead (load=%v open=%v): replatforming must stay PG-only",
			b.graphRead.loadBuilt, b.graphRead.openBuilt)
	}
	if b.replatformingReader == nil || b.replatformingReader.db == nil {
		t.Fatalf("replatformingReader pool did not open; logs=%s", logs.String())
	}
	for _, want := range []string{"replatforming schema probe passed", `"db_ready":true`, api.ReplatformingComputeEnvVar} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("boot logs missing %q:\n%s", want, logs.String())
		}
	}

	onHandler := b.api.Handler(api.DefaultV0Sunset)
	refMux := replatformingLiveCoreMux(t, db, roleDSN)

	serve := func(h http.Handler, method, target, body, accept, auth, cookie string) *httptest.ResponseRecorder {
		var rBody io.Reader
		if body != "" {
			rBody = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rBody)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	t.Run("differential parity across all four routes with zero core hits", func(t *testing.T) {
		before := coreHits.Load()
		cases := []struct {
			name     string
			method   string
			target   string
			body     string
			accept   string
			wantCode int
			contains []string
			excludes []string
		}{
			{
				name:     "selectors 200 plain",
				method:   http.MethodGet,
				target:   "/api/v0/replatforming/selectors?limit=50",
				wantCode: http.StatusOK,
				contains: []string{replatformingLiveScopeEast, replatformingLiveScopeWest, replatformingLiveScopeOther},
				excludes: []string{replatformingLiveScopeDisabled},
			},
			{
				name:     "selectors 200 envelope and excludes disabled",
				method:   http.MethodGet,
				target:   "/api/v0/replatforming/selectors?limit=50",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{replatformingLiveScopeEast, replatformingLiveScopeWest, replatformingLiveScopeOther, `"truth"`},
				excludes: []string{replatformingLiveScopeDisabled},
			},
			{
				name:     "selectors 400 invalid limit",
				method:   http.MethodGet,
				target:   "/api/v0/replatforming/selectors?limit=0",
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "selectors v1 alias",
				method:   http.MethodGet,
				target:   "/api/v1/replatforming/selectors?limit=50",
				wantCode: http.StatusOK,
			},
			{
				name:     "ownership-packets 200 account excludes stale tombstone and wrong fact kind",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/ownership-packets",
				body:     `{"account_id":"123456789012","limit":50}`,
				wantCode: http.StatusOK,
				contains: []string{"arn:aws:s3:::orders-bucket", "arn:aws:s3:::shared-bucket"},
				excludes: []string{"arn:aws:s3:::stale-bucket", "arn:aws:s3:::tombstone-bucket", "arn:aws:s3:::wrong-kind-bucket", "999999999999"},
			},
			{
				name:     "ownership-packets 200 envelope",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/ownership-packets",
				body:     `{"account_id":"123456789012","limit":50}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
			},
			{
				name:     "ownership-packets 400 missing scope",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/ownership-packets",
				body:     `{}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "plans 200 region scope",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/plans",
				body:     `{"scope_kind":"region","scope_id":"` + replatformingLiveScopeEast + `","region":"us-east-1","limit":50}`,
				wantCode: http.StatusOK,
				contains: []string{"arn:aws:s3:::orders-bucket"},
				excludes: []string{"arn:aws:eks:us-west-2:123456789012:cluster/core", "arn:aws:s3:::stale-bucket", "arn:aws:s3:::tombstone-bucket"},
			},
			{
				name:     "plans 400 missing scope_kind",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/plans",
				body:     `{"account_id":"123456789012"}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusBadRequest,
			},
			{
				name:     "rollups 200 account envelope",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/rollups",
				body:     `{"account_id":"123456789012","limit":50}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusOK,
				contains: []string{"123456789012"},
				excludes: []string{"arn:aws:s3:::stale-bucket", "arn:aws:s3:::tombstone-bucket", "arn:aws:s3:::wrong-kind-bucket"},
			},
			{
				name:     "rollups empty account 200",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/rollups",
				body:     `{"account_id":"555555555555","limit":10}`,
				wantCode: http.StatusOK,
			},
			{
				name:     "rollups 400 invalid region",
				method:   http.MethodPost,
				target:   "/api/v0/replatforming/rollups",
				body:     `{"account_id":"123456789012","region":"US_EAST"}`,
				accept:   api.EnvelopeMIME,
				wantCode: http.StatusBadRequest,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := serve(onHandler, tc.method, tc.target, tc.body, tc.accept, "Bearer key", "")
				if got.Code != tc.wantCode {
					t.Fatalf("boot status = %d, want %d; body=%s", got.Code, tc.wantCode, got.Body.String())
				}
				directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
				want := serve(refMux, tc.method, directTarget, tc.body, tc.accept, "Bearer key", "")
				if got.Code != want.Code || got.Body.String() != want.Body.String() {
					t.Fatalf("boot vs reference coreserve mismatch:\ngot  (%d): %s\nwant (%d): %s",
						got.Code, got.Body.String(), want.Code, want.Body.String())
				}
				for _, sub := range tc.contains {
					if !strings.Contains(got.Body.String(), sub) {
						t.Errorf("response missing %q; body=%s", sub, got.Body.String())
					}
				}
				for _, sub := range tc.excludes {
					if strings.Contains(got.Body.String(), sub) {
						t.Errorf("response unexpectedly leaked %q; body=%s", sub, got.Body.String())
					}
				}
			})
		}
		if delta := coreHits.Load() - before; delta != 0 {
			t.Fatalf("flag-ON shared-key serves hit core %d times, want 0", delta)
		}
	})

	t.Run("foreign credentials relay unauthenticated stays 401 and schema errors check out", func(t *testing.T) {
		before := coreHits.Load()
		if rec := serve(onHandler, http.MethodGet, "/api/v0/replatforming/selectors", "", "", "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("credential-less status = %d, want 401", rec.Code)
		}
		if rec := serve(onHandler, http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012"}`, "", "", "junk=1"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("junk cookie status = %d, want 401", rec.Code)
		}
		if coreHits.Load() != before {
			t.Fatalf("401 denials contacted core: hits=%d", coreHits.Load()-before)
		}
		if rec := serve(onHandler, http.MethodGet, "/api/v0/replatforming/selectors", "", "", "Bearer foreign.jwt.token", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("foreign Bearer without unifiedAuth status = %d, want 401", rec.Code)
		}
		if rec := serve(onHandler, http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012"}`, "", "", "eshu_session=test"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("session cookie without unifiedAuth status = %d, want 401", rec.Code)
		}
		if got := coreHits.Load() - before; got != 0 {
			t.Fatalf("foreign credential core hits = %d, want 0", got)
		}
	})

	t.Run("42501 on ungranted columns and tables plus every column necessary", func(t *testing.T) {
		for _, denied := range []string{
			`SELECT schema_version FROM public.fact_records LIMIT 1`,
			`SELECT payload FROM public.ingestion_scopes LIMIT 1`,
			`SELECT generation_id FROM public.scope_generations LIMIT 1`,
		} {
			if code := db.sqlStateAs(t, role, denied); code != "42501" {
				t.Fatalf("%q SQLSTATE = %q, want 42501", denied, code)
			}
		}

		// Dropping any single granted column fails Probe with VerdictIncompatible.
		allGrants := replatformingread.Grants()
		for gi, g := range allGrants {
			if g.Table == "" {
				continue
			}
			for ci, col := range g.Columns {
				trimmed := make([]coreserve.AdminMutationGrant, 0, len(allGrants))
				for gj, orig := range allGrants {
					cp := orig
					if gj == gi {
						cols := make([]string, 0, len(orig.Columns)-1)
						for ck, c := range orig.Columns {
							if ck != ci {
								cols = append(cols, c)
							}
						}
						cp.Columns = cols
					}
					trimmed = append(trimmed, cp)
				}
				partialRole := db.createLoginRole(t, "part", trimmed)
				cfg, err := replatformingread.LoadConfig(func(k string) string {
					if k == replatformingread.DSNEnv {
						return db.roleDSN(partialRole, "auto")
					}
					return ""
				})
				if err != nil {
					t.Fatal(err)
				}
				pDB, err := replatformingread.Open(cfg, replatformingread.OpenOptions{})
				if err != nil {
					t.Fatal(err)
				}
				rep, pErr := replatformingread.Probe(context.Background(), pDB)
				_ = pDB.Close()
				if pErr != nil || rep.Verdict != replatformingread.VerdictIncompatible || len(rep.Missing) != 1 || rep.Missing[0] != g.Table+"."+col {
					t.Fatalf("dropped %s.%s: Probe = (%+v, %v), want incompatible [%s.%s]",
						g.Table, col, rep, pErr, g.Table, col)
				}
			}
		}

		// Missing column in full boot fails closed 503 with zero core hits and no nil-DB panic.
		partialRole := db.createLoginRole(t, "miss", allGrants[:2]) // omits ingestion_scopes
		pb, _ := bootRetireLane(t, map[string]string{
			api.ReplatformingComputeEnvVar: "1",
			replatformingread.DSNEnv:       db.roleDSN(partialRole, "auto"),
		})
		before := coreHits.Load()
		rec := serve(pb.api.Handler(api.DefaultV0Sunset), http.MethodPost, "/api/v0/replatforming/ownership-packets", `{"account_id":"123456789012"}`, "", "Bearer key", "")
		if rec.Code != http.StatusServiceUnavailable || coreHits.Load() != before {
			t.Fatalf("partial role boot serve = %d (core delta=%d), want 503 with 0 core hits",
				rec.Code, coreHits.Load()-before)
		}
	})

	t.Run("flag off fails closed locally on all four routes", func(t *testing.T) {
		before := coreHits.Load()
		offBoot, _ := bootRetireLane(t, map[string]string{
			api.ReplatformingComputeEnvVar: "0",
			replatformingread.DSNEnv:       roleDSN,
		})
		if offBoot.replatformingReader != nil && offBoot.replatformingReader.db != nil {
			t.Fatal("flag OFF opened replatforming reader pool")
		}
		h := offBoot.api.Handler(api.DefaultV0Sunset)
		for _, tc := range []struct{ method, target, body string }{
			{http.MethodGet, "/api/v0/replatforming/selectors", ""},
			{http.MethodPost, "/api/v0/replatforming/ownership-packets", `{"account_id":"123456789012"}`},
			{http.MethodPost, "/api/v0/replatforming/plans", `{"scope_kind":"account","account_id":"123456789012"}`},
			{http.MethodPost, "/api/v0/replatforming/rollups", `{"account_id":"123456789012"}`},
		} {
			rec := serve(h, tc.method, tc.target, tc.body, "", "Bearer key", "")
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
				t.Fatalf("flag OFF %s %s = %d %s, want fail-closed 503 unconfigured", tc.method, tc.target, rec.Code, rec.Body.String())
			}
		}
		if got := coreHits.Load() - before; got != 0 {
			t.Fatalf("flag OFF core hits = %d, want 0", got)
		}
	})
}

func replatformingLiveCoreMux(t *testing.T, _ *retireLiveDB, dsn string) http.Handler {
	t.Helper()
	cfg, err := replatformingread.LoadConfig(func(k string) string {
		if k == replatformingread.DSNEnv {
			return dsn
		}
		return ""
	})
	if err != nil {
		t.Fatalf("replatformingLiveCoreMux LoadConfig: %v", err)
	}
	refDB, err := replatformingread.Open(cfg, replatformingread.OpenOptions{})
	if err != nil {
		t.Fatalf("replatformingLiveCoreMux Open: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		Graph:                     nil,
		Getenv:                    func(string) string { return "" },
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   replatformingQueryProfile,
	})
	if err != nil {
		t.Fatalf("replatformingLiveCoreMux NewCoreServeMux: %v", err)
	}
	return mux
}

func seedReplatformingLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	insertScope := func(id, status, active, stale string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id)
			VALUES ($1, 'region', 'aws', $1, 'aws', $1, $2, $2, $3, NULL)`, id, now, status)
		if active != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
			db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
		}
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
	}
	insertScope(replatformingLiveScopeEast, "active", "gen-east-active", "gen-east-stale")
	insertScope(replatformingLiveScopeWest, "active", "gen-west-active", "")
	insertScope(replatformingLiveScopeOther, "active", "gen-other-active", "")
	insertScope(replatformingLiveScopeDisabled, "disabled", "gen-disabled", "")

	insertFact := func(id, scopeID, gen, kind string, obs time.Time, tomb bool, p map[string]any) {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'aws', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`,
			id, scopeID, gen, kind, obs, tomb, string(raw))
	}

	insertFact("rl-1", replatformingLiveScopeEast, "gen-east-active", replatformingLiveFactKind, now, false, map[string]any{
		"arn":                    "arn:aws:s3:::orders-bucket",
		"candidate_kind":         "s3_bucket",
		"finding_kind":           "unmanaged_cloud_resource",
		"management_status":      "cloud_only",
		"confidence":             0.95,
		"service_candidates":     []string{"orders"},
		"environment_candidates": []string{"prod"},
		"recommended_action":     "import",
	})
	insertFact("rl-2", replatformingLiveScopeEast, "gen-east-active", replatformingLiveFactKind, now.Add(-time.Minute), false, map[string]any{
		"arn":                    "arn:aws:s3:::shared-bucket",
		"candidate_kind":         "s3_bucket",
		"finding_kind":           "ambiguous_cloud_resource",
		"management_status":      "ambiguous",
		"confidence":             0.5,
		"service_candidates":     []string{"billing", "checkout"},
		"environment_candidates": []string{"prod"},
		"warning_flags":          []string{"security_sensitive_resource"},
		"recommended_action":     "review",
	})
	insertFact("rl-stale", replatformingLiveScopeEast, "gen-east-stale", replatformingLiveFactKind, now.Add(-time.Hour), false, map[string]any{
		"arn": "arn:aws:s3:::stale-bucket", "candidate_kind": "s3_bucket", "finding_kind": "unmanaged_cloud_resource", "management_status": "cloud_only", "confidence": 0.9,
	})
	insertFact("rl-tomb", replatformingLiveScopeEast, "gen-east-active", replatformingLiveFactKind, now, true, map[string]any{
		"arn": "arn:aws:s3:::tombstone-bucket", "candidate_kind": "s3_bucket", "finding_kind": "unmanaged_cloud_resource", "management_status": "cloud_only", "confidence": 0.9,
	})
	insertFact("rl-wrong-kind", replatformingLiveScopeEast, "gen-east-active", "aws_resource", now, false, map[string]any{
		"arn": "arn:aws:s3:::wrong-kind-bucket", "candidate_kind": "s3_bucket", "finding_kind": "unmanaged_cloud_resource", "management_status": "cloud_only", "confidence": 0.9,
	})
	insertFact("rl-west", replatformingLiveScopeWest, "gen-west-active", replatformingLiveFactKind, now, false, map[string]any{
		"arn": "arn:aws:eks:us-west-2:123456789012:cluster/core", "candidate_kind": "eks_cluster", "finding_kind": "unmanaged_cloud_resource", "management_status": "cloud_only", "confidence": 0.9, "service_candidates": []string{"platform"},
	})
	insertFact("rl-other", replatformingLiveScopeOther, "gen-other-active", replatformingLiveFactKind, now, false, map[string]any{
		"arn": "arn:aws:rds:eu-west-1:999999999999:db:ledger", "candidate_kind": "rds_instance", "finding_kind": "unmanaged_cloud_resource", "management_status": "cloud_only", "confidence": 0.85,
	})
}
