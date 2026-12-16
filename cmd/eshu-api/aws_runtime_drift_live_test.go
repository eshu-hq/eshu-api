// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
)

const (
	awsDriftLivePath       = "/api/v0/aws/runtime-drift/findings"
	awsDriftLiveScopeEast  = "aws:123456789012:us-east-1:s3"
	awsDriftLiveScopeWest  = "aws:123456789012:us-west-2:s3"
	awsDriftLiveScopeOther = "aws:210987654321:us-east-1:s3"
	awsDriftLiveFactKind   = "reducer_aws_cloud_runtime_drift_finding"
)

// TestAWSRuntimeDriftLive is the live PostgreSQL 18 proof for
// POST /api/v0/aws/runtime-drift/findings (eshu-hq/eshu-api#369). It
// boots the real production lane (applyFindingsLanes) with
// ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE=1 alone over a disposable PG18
// database and a least-privilege role holding only findingsread.Grants
// (+ schema probe grants), proves zero Neo4j runtime contact even when
// graph env is present, verifies live SQL predicate semantics (active
// generation, tombstones, account/region/scope/arn/finding_kinds/limit/
// offset), checks byte-equal differential parity against a standalone
// coreserve mux over the same DB in plain and EnvelopeMIME formats,
// sweeps all 10 drift columns for necessity, and verifies flag-OFF core
// forwarding. Selected automatically by the CI live-postgres job.
func TestAWSRuntimeDriftLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the AWS runtime-drift proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "ad", slices.Concat(findingsread.Grants(), coreserve.AdminMutationSchemaProbeGrants()))
	seedAWSRuntimeDriftLive(t, db)

	coreOrigin, coreHits := countingCore(t)
	handler := awsRuntimeDriftLiveServer(t, coreOrigin.URL, db, role, true)

	t.Run("live SQL predicates with zero core hits", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			body     string
			contains []string
			excludes []string
		}{
			{
				name:     "account default widened kinds across regions",
				body:     `{"account_id":"123456789012","limit":10}`,
				contains: []string{"bucket-east-unmanaged", "svc-east-image-drift", "db-east-inconclusive", "vpc-west-orphan", `"total_findings_count":4`},
				excludes: []string{"bucket-east-stale", "bucket-east-tomb", "bucket-other-acct"},
			},
			{
				name:     "region narrows account scan",
				body:     `{"account_id":"123456789012","region":"us-east-1","limit":10}`,
				contains: []string{"bucket-east-unmanaged", "svc-east-image-drift", "db-east-inconclusive", `"total_findings_count":3`},
				excludes: []string{"vpc-west-orphan", "bucket-east-stale", "bucket-east-tomb", "bucket-other-acct"},
			},
			{
				name:     "exact scope_id",
				body:     `{"scope_id":"` + awsDriftLiveScopeWest + `","limit":10}`,
				contains: []string{"vpc-west-orphan", `"total_findings_count":1`},
				excludes: []string{"bucket-east-unmanaged", "bucket-other-acct"},
			},
			{
				name:     "arn filter",
				body:     `{"account_id":"123456789012","arn":"arn:aws:s3:::bucket-east-unmanaged"}`,
				contains: []string{"bucket-east-unmanaged", `"total_findings_count":1`},
				excludes: []string{"svc-east-image-drift", "vpc-west-orphan"},
			},
			{
				name:     "explicit finding_kinds",
				body:     `{"account_id":"123456789012","finding_kinds":["image_version_drift"]}`,
				contains: []string{"svc-east-image-drift", `"outcome":"exact"`, `"total_findings_count":1`},
				excludes: []string{"bucket-east-unmanaged", "db-east-inconclusive", "vpc-west-orphan"},
			},
			{
				name:     "limit and offset pagination",
				body:     `{"account_id":"123456789012","limit":1,"offset":1}`,
				contains: []string{`"findings_count":1`, `"total_findings_count":4`, `"truncated":true`, `"next_offset":2`},
			},
		} {
			rec := awsRuntimeDriftLiveServe(handler, awsDriftLivePath, tc.body, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %q, want 200", tc.name, rec.Code, rec.Body.String())
			}
			for _, w := range tc.contains {
				if !strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, want substring %q", tc.name, rec.Body.String(), w)
				}
			}
			for _, w := range tc.excludes {
				if strings.Contains(rec.Body.String(), w) {
					t.Errorf("%s = %q, must not contain %q", tc.name, rec.Body.String(), w)
				}
			}
		}
		if got := coreHits.Load(); got != 0 {
			t.Errorf("core hits after flag-ON serves = %d, want 0", got)
		}
	})

	t.Run("differential parity against pinned library", func(t *testing.T) {
		coreMux := findingsLiveCoreMux(t, db, "UTC", nil)
		cases := []struct {
			name     string
			target   string
			body     string
			wantCode int
		}{
			{"account data", awsDriftLivePath, `{"account_id":"123456789012","limit":10}`, http.StatusOK},
			{"region data", awsDriftLivePath, `{"account_id":"123456789012","region":"us-east-1","limit":2,"offset":1}`, http.StatusOK},
			{"empty account", awsDriftLivePath, `{"account_id":"999999999999","limit":10}`, http.StatusOK},
			{"empty body 400", awsDriftLivePath, `{}`, http.StatusBadRequest},
			{"bad region 400", awsDriftLivePath, `{"account_id":"123456789012","region":"US_EAST"}`, http.StatusBadRequest},
			{"slash twin 404", awsDriftLivePath + "/", `{"account_id":"123456789012"}`, http.StatusNotFound},
		}
		for _, tc := range cases {
			for _, accept := range []string{"", api.EnvelopeMIME} {
				got := awsRuntimeDriftLiveServe(handler, tc.target, tc.body, accept)
				want := awsRuntimeDriftLiveServe(coreMux, tc.target, tc.body, accept)
				if got.Code != tc.wantCode {
					t.Errorf("%s accept=%q: status %d, want %d (body %q)", tc.name, accept, got.Code, tc.wantCode, got.Body.String())
				}
				if got.Code != want.Code || got.Body.String() != want.Body.String() {
					t.Errorf("%s accept=%q mismatch:\n dest %d %s\n core %d %s", tc.name, accept, got.Code, got.Body.String(), want.Code, want.Body.String())
				}
			}
		}
	})

	t.Run("every drift column is necessary", func(t *testing.T) {
		driftCols := []struct {
			table string
			col   string
		}{
			{"fact_records", "fact_id"},
			{"fact_records", "fact_kind"},
			{"fact_records", "generation_id"},
			{"fact_records", "is_tombstone"},
			{"fact_records", "observed_at"},
			{"fact_records", "payload"},
			{"fact_records", "scope_id"},
			{"fact_records", "source_system"},
			{"ingestion_scopes", "active_generation_id"},
			{"ingestion_scopes", "scope_id"},
		}
		const body = `{"account_id":"123456789012","limit":10}`
		baseRec := awsRuntimeDriftLiveServe(handler, awsDriftLivePath, body, "")
		if baseRec.Code != http.StatusOK {
			t.Fatalf("baseline = %d %q, want 200", baseRec.Code, baseRec.Body.String())
		}
		for _, tc := range driftCols {
			db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, tc.col, tc.table, role.name))
			got := awsRuntimeDriftLiveServe(handler, awsDriftLivePath, body, "")
			db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, tc.col, tc.table, role.name))
			if got.Code != http.StatusInternalServerError || !strings.Contains(got.Body.String(), "failed") {
				t.Errorf("revoking %s.%s = %d %q, want fixed 500", tc.table, tc.col, got.Code, got.Body.String())
			}
			restored := awsRuntimeDriftLiveServe(handler, awsDriftLivePath, body, "")
			if restored.Code != http.StatusOK || restored.Body.String() != baseRec.Body.String() {
				t.Fatalf("restoring %s.%s failed: %d %q", tc.table, tc.col, restored.Code, restored.Body.String())
			}
		}
	})

	t.Run("flag off fails closed locally", func(t *testing.T) {
		before := coreHits.Load()
		offHandler := awsRuntimeDriftLiveServer(t, coreOrigin.URL, db, role, false)
		rec := awsRuntimeDriftLiveServe(offHandler, awsDriftLivePath, `{"account_id":"123456789012","limit":10}`, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "unconfigured") {
			t.Fatalf("flag OFF = %d %q, want fail-closed 503 unconfigured", rec.Code, rec.Body.String())
		}
		if got := coreHits.Load(); got != before {
			t.Errorf("core hits = %d (was %d), want 0", got, before)
		}
	})
}

