// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Scaled local-vs-relay measurement legs for the status leaves:
// #284 collectors (PR1), the PR2 projection leaves (#283
// collector-readiness, #285 freshness-causality, #294
// semantic-extraction), the PR3 operations leaves (#291
// operations, #292 operator-control-plane), and the PR4
// governance leaf (#286 governance). Each leg seeds a fleet-shaped state at
// the stated cardinality, pins both arms to the owner-backed
// reference body during warmup, then times the flag-ON local
// lane (real boot over the statusread pool) against the flag-OFF
// forward to a core serving the owner-DB reference mux over the
// same database, in alternating A/B rounds. The median ratio
// must stay inside the D6 1.50 stop threshold. Shared matrix and
// privilege legs live in status_snapshot_live_test.go. Nothing
// here names the live DSN env: each leaf's Test function reads
// it, as the lane census requires.

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
)

// Scaled-measurement seed cardinality: a fleet-shaped state of
// active scopes, each with an active generation, plus the
// leaf-specific volume below. The counts ride each leg's log
// line and the census record, not a production wall-time claim.
const (
	statusScaledScopes    = 2000
	statusScaledInstances = 50
	statusScaledWorkItems = 2000
	// statusScaledFreshnessExtraGenerations are the lifecycle
	// generations (pending, superseded, failed, extra active)
	// the causality leg adds on top of the active spine.
	statusScaledFreshnessExtraGenerations = 2000
	// statusScaledSemanticJobs is the extraction-job volume the
	// semantic leg aggregates over.
	statusScaledSemanticJobs = 10000
	// statusScaledOperationsInFlight is the claimed/running/
	// retrying volume the operations leg's live-activity read
	// orders and truncates over, past the 500 limit ceiling.
	statusScaledOperationsInFlight = 2000
	// statusScaledControlPlaneDomains is the work-domain spread
	// the control-plane leg projects under DomainLimit 256,
	// far past the default top-5 backlog cap.
	statusScaledControlPlaneDomains = 100
	// statusScaledGovernanceAuditRows is the audit-event volume
	// the governance leg's summary aggregates over.
	statusScaledGovernanceAuditRows = 10000
	statusScaledWarmups             = 3
	statusScaledRounds              = 15
	// statusScaledRatioBound is the D6 latency-doc stop
	// threshold (docs/d6-latency.md): the local lane must not
	// exceed the forward it replaces by more than 50%.
	statusScaledRatioBound = 1.50
)

// seedStatusCollectorsScaled plants the scaled collectors state
// on top of the collectors seed with single generate_series
// inserts: one collector-evidence summary row per scope, enabled
// collector instances, and outstanding reducer work items spread
// over the scopes.
func seedStatusCollectorsScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, fmt.Sprintf(`INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
SELECT 'st-scale-' || g, 'repository', 'git', 'st-scale-' || g, 'git', 'p', $1, $1, 'active', '{}' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
SELECT 'st-scale-' || g || '-gen', 'st-scale-' || g, 'scheduled', $1, $1, 'active' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = scope_id || '-gen' WHERE scope_id LIKE 'st-scale-%'`)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_evidence_summary (scope_id, generation_id, collector_kind, evidence_source, source_system, collector_instance_id, observation_count, last_observed_at, last_ingested_at, materialized_at)
SELECT 'st-scale-' || g, 'st-scale-' || g || '-gen', 'git', 'source_facts', 'git', 'st-coll', (g %% 97) + 1, $1, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
SELECT 'st-scale-coll-' || g, 'git', 'scheduled', TRUE, FALSE, FALSE, '{"scan_interval":"15m"}'::jsonb, $1, NULL, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledInstances), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
SELECT 'st-scale-work-' || g, 'st-scale-' || (((g - 1) %% %d) + 1), 'st-scale-' || (((g - 1) %% %d) + 1) || '-gen', 'reducer', 'repository_index', 'pending', '{}', $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledScopes, statusScaledWorkItems), now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, collector_evidence_summary, collector_instances, fact_work_items`)
}

// statusScaledCollectorKinds are the four catalog families the
// readiness seed spreads scopes, evidence, and instances over
// (scope kinds from the promotion catalog's source scopes).
var statusScaledCollectorKinds = []struct{ kind, scopeKind string }{
	{"git", "repository"},
	{"aws", "account"},
	{"terraform_state", "state_snapshot"},
	{"oci_registry", "container_registry_repository"},
}

// seedStatusCollectorReadinessScaled plants the scaled
// readiness state: scopes with active generations and one
// collector-evidence summary row each, spread across the four
// collector kinds above, plus enabled instances across the
// kinds and outstanding reducer work items.
func seedStatusCollectorReadinessScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	kinds := len(statusScaledCollectorKinds)
	kindCase := "CASE g % " + fmt.Sprint(kinds)
	scopeKindCase := "CASE g % " + fmt.Sprint(kinds)
	for i, k := range statusScaledCollectorKinds {
		kindCase += fmt.Sprintf(" WHEN %d THEN '%s'", i, k.kind)
		scopeKindCase += fmt.Sprintf(" WHEN %d THEN '%s'", i, k.scopeKind)
	}
	kindCase += " END"
	scopeKindCase += " END"
	db.exec(t, fmt.Sprintf(`INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
