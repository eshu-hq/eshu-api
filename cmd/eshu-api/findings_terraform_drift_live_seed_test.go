// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	tdLivePath      = "/api/v0/terraform/config-state-drift/findings"
	tdLiveV1Path    = "/api/v1/terraform/config-state-drift/findings"
	tdLiveMainScope = "state_snapshot:s3:live-bucket:state.tfstate"
	tdLiveOthScope  = "state_snapshot:s3:live-other:state.tfstate"
	tdLiveEmptScope = "state_snapshot:s3:live-empty:state.tfstate"
	tdLiveFactKind  = "reducer_terraform_config_state_drift_finding"
)

var (
	tdLiveObservedAt = time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	tdLiveClockRE    = regexp.MustCompile(`"(as_of|observed_at)":"([^"]+)"`)
)

func tdLiveEnv(flagOn bool, dsn string) map[string]string {
	v := ""
	if flagOn {
		v = "1"
	}
	return map[string]string{
		api.DocumentationComputeEnvVar:  "",
		api.SecretsIAMComputeEnvVar:     "",
		api.IaCComputeEnvVar:            "",
		api.IaCDeadComputeEnvVar:        "",
		api.TerraformDriftComputeEnvVar: v,
		findingsread.DSNEnv:             dsn,
		graphread.EnvURI:                "",
		graphread.EnvUsername:           "",
		graphread.EnvPassword:           "",
		graphread.EnvDatabase:           "",
		"ESHU_API_STATUS_COMPUTE":       "",
		"ESHU_API_IMPACT_COMPUTE":       "",
		"ESHU_API_REPOSITORIES_COMPUTE": "",
	}
}

func tdLivePayload(id, addr, outcome, driftKind, backend string, conf float64) string {
	return fmt.Sprintf(
		`{"canonical_id":"tf:%s","candidate_id":"cand:%s","candidate_kind":"terraform_resource","outcome":%q,"address":%q,"drift_kind":%q,"backend_kind":%q,"locator_hash":"hash-%s","confidence":%g,"ambiguous_owner_candidates":[],"evidence":[{"id":"ev-%s","source_system":"terraform_state","evidence_type":"address_match","scope_id":%q,"key":"address","value":%q,"confidence":%g}]}`,
		addr, id, outcome, addr, driftKind, backend, id, conf, id, tdLiveMainScope, addr, conf,
	)
}

func seedTerraformDriftLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := tdLiveObservedAt
	scope := func(id, active, stale string) {
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id)
			VALUES ($1, 'state_snapshot', 'eshu', $1, 'terraform_state', $1, $2, $2, 'active', NULL)`, id, now)
		db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
			VALUES ($1, $2, 'test', $3, $3, 'active')`, active, id, now)
		if stale != "" {
			db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
				VALUES ($1, $2, 'test', $3, $3, 'superseded')`, stale, id, now.Add(-time.Hour))
		}
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, active, id)
	}
	scope(tdLiveMainScope, "gen-td-active", "gen-td-stale")
	scope(tdLiveOthScope, "gen-td-other", "")
	scope(tdLiveEmptScope, "gen-td-empty", "")

	fact := func(id, scopeID, gen string, tombstone bool, offset time.Duration, payload string) {
		ts := now.Add(offset)
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system,
			source_fact_key, observed_at, ingested_at, is_tombstone, payload, domain_family)
			VALUES ($1, $2, $3, $4, $1, 'reducer', $1, $5, $5, $6, $7::jsonb, fact_domain_family($4))`, id, scopeID, gen, tdLiveFactKind, ts, tombstone, payload)
	}
	fact("td-fact-1", tdLiveMainScope, "gen-td-active", false, 0, tdLivePayload("1", "aws_s3_bucket.logs", "exact", "attribute_mismatch", "s3", 0.98))
	fact("td-fact-2", tdLiveMainScope, "gen-td-active", false, -time.Minute, tdLivePayload("2", "aws_iam_role.app", "ambiguous", "missing_in_state", "s3", 0.62))
	fact("td-fact-3", tdLiveMainScope, "gen-td-active", false, -2*time.Minute, tdLivePayload("3", "aws_kms_key.orphan", "unresolved", "unmanaged_resource", "s3", 0.25))
	fact("td-fact-stale", tdLiveMainScope, "gen-td-stale", false, time.Minute, tdLivePayload("stale", "aws_s3_bucket.old", "exact", "attribute_mismatch", "s3", 0.9))
	fact("td-fact-dead", tdLiveMainScope, "gen-td-active", true, time.Minute, tdLivePayload("dead", "aws_s3_bucket.dead", "exact", "attribute_mismatch", "s3", 0.9))
	fact("td-fact-other", tdLiveOthScope, "gen-td-other", false, 0, tdLivePayload("other", "aws_vpc.main", "derived", "state_only", "gcs", 0.8))
}

