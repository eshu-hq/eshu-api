// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/servicecatalogread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

func issueHTTPRequestRecorder(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestServiceCatalogCorrelationsLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN unset")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	db := newRetireLiveDB(t, dsn)
	seedW8bNarrowPGCorpus(t, db)

	adminDSN := db.dsn("", "", nil)
	refHandler := buildReferenceCoreMux(t, adminDSN)
	coreSpy, coreHits := openCoreSpyServer(t, refHandler)

	// 1. Real boot path with least-privilege role built strictly from servicecatalogread.Grants().
	role := db.createLoginRole(t, "sc_live_full", servicecatalogread.Grants())
	roleDSN := roleDSNWithParams(t, adminDSN, role, nil)
	_, _, handler, tel := newBootedW8bHarness(t, coreSpy.URL, map[string]string{
		api.ServiceCatalogComputeEnvVar: "1",
		servicecatalogread.DSNEnv:       roleDSN,
	})

	// Zero write privileges check directly on a role connection.
	for _, stmt := range []string{
		"DELETE FROM fact_records WHERE false",
		"UPDATE ingestion_scopes SET scope_id = scope_id WHERE false",
		"INSERT INTO scope_generations(generation_id, scope_id, status) VALUES ('x', 'y', 'active')",
	} {
		if code := db.sqlStateAs(t, role, stmt); code != "42501" {
			t.Fatalf("write stmt %q SQLSTATE = %q, want 42501", stmt, code)
		}
	}

	// 2. Differential parity across canonical id, non-canonical slug selector matching
	// (ingestion_scopes.payload + scope_kind), 404/409 selector errors, 400 validation, trailing slash,
	// and both Accept shapes.
	auth := "Bearer " + w8bPGTestAPIKey
	targets := []string{
		"/api/v0/service-catalog/correlations?repository_id=repo-canon-1&limit=20",
		"/api/v0/service-catalog/correlations?repository_id=org/demo-service&limit=20",
		"/api/v0/service-catalog/correlations?scope_id=git-repository-scope:repo-canon-1&limit=20",
		"/api/v0/service-catalog/correlations?entity_ref=component:default/demo-svc&limit=20",
		"/api/v0/service-catalog/correlations?repository_id=org/unknown-repo&limit=20",
		"/api/v0/service-catalog/correlations?repository_id=org/shared-slug&limit=20",
		"/api/v0/service-catalog/correlations",
		"/api/v0/service-catalog/correlations/",
	}
	accepts := []string{"application/json", "application/eshu.envelope+json"}
	for _, target := range targets {
		for _, acc := range accepts {
			before := coreHits.Load()
			got := issueW8bLiveReq(handler, http.MethodGet, target, auth, "", acc)
			want := issueW8bLiveReq(refHandler, http.MethodGet, target, auth, "", acc)
			if coreHits.Load() != before {
				t.Fatalf("%s (%s): coreHits moved %d->%d when flag ON", target, acc, before, coreHits.Load())
			}
			assertDifferentialMatch(t, target+"["+acc+"]", got, want)
		}
	}

	// Non-canonical slug response MUST report local_descriptors.state == "present" with seeded catalog-info.yaml!
	nonCanonRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=org/demo-service&limit=20", auth, "", "application/json")
	if nonCanonRes.status != http.StatusOK {
		t.Fatalf("non-canonical selector = %d %s, want 200", nonCanonRes.status, nonCanonRes.body)
	}
	if state := extractLocalDescriptorsState(t, nonCanonRes.body); state != "present" {
		t.Fatalf("local_descriptors.state = %q with full grants, want \"present\"\nbody=%s", state, nonCanonRes.body)
	}
	if !strings.Contains(nonCanonRes.body, "catalog-info.yaml") {
		t.Fatalf("local_descriptors missing seeded source_uri catalog-info.yaml\nbody=%s", nonCanonRes.body)
	}

	// Subtree /extra stopped locally before library or core.
	before := coreHits.Load()
	extraRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/service-catalog/correlations/extra", auth, "", "application/json")
	if extraRes.status != http.StatusNotFound || coreHits.Load() != before {
		t.Fatalf("/extra = %d coreHits %d->%d, want 404/0", extraRes.status, before, coreHits.Load())
	}

	// Telemetry pool gauges + store spans check.
	var metricsOut strings.Builder
	tel.writeMetrics(&metricsOut)
	if !strings.Contains(metricsOut.String(), servicecatalogread.PoolName) {
		t.Fatalf("telemetry missing pool metrics %q", servicecatalogread.PoolName)
	}
	var spanRec storespans.RecordingStoreSpans
	spanReq, _ := http.NewRequestWithContext(storespans.WithStoreSpanRecorder(ctx, &spanRec), http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=org/demo-service&limit=20", nil)
	spanReq.Header.Set("Authorization", auth)
	recW := issueW8bRequestRecorder(handler, spanReq)
	if recW.status != http.StatusOK {
		t.Fatalf("span check = %d", recW.status)
	}
	if !slices.ContainsFunc(spanRec.Snapshot(), func(sp storespans.StoreSpan) bool {
		return sp.System == storespans.StoreSystemPostgreSQL && sp.Operation == storespans.StoreOpRead && sp.Name == "service catalog read"
	}) {
		t.Fatalf("missing postgresql/read 'service catalog read' span in %+v", spanRec.Snapshot())
	}

	// 3. Flag OFF forwards to core, unset DSN returns local 503, foreign creds relay, keyless 401.
	offBoot, _, offHandler, _ := newBootedW8bHarness(t, coreSpy.URL, map[string]string{servicecatalogread.DSNEnv: roleDSN})
	if offBoot.serviceCatalogReader.db != nil {
		t.Fatal("flag OFF opened serviceCatalogReader pool unexpectedly")
	}
	beforeOff := coreHits.Load()
	offRes := issueW8bLiveReq(offHandler, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=repo-canon-1&limit=20", auth, "", "application/json")
	if offRes.status != http.StatusServiceUnavailable || !strings.Contains(offRes.body, "unconfigured") || coreHits.Load() != beforeOff {
		t.Fatalf("flag OFF = %d (%s) core %d->%d, want fail-closed 503 unconfigured / 0", offRes.status, offRes.body, beforeOff, coreHits.Load())
	}

	_, _, noDSNHandler, _ := newBootedW8bHarness(t, coreSpy.URL, map[string]string{api.ServiceCatalogComputeEnvVar: "1"})
	beforeNoDSN := coreHits.Load()
	noDSNRes := issueW8bLiveReq(noDSNHandler, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=repo-canon-1", auth, "", "application/json")
	if noDSNRes.status != http.StatusServiceUnavailable || noDSNRes.retryAfter != "" || coreHits.Load() != beforeNoDSN {
		t.Fatalf("unset DSN = %d retry=%q core %d->%d, want permanent 503/0", noDSNRes.status, noDSNRes.retryAfter, beforeNoDSN, coreHits.Load())
	}

	beforeRel := coreHits.Load()
	relRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=repo-canon-1", "Bearer eshu_foreign_scoped_token", "", "application/json")
	if relRes.status != http.StatusUnauthorized || coreHits.Load() != beforeRel {
		t.Fatalf("foreign creds without unifiedAuth = %d core %d->%d, want 401/0", relRes.status, beforeRel, coreHits.Load())
	}
	beforeAnon := coreHits.Load()
	anonRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=repo-canon-1", "", "tracking=junk", "application/json")
	if anonRes.status != http.StatusUnauthorized || coreHits.Load() != beforeAnon {
		t.Fatalf("keyless/junk = %d core %d->%d, want 401/0", anonRes.status, beforeAnon, coreHits.Load())
	}

	// 4. Superuser & read-only session refusal through servicecatalogread.Open.
	supCfg, err := servicecatalogread.LoadConfig(func(k string) string {
		if k == servicecatalogread.DSNEnv {
			return adminDSN
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	supDB, err := servicecatalogread.Open(supCfg, servicecatalogread.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = supDB.Close() }()
	assertSuperuserOpenAndPingFails(t, ctx, supDB, "servicecatalogread superuser")

	roRole := db.createLoginRole(t, "sc_live_ro", servicecatalogread.Grants())
	db.exec(t, "ALTER ROLE "+pgx.Identifier{roRole.name}.Sanitize()+" SET default_transaction_read_only = on")
	roCfg, err := servicecatalogread.LoadConfig(func(k string) string {
		if k == servicecatalogread.DSNEnv {
			return roleDSNWithParams(t, adminDSN, roRole, nil)
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	roDB, err := servicecatalogread.Open(roCfg, servicecatalogread.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = roDB.Close() }()
	assertSuperuserOpenAndPingFails(t, ctx, roDB, "servicecatalogread read-only role")

	// 5. Full per-column necessity sweep:
	// - Dropping ANY column fails Probe (`VerdictIncompatible`, missing `<table>.<col>`).
	// - Bypassing Probe: `fact_records.source_uri` silently degrades to `local_descriptors.state == "unavailable"`!
	// - All other 13 columns fail with HTTP 500 when querying non-canonical `repository_id=org/demo-service`.
	for _, g := range servicecatalogread.Grants() {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, col := range g.Columns {
			trimmed := withoutColumn(servicecatalogread.Grants(), g.Table, g.Privilege, col)
			dropRole := db.createLoginRole(t, "sc_drop", trimmed)
			dropDSN := roleDSNWithParams(t, adminDSN, dropRole, nil)
			dropCfg, err := servicecatalogread.LoadConfig(func(k string) string {
				if k == servicecatalogread.DSNEnv {
					return dropDSN
				}
				return ""
			})
			if err != nil {
				t.Fatal(err)
			}
			dropPool, err := servicecatalogread.Open(dropCfg, servicecatalogread.OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rep, err := servicecatalogread.Probe(ctx, dropPool)
			if err != nil {
				_ = dropPool.Close()
				t.Fatalf("Probe(drop %s.%s): %v", g.Table, col, err)
			}
			if rep.Verdict != servicecatalogread.VerdictIncompatible || !slices.Contains(rep.Missing, g.Table+"."+col) {
				_ = dropPool.Close()
				t.Fatalf("Probe(drop %s.%s) = %+v, want incompatible missing %s.%s", g.Table, col, rep, g.Table, col)
			}
			bypassMux, err := buildServiceCatalogMuxForFlag(&coreserve.ScopedTokenAuth{EnforcementConfigured: true}, func(string) string { return "" }, w8bPGTestAPIKey, dropPool, nil, nil, api.ServiceCatalogComputeEnvVar)
			if err != nil {
				_ = dropPool.Close()
				t.Fatal(err)
			}
			res := issueW8bLiveReq(bypassMux, http.MethodGet, "/api/v0/service-catalog/correlations?repository_id=org/demo-service&limit=20", auth, "", "application/json")
			_ = dropPool.Close()
			if g.Table == "fact_records" && col == "source_uri" {
				if res.status != http.StatusOK {
					t.Fatalf("bypass(drop fact_records.source_uri) = %d (%s), want silent-degradation 200", res.status, res.body)
				}
				if gotState := extractLocalDescriptorsState(t, res.body); gotState != "unavailable" {
					t.Fatalf("bypass(drop fact_records.source_uri) local_descriptors.state = %q, want \"unavailable\"\nbody=%s", gotState, res.body)
				}
				continue
			}
			if res.status != http.StatusInternalServerError {
				t.Fatalf("bypass(drop %s.%s) = %d (%s), want 500 on missing privilege", g.Table, col, res.status, res.body)
			}
		}
	}
}

func extractLocalDescriptorsState(t *testing.T, body string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("decode correlation JSON: %v\nbody=%s", err, body)
	}
	if data, ok := m["data"].(map[string]any); ok {
		m = data
	}
	if summary, ok := m["evidence_summary"].(map[string]any); ok {
		if ld, ok := summary["local_descriptors"].(map[string]any); ok {
			s, _ := ld["state"].(string)
			return s
		}
	}
	if ld, ok := m["local_descriptors"].(map[string]any); ok {
		s, _ := ld["state"].(string)
		return s
	}
	t.Fatalf("local_descriptors missing in response: %s", body)
	return ""
}