SELECT 'st-rscale-' || g, %s, %s, 'st-rscale-' || g, %s, 'p', $1, $1, 'active', '{}' FROM generate_series(1, %d) AS g`, scopeKindCase, kindCase, kindCase, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
SELECT 'st-rscale-' || g || '-gen', 'st-rscale-' || g, 'scheduled', $1, $1, 'active' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = scope_id || '-gen' WHERE scope_id LIKE 'st-rscale-%'`)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_evidence_summary (scope_id, generation_id, collector_kind, evidence_source, source_system, collector_instance_id, observation_count, last_observed_at, last_ingested_at, materialized_at)
SELECT 'st-rscale-' || g, 'st-rscale-' || g || '-gen', %s, 'source_facts', %s, 'st-rscale-coll-' || (((g - 1) %% %d) + 1), (g %% 97) + 1, $1, $1, $1 FROM generate_series(1, %d) AS g`, kindCase, kindCase, statusScaledInstances, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
SELECT 'st-rscale-coll-' || g, %s, 'scheduled', TRUE, FALSE, FALSE, '{"scan_interval":"15m"}'::jsonb, $1, NULL, $1, $1 FROM generate_series(1, %d) AS g`, kindCase, statusScaledInstances), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
SELECT 'st-rscale-work-' || g, 'st-rscale-' || (((g - 1) %% %d) + 1), 'st-rscale-' || (((g - 1) %% %d) + 1) || '-gen', 'reducer', 'repository_index', 'pending', '{}', $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledScopes, statusScaledWorkItems), now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, collector_evidence_summary, collector_instances, fact_work_items`)
}

// seedStatusFreshnessScaled plants the scaled causality state:
// the collectors-shaped scope spine (one active generation per
// scope — the partial unique index admits no second), extra
// lifecycle generations (pending, superseded with
// superseded_at, failed) on the scaled scopes, and work items
// spread across four domains and four statuses including
// dead_letter.
func seedStatusFreshnessScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, fmt.Sprintf(`INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
SELECT 'st-fscale-' || g, 'repository', 'git', 'st-fscale-' || g, 'git', 'p', $1, $1, 'active', '{}' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
SELECT 'st-fscale-' || g || '-gen', 'st-fscale-' || g, 'scheduled', $1, $1, 'active' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = scope_id || '-gen' WHERE scope_id LIKE 'st-fscale-%'`)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, superseded_at)
SELECT 'st-fscale-extra-' || g, 'st-fscale-' || (((g - 1) %% %d) + 1), 'scheduled', $1, $1, CASE g %% 3 WHEN 0 THEN 'pending' WHEN 1 THEN 'superseded' ELSE 'failed' END, CASE WHEN g %% 3 = 1 THEN $1::timestamptz ELSE NULL END FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledFreshnessExtraGenerations), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
SELECT 'st-fscale-work-' || g, 'st-fscale-' || (((g - 1) %% %d) + 1), 'st-fscale-' || (((g - 1) %% %d) + 1) || '-gen', 'reducer', CASE g %% 4 WHEN 0 THEN 'repository_index' WHEN 1 THEN 'vulnerability_impact' WHEN 2 THEN 'workload_materialization' ELSE 'security_alert_reconciliation' END, CASE g %% 4 WHEN 0 THEN 'pending' WHEN 1 THEN 'succeeded' WHEN 2 THEN 'failed' ELSE 'dead_letter' END, '{}', $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledScopes, statusScaledWorkItems), now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, fact_work_items`)
}