func tdLiveScrubClock(body string) string {
	now := time.Now()
	return tdLiveClockRE.ReplaceAllStringFunc(body, func(field string) string {
		parts := tdLiveClockRE.FindStringSubmatch(field)
		stamp, err := time.Parse(time.RFC3339, parts[2])
		if err != nil || stamp.Sub(now).Abs() > 30*time.Second {
			return field
		}
		return `"` + parts[1] + `":"NORMALIZED"`
	})
}

func tdLivePost(handler http.Handler, path, body, accept string, hdrs map[string]string, rec *storespans.RecordingStoreSpans) documentationLiveAnswer {
	var rBody *strings.Reader
	if body != "" {
		rBody = strings.NewReader(body)
	} else {
		rBody = strings.NewReader("")
	}
	req := httptest.NewRequest(http.MethodPost, path, rBody)
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("X-Correlation-ID", "td-live-proof")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	for k, v := range hdrs {
		if v == "" {
			req.Header.Del(k)
			continue
		}
		req.Header.Set(k, v)
	}
	if rec != nil {
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), rec))
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return documentationLiveAnswer{
		code:        w.Code,
		body:        tdLiveScrubClock(w.Body.String()),
		contentType: w.Header().Get("Content-Type"),
		retryAfter:  w.Header().Get("Retry-After"),
	}
}

type tdLiveCase struct {
	name, path, body string
	wantCode         int
	contains         []string
	excludes         []string
}

func tdLiveCases() []tdLiveCase {
	return []tdLiveCase{
		{
			name: "active findings all", path: tdLivePath,
			body: fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope), wantCode: http.StatusOK,
			contains: []string{`"td-fact-1"`, `"td-fact-2"`, `"td-fact-3"`, `"total_findings_count":3`},
			excludes: []string{`"td-fact-stale"`, `"td-fact-dead"`, `"td-fact-other"`},
		},
		{
			name: "filter outcome", path: tdLivePath,
			body: fmt.Sprintf(`{"scope_id":%q,"outcome":"ambiguous"}`, tdLiveMainScope), wantCode: http.StatusOK,
			contains: []string{`"td-fact-2"`, `"total_findings_count":1`},
			excludes: []string{`"td-fact-1"`},
		},
		{
			name: "filter address and drift_kinds", path: tdLivePath,
			body: fmt.Sprintf(`{"scope_id":%q,"address":"aws_s3_bucket.logs","drift_kinds":["attribute_mismatch"]}`, tdLiveMainScope), wantCode: http.StatusOK,
			contains: []string{`"td-fact-1"`, `"total_findings_count":1`},
		},
		{
			name: "pagination limit offset", path: tdLivePath,
			body: fmt.Sprintf(`{"scope_id":%q,"limit":1,"offset":1}`, tdLiveMainScope), wantCode: http.StatusOK,
			contains: []string{`"td-fact-2"`, `"total_findings_count":3`, `"truncated":true`, `"next_offset":2`},
			excludes: []string{`"td-fact-1"`, `"td-fact-3"`},
		},
		{
			name: "empty active scope", path: tdLivePath,
			body: fmt.Sprintf(`{"scope_id":%q}`, tdLiveEmptScope), wantCode: http.StatusOK,
			contains: []string{`"total_findings_count":0`},
		},
		{name: "missing scope_id 400", path: tdLivePath, body: `{}`, wantCode: http.StatusBadRequest},
		{name: "bad json 400", path: tdLivePath, body: `{bad`, wantCode: http.StatusBadRequest},
		{name: "bad scope prefix 400", path: tdLivePath, body: `{"scope_id":"repo:wrong"}`, wantCode: http.StatusBadRequest},
		{name: "bad outcome 400", path: tdLivePath, body: fmt.Sprintf(`{"scope_id":%q,"outcome":"nope"}`, tdLiveMainScope), wantCode: http.StatusBadRequest},
		{name: "trailing slash 404", path: tdLivePath + "/", body: fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope), wantCode: http.StatusNotFound},
	}
}

