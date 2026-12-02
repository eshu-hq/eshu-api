// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Shared live-probe helpers for the PR1 snapshot-core status
// leaves (#284 collectors, #290 ingester detail, #293 pipeline),
// the PR2 projection leaves (#283 collector-readiness, #285
// freshness-causality, #294 semantic-extraction), the PR3
// operations leaves (#291, #292), and the PR4 governance leaf
// (#286, W8a lane). The per-leaf
// proofs live in status_collectors_live_test.go,
// status_ingester_detail_live_test.go,
// status_pipeline_live_test.go,
// status_collector_readiness_live_test.go,
// status_freshness_causality_live_test.go,
// status_semantic_extraction_live_test.go,
// status_operations_live_test.go,
// status_operator_control_plane_live_test.go, and
// status_governance_live_test.go; each owns its DSN
// read, seed, and input table, and drives the legs below through
// the real boot (bootRetireLane) as a role holding only the
// statusread manifest. Nothing here names the live DSN env: the
// lane census (ci_live_lane_test.go) requires that name inside a
// Test function, which each leaf file provides. The scaled
// local-vs-relay measurement legs live in
// status_scaled_live_test.go.

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// statusSnapshotLiveInput is one matrix leg of a snapshot-core
// live proof.
type statusSnapshotLiveInput struct {
	name   string
	target string
	accept string
	want   int
}

// seedStatusCollectorsLive plants the ingesters seed plus one
// collector-evidence summary row on the active scope/generation,
// so the collectors payload (and the pipeline collector_runtimes)
// carries a non-vacuous observation count from the summary table
// the fact-evidence read aggregates.
func seedStatusCollectorsLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusIngestersLive(t, db)
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO collector_evidence_summary (scope_id, generation_id, collector_kind, evidence_source, source_system, collector_instance_id, observation_count, last_observed_at, last_ingested_at, materialized_at)
VALUES ('st-scope', 'st-scope-gen', 'git', 'source_facts', 'git', 'st-coll', 3, $1, $1, $1)`, now)
}

// seedStatusPipelineLive plants the collectors seed plus one
// Terraform-state snapshot scope with a warning fact, so the
// pipeline payload's terraform_state section carries the seeded
// warning from the live Terraform statements (the serial
// statement runs over the same scope payload columns).
func seedStatusPipelineLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusCollectorsLive(t, db)
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ('st-tfscope', 'state_snapshot', 'terraform_state', 'st-tfscope', 'terraform_state', 'p', $1, $1, 'active', '{"locator_hash":"st-locator","backend_kind":"s3"}')`, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('terraform_state:st-tfscope:locator:lineage-1:serial:7', 'st-tfscope', 'scheduled', $1, $1, 'active')`, now)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, observed_at, ingested_at, payload)
VALUES ('st-tf-warn-1', 'st-tfscope', 'terraform_state:st-tfscope:locator:lineage-1:serial:7', 'terraform_state_warning', 'st-tf-warn-1', 'terraform_state', 'st-tf-warn-1', $1, $1, '{"warning_kind":"state_serial_gap","reason":"seeded","severity":"warning","actionability":"operator","source":"seed","source_handle":"seed-handle"}')`, now)
}

// seedStatusFreshnessLive plants the ingesters seed plus
// lifecycle generations the active one does not cover (pending,
// superseded with its superseded_at, failed) and one dead-letter
// work item in a second domain, so the causality payload's
// generation counts, recent transitions, and pending-projection
// dead-letter count are non-vacuous over live rows.
func seedStatusFreshnessLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusIngestersLive(t, db)
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('st-scope-gen-pending', 'st-scope', 'scheduled', $1, $1, 'pending')`, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, superseded_at)
VALUES ('st-scope-gen-old', 'st-scope', 'scheduled', $1, $1, 'superseded', $1)`, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('st-scope-gen-failed', 'st-scope', 'scheduled', $1, $1, 'failed')`, now)
	db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
VALUES ('st-work-dl', 'st-scope', 'st-scope-gen', 'projector', 'vulnerability_impact', 'dead_letter', '{}', $1, $1)`, now)
	db.exec(t, `ANALYZE fact_work_items`)
}