// seedStatusSemanticScaled plants the scaled semantic state:
// extraction jobs on the base seed's scope/generation, spread
// across five statuses and both seeded source classes, three
// provider profiles, and budget metadata on alternating rows.
func seedStatusSemanticScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, fmt.Sprintf(`INSERT INTO semantic_extraction_jobs (job_id, work_item_id, fingerprint, scope_id, generation_id, source_class, source_id_hash, chunk_id_hash, source_hash, chunk_hash, source_version, prompt_version, redaction_version, extractor_version, extraction_mode, provider_kind, provider_profile_id, provider_profile_class, policy_state, policy_reason, guard_state, guard_reason, actor_class, acl_state, status, budget_metadata, created_at, updated_at)
SELECT 'st-sscale-' || g, 'st-sscale-work-' || g, 'st-sscale-fp-' || g, 'st-scope', 'st-scope-gen', CASE g %% 2 WHEN 0 THEN 'documentation' ELSE 'code_hint' END, 'h' || g, 'h' || g, 'h' || g, 'h' || g, 'v1', 'v1', 'v1', 'v1', 'provider', 'openai_compatible', 'st-profile-' || (g %% 3), 'managed', 'allowed', 'seeded', 'passed', 'seeded', 'operator', 'allowed', CASE g %% 5 WHEN 0 THEN 'pending' WHEN 1 THEN 'claimed' WHEN 2 THEN 'succeeded' WHEN 3 THEN 'dead_letter' ELSE 'skipped_budget' END, CASE g %% 2 WHEN 0 THEN '{"state":"within_budget","reason":"seeded","budget_unit":"tokens","estimated_input_tokens":120,"estimated_output_tokens":30,"estimated_cost_micros":450,"actual_input_tokens":100,"actual_output_tokens":25,"actual_cost_micros":400,"remaining_tokens":900,"remaining_cost_micros":5000}'::jsonb ELSE '{}'::jsonb END, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledSemanticJobs), now)
	db.exec(t, `ANALYZE semantic_extraction_jobs`)
}

// seedStatusOperationsScaled plants the scaled operations
// state: the collectors-shaped scope spine (active generation
// plus evidence row per scope, enabled instances), a superseded
// generation per scope ingested an hour earlier, and in-flight
// work items spread over the scopes — claimed and running on
// the active generation, retrying on the superseded one (the
// generation_state "stale" rows) — past the limit ceiling, so
// the live-activity leg's ordered LIMIT +1 read truncates.
// Each in-flight row carries its own conflict key: the
// live-lease unique index admits one in-flight reducer row per
// key.
func seedStatusOperationsScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	old := now.Add(-time.Hour)
	db.exec(t, fmt.Sprintf(`INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
SELECT 'st-oscale-' || g, 'repository', 'git', 'st-oscale-' || g, 'git', 'p', $1, $1, 'active', '{}' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
SELECT 'st-oscale-' || g || '-gen', 'st-oscale-' || g, 'scheduled', $1, $1, 'active' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, superseded_at)
SELECT 'st-oscale-' || g || '-old', 'st-oscale-' || g, 'scheduled', $1, $1, 'superseded', $1 FROM generate_series(1, %d) AS g`, statusScaledScopes), old)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = scope_id || '-gen' WHERE scope_id LIKE 'st-oscale-%'`)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_evidence_summary (scope_id, generation_id, collector_kind, evidence_source, source_system, collector_instance_id, observation_count, last_observed_at, last_ingested_at, materialized_at)
SELECT 'st-oscale-' || g, 'st-oscale-' || g || '-gen', 'git', 'source_facts', 'git', 'st-coll', (g %% 97) + 1, $1, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
SELECT 'st-oscale-coll-' || g, 'git', 'scheduled', TRUE, FALSE, FALSE, '{"scan_interval":"15m"}'::jsonb, $1, NULL, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledInstances), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, attempt_count, conflict_key, created_at, updated_at)
SELECT 'st-oscale-work-' || g, 'st-oscale-' || (((g - 1) %% %d) + 1), CASE WHEN g %% 3 = 2 THEN 'st-oscale-' || (((g - 1) %% %d) + 1) || '-old' ELSE 'st-oscale-' || (((g - 1) %% %d) + 1) || '-gen' END, 'reducer', 'repository_index', CASE g %% 3 WHEN 0 THEN 'claimed' WHEN 1 THEN 'running' ELSE 'retrying' END, '{}', 1, 'st-oscale-work-' || g, $1::timestamptz - (g * interval '1 second'), $1::timestamptz - (g * interval '1 second') FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledScopes, statusScaledScopes, statusScaledOperationsInFlight), now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, collector_evidence_summary, collector_instances, fact_work_items`)
}

// seedStatusControlPlaneScaled plants the scaled
// control-plane state: the collectors-shaped scope spine plus
// work items spread across many domains and four statuses
// including dead_letter, so dead-lettered domains sit far past
// the default top-5 backlog cap the DomainLimit 256 selection
// exists to surface.
func seedStatusControlPlaneScaled(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()
	db.exec(t, fmt.Sprintf(`INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