func tdLiveColumns() []struct{ table, col string } {
	return []struct{ table, col string }{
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
}

func requireTDLiveColumnSweep(t *testing.T, db *retireLiveDB, role liveRole, handler http.Handler) {
	t.Helper()
	targets := []struct{ name, body string }{
		{"full", fmt.Sprintf(`{"scope_id":%q,"limit":10}`, tdLiveMainScope)},
		{"filtered", fmt.Sprintf(`{"scope_id":%q,"address":"aws_s3_bucket.logs","outcome":"exact","drift_kinds":["attribute_mismatch"]}`, tdLiveMainScope)},
	}
	base := make([]documentationLiveAnswer, len(targets))
	for i, tgt := range targets {
		base[i] = tdLivePost(handler, tdLivePath, tgt.body, "", nil, nil)
		if base[i].code != http.StatusOK {
			t.Fatalf("baseline %s = %d %s, want 200", tgt.name, base[i].code, base[i].body)
		}
	}
	swept := 0
	for _, tc := range tdLiveColumns() {
		swept++
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "public".%q FROM %q`, tc.col, tc.table, role.name))
		degraded := 0
		for i, tgt := range targets {
			got := tdLivePost(handler, tdLivePath, tgt.body, "", nil, nil)
			if got != base[i] {
				degraded++
				if got.code != http.StatusInternalServerError || (!strings.Contains(got.body, "count Terraform config-vs-state drift findings failed") && !strings.Contains(got.body, "list Terraform config-vs-state drift findings failed")) {
					t.Errorf("%s.%s revoked (%s): got %d %q, want fixed 500", tc.table, tc.col, tgt.name, got.code, got.body)
				}
			}
		}
		db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "public".%q TO %q`, tc.col, tc.table, role.name))
		if degraded == 0 {
			t.Errorf("%s.%s: served byte-identically without SELECT grant", tc.table, tc.col)
		}
		for i, tgt := range targets {
			if got := tdLivePost(handler, tdLivePath, tgt.body, "", nil, nil); got != base[i] {
				t.Fatalf("%s.%s restore (%s) = %+v, want %+v", tc.table, tc.col, tgt.name, got, base[i])
			}
		}
	}
	if swept != 10 {
		t.Fatalf("swept %d columns, want 10", swept)
	}
}

func requireTDLiveLeastPrivilege(t *testing.T, db *retireLiveDB, role liveRole) {
	t.Helper()
	var writeChecks []string
	var readChecks []string
	for _, row := range findingsread.IaCGrants() {
		if row.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		if row.Table != "fact_records" && row.Table != "ingestion_scopes" {
			continue
		}
		readChecks = append(readChecks, fmt.Sprintf(`SELECT %s FROM "public".%q LIMIT 1`, strings.Join(row.Columns, ", "), row.Table))
		writeChecks = append(writeChecks,
			`INSERT INTO "public".`+row.Table+` DEFAULT VALUES`,
			`DELETE FROM "public".`+row.Table,
			`TRUNCATE "public".`+row.Table,
		)
	}
	for _, mode := range readerPlanCacheModes {
		for _, q := range readChecks {
			if got := db.sqlStateAsMode(t, role, mode, q); got != "" {
				t.Errorf("[%s] granted %s = SQLSTATE %q, want success", mode, q, got)
			}
		}
		for _, q := range writeChecks {
			if got := db.sqlStateAsMode(t, role, mode, q); got != sqlStateDenied {
				t.Errorf("[%s] denied %s = SQLSTATE %q, want %s", mode, q, got, sqlStateDenied)
			}
		}
	}
}