func awsRuntimeDriftLiveServer(t *testing.T, coreURL string, db *retireLiveDB, role liveRole, on bool) http.Handler {
	t.Helper()
	log, logs := bootLog()
	srv := api.NewServer("key")
	b := &boot{api: srv}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	vars := graphEnv(map[string]string{
		findingsread.DSNEnv: documentationLiveRoleDSN(db, role, "UTC"),
	})
	delete(vars, api.DeltaUnionComputeEnvVar)
	if on {
		vars[api.AWSRuntimeDriftComputeEnvVar] = "1"
	}
	env := bootEnv(vars)
	graph := newGraphReadRuntime(b, env)
	if err := applyFindingsLanes(b, srv, env, "key", graph, &supplyChainChainSource{}, log); err != nil {
		t.Fatalf("applyFindingsLanes(on=%v): %v", on, err)
	}
	if graph.loadBuilt || graph.openBuilt || graph.source != nil {
		t.Fatalf("AWSRuntimeDrift boot touched graph runtime (load=%v open=%v): PG-only route must never touch graph", graph.loadBuilt, graph.openBuilt)
	}
	if on {
		for _, want := range []string{`"db_ready":true`, `"graph_ready":false`, "findings schema probe passed", api.AWSRuntimeDriftComputeEnvVar} {
			if !strings.Contains(logs.String(), want) {
				t.Fatalf("boot logs lack %s:\n%s", want, logs.String())
			}
		}
	}
	return srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
}