SELECT 'st-cpscale-' || g, 'repository', 'git', 'st-cpscale-' || g, 'git', 'p', $1, $1, 'active', '{}' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
SELECT 'st-cpscale-' || g || '-gen', 'st-cpscale-' || g, 'scheduled', $1, $1, 'active' FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = scope_id || '-gen' WHERE scope_id LIKE 'st-cpscale-%'`)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_evidence_summary (scope_id, generation_id, collector_kind, evidence_source, source_system, collector_instance_id, observation_count, last_observed_at, last_ingested_at, materialized_at)
SELECT 'st-cpscale-' || g, 'st-cpscale-' || g || '-gen', 'git', 'source_facts', 'git', 'st-coll', (g %% 97) + 1, $1, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, bootstrap, claims_enabled, configuration, last_observed_at, deactivated_at, created_at, updated_at)
SELECT 'st-cpscale-coll-' || g, 'git', 'scheduled', TRUE, FALSE, FALSE, '{"scan_interval":"15m"}'::jsonb, $1, NULL, $1, $1 FROM generate_series(1, %d) AS g`, statusScaledInstances), now)
	db.exec(t, fmt.Sprintf(`INSERT INTO fact_work_items (work_item_id, scope_id, generation_id, stage, domain, status, payload, created_at, updated_at)
SELECT 'st-cpscale-work-' || g, 'st-cpscale-' || (((g - 1) %% %d) + 1), 'st-cpscale-' || (((g - 1) %% %d) + 1) || '-gen', 'reducer', 'st_cp_' || (g %% %d), CASE g %% 4 WHEN 0 THEN 'dead_letter' WHEN 1 THEN 'pending' WHEN 2 THEN 'succeeded' ELSE 'failed' END, '{}', $1, $1 FROM generate_series(1, %d) AS g`, statusScaledScopes, statusScaledScopes, statusScaledControlPlaneDomains, statusScaledWorkItems), now)
	db.exec(t, `ANALYZE ingestion_scopes, scope_generations, collector_evidence_summary, collector_instances, fact_work_items`)
}

