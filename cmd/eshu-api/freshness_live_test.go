// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codeownersread"
	"github.com/eshu-hq/eshu-api/internal/compareread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/freshnessread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

type freshnessLiveSeed struct {
	scopeID      string
	repository   string
	priorGenID   string
	currentGenID string
	serviceID    string
	svcPriorGen  string
	svcCurrGen   string
}

func seedFreshnessLivePG(t *testing.T, db *retireLiveDB, seed freshnessLiveSeed) {
	t.Helper()
	db.exec(t, "REVOKE ALL ON SCHEMA public FROM PUBLIC")
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id, payload
	) VALUES ($1, 'repository', 'git', $2, 'git', 'p0', $3, $3, 'active', $4, '{}'::jsonb)`,
		seed.scopeID, seed.repository, t2, seed.currentGenID)

	db.exec(t, `INSERT INTO scope_generations (
		generation_id, scope_id, trigger_kind, is_delta, observed_at, ingested_at, status, activated_at, superseded_at, freshness_hint
	) VALUES
		($1, $2, 'manual', false, $3, $3, 'superseded', $3, $4, 'superseded'),
		($5, $2, 'manual', false, $4, $4, 'active', $4, NULL, 'fresh')`,
		seed.priorGenID, seed.scopeID, t1, t2, seed.currentGenID)

	// One unchanged fact present in both generations + one added fact in current generation.
	db.exec(t, `INSERT INTO fact_records (
		fact_id, scope_id, generation_id, fact_kind, schema_version, collector_kind,
		source_confidence, source_system, source_fact_key, stable_fact_key,
		observed_at, ingested_at, is_tombstone, payload, domain_family
	) VALUES
		($1, $2, $3, 'service_catalog.entity', '1.0.0', 'git', 'declared', 'git', 'k-unchanged', 'fact-unchanged', $4, $4, false, '{"method":"GET","path":"/health"}'::jsonb, fact_domain_family('service_catalog.entity')),
		($5, $2, $6, 'service_catalog.entity', '1.0.0', 'git', 'declared', 'git', 'k-unchanged', 'fact-unchanged', $7, $7, false, '{"method":"GET","path":"/health"}'::jsonb, fact_domain_family('service_catalog.entity')),
		($8, $2, $6, 'service_catalog.entity', '1.0.0', 'git', 'declared', 'git', 'k-added', 'fact-added', $7, $7, false, '{"method":"POST","path":"/orders"}'::jsonb, fact_domain_family('service_catalog.entity'))`,
		"f1-"+seed.priorGenID, seed.scopeID, seed.priorGenID, t1,
		"f2-"+seed.currentGenID, seed.currentGenID, t2,
		"f3-"+seed.currentGenID)

	// Work items with TEXT failure_details (structured prior_failure JSON) on failed item.
	db.exec(t, `INSERT INTO fact_work_items (
		work_item_id, scope_id, generation_id, stage, domain, status,
		attempt_count, failure_class, failure_message, failure_details, created_at, updated_at, payload
	) VALUES
		($1, $2, $3, 'reducer', 'workload_materialization', 'succeeded', 1, NULL, NULL, NULL, $4, $4, '{}'::jsonb),
		($5, $2, $3, 'reducer', 'service_catalog', 'failed', 2, 'timeout', 'upstream timeout', '{"prior_failure":{"status":"failed","failure_class":"network","failure_message":"prior dial"}}', $4, $4, '{}'::jsonb)`,
		"wi-ok-"+seed.currentGenID, seed.scopeID, seed.currentGenID, t2,
		"wi-fail-"+seed.currentGenID)

	// Changed-since link ledger consistent with the seeded facts so ledger=true
	// exercises the Option A ledger-read path cleanly without fallback.
	db.exec(t, `INSERT INTO changed_since_scope_cursor (
		scope_id, state_generation_id, state_activation_seq, digest_version, updated_at
	) VALUES ($1, $2, 2, 1, $3)`, seed.scopeID, seed.currentGenID, t2)

	db.exec(t, `INSERT INTO changed_since_links (
		scope_id, generation_id, prior_generation_id, link_kind, digest_version,
		delta_rows, files_keys, content_entities_keys, facts_keys, computed_at
	) VALUES ($1, $2, $3, 'delta', 1, 1, 0, 0, 2, $4)`,
		seed.scopeID, seed.currentGenID, seed.priorGenID, t2)

	db.exec(t, `INSERT INTO changed_since_link_deltas (
		scope_id, generation_id, prior_generation_id, fact_category, classification,
		stable_fact_key, prior_fact_kind, current_fact_kind, prior_state, current_state, current_tombstoned
	) VALUES ($1, $2, $3, 'facts', 'added', 'fact-added', NULL, 'service_catalog.entity', NULL, E'\\x01', false)`,
		seed.scopeID, seed.currentGenID, seed.priorGenID)

	db.exec(t, `INSERT INTO changed_since_key_state (
		scope_id, fact_category, stable_fact_key, fact_kind, state, owner_uri
	) VALUES
		($1, 'facts', 'fact-unchanged', 'service_catalog.entity', E'\\x02', NULL),
		($1, 'facts', 'fact-added', 'service_catalog.entity', E'\\x01', NULL)`,
		seed.scopeID)

	// Service materialization lineage + snapshots (#228).
	db.exec(t, `INSERT INTO service_materialization_generations (
		generation_id, service_id, trigger_kind, observed_at, ingested_at, status, activated_at, superseded_at, payload, scope_id
	) VALUES
		($1, $2, 'manual', $3, $3, 'superseded', $3, $4, '{}'::jsonb, $5),
		($6, $2, 'manual', $4, $4, 'active', $4, NULL, '{}'::jsonb, $5)`,
		seed.svcPriorGen, seed.serviceID, t1, t2, seed.scopeID, seed.svcCurrGen)

	db.exec(t, `INSERT INTO service_evidence_snapshots (
		generation_id, service_id, evidence_family, service_evidence_key, payload_hash, is_tombstone, observed_at, payload
	) VALUES
		($1, $2, 'runtime', 'ep-unchanged', 'hash-same', false, $3, '{}'::jsonb),
		($4, $2, 'runtime', 'ep-unchanged', 'hash-same', false, $5, '{}'::jsonb),
		($4, $2, 'runtime', 'ep-added', 'hash-new', false, $5, '{}'::jsonb)`,
		seed.svcPriorGen, seed.serviceID, t1, seed.svcCurrGen, t2)
}

func freshnessLiveBootEnv(on bool, dsn, ledgerEnabled string) map[string]string {
	flagVal := ""
	if on {
		flagVal = "true"
	}
	return map[string]string{
		api.FreshnessComputeEnvVar:     flagVal,
		freshnessread.DSNEnv:           dsn,
		freshnessread.MaxConnsEnv:      "",
		freshnessLedgerReadEnvVar:      ledgerEnabled,
		api.ServicesComputeEnvVar:      "",
		servicesread.DSNEnv:            "",
		api.CompareComputeEnvVar:       "",
		compareread.DSNEnv:             "",
		api.CodeownersComputeEnvVar:    "",
		codeownersread.DSNEnv:          "",
		api.DocumentationComputeEnvVar: "",
		api.SecretsIAMComputeEnvVar:    "",
		api.IaCComputeEnvVar:           "",
		api.IaCDeadComputeEnvVar:       "",
		findingsread.DSNEnv:            "",
		api.ImpactComputeEnvVar:        "",
		impactread.DSNEnv:              "",
		api.StatusComputeEnvVar:        "",
		statusread.DSNEnv:              "",
		api.DeltaUnionComputeEnvVar:    "",
		api.SupplyChainComputeEnvVar:   "",
		supplyread.DSNEnv:              "",
	}
}

// TestFreshnessLive proves end-to-end Wave 2B freshness execution against
// live PostgreSQL 18: least-privilege role (ONLY freshnessread.Grants()),
// zero core HTTP calls when flag ON, zero Neo4j dependencies, byte-identical
// parity against standalone coreserve across #226 (both ledger OFF and
// ledger ON), #227, and #228, fail-closed 503 on missing grant, and flag OFF
// forward control.
func TestFreshnessLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the live freshness proof needs a live PostgreSQL database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestFreshnessLive wall: %s", time.Since(start).Round(time.Millisecond))
	})

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "frsh", freshnessread.Grants())
	suffix := liveHex(t, 4)
	seed := freshnessLiveSeed{
		scopeID:      "scope-fresh-live-" + suffix,
		repository:   "org/fresh-live-" + suffix,
		priorGenID:   "gen-fresh-1-" + suffix,
		currentGenID: "gen-fresh-2-" + suffix,
		serviceID:    "svc-fresh-live-" + suffix,
		svcPriorGen:  "sg-live-1-" + suffix,
		svcCurrGen:   "sg-live-2-" + suffix,
	}
	seedFreshnessLivePG(t, db, seed)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSub    string
	}{
		{
			name:       "changed-since 200 plain",
			target:     "/api/v0/freshness/changed-since?scope_id=" + seed.scopeID + "&since_generation_id=" + seed.priorGenID,
			wantStatus: http.StatusOK,
			wantSub:    `"stable_fact_key":"fact-added"`,
		},
		{
			name:       "changed-since 200 envelope",
			target:     "/api/v0/freshness/changed-since?scope_id=" + seed.scopeID + "&since_generation_id=" + seed.priorGenID,
			accept:     api.EnvelopeMIME,
			wantStatus: http.StatusOK,
			wantSub:    `"stable_fact_key":"fact-unchanged"`,
		},
		{
			name:       "changed-since 404 missing scope",
			target:     "/api/v0/freshness/changed-since?scope_id=nonexistent-" + suffix + "&since_generation_id=" + seed.priorGenID,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "changed-since trailing slash 404",
			target:     "/api/v0/freshness/changed-since/?scope_id=" + seed.scopeID + "&since_generation_id=" + seed.priorGenID,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "generations 200 plain",
			target:     "/api/v0/freshness/generations?scope_id=" + seed.scopeID + "&limit=10",
			wantStatus: http.StatusOK,
			wantSub:    seed.currentGenID,
		},
		{
			name:       "generations 200 envelope",
			target:     "/api/v0/freshness/generations?scope_id=" + seed.scopeID + "&limit=10",
			accept:     api.EnvelopeMIME,
			wantStatus: http.StatusOK,
			wantSub:    `"prior_failure":{"status":"failed","failure_class":"network","failure_message":"prior dial"}`,
		},
		{
			name:       "generations 404 missing",
			target:     "/api/v0/freshness/generations?scope_id=nonexistent-" + suffix,
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "services changed-since 200 plain",
			target:     "/api/v0/freshness/services/changed-since?service_id=" + seed.serviceID + "&since_generation_id=" + seed.svcPriorGen,
			wantStatus: http.StatusOK,
			wantSub:    `"ep-added"`,
		},
		{
			name:       "services changed-since 200 envelope",
			target:     "/api/v0/freshness/services/changed-since?service_id=" + seed.serviceID + "&since_generation_id=" + seed.svcPriorGen,
			accept:     api.EnvelopeMIME,
			wantStatus: http.StatusOK,
			wantSub:    `"service_id":"` + seed.serviceID + `"`,
		},
		{
			name:       "services changed-since 404 missing",
			target:     "/api/v0/freshness/services/changed-since?service_id=nonexistent-" + suffix + "&since_generation_id=" + seed.svcPriorGen,
			wantStatus: http.StatusNotFound,
		},
	}

	seamSkip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	var ledgerOffBody string

	for _, ledgerEnabled := range []string{"", "true"} {
		t.Run("flag=on/ledger="+ledgerEnabled, func(t *testing.T) {
			ref := supplyReferenceMux(t, ownerDB, map[string]string{freshnessLedgerReadEnvVar: ledgerEnabled})

			b, logs := bootRetireLane(t, freshnessLiveBootEnv(true, db.roleDSN(role, "auto"), ledgerEnabled))
			if !strings.Contains(logs.String(), `"db_ready":true`) {
				t.Fatalf("logs missing db_ready=true: %s", logs.String())
			}

			for _, tc := range cases {
				got := bootScannerIdentical(b.handler, "key", tc.target, tc.accept)
				want := bootScannerIdentical(ref, "key", tc.target, tc.accept)
				if got.Code != tc.wantStatus {
					t.Fatalf("%s: status = %d %q, want %d", tc.name, got.Code, got.Body.String(), tc.wantStatus)
				}
				if tc.wantSub != "" && !strings.Contains(got.Body.String(), tc.wantSub) {
					t.Errorf("%s: body lacks %s: %s", tc.name, tc.wantSub, got.Body.String())
				}
				assertBootScannerParity(t, tc.name, got, want, seamSkip)

				if tc.name == "changed-since 200 plain" {
					if ledgerEnabled == "" {
						ledgerOffBody = got.Body.String()
					} else if got.Body.String() != ledgerOffBody {
						t.Fatalf("ledger ON vs OFF mismatch:\nON:  %s\nOFF: %s", got.Body.String(), ledgerOffBody)
					}
				}
			}

			// Verify /api/v1 alias works end-to-end against real PG pool with zero core hits.
			v1Rec := bootScannerIdentical(b.handler, "key",
				"/api/v1/freshness/changed-since?scope_id="+seed.scopeID+"&since_generation_id="+seed.priorGenID, "")
			if v1Rec.Code != http.StatusOK || v1Rec.Body.String() != ledgerOffBody {
				t.Fatalf("v1 alias mismatch = %d %s", v1Rec.Code, v1Rec.Body.String())
			}

			// Verify Option A ledger read executes the ledger query path ONLY when ledgerEnabled == "true"
			// by counting synchronous "freshness read" PostgreSQL store spans (3 legacy vs 9 ledger).
			var spanRec storespans.RecordingStoreSpans
			spanReq, err := http.NewRequest(http.MethodGet,
				"/api/v0/freshness/changed-since?scope_id="+seed.scopeID+"&since_generation_id="+seed.priorGenID, nil)
			if err != nil {
				t.Fatal(err)
			}
			spanReq.Header.Set("Authorization", "Bearer key")
			spanReq = spanReq.WithContext(storespans.WithStoreSpanRecorder(spanReq.Context(), &spanRec))
			spanRecWriter := httptest.NewRecorder()
			b.handler.ServeHTTP(spanRecWriter, spanReq)
			if spanRecWriter.Code != http.StatusOK || spanRecWriter.Body.String() != ledgerOffBody {
				t.Fatalf("span probe = %d %s", spanRecWriter.Code, spanRecWriter.Body.String())
			}
			pgReads := len(spanRec.Snapshot())
			if ledgerEnabled == "true" && pgReads != 9 {
				t.Fatalf("ledger=%q: freshness read spans = %d, want 9 (2 resolve + 7 ledger)", ledgerEnabled, pgReads)
			}
			if ledgerEnabled == "" && pgReads != 3 {
				t.Fatalf("ledger=%q: freshness read spans = %d, want 3 (2 resolve + 1 legacy)", ledgerEnabled, pgReads)
			}
		})
	}

	t.Run("flag=off fails closed locally without opening reader pool", func(t *testing.T) {
		core, hits := countingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, freshnessLiveBootEnv(false, db.roleDSN(role, "auto"), ""))
		if b.freshnessReader != nil && b.freshnessReader.db != nil {
			t.Fatal("flag OFF opened freshness reader pool")
		}
		for _, target := range []string{
			"/api/v0/freshness/changed-since",
			"/api/v0/freshness/generations",
			"/api/v0/freshness/services/changed-since",
		} {
			rec := bootScannerIdentical(b.handler, "key", target, "")
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
				t.Fatalf("flag OFF %s = %d %q, want fail-closed 503 unconfigured", target, rec.Code, rec.Body.String())
			}
		}
		if hits.Load() != 0 {
			t.Fatalf("flag OFF core hits = %d, want 0", hits.Load())
		}
	})

	t.Run("missing privilege fails probe and answers local 503", func(t *testing.T) {
		db.exec(t, `REVOKE SELECT ("delta_rows") ON TABLE "public"."changed_since_links" FROM "`+role.name+`"`)
		b, logs := bootRetireLane(t, freshnessLiveBootEnv(true, db.roleDSN(role, "auto"), "true"))
		if !strings.Contains(logs.String(), `"db_ready":false`) {
			t.Fatalf("expected db_ready=false log, got %s", logs.String())
		}
		for _, target := range []string{
			"/api/v0/freshness/changed-since?bad=1",
			"/api/v0/freshness/generations?status=bogus",
			"/api/v0/freshness/services/changed-since",
		} {
			rec := bootScannerIdentical(b.handler, "key", target, "")
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("degraded %s = %d %q, want 503", target, rec.Code, rec.Body.String())
			}
		}
	})
}