func awsRuntimeDriftLiveServe(handler http.Handler, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func seedAWSRuntimeDriftLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	scope := func(id, active, stale string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id)
			VALUES ($1, 'aws', 'aws', $1, 'aws', $1, $2, $2, 'active', NULL)`, id, now)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
	}
	scope(awsDriftLiveScopeEast, "gen-east-active", "gen-east-stale")
	scope(awsDriftLiveScopeWest, "gen-west-active", "")
	scope(awsDriftLiveScopeOther, "gen-other-active", "")

	fact := func(id, scopeID, gen string, obs time.Time, tomb bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'aws', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`,
			id, scopeID, gen, awsDriftLiveFactKind, obs, tomb, payload)
	}
	payload := func(arn, kind, status string) string {
		return fmt.Sprintf(`{"arn":%q,"finding_kind":%q,"management_status":%q,"candidate_kind":"s3_bucket","confidence":0.9}`, arn, kind, status)
	}
	fact("ad-1", awsDriftLiveScopeEast, "gen-east-active", now, false,
		payload("arn:aws:s3:::bucket-east-unmanaged", "unmanaged_cloud_resource", "cloud_only"))
	fact("ad-2", awsDriftLiveScopeEast, "gen-east-active", now.Add(-time.Minute), false,
		payload("arn:aws:ecs:us-east-1:123456789012:service/prod/svc-east-image-drift", "image_version_drift", "managed_by_terraform"))
	fact("ad-3", awsDriftLiveScopeEast, "gen-east-active", now.Add(-2*time.Minute), false,
		payload("arn:aws:rds:us-east-1:123456789012:db:db-east-inconclusive", "value_comparison_inconclusive", "ambiguous"))
	fact("ad-4", awsDriftLiveScopeWest, "gen-west-active", now.Add(-3*time.Minute), false,
		payload("arn:aws:ec2:us-west-2:123456789012:vpc/vpc-west-orphan", "orphaned_cloud_resource", "stale_iac_candidate"))
	fact("ad-stale", awsDriftLiveScopeEast, "gen-east-stale", now, false,
		payload("arn:aws:s3:::bucket-east-stale", "unmanaged_cloud_resource", "cloud_only"))
	fact("ad-tomb", awsDriftLiveScopeEast, "gen-east-active", now, true,
		payload("arn:aws:s3:::bucket-east-tomb", "unmanaged_cloud_resource", "cloud_only"))
	fact("ad-other", awsDriftLiveScopeOther, "gen-other-active", now, false,
		payload("arn:aws:s3:::bucket-other-acct", "unmanaged_cloud_resource", "cloud_only"))
}