// statusScaledMedian returns the median sample (upper middle for
// an even count).
func statusScaledMedian(samples []time.Duration) time.Duration {
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

// statusScaledLeg names one leaf's scaled measurement: the log
// prefix, the timed target, and the pre-rendered seed counts.
type statusScaledLeg struct {
	name   string
	target string
	seed   string
}

// statusScaledFinish logs the medians and ratio in the shared
// shape and fails past the D6 stop threshold.
func statusScaledFinish(t *testing.T, leg statusScaledLeg, payloadBytes int, localSamples, relaySamples []time.Duration) {
	t.Helper()
	localMedian := statusScaledMedian(localSamples)
	relayMedian := statusScaledMedian(relaySamples)
	ratio := float64(localMedian) / float64(relayMedian)
	t.Logf("scaled %s: seed %s payload_bytes=%d rounds=%d local_median_ns=%d relay_median_ns=%d ratio=%.3f bound=%.2f",
		leg.name, leg.seed, payloadBytes, statusScaledRounds, localMedian.Nanoseconds(), relayMedian.Nanoseconds(), ratio, statusScaledRatioBound)
	if ratio > statusScaledRatioBound {
		t.Errorf("scaled %s ratio %.3f exceeds the %.2f stop threshold (local median %d ns/op, relay median %d ns/op)", leg.name, ratio, statusScaledRatioBound, localMedian.Nanoseconds(), relayMedian.Nanoseconds())
	}
}

// measureStatusScaled times one leaf's target over its scaled
// seed: the flag-ON local lane (real boot, real statusread pool
// + library mux, zero core contact) against the flag-OFF
// forward to a core serving the owner-DB reference mux. Both
// arms run the identical read over the same database;
// alternating A/B rounds keep host drift shared. It runs last
// in its proof: the bulk seed must not disturb the earlier
// matrix legs.
func measureStatusScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler, leg statusScaledLeg) {
	t.Helper()

	local, _ := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), nil))

	relayCore := httptest.NewServer(reference)
	defer relayCore.Close()
	offEnv := statusLiveEnv(db.roleDSN(reader, "auto"), nil)
	offEnv[api.StatusComputeEnvVar] = ""
	relay, _ := bootRetireLane(t, offEnv)
	if relay.statusReader.db != nil {
		t.Fatal("scaled relay arm opened the reader pool with the flag off")
	}
	offRec := bootScannerIdentical(relay.handler, "key", leg.target, "")
	if offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), "unconfigured") {
		t.Fatalf("scaled flag-off = %d %q, want fail-closed 503 unconfigured", offRec.Code, offRec.Body.String())
	}

	serve := func(h http.Handler) (time.Duration, *httptest.ResponseRecorder) {
		start := time.Now()
		rec := bootScannerIdentical(h, "key", leg.target, "")
		return time.Since(start), rec
	}
	// Warmup doubles as the correctness anchor: both arms must
	// answer the owner-backed reference body (volatile fields
	// scrubbed) over the scaled seed before anything is timed.
	want := bootScannerIdentical(reference, "key", leg.target, "")
	if want.Code != http.StatusOK {
		t.Fatalf("scaled reference = %d %q, want 200", want.Code, want.Body.String())
	}
	for _, arm := range []struct {
		name string
		h    http.Handler
	}{{"local", local.handler}, {"reference", reference}} {
		for i := 0; i < statusScaledWarmups; i++ {
			_, rec := serve(arm.h)
			if rec.Code != http.StatusOK || scrubbedStatusBody(t, rec.Body.String()) != scrubbedStatusBody(t, want.Body.String()) {
				t.Fatalf("scaled %s warmup = %d, want the reference 200 body", arm.name, rec.Code)
			}
		}
	}

	var localSamples, relaySamples []time.Duration
	arms := []struct {
		h       http.Handler
		samples *[]time.Duration
	}{{local.handler, &localSamples}, {reference, &relaySamples}}
	for round := 0; round < statusScaledRounds; round++ {
		order := []int{0, 1}
		if round%2 == 1 {
			order = []int{1, 0}
		}
		for _, i := range order {
			d, rec := serve(arms[i].h)
			if rec.Code != http.StatusOK {
				t.Fatalf("scaled round %d = %d %q, want 200", round, rec.Code, rec.Body.String())
			}
			*arms[i].samples = append(*arms[i].samples, d)
		}
	}
	statusScaledFinish(t, leg, want.Body.Len(), localSamples, relaySamples)
}