// seedStatusSemanticLive plants the ingesters seed (the scope
// and generation the jobs' foreign keys need) plus two semantic
// extraction jobs with distinct status, source class, and
// provider profile, the first carrying budget metadata, so the
// semantic payload's queue counts, provider-profile counts, and
// budget section are non-vacuous over live rows.
func seedStatusSemanticLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusIngestersLive(t, db)
	now := time.Now().UTC()
	db.exec(t, `INSERT INTO semantic_extraction_jobs (job_id, work_item_id, fingerprint, scope_id, generation_id, source_class, source_id_hash, chunk_id_hash, source_hash, chunk_hash, source_version, prompt_version, redaction_version, extractor_version, extraction_mode, provider_kind, provider_profile_id, provider_profile_class, policy_state, policy_reason, guard_state, guard_reason, actor_class, acl_state, status, budget_metadata, created_at, updated_at)
VALUES ('st-sem-1', 'st-sem-work-1', 'st-fp-1', 'st-scope', 'st-scope-gen', 'documentation', 'h1', 'h2', 'h3', 'h4', 'v1', 'v1', 'v1', 'v1', 'provider', 'openai_compatible', 'st-profile', 'managed', 'allowed', 'seeded', 'passed', 'seeded', 'operator', 'allowed', 'pending', '{"state":"within_budget","reason":"seeded","budget_unit":"tokens","estimated_input_tokens":120,"estimated_output_tokens":30,"estimated_cost_micros":450,"actual_input_tokens":100,"actual_output_tokens":25,"actual_cost_micros":400,"remaining_tokens":900,"remaining_cost_micros":5000}'::jsonb, $1, $1)`, now)
	db.exec(t, `INSERT INTO semantic_extraction_jobs (job_id, work_item_id, fingerprint, scope_id, generation_id, source_class, source_id_hash, chunk_id_hash, source_hash, chunk_hash, source_version, prompt_version, redaction_version, extractor_version, extraction_mode, provider_kind, provider_profile_id, provider_profile_class, policy_state, policy_reason, guard_state, guard_reason, actor_class, acl_state, status, failure_class, budget_metadata, created_at, updated_at)
VALUES ('st-sem-2', 'st-sem-work-2', 'st-fp-2', 'st-scope', 'st-scope-gen', 'code_hint', 'h5', 'h6', 'h7', 'h8', 'v1', 'v1', 'v1', 'v1', 'provider', 'openai_compatible', 'st-profile', 'managed', 'allowed', 'seeded', 'passed', 'seeded', 'operator', 'allowed', 'succeeded', '', '{}'::jsonb, $1, $1)`, now)
}

// seedStatusOperationsLive plants the collectors seed (the
// operator selection's evidence row) plus one superseded
// generation ingested an hour before the active one and five
// in-flight work items on the repository scope — claimed,
// running, one retrying on the superseded generation (the
// generation_state "stale" row), and two more so a limit of 2
// truncates — making the live-activity leg non-vacuous.
func seedStatusOperationsLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusCollectorsLive(t, db)
	now := time.Now().UTC()
	old := now.Add(-time.Hour)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, superseded_at)
VALUES ('st-scope-gen-old', 'st-scope', 'scheduled', $1, $1, 'superseded', $1)`, old)
	for i, row := range []struct{ id, gen, status string }{
		{"st-live-claimed", "st-scope-gen", "claimed"},
		{"st-live-running", "st-scope-gen", "running"},
		{"st-live-stale", "st-scope-gen-old", "retrying"},
		{"st-live-extra1", "st-scope-gen", "claimed"},
		{"st-live-extra2", "st-scope-gen", "running"},
	} {
		at := now.Add(-time.Duration(i) * time.Minute)
		// Distinct conflict keys: the live-lease unique index
		// allows one in-flight reducer row per conflict key.
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, attempt_count, conflict_key, created_at, updated_at)
VALUES ($1, 'st-scope', $2, 'reducer', 'repository_index', $3, '{}', 1, $1, $4, $4)`, row.id, row.gen, row.status, at)
	}
	db.exec(t, `ANALYZE fact_work_items`)
}

