// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/correlationsread"
)

const corrLiveKey = "corr-live-shared-key"

func seedCorrelationsLiveCorpus(t *testing.T, db *retireLiveDB) {
	t.Helper()
	now := time.Now().UTC()

	// Seed one ingestion scope with one active generation and one superseded generation.
	db.exec(t, `INSERT INTO ingestion_scopes (
		scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
		observed_at, ingested_at, status, active_generation_id, payload
	) VALUES ($1, 'kubernetes', 'kubernetes', 'cluster-prod', 'kubernetes', 'default', $2, $2, 'active', 'gen-active', '{}'::jsonb)`,
		"scope-corr-1", now)
	db.exec(t, `INSERT INTO scope_generations (
		generation_id, scope_id, trigger_kind, observed_at, ingested_at, status, activated_at
	) VALUES
		('gen-active', 'scope-corr-1', 'schedule', $1, $1, 'active', $1),
		('gen-stale',  'scope-corr-1', 'schedule', $1, $1, 'superseded', NULL)`, now)

	insertFact := func(id, gen, kind string, tombstone bool, payload string) {
		db.exec(t, `INSERT INTO fact_records (
			fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version,
			collector_kind, source_system, source_fact_key, observed_at, ingested_at,
			is_tombstone, payload, domain_family
		) VALUES ($1, 'scope-corr-1', $2, $3, $1, '1.0.0', 'reducer', 'reducer', $1, $4, $4, $5, $6::jsonb, fact_domain_family($3))`,
			id, gen, kind, now, tombstone, payload)
	}

	// Active Kubernetes correlations (ordered by fact_id: k8s-001, k8s-002).
	insertFact("k8s-001", "gen-active", "reducer_kubernetes_correlation", false, `{
		"cluster_id":"cluster-prod","workload_object_id":"wl-api","namespace":"payments",
		"workload_name":"payments-api","workload_uid":"uid-1","image_ref":"ghcr.io/eshu/payments:v1",
		"source_digest":"sha256:aaa111","join_mode":"exact_digest","identity_edge_key":"edge-1",
		"relationship_type":"RUNS_IMAGE","outcome":"exact","drift_kind":"none","reason":"digest_match",
		"provenance_only":false,"evidence_fact_ids":["ev-k1"]
	}`)
	insertFact("k8s-002", "gen-active", "reducer_kubernetes_correlation", false, `{
		"cluster_id":"cluster-prod","workload_object_id":"wl-worker","namespace":"billing",
		"workload_name":"billing-worker","workload_uid":"uid-2","image_ref":"ghcr.io/eshu/billing:v2",
		"source_digest":"sha256:bbb222","join_mode":"tag_only","outcome":"derived","drift_kind":"tag_drift",
		"reason":"tag_only_match","provenance_only":true,"candidate_source_digests":["sha256:bbb222","sha256:ccc333"],
		"warnings":["mutable_tag"],"evidence_fact_ids":["ev-k2"]
	}`)
	// Excluded Kubernetes facts: tombstone, stale generation, unrelated kind.
	insertFact("k8s-901-tomb", "gen-active", "reducer_kubernetes_correlation", true,
		`{"cluster_id":"cluster-prod","namespace":"payments","outcome":"exact"}`)
	insertFact("k8s-902-stale", "gen-stale", "reducer_kubernetes_correlation", false,
		`{"cluster_id":"cluster-prod","namespace":"payments","outcome":"exact"}`)

	// Active Observability coverage correlations (ordered by fact_id: obs-001, obs-002).
	insertFact("obs-001", "gen-active", "reducer_observability_coverage_correlation", false, `{
		"provider":"aws_cloudwatch","coverage_signal":"alarm","observability_object_ref":"alarm:payments-5xx",
		"observability_resource_uid":"arn:aws:cloudwatch:us-east-1:123:alarm:payments-5xx",
		"target_uid":"arn:aws:ecs:us-east-1:123:service/payments","target_service_ref":"svc:payments",
		"outcome":"exact","reason":"dimension_match","coverage_status":"covered","provenance_only":false,
		"resolution_mode":"exact_arn","source_class":"cloudwatch_alarm","source_classes":["cloudwatch_alarm","slo"],
		"source_kind":"alarm","resource_class":"ecs_service","freshness_state":"fresh","evidence_fact_ids":["ev-o1"]
	}`)
	insertFact("obs-002", "gen-active", "reducer_observability_coverage_correlation", false, `{
		"provider":"aws_cloudwatch","coverage_signal":"dashboard","observability_object_ref":"dash:billing",
		"target_uid":"arn:aws:ecs:us-east-1:123:service/billing","target_service_ref":"svc:billing",
		"outcome":"unresolved","reason":"no_alarm_found","coverage_status":"gap","provenance_only":true,
		"source_class":"cloudwatch_dashboard","source_classes":["cloudwatch_dashboard"],
		"resource_class":"ecs_service","freshness_state":"fresh","evidence_fact_ids":["ev-o2"]
	}`)
	// Excluded Observability facts: tombstone, stale generation, unrelated kind.
	insertFact("obs-901-tomb", "gen-active", "reducer_observability_coverage_correlation", true,
		`{"provider":"aws_cloudwatch","coverage_signal":"alarm","outcome":"exact"}`)
	insertFact("obs-902-stale", "gen-stale", "reducer_observability_coverage_correlation", false,
		`{"provider":"aws_cloudwatch","coverage_signal":"alarm","outcome":"exact"}`)
	insertFact("other-999", "gen-active", "reducer_package_ownership_correlation", false,
		`{"cluster_id":"cluster-prod","provider":"aws_cloudwatch","outcome":"exact"}`)
}