// measureStatusScaledFreshBoot is measureStatusScaled for a
// handler that caches its computed payload per mux instance
// (#283 collector-readiness caches for 30 s): timing repeated
// serves on one boot would measure cache hits, not the scaled
// read. Every warmup and timed sample on both arms therefore
// runs against a freshly booted dest (a fresh library mux with
// an empty cache), and the relay arm's core is a freshly built
// owner-DB reference mux per sample for the same reason. Only
// the request serve is timed; the boot is excluded, and each
// local boot's reader pool is warmed by an untimed sibling
// serve first so the boundary matches production's long-lived
// pool (and the collectors leg). No sample ever measures
// across a warmed readiness cache.
func measureStatusScaledFreshBoot(t *testing.T, db *retireLiveDB, reader liveRole, ownerDB *sql.DB, leg statusScaledLeg) {
	t.Helper()

	want := bootScannerIdentical(supplyReferenceMux(t, ownerDB, nil), "key", leg.target, "")
	if want.Code != http.StatusOK {
		t.Fatalf("scaled reference = %d %q, want 200", want.Code, want.Body.String())
	}
	serveLocal := func() (time.Duration, *httptest.ResponseRecorder) {
		b, _ := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		// Warm this boot's reader pool with one untimed sibling
		// serve: production runs one long-lived pool, and the
		// collectors leg's boundary is warm-pool on both arms —
		// timing the first request on a cold pool would charge
		// connection setup to the lane (measured: it alone took
		// the ratio to 1.80). The sibling route cannot populate
		// the readiness cache, so the timed serve still runs the
		// full cold-cache read.
		_ = bootScannerIdentical(b.handler, "key", "/api/v0/status/collectors", "")
		start := time.Now()
		rec := bootScannerIdentical(b.handler, "key", leg.target, "")
		return time.Since(start), rec
	}
	offEnv := statusLiveEnv(db.roleDSN(reader, "auto"), nil)
	offEnv[api.StatusComputeEnvVar] = ""
	offBoot, _ := bootRetireLane(t, offEnv)
	if offBoot.statusReader.db != nil {
		t.Fatal("scaled flag-off boot opened the reader pool with the flag off")
	}
	if offRec := bootScannerIdentical(offBoot.handler, "key", leg.target, ""); offRec.Code != http.StatusServiceUnavailable || !strings.Contains(offRec.Body.String(), "unconfigured") {
		t.Fatalf("scaled fresh-boot flag-off = %d %q, want fail-closed 503 unconfigured", offRec.Code, offRec.Body.String())
	}
	serveRelay := func() (time.Duration, *httptest.ResponseRecorder) {
		ref := supplyReferenceMux(t, ownerDB, nil)
		start := time.Now()
		rec := bootScannerIdentical(ref, "key", leg.target, "")
		return time.Since(start), rec
	}
	for _, arm := range []struct {
		name  string
		serve func() (time.Duration, *httptest.ResponseRecorder)
	}{{"local", serveLocal}, {"relay", serveRelay}} {
		for i := 0; i < statusScaledWarmups; i++ {
			_, rec := arm.serve()
			if rec.Code != http.StatusOK || scrubbedStatusBody(t, rec.Body.String()) != scrubbedStatusBody(t, want.Body.String()) {
				t.Fatalf("scaled %s warmup = %d, want the reference 200 body", arm.name, rec.Code)
			}
		}
	}

	var localSamples, relaySamples []time.Duration
	arms := []struct {
		serve   func() (time.Duration, *httptest.ResponseRecorder)
		samples *[]time.Duration
	}{{serveLocal, &localSamples}, {serveRelay, &relaySamples}}
	for round := 0; round < statusScaledRounds; round++ {
		order := []int{0, 1}
		if round%2 == 1 {
			order = []int{1, 0}
		}
		for _, i := range order {
			d, rec := arms[i].serve()
			if rec.Code != http.StatusOK {
				t.Fatalf("scaled round %d = %d %q, want 200", round, rec.Code, rec.Body.String())
			}
			*arms[i].samples = append(*arms[i].samples, d)
		}
	}
	statusScaledFinish(t, leg, want.Body.Len(), localSamples, relaySamples)
}

