// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/storespans"
	"github.com/eshu-hq/eshu-api/internal/workitemread"
)

func TestWorkItemEvidenceLive(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if dsn == "" {
		t.Skip("ESHU_TEST_PG_DSN unset")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	db := newRetireLiveDB(t, dsn)
	db.bootstrap(t)
	db.exec(t, "REVOKE ALL ON SCHEMA public FROM PUBLIC")
	seedW8bNarrowPGCorpus(t, db)

	adminDSN := db.dsn("", "", nil)
	refHandler := buildReferenceCoreMux(t, adminDSN)
	coreSpy, coreHits := openCoreSpyServer(t, refHandler)

	// 1. Real boot path with least-privilege role built strictly from workitemread.Grants().
	role := db.createLoginRole(t, "wi_live_full", workitemread.Grants())
	roleDSN := roleDSNWithParams(t, adminDSN, role, nil)
	_, _, handler, tel := newBootedW8bHarness(t, coreSpy.URL, map[string]string{
		api.WorkItemEvidenceComputeEnvVar: "1",
		workitemread.DSNEnv:               roleDSN,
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

	// 2. Differential parity across queries, pagination, errors, trailing slash, and both Accept shapes.
	auth := "Bearer " + w8bPGTestAPIKey
	targets := []string{
		"/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=2",
		"/api/v0/work-items/evidence?work_item_key=TEST-102",
		"/api/v0/work-items/evidence?scope_id=jira:proj:MISSING",
		"/api/v0/work-items/evidence",
		"/api/v0/work-items/evidence/",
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

	// Verify pagination cursor page 2 matches reference mux too.
	page1 := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=2", auth, "", "application/json")
	var p1Body map[string]any
	if err := json.Unmarshal([]byte(page1.body), &p1Body); err != nil {
		t.Fatalf("decode page1: %v", err)
	}
	nextCursor, _ := p1Body["next_cursor"].(string)
	if nextCursor == "" {
		if pgMap, ok := p1Body["pagination"].(map[string]any); ok {
			nextCursor, _ = pgMap["next_cursor"].(string)
		}
	}
	if nextCursor != "" {
		p2Target := "/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=2&cursor=" + nextCursor
		before := coreHits.Load()
		gotP2 := issueW8bLiveReq(handler, http.MethodGet, p2Target, auth, "", "application/json")
		wantP2 := issueW8bLiveReq(refHandler, http.MethodGet, p2Target, auth, "", "application/json")
		if coreHits.Load() != before {
			t.Fatalf("page2 hit core")
		}
		assertDifferentialMatch(t, "page2", gotP2, wantP2)
	}

	// Subtree /extra stopped locally before library or core.
	before := coreHits.Load()
	extraRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/work-items/evidence/extra", auth, "", "application/json")
	if extraRes.status != http.StatusNotFound || coreHits.Load() != before {
		t.Fatalf("/extra = %d coreHits %d->%d, want 404/0", extraRes.status, before, coreHits.Load())
	}

	// Telemetry pool gauges + store spans check.
	var metricsOut strings.Builder
	tel.writeMetrics(&metricsOut)
	if !strings.Contains(metricsOut.String(), workitemread.PoolName) {
		t.Fatalf("telemetry missing pool metrics %q", workitemread.PoolName)
	}
	var spanRec storespans.RecordingStoreSpans
	spanReq, _ := http.NewRequestWithContext(storespans.WithStoreSpanRecorder(ctx, &spanRec), http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=20", nil)
	spanReq.Header.Set("Authorization", auth)
	recW := issueW8bRequestRecorder(handler, spanReq)
	if recW.status != http.StatusOK {
		t.Fatalf("span check = %d", recW.status)
	}
	if !slices.ContainsFunc(spanRec.Snapshot(), func(sp storespans.StoreSpan) bool {
		return sp.System == storespans.StoreSystemPostgreSQL && sp.Operation == storespans.StoreOpRead && sp.Name == "work item read"
	}) {
		t.Fatalf("missing postgresql/read 'work item read' span in %+v", spanRec.Snapshot())
	}

	// 3. Flag OFF forwards to core, unset DSN returns local 503, foreign creds relay, keyless 401.
	offBoot, _, offHandler, _ := newBootedW8bHarness(t, coreSpy.URL, map[string]string{workitemread.DSNEnv: roleDSN})
	if offBoot.workItemReader.db != nil {
		t.Fatal("flag OFF opened workItemReader pool unexpectedly")
	}
	beforeOff := coreHits.Load()
	offRes := issueW8bLiveReq(offHandler, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=20", auth, "", "application/json")
	if offRes.status != http.StatusOK || coreHits.Load() != beforeOff+1 {
		t.Fatalf("flag OFF = %d (%s) core %d->%d, want forward 200", offRes.status, offRes.body, beforeOff, coreHits.Load())
	}

	_, _, noDSNHandler, _ := newBootedW8bHarness(t, coreSpy.URL, map[string]string{api.WorkItemEvidenceComputeEnvVar: "1"})
	beforeNoDSN := coreHits.Load()
	noDSNRes := issueW8bLiveReq(noDSNHandler, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST", auth, "", "application/json")
	if noDSNRes.status != http.StatusServiceUnavailable || noDSNRes.retryAfter != "" || coreHits.Load() != beforeNoDSN {
		t.Fatalf("unset DSN = %d retry=%q core %d->%d, want permanent 503/0", noDSNRes.status, noDSNRes.retryAfter, beforeNoDSN, coreHits.Load())
	}

	beforeRel := coreHits.Load()
	relRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST", "Bearer eshu_foreign_scoped_token", "", "application/json")
	if coreHits.Load() != beforeRel+1 {
		t.Fatalf("foreign creds relay did not forward: status=%d core %d->%d", relRes.status, beforeRel, coreHits.Load())
	}
	beforeAnon := coreHits.Load()
	anonRes := issueW8bLiveReq(handler, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST", "", "tracking=junk", "application/json")
	if anonRes.status != http.StatusUnauthorized || coreHits.Load() != beforeAnon {
		t.Fatalf("keyless/junk = %d core %d->%d, want 401/0", anonRes.status, beforeAnon, coreHits.Load())
	}

	// 4. Superuser & read-only session refusal through workitemread.Open.
	supCfg, err := workitemread.LoadConfig(func(k string) string {
		if k == workitemread.DSNEnv {
			return adminDSN
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	supDB, err := workitemread.Open(supCfg, workitemread.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = supDB.Close() }()
	assertSuperuserOpenAndPingFails(t, ctx, supDB, "workitemread superuser")

	roRole := db.createLoginRole(t, "wi_live_ro", workitemread.Grants())
	db.exec(t, "ALTER ROLE "+pgx.Identifier{roRole.name}.Sanitize()+" SET default_transaction_read_only = on")
	roCfg, err := workitemread.LoadConfig(func(k string) string {
		if k == workitemread.DSNEnv {
			return roleDSNWithParams(t, adminDSN, roRole, nil)
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	roDB, err := workitemread.Open(roCfg, workitemread.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = roDB.Close() }()
	assertSuperuserOpenAndPingFails(t, ctx, roDB, "workitemread read-only role")

	// 5. Full per-column necessity sweep: each dropped column fails Probe AND causes 42501 / 500 when queried.
	for _, g := range workitemread.Grants() {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		for _, col := range g.Columns {
			trimmed := withoutColumn(workitemread.Grants(), g.Table, g.Privilege, col)
			dropRole := db.createLoginRole(t, "wi_drop", trimmed)
			dropDSN := roleDSNWithParams(t, adminDSN, dropRole, nil)
			dropCfg, err := workitemread.LoadConfig(func(k string) string {
				if k == workitemread.DSNEnv {
					return dropDSN
				}
				return ""
			})
			if err != nil {
				t.Fatal(err)
			}
			dropPool, err := workitemread.Open(dropCfg, workitemread.OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rep, err := workitemread.Probe(ctx, dropPool)
			if err != nil {
				_ = dropPool.Close()
				t.Fatalf("Probe(drop %s.%s): %v", g.Table, col, err)
			}
			if rep.Verdict != workitemread.VerdictIncompatible || !slices.Contains(rep.Missing, g.Table+"."+col) {
				_ = dropPool.Close()
				t.Fatalf("Probe(drop %s.%s) = %+v, want incompatible missing %s.%s", g.Table, col, rep, g.Table, col)
			}
			// Bypass probe with direct coreserve mux -> query fails 500 (42501 underneath).
			bypassMux, err := buildWorkItemMuxForFlag(&coreserve.ScopedTokenAuth{EnforcementConfigured: true}, func(string) string { return "" }, w8bPGTestAPIKey, dropPool, nil, nil, api.WorkItemEvidenceComputeEnvVar)
			if err != nil {
				_ = dropPool.Close()
				t.Fatal(err)
			}
			res := issueW8bLiveReq(bypassMux, http.MethodGet, "/api/v0/work-items/evidence?scope_id=jira:proj:TEST&limit=20", auth, "", "application/json")
			_ = dropPool.Close()
			if res.status != http.StatusInternalServerError {
				t.Fatalf("bypass(drop %s.%s) = %d (%s), want 500 on missing privilege", g.Table, col, res.status, res.body)
			}
		}
	}
}

func issueW8bRequestRecorder(h http.Handler, req *http.Request) w8bLiveResponse {
	rec := issueHTTPRequestRecorder(h, req)
	return w8bLiveResponse{status: rec.Code, contentType: rec.Header().Get("Content-Type"), retryAfter: rec.Header().Get("Retry-After"), body: rec.Body.String()}
}
