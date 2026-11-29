// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// ackLiveFailureMessage is the provider text seeded on every terminal
// failure; the writer role cannot read it and no answer may carry it.
const ackLiveFailureMessage = "provider text that must never be read"

// TestAdminMutationCollectorFailuresAcknowledgeLive is the #320 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent, a writer role holding only
// core's AdminMutationOperations manifest for the operation and a separate
// audit role holding only GovernanceAuditAppendGrants (each plus the probe
// rows), pools in all three plan_cache_mode values, every status the route
// answers with its audit row and durable state, the denials outside both
// manifests, every fail-closed boot, OFF rollback, and two replicas
// acknowledging one failure concurrently. It needs ESHU_TEST_PG_DSN naming
// a superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestAdminMutationCollectorFailuresAcknowledgeLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the acknowledge lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationCollectorFailuresAcknowledge)
	if !ok {
		t.Fatal("coreserve lists no collector_failures_acknowledge manifest")
	}
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "ack_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "ack_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireAckLaneServes(t, db, writer, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireAckLaneDenied(t, db, writer, audit)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireAckLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"acknowledged"}`)
		}))
		defer core.Close()
		env := ackLiveEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[ackFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		if code, body := retirePost(b.handler, ackPath, "key", ackBody); code != http.StatusOK || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", code, body, coreHits.Load())
		}
	})

	t.Run("two replicas acknowledge one failure", func(t *testing.T) {
		requireAckLaneContention(t, db, writer, audit)
	})
}

// ackLiveEnv is the ON acknowledge lane environment over the two role DSNs.
func ackLiveEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		ackFlag:                   "true",
		retireFlag:                "",
		ackWriterDSNEnv:           writerDSN,
		ackWriterMaxConnsEnv:      "",
		retireAuditDSNEnv:         auditDSN,
		retireAuditMaxConnsEnv:    "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	}
}

// ackLiveCase is one request of the serves leg and what it must answer.
type ackLiveCase struct {
	name, path, key, body string
	code                  int
	want                  string // a substring of the answer
	reason                string // the audit row appended, "" for none
}

// requireAckLaneServes boots the lane with both pools in mode and drives
// every answer of the route through the real handler chain, then checks
// the durable state, the audit rows and the per-boot counters.
func requireAckLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, p string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, ackLiveEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"collector_failures_acknowledge"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(api.AdminMutationCollectorFailuresAcknowledge)
	auditDB, _ := b.adminMutation.pools.AuditDB()
	for name, pool := range map[string]*sql.DB{"writer": writerDB, "audit": auditDB} {
		var user, gotMode, path, super string
		if err := pool.QueryRowContext(db.ctx, `SELECT current_user, current_setting('plan_cache_mode'), current_setting('search_path'), current_setting('is_superuser')`).
			Scan(&user, &gotMode, &path, &super); err != nil {
			t.Fatalf("%s pool settings: %v", name, err)
		}
		if gotMode != mode || path != "public" || super != "off" {
			t.Fatalf("%s pool as %s: plan_cache_mode=%s search_path=%s superuser=%s, want %s, public, off", name, user, gotMode, path, super, mode)
		}
	}

	a := ackSeed(t, db, p, true, 5*time.Minute)
	other := ackSeed(t, db, p+"-b", true, 5*time.Minute)
	stale := ackSeed(t, db, p+"-stale", false, 5*time.Minute)
	disabled := ackSeed(t, db, p+"-dis", true, 5*time.Minute)
	db.exec(t, `UPDATE collector_instances SET enabled = FALSE WHERE instance_id = $1`, disabled.instance)
	aged := ackSeed(t, db, p+"-old", true, 30*24*time.Hour)
	db.exec(t, `INSERT INTO admin_replay_requests (idempotency_key, request_fingerprint, status, created_at) VALUES ($1, 'replay-fingerprint', 'completed', now())`, p+"-foreign")

	const (
		reasonText = "live proof"
		noFailure  = "no unresolved terminal failure inside the window"
		notFound   = "collector instance is not registered or not active"
	)
	cases := []ackLiveCase{
		{"acknowledged", ackPath, "key", a.body(reasonText, p+"-k1"), 200, `"status":"acknowledged"`, "ack_recorded"},
		{"duplicate same key", ackPath, "key", a.body(reasonText, p+"-k1"), 200, `"status":"duplicate"`, "ack_idempotent_replay"},
		{"duplicate over the v1 alias", ackAlias, "key", a.body(reasonText, p+"-k1"), 200, `"status":"duplicate"`, "ack_idempotent_replay"},
		{"second key same target", ackPath, "key", a.body("second reason", p+"-k2"), 200, `"status":"acknowledged"`, "ack_recorded"},
		{"key reused on a second target", ackPath, "key", other.body(reasonText, p+"-k1"), 409, "already used with a different", "ack_idempotency_key_reused"},
		{"key reused on a scope with no failure", ackPath, "key", ackBodyFor(a.instance, p+"-noscope", reasonText, p+"-k1"), 422, noFailure, "ack_refused_no_terminal_failure"},
		{"key another operation used", ackPath, "key", a.body(reasonText, p+"-foreign"), 409, "already used with a different", "ack_idempotency_key_reused"},
		{"bad json", ackPath, "key", `{not json`, 400, "invalid JSON", ""},
		{"missing ids", ackPath, "key", `{"reason":"r","idempotency_key":"k"}`, 400, "are required", "ack_refused_invalid_request"},
		{"missing reason", ackPath, "key", a.body("", p+"-k3"), 400, "reason is required", "ack_refused_missing_reason"},
		{"reason of 513 characters", ackPath, "key", a.body(strings.Repeat("x", 513), p+"-k3"), 400, "at most 512 characters", "ack_refused_invalid_request"},
		{"missing key", ackPath, "key", a.body(reasonText, ""), 400, "idempotency_key is required", "ack_refused_missing_idempotency_key"},
		{"unknown instance", ackPath, "key", ackBodyFor(p+"-nope", a.scope, reasonText, p+"-k4"), 404, notFound, "ack_refused_instance_not_found"},
		{"disabled instance", ackPath, "key", disabled.body(reasonText, p+"-k10"), 404, notFound, "ack_refused_instance_not_found"},
		{"scope with no failure", ackPath, "key", ackBodyFor(a.instance, p+"-noscope", reasonText, p+"-k5"), 422, "the idempotency key was not consumed", "ack_refused_no_terminal_failure"},
		{"aged-out failure", ackPath, "key", aged.body(reasonText, p+"-k11"), 422, "the idempotency key was not consumed", "ack_refused_no_terminal_failure"},
		{"projection not current", ackPath, "key", stale.body(reasonText, p+"-k9"), 500, "collector terminal failure acknowledgement failed", "ack_failed"},
		{"wrong shared key", ackPath, "wrong", a.body(reasonText, p+"-k6"), 401, "authentication is required", ""},
		{"slash twin", ackPath + "/", "key", a.body(reasonText, p+"-k7"), 404, "404 page not found", ""},
		{"subpath", ackPath + "/x", "key", a.body(reasonText, p+"-k8"), 404, "404 page not found", ""},
	}
	before := db.auditReasons(t)
	var firstAck string
	for _, tc := range cases {
		was := db.auditReasons(t)
		code, body := retirePost(b.handler, tc.path, tc.key, tc.body)
		if code != tc.code || !strings.Contains(body, tc.want) {
			t.Fatalf("%s = %d %s, want %d containing %q", tc.name, code, body, tc.code, tc.want)
		}
		if strings.Contains(body, ackLiveFailureMessage) {
			t.Fatalf("%s answer carries the seeded failure message: %s", tc.name, body)
		}
		want := ""
		if tc.reason != "" {
			want = tc.reason + ":+1"
		}
		if got := ackDelta(was, db.auditReasons(t)); got != want {
			t.Fatalf("%s audit = %q, want %q", tc.name, got, want)
		}
		if tc.name == "acknowledged" {
			firstAck = ackObject(t, body)
		} else if tc.code == 200 && tc.reason == "ack_idempotent_replay" && ackObject(t, body) != firstAck {
			t.Fatalf("%s acknowledgement = %s, want the first answer's %s", tc.name, ackObject(t, body), firstAck)
		}
	}
	requireAckLaneServedState(t, db, b.handler, a, stale, p, ackDelta(before, db.auditReasons(t)))
}

// requireAckLaneServedState checks what the serves leg left behind: one
// acknowledgement row carrying the last writer's reason, completed ledger
// rows for the two accepted keys and none for any refused key, audit rows
// with the forwarded calls' actor and no instance, scope or reason text,
// and the per-boot counters on GET /metrics.
func requireAckLaneServedState(t *testing.T, db *retireLiveDB, h http.Handler, a, stale ackTarget, p, audited string) {
	t.Helper()
	const wantAudit = "ack_failed:+1 ack_idempotency_key_reused:+2 ack_idempotent_replay:+2 ack_recorded:+2 " +
		"ack_refused_instance_not_found:+2 ack_refused_invalid_request:+2 ack_refused_missing_idempotency_key:+1 " +
		"ack_refused_missing_reason:+1 ack_refused_no_terminal_failure:+3"
	if audited != wantAudit {
		t.Errorf("audit rows appended = %q, want %q", audited, wantAudit)
	}
	var actor, reason, item string
	if err := db.admin.QueryRow(db.ctx, `SELECT actor_class, reason, work_item_id FROM collector_terminal_failure_acknowledgements
WHERE collector_instance_id = $1 AND scope_id = $2`, a.instance, a.scope).Scan(&actor, &reason, &item); err != nil {
		t.Fatalf("read the acknowledgement row: %v", err)
	}
	if actor != "shared_token" || reason != "second reason" || item != a.item {
		t.Errorf("acknowledgement row = %s %q %s, want shared_token, the last writer's reason, %s", actor, reason, item, a.item)
	}
	if n := db.count(t, `SELECT count(*) FROM collector_terminal_failure_acknowledgements WHERE collector_instance_id LIKE $1`, p+"%"); n != 1 {
		t.Errorf("acknowledgement rows = %d, want 1 (the second key upserts the same row; refusals and the 500 write none)", n)
	}
	for _, k := range []string{p + "-k1", p + "-k2"} {
		if n := db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key = $1 AND status = 'completed'
AND replayed_count = 1 AND jsonb_array_length(work_item_ids) = 8`, k); n != 1 {
			t.Errorf("ledger row %s is not completed with replayed_count 1 and 8 outcome strings", k)
		}
	}
	refused := []string{p + "-k3", p + "-k4", p + "-k5", p + "-k6", p + "-k7", p + "-k8", p + "-k9", p + "-k10", p + "-k11"}
	if n := db.count(t, `SELECT count(*) FROM admin_replay_requests WHERE idempotency_key = ANY($1)`, refused); n != 0 {
		t.Errorf("refused keys left %d ledger rows, want 0 (the key is not consumed)", n)
	}
	if n := db.count(t, `SELECT count(*) FROM collector_terminal_failure_acknowledgements WHERE collector_instance_id = $1`, stale.instance); n != 0 {
		t.Errorf("projection-not-current instance has %d acknowledgement rows, want 0", n)
	}
	if n := db.count(t, `SELECT count(*) FROM governance_audit_events WHERE reason_code LIKE 'ack_%'
AND (actor_class <> 'shared_token' OR event_type <> 'admin_recovery_action' OR decision NOT IN ('allowed', 'denied'))`); n != 0 {
		t.Errorf("%d ack audit rows are not shared_token admin_recovery_action allowed or denied", n)
	}
	for _, secret := range []string{a.instance, a.scope, "live proof", "second reason", ackLiveFailureMessage} {
		if n := db.count(t, `SELECT count(*) FROM governance_audit_events g WHERE strpos(g::text, $1) > 0`, secret); n != 0 {
			t.Errorf("%d audit rows carry %q in clear text", n, secret)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for series, want := range map[string]int{
		`eshu_dp_collector_terminal_failure_acknowledgements_total{|outcome="acknowledged"`:                 2,
		`eshu_dp_collector_terminal_failure_acknowledgements_total{|outcome="duplicate"`:                    2,
		`eshu_dp_collector_terminal_failure_acknowledgements_total{|outcome="refused"`:                      11,
		`eshu_api_admin_mutation_lane_total{|operation="collector_failures_acknowledge",result="ok"}`:       4,
		`eshu_api_admin_mutation_lane_total{|operation="collector_failures_acknowledge",result="rejected"}`: 14,
		`eshu_api_admin_mutation_lane_total{|operation="collector_failures_acknowledge",result="failed"}`:   1,
		`eshu_api_db_pool_max_open_connections{|pool="admin_mutation_collector_failures_acknowledge"`:       2,
	} {
		name, label, _ := strings.Cut(series, "|")
		if got := ackMetric(rec.Body.String(), name, label); got != want {
			t.Errorf("%s%s = %d, want %d", name, label, got, want)
		}
	}
}

// ackMetric reads the value of the first exposition line of name carrying
// label, or -1.
func ackMetric(exposition, name, label string) int {
	for _, line := range strings.Split(exposition, "\n") {
		if !strings.HasPrefix(line, name) || !strings.Contains(line, label) {
			continue
		}
		var v float64
		if _, err := fmt.Sscan(line[strings.LastIndexByte(line, ' ')+1:], &v); err != nil {
			return -1
		}
		return int(v)
	}
	return -1
}

// ackObject returns the acknowledgement object of a 200 answer.
func ackObject(t *testing.T, body string) string {
	t.Helper()
	var out struct {
		Acknowledgement json.RawMessage `json:"acknowledgement"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || len(out.Acknowledgement) == 0 {
		t.Fatalf("acknowledge body %q: %v", body, err)
	}
	return string(out.Acknowledgement)
}
