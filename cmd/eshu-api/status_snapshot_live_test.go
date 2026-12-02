// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Shared live-probe helpers for the PR1 snapshot-core status
// leaves (#284 collectors, #290 ingester detail, #293 pipeline)
// and the PR2 projection leaves (#283 collector-readiness, #285
// freshness-causality, #294 semantic-extraction). The per-leaf
// proofs live in status_collectors_live_test.go,
// status_ingester_detail_live_test.go,
// status_pipeline_live_test.go,
// status_collector_readiness_live_test.go,
// status_freshness_causality_live_test.go, and
// status_semantic_extraction_live_test.go; each owns its DSN
// read, seed, and input table, and drives the legs below through
// the real boot (bootRetireLane) as a role holding only the
// statusread manifest. Nothing here names the live DSN env: the
// lane census (ci_live_lane_test.go) requires that name inside a
// Test function, which each leaf file provides.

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

// Scaled-measurement seed cardinality for the collectors leg
// (the widest PR1 snapshot read): a fleet-shaped state of active
// scopes, each with an active generation and one
// collector-evidence summary row, plus enabled collector
// instances and outstanding reducer work items spread over the
// scopes. The counts ride the leg's log line and the census
// record, not a production wall-time claim.
const (
	statusScaledScopes    = 2000
	statusScaledInstances = 50
	statusScaledWorkItems = 2000
	statusScaledWarmups   = 3
	statusScaledRounds    = 15
	// statusScaledRatioBound is the D6 latency-doc stop
	// threshold (docs/d6-latency.md): the local lane must not
	// exceed the forward it replaces by more than 50%.
	statusScaledRatioBound = 1.50
)

// seedStatusCollectorsScaled plants the scaled state on top of
// the collectors seed with single generate_series inserts.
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

// statusScaledMedian returns the median sample (upper middle for
// an even count).
func statusScaledMedian(samples []time.Duration) time.Duration {
	sorted := slices.Clone(samples)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}

// requireStatusCollectorsScaled is the owed scaled before/after
// measurement for the collectors flip (#284): over the scaled
// seed it times the flag-ON local lane (real boot, real
// statusread pool + library mux, zero core contact) against the
// flag-OFF forward to a core serving the owner-DB reference mux.
// Both arms run the identical snapshot read over the same
// database; alternating A/B rounds keep host drift shared. The
// leg logs median ns/op per arm and the ratio, and fails past
// the D6 1.50 stop threshold. It runs last in its proof: the
// bulk seed must not disturb the earlier matrix legs.
func requireStatusCollectorsScaled(t *testing.T, db *retireLiveDB, reader liveRole, reference http.Handler) {
	t.Helper()
	seedStatusCollectorsScaled(t, db)
	const target = "/api/v0/status/collectors"

	core := screamingCore(t)
	defer core.Close()
	local, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))

	relayCore := httptest.NewServer(reference)
	defer relayCore.Close()
	offEnv := statusLiveEnv(db.roleDSN(reader, "auto"), nil)
	offEnv[api.StatusComputeEnvVar] = ""
	relay, _ := bootRetireLane(t, relayCore.URL, offEnv)
	if relay.statusReader.db != nil {
		t.Fatal("scaled relay arm opened the reader pool with the flag off")
	}

	serve := func(h http.Handler) (time.Duration, *httptest.ResponseRecorder) {
		start := time.Now()
		rec := bootScannerIdentical(h, "key", target, "")
		return time.Since(start), rec
	}
	// Warmup doubles as the correctness anchor: both arms must
	// answer the owner-backed reference body (volatile fields
	// scrubbed) over the scaled seed before anything is timed.
	want := bootScannerIdentical(reference, "key", target, "")
	if want.Code != http.StatusOK {
		t.Fatalf("scaled reference = %d %q, want 200", want.Code, want.Body.String())
	}
	for _, arm := range []struct {
		name string
		h    http.Handler
	}{{"local", local.handler}, {"relay", relay.handler}} {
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
	}{{local.handler, &localSamples}, {relay.handler, &relaySamples}}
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
	localMedian := statusScaledMedian(localSamples)
	relayMedian := statusScaledMedian(relaySamples)
	ratio := float64(localMedian) / float64(relayMedian)
	t.Logf("scaled collectors: seed scopes=%d summary_rows=%d instances=%d work_items=%d payload_bytes=%d rounds=%d local_median_ns=%d relay_median_ns=%d ratio=%.3f bound=%.2f",
		statusScaledScopes, statusScaledScopes, statusScaledInstances, statusScaledWorkItems, want.Body.Len(), statusScaledRounds, localMedian.Nanoseconds(), relayMedian.Nanoseconds(), ratio, statusScaledRatioBound)
	if ratio > statusScaledRatioBound {
		t.Errorf("scaled collectors ratio %.3f exceeds the %.2f stop threshold (local median %d ns/op, relay median %d ns/op)", ratio, statusScaledRatioBound, localMedian.Nanoseconds(), relayMedian.Nanoseconds())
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