// requireStatusCollectorsScaled is the scaled before/after
// measurement for the collectors flip (#284), the widest PR1
// snapshot read.
func requireStatusCollectorsScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusCollectorsScaled(t, db)
	measureStatusScaled(t, db, reader, reference, statusScaledLeg{
		name:   "collectors",
		target: "/api/v0/status/collectors",
		seed:   fmt.Sprintf("scopes=%d summary_rows=%d instances=%d work_items=%d", statusScaledScopes, statusScaledScopes, statusScaledInstances, statusScaledWorkItems),
	})
}

// requireStatusCollectorReadinessScaled is the scaled
// before/after measurement for the readiness flip (#283). The
// handler's 30 s per-mux cache forces the fresh-boot variant:
// see measureStatusScaledFreshBoot.
func requireStatusCollectorReadinessScaled(t *testing.T, db *retireLiveDB, reader liveRole, ownerDB *sql.DB) {
	t.Helper()
	seedStatusCollectorReadinessScaled(t, db)
	measureStatusScaledFreshBoot(t, db, reader, ownerDB, statusScaledLeg{
		name:   "collector-readiness (fresh mux per sample; 30s handler cache)",
		target: "/api/v0/status/collector-readiness",
		seed:   fmt.Sprintf("scopes=%d summary_rows=%d kinds=%d instances=%d work_items=%d", statusScaledScopes, statusScaledScopes, len(statusScaledCollectorKinds), statusScaledInstances, statusScaledWorkItems),
	})
}

// requireStatusFreshnessScaled is the scaled before/after
// measurement for the freshness-causality flip (#285).
func requireStatusFreshnessScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusFreshnessScaled(t, db)
	measureStatusScaled(t, db, reader, reference, statusScaledLeg{
		name:   "freshness-causality",
		target: "/api/v0/status/freshness-causality",
		seed:   fmt.Sprintf("scopes=%d generations=%d work_items=%d domains=4", statusScaledScopes, statusScaledScopes+statusScaledFreshnessExtraGenerations, statusScaledWorkItems),
	})
}

// requireStatusSemanticScaled is the scaled before/after
// measurement for the semantic-extraction flip (#294).
func requireStatusSemanticScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusSemanticScaled(t, db)
	measureStatusScaled(t, db, reader, reference, statusScaledLeg{
		name:   "semantic-extraction",
		target: "/api/v0/status/semantic-extraction",
		seed:   fmt.Sprintf("jobs=%d statuses=5 source_classes=2 profiles=3", statusScaledSemanticJobs),
	})
}

// requireStatusOperationsScaled is the scaled before/after
// measurement for the operations flip (#291): the timed serve
// runs at the 500 limit ceiling over the in-flight volume, so
// the live-activity leg's ordered read truncates on every
// sample.
func requireStatusOperationsScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusOperationsScaled(t, db)
	measureStatusScaled(t, db, reader, reference, statusScaledLeg{
		name:   "operations",
		target: "/api/v0/status/operations?limit=500",
		seed:   fmt.Sprintf("scopes=%d summary_rows=%d instances=%d in_flight=%d limit=500", statusScaledScopes, statusScaledScopes, statusScaledInstances, statusScaledOperationsInFlight),
	})
}

// requireStatusControlPlaneScaled is the scaled before/after
// measurement for the operator-control-plane flip (#292).
func requireStatusControlPlaneScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusControlPlaneScaled(t, db)
	measureStatusScaled(t, db, reader, reference, statusScaledLeg{
		name:   "operator-control-plane",
		target: "/api/v0/status/operator-control-plane",
		seed:   fmt.Sprintf("scopes=%d summary_rows=%d instances=%d work_items=%d domains=%d", statusScaledScopes, statusScaledScopes, statusScaledInstances, statusScaledWorkItems, statusScaledControlPlaneDomains),
	})
}