// seedStatusControlPlaneLive plants the collectors seed plus
// one dead-letter work item in each of six domains, so the
// control plane's DomainLimit 256 projection surfaces a sixth
// dead-lettered domain the default top-5 backlog cap would
// drop.
func seedStatusControlPlaneLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusCollectorsLive(t, db)
	now := time.Now().UTC()
	for _, d := range []string{"st_dl_a", "st_dl_b", "st_dl_c", "st_dl_d", "st_dl_e", "st_dl_f"} {
		db.exec(t, `INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
VALUES ($1, 'st-scope', 'st-scope-gen', 'reducer', $2, 'dead_letter', '{}', $3, $3)`, "st-dl-"+d, d, now)
	}
	db.exec(t, `ANALYZE fact_work_items`)
}

// seedStatusGovernanceLive plants the collectors seed (the
// operator selection's evidence row) plus four governance
// audit events — one allowed, two denied, one unavailable,
// across two event types, two actor classes, and two reason
// codes — so the governance payload's audit counts are
// non-vacuous and the DB summary visibly overrides the env
// seed counts.
func seedStatusGovernanceLive(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedStatusCollectorsLive(t, db)
	now := time.Now().UTC()
	for _, row := range []struct{ id, typ, actor, decision, reason string }{
		{"st-gov-1", "route_admission", "operator", "allowed", "policy_allowed"},
		{"st-gov-2", "route_admission", "operator", "denied", "scope_denied"},
		{"st-gov-3", "data_export", "service", "denied", "scope_denied"},
		{"st-gov-4", "data_export", "service", "unavailable", "policy_missing"},
	} {
		db.exec(t, `INSERT INTO governance_audit_events (event_id, event_type, actor_class, scope_class, decision, reason_code, occurred_at, persisted_at)
VALUES ($1, $2, $3, 'global', $4, $5, $6, $6)`, row.id, row.typ, row.actor, row.decision, row.reason, now)
	}
}