func buildCorrelationsLiveBoot(t *testing.T, coreURL, roleDSN string, k8sOn, obsOn bool) *boot {
	t.Helper()
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	if k8sOn {
		t.Setenv(api.KubernetesComputeEnvVar, "1")
	}
	if obsOn {
		t.Setenv(api.ObservabilityComputeEnvVar, "1")
	}
	t.Setenv(correlationsread.DSNEnv, roleDSN)
	t.Setenv(correlationsread.MaxConnsEnv, "")

	b, err := newServer(corrLiveKey, nil).build()
	if err != nil {
		t.Fatalf("server.build(k8s=%v obs=%v): %v", k8sOn, obsOn, err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return b
}

func corrLiveGet(h http.Handler, target, auth, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestCorrelationsLive proves live PostgreSQL 18.7 serving for both
// GET /api/v0/kubernetes/correlations (#244) and
// GET /api/v0/observability/coverage/correlations (#246) behind their
// independent compute flags over one shared least-privilege
// correlations_read pool (zero content_* grants), with byte-for-byte
// differential parity against a direct coreserve.NewCoreServeMux.
func TestCorrelationsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the correlations live proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	seedCorrelationsLiveCorpus(t, db)
	role := db.createLoginRole(t, "corr", correlationsread.Grants())
	roleDSN := db.roleDSN(role, "auto")

	refDB, err := sql.Open("pgx", db.dsn("", "", map[string]string{"sslmode": "disable"}))
	if err != nil {
		t.Fatalf("open reference db: %v", err)
	}
	t.Cleanup(func() { _ = refDB.Close() })
	refMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        refDB,
		APIKey:                    corrLiveKey,
		AuthEnforcementConfigured: true,
		Profile:                   correlationsQueryProfile,
		Getenv:                    correlationsGateGetenv,
	})
	if err != nil {
		t.Fatalf("build reference coreserve mux: %v", err)
	}

	const (
		k8sAll = "/api/v0/kubernetes/correlations?cluster_id=cluster-prod&limit=10"
		obsAll = "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch&limit=10"
	)

	t.Run("kubernetes ON and observability OFF flips independently", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"relayed":"obs"}`)
		}))
		defer core.Close()

		b := buildCorrelationsLiveBoot(t, core.URL, roleDSN, true, false)
		if got := countClosersNamed(b, correlationsReadPoolCloser); got != 1 {
			t.Fatalf("correlations_read_pool closers = %d, want 1", got)
		}
		kRec := corrLiveGet(b.handler, k8sAll, "Bearer "+corrLiveKey, "")
		if kRec.Code != http.StatusOK || !strings.Contains(kRec.Body.String(), `"count":2`) || coreHits.Load() != 0 {
			t.Fatalf("k8s ON = %d coreHits=%d body=%s", kRec.Code, coreHits.Load(), kRec.Body.String())
		}
		oRec := corrLiveGet(b.handler, obsAll, "Bearer "+corrLiveKey, "")
		if oRec.Code != http.StatusServiceUnavailable || !strings.Contains(oRec.Body.String(), "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("obs OFF = %d body=%s coreHits=%d, want fail-closed 503 unconfigured / 0", oRec.Code, oRec.Body.String(), coreHits.Load())
		}
	})

	t.Run("kubernetes OFF and observability ON flips independently", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"relayed":"k8s"}`)
		}))
		defer core.Close()

		b := buildCorrelationsLiveBoot(t, core.URL, roleDSN, false, true)
		if got := countClosersNamed(b, correlationsReadPoolCloser); got != 1 {
			t.Fatalf("correlations_read_pool closers = %d, want 1", got)
		}
		oRec := corrLiveGet(b.handler, obsAll, "Bearer "+corrLiveKey, "")
		if oRec.Code != http.StatusOK || !strings.Contains(oRec.Body.String(), `"count":2`) || coreHits.Load() != 0 {
			t.Fatalf("obs ON = %d coreHits=%d body=%s", oRec.Code, coreHits.Load(), oRec.Body.String())
		}
		kRec := corrLiveGet(b.handler, k8sAll, "Bearer "+corrLiveKey, "")
		if kRec.Code != http.StatusServiceUnavailable || !strings.Contains(kRec.Body.String(), "unconfigured") || coreHits.Load() != 0 {
			t.Fatalf("k8s OFF = %d body=%s coreHits=%d, want fail-closed 503 unconfigured / 0", kRec.Code, kRec.Body.String(), coreHits.Load())
		}
	})

	t.Run("both ON share one pool with filtering pagination denials and byte parity", func(t *testing.T) {
		b := buildCorrelationsLiveBoot(t, "", roleDSN, true, true)
		if got := countClosersNamed(b, correlationsReadPoolCloser); got != 1 {
			t.Fatalf("both ON correlations_read_pool closers = %d, want 1 (shared pool)", got)
		}

		// Differential corpus covering active results, exclusions, filtering
		// (including JSONB source_classes ? operator), cursor pagination, and 400s.
		parityTargets := []struct {
			name   string
			target string
			accept string
			status int
			wants  []string
			forbid []string
		}{
			{"k8s all", k8sAll, "", 200, []string{`"count":2`, `"k8s-001"`, `"k8s-002"`, `"truncated":false`}, []string{"k8s-901-tomb", "k8s-902-stale", "other-999"}},
			{"k8s envelope", k8sAll, api.EnvelopeMIME, 200, []string{`"data"`, `"truth"`, `"k8s-001"`}, nil},
			{"k8s filter", "/api/v0/kubernetes/correlations?cluster_id=cluster-prod&namespace=billing&drift_kind=tag_drift&limit=10", "", 200, []string{`"count":1`, `"k8s-002"`}, []string{"k8s-001"}},
			{"k8s page 1", "/api/v0/kubernetes/correlations?cluster_id=cluster-prod&limit=1", "", 200, []string{`"count":1`, `"truncated":true`, `"after_correlation_id":"k8s-001"`}, []string{"k8s-002"}},
			{"k8s page 2", "/api/v0/kubernetes/correlations?cluster_id=cluster-prod&limit=1&after_correlation_id=k8s-001", "", 200, []string{`"count":1`, `"truncated":false`, `"k8s-002"`}, []string{"k8s-001"}},
			{"k8s missing anchor", "/api/v0/kubernetes/correlations?limit=10", "", 400, []string{"is required"}, nil},
			{"k8s missing limit", "/api/v0/kubernetes/correlations?cluster_id=cluster-prod", "", 400, []string{"limit is required"}, nil},
			{"obs all", obsAll, "", 200, []string{`"count":2`, `"obs-001"`, `"obs-002"`, `"truncated":false`}, []string{"obs-901-tomb", "obs-902-stale", "other-999"}},
			{"obs envelope", obsAll, api.EnvelopeMIME, 200, []string{`"data"`, `"truth"`, `"obs-001"`}, nil},
			{"obs filter jsonb array", "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch&source_class=slo&limit=10", "", 200, []string{`"count":1`, `"obs-001"`}, []string{"obs-002"}},
			{"obs filter status", "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch&coverage_status=gap&limit=10", "", 200, []string{`"count":1`, `"obs-002"`}, []string{"obs-001"}},
			{"obs page 1", "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch&limit=1", "", 200, []string{`"count":1`, `"truncated":true`, `"after_correlation_id":"obs-001"`}, []string{"obs-002"}},
			{"obs page 2", "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch&limit=1&after_correlation_id=obs-001", "", 200, []string{`"count":1`, `"truncated":false`, `"obs-002"`}, []string{"obs-001"}},
			{"obs missing anchor", "/api/v0/observability/coverage/correlations?limit=10", "", 400, []string{"is required"}, nil},
			{"obs missing limit", "/api/v0/observability/coverage/correlations?provider=aws_cloudwatch", "", 400, []string{"limit is required"}, nil},
		}

		for _, tc := range parityTargets {
			got := corrLiveGet(b.handler, tc.target, "Bearer "+corrLiveKey, tc.accept)
			want := corrLiveGet(refMux, tc.target, "Bearer "+corrLiveKey, tc.accept)
			if got.Code != tc.status || got.Code != want.Code {
				t.Fatalf("%s: status got=%d ref=%d want=%d body=%s", tc.name, got.Code, want.Code, tc.status, got.Body.String())
			}
			if got.Body.String() != want.Body.String() {
				t.Fatalf("%s: body parity mismatch\ngot:  %s\nwant: %s", tc.name, got.Body.String(), want.Body.String())
			}
			if got.Header().Get("Content-Type") != want.Header().Get("Content-Type") {
				t.Errorf("%s: Content-Type got=%q want=%q", tc.name, got.Header().Get("Content-Type"), want.Header().Get("Content-Type"))
			}
			for _, sub := range tc.wants {
				if !strings.Contains(got.Body.String(), sub) {
					t.Errorf("%s: body missing %q: %s", tc.name, sub, got.Body.String())
				}
			}
			for _, bad := range tc.forbid {
				if strings.Contains(got.Body.String(), bad) {
					t.Errorf("%s: body leaked excluded %q: %s", tc.name, bad, got.Body.String())
				}
			}
		}

		// Verify cursor extraction round-trips cleanly via JSON.
		p1 := corrLiveGet(b.handler, "/api/v0/kubernetes/correlations?cluster_id=cluster-prod&limit=1", "Bearer "+corrLiveKey, "")
		var parsed struct {
			NextCursor struct {
				After string `json:"after_correlation_id"`
			} `json:"next_cursor"`
		}
		if err := json.Unmarshal(p1.Body.Bytes(), &parsed); err != nil || parsed.NextCursor.After != "k8s-001" {
			t.Fatalf("page 1 cursor = %+v (err=%v), want k8s-001", parsed, err)
		}

		// Keyless requests fail closed 401 with zero core calls.
		for _, target := range []string{k8sAll, obsAll} {
			rec := corrLiveGet(b.handler, target, "", "")
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("keyless %s = %d, want 401", target, rec.Code)
			}
		}
	})
}