// requireStatusSnapshotMatrix boots the dest lane over the
// manifest-only reader role and pins every input byte-identical
// (after the volatile scrub) to the owner-backed reference mux,
// with zero core contact (screamingCore).
func requireStatusSnapshotMatrix(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, inputs []statusSnapshotLiveInput, gates map[string]string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"msg":"status compute lane wired","flag":"ESHU_API_STATUS_COMPUTE","store_ready":true`) {
		t.Fatalf("lane not wired store-ready; logs:\n%s", logs.String())
	}
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range inputs {
		want := bootScannerIdentical(reference, "key", in.target, in.accept)
		if want.Code != in.want {
			t.Errorf("%s: reference status = %d %q, want %d (seed or matrix drift)", in.name, want.Code, want.Body.String(), in.want)
			continue
		}
		got := bootScannerIdentical(b.handler, "key", in.target, in.accept)
		assertStatusParity(t, in.name, got, want, skip)
	}
}

// requireStatusLeastPrivilege runs one leaf's SQLState sweep as
// the reader role: granted statements succeed, denied statements
// answer 42501.
func requireStatusLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole, granted, denied []string) {
	t.Helper()
	for _, q := range granted {
		if got := db.sqlStateAs(t, r, q); got != "" {
			t.Fatalf("granted read %.60q = %s, want success", q, got)
		}
	}
	for _, q := range denied {
		if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
			t.Errorf("%s as reader = %q, want %s", q, got, sqlStateDenied)
		}
	}
}

// requireStatusSnapshotColumnDrops boots once per dropped census
// column as a role missing exactly that column: the boot probe
// must refuse store-ready, every store-backed target must answer
// the dest local 503 (never the library 500), and the static
// ingesters list must keep its degraded 200.
func requireStatusSnapshotColumnDrops(t *testing.T, db *retireLiveDB, manifest, probeRows []coreserve.AdminMutationGrant, drops []struct{ table, column string }, targets []string) {
	t.Helper()
	for _, drop := range drops {
		short := withoutColumn(manifest, drop.table, coreserve.AdminMutationPrivilegeSelect, drop.column)
		weak := db.createLoginRole(t, "ssw", slices.Concat(short, probeRows))
		core := screamingCore(t)
		b, logs := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(weak, "auto"), nil))
		if strings.Contains(logs.String(), `"msg":"status compute lane wired","flag":"ESHU_API_STATUS_COMPUTE","store_ready":true`) {
			t.Errorf("drop %s.%s: lane wired store-ready; logs:\n%s", drop.table, drop.column, logs.String())
		}
		for _, target := range targets {
			rec := bootScannerIdentical(b.handler, "key", target, "")
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "status compute is not configured") {
				t.Errorf("drop %s.%s: %s = %d %q, want the dest local 503 (probe must refuse store-ready)", drop.table, drop.column, target, rec.Code, rec.Body.String())
			}
		}
		rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "queue_outstanding") {
			t.Errorf("drop %s.%s: list = %d %q, want the static 200", drop.table, drop.column, rec.Code, rec.Body.String())
		}
		core.Close()
	}
}

// requireStatusSnapshotRevokedAfterBoot boots store-ready, then
// revokes one granted column: the strict store-backed target now
// surfaces the library 500 through dest (the boot probe gates
// only at boot; a runtime revoke is the library's own failure
// shape, exactly as core answers it), never a dest 503 and never
// a relay. The grant is restored on return.
func requireStatusSnapshotRevokedAfterBoot(t *testing.T, db *retireLiveDB, reader liveRole, table, column, target string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not store-ready; logs:\n%s", logs.String())
	}
	db.exec(t, fmt.Sprintf(`REVOKE SELECT (%s) ON TABLE "public"."%s" FROM "%s"`, column, table, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (%s) ON TABLE "public"."%s" TO "%s"`, column, table, reader.name))
	rec := bootScannerIdentical(b.handler, "key", target, "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "read failed") {
		t.Errorf("revoked %s.%s: %s = %d %q, want the library 500 through dest", table, column, target, rec.Code, rec.Body.String())
	}
}

// requireStatusSnapshotDeadDSN boots with an unreachable reader
// DSN: every store-backed target answers the dest local 503,
// never 500, and the static list keeps its 200.
func requireStatusSnapshotDeadDSN(t *testing.T, targets []string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, _ := bootRetireLane(t, core.URL, statusLiveEnv("postgres://status_role:pw@127.0.0.1:1/eshu?sslmode=disable", nil))
	for _, target := range targets {
		rec := bootScannerIdentical(b.handler, "key", target, "")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "status compute is not configured") {
			t.Errorf("dead store %s = %d %q, want the dest local 503", target, rec.Code, rec.Body.String())
		}
	}
	rec := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "queue_outstanding") {
		t.Errorf("list dead store = %d %q, want the static 200", rec.Code, rec.Body.String())
	}
}

// requireStatusSnapshotOffRollback boots with the flag off: the
// reader pool never opens and every target relays to core byte
// for byte.
func requireStatusSnapshotOffRollback(t *testing.T, db *retireLiveDB, reader liveRole, targets []string) {
	t.Helper()
	var coreHits atomic.Int64
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		coreHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	defer core.Close()
	env := statusLiveEnv(db.roleDSN(reader, "auto"), nil)
	env[api.StatusComputeEnvVar] = ""
	b, _ := bootRetireLane(t, core.URL, env)
	if b.statusReader.db != nil || slices.Contains(closerNames(b), statusReadPoolCloser) {
		t.Fatal("flag off opened the reader pool")
	}
	for i, target := range targets {
		got := bootScannerIdentical(b.handler, "key", target, "")
		if got.Code != http.StatusOK || got.Body.String() != `{"relayed":true}` || coreHits.Load() != int64(i+1) {
			t.Errorf("OFF %s = %d %s hits %d", target, got.Code, got.Body.String(), coreHits.Load())
		}
	}
}
