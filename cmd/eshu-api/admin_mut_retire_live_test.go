// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	retireWriterDSNEnv      = "ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN"
	retireWriterMaxConnsEnv = "ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_MAX_CONNS"
	retireAuditDSNEnv       = "ESHU_API_ADMIN_WRITE_AUDIT_DSN"
	retireAuditMaxConnsEnv  = "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS"

	reasonAccepted       = "retire_unclaimed_accepted"
	reasonUnknownRefused = "retire_unclaimed_refused_unknown_instance"
	reasonActiveRefused  = "retire_unclaimed_refused_instance_active"
)

// TestAdminMutationWorkflowRetireUnclaimedLive is the #336 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent, a writer role holding only
// core's AdminMutationOperations manifest and a separate audit role
// holding only GovernanceAuditAppendGrants (each plus the probe rows),
// pools in all three plan_cache_mode values, every status the route
// answers, the audit rows the audit role appended, the denials outside
// both manifests, every fail-closed boot, OFF rollback, and two replicas
// retiring one instance concurrently. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestAdminMutationWorkflowRetireUnclaimedLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the retire lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationWorkflowRetireUnclaimed)
	if !ok {
		t.Fatal("coreserve lists no workflow_retire_unclaimed manifest")
	}
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "retire_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "retire_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireRetireLaneServes(t, db, writer, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		if got := db.sqlStateAs(t, writer, `SELECT status, scope_id FROM workflow_work_items LIMIT 1`); got != "" {
			t.Fatalf("positive control: writer reading granted columns = SQLSTATE %q", got)
		}
		for _, stmt := range []string{
			`SELECT configuration FROM collector_instances`,
			`SELECT last_failure_message FROM workflow_work_items`,
			`SELECT * FROM workflow_work_items`,
			`UPDATE workflow_work_items SET attempt_count = 1`,
			`SELECT event_id FROM governance_audit_events`,
			`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		} {
			if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
				t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
			}
		}
		for _, stmt := range []string{
			`SELECT work_item_id FROM workflow_work_items`,
			`SELECT configuration FROM collector_instances`,
		} {
			if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
				t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
			}
		}
	})

	t.Run("fail closed", func(t *testing.T) {
		requireRetireLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"count":0,"items":[]}`)
		}))
		defer core.Close()
		env := retireLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[retireFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		if code, body := retirePost(b.handler, retirePath, "key", retireBody); code != http.StatusOK || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", code, body, coreHits.Load())
		}
	})

	t.Run("two replicas retire one instance", func(t *testing.T) {
		requireRetireLaneContention(t, db, writer, audit)
	})
}

// requireRetireLaneServes boots the lane with both pools in mode and
// drives every answer of the route through the real handler chain.
func requireRetireLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, prefix string) {
	t.Helper()
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, retireLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"workflow_retire_unclaimed"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	writerDB, _ := b.adminMutation.writer(retireOp)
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

	seed := db.seed(t, prefix, 8)
	before := db.auditReasons(t)
	h := b.handler
	post := func(path, body string) (int, string) { return retirePost(h, path, "key", body) }
	retire := func(kind, instance string) string {
		return fmt.Sprintf(`{"collector_kind":%q,"collector_instance_id":%q,"operator_note":"live proof"}`, kind, instance)
	}

	if code, body := post(retirePath, retire("git", seed.gitInstance)); code != http.StatusOK || retireCount(t, body) != 8 {
		t.Fatalf("git retire = %d %s, want 200 count 8", code, body)
	}
	if got := db.statusCount(t, seed.gitRetirable, "failed_terminal"); got != 8 {
		t.Fatalf("retired git rows = %d, want 8", got)
	}
	if got := db.statusCount(t, []string{seed.gitClaimed}, "claimed"); got != 1 {
		t.Fatal("a claimed item changed")
	}
	if code, body := post(retirePath, retire("git", seed.gitInstance)); code != http.StatusOK || retireCount(t, body) != 0 {
		t.Fatalf("git re-run = %d %s, want 200 count 0", code, body)
	}
	if code, body := post("/api/v1/admin/workflow-retire-unclaimed", retire("git", seed.gitInstance)); code != http.StatusOK || retireCount(t, body) != 0 {
		t.Fatalf("v1 alias = %d %s, want 200 count 0 from the lane", code, body)
	}
	if code, body := post(retirePath, retire("scanner_worker", seed.scanInstance)); code != http.StatusOK || retireCount(t, body) != 2 {
		t.Fatalf("scanner_worker retire = %d %s, want 200 count 2", code, body)
	}
	if got := db.count(t, `SELECT count(*) FROM scanner_image_target_attempts WHERE work_item_id = ANY($1) AND finished_at IS NOT NULL`, seed.scanRetirable); got != 2 {
		t.Fatalf("finished scanner attempts = %d, want 2 (the invoker trigger ran as the writer role)", got)
	}
	if code, body := post(retirePath, retire("git", prefix+"-nope")); code != http.StatusNotFound || !strings.Contains(body, "git/"+prefix+"-nope") {
		t.Fatalf("unknown instance = %d %s, want 404 naming kind/instance", code, body)
	}
	if code, body := post(retirePath, retire("git", seed.liveInstance)); code != http.StatusConflict || !strings.Contains(body, "git/"+seed.liveInstance) {
		t.Fatalf("configured instance = %d %s, want 409 naming kind/instance", code, body)
	}
	if got := db.statusCount(t, []string{prefix + "-live-1"}, "pending"); got != 1 {
		t.Fatal("a configured instance's item changed")
	}
	if code, body := post(retirePath, `{not json`); code != http.StatusBadRequest {
		t.Fatalf("bad JSON = %d %s, want 400", code, body)
	}
	if code, _ := retirePost(h, retirePath, "wrong", retireBody); code != http.StatusUnauthorized {
		t.Fatalf("wrong key = %d, want the host 401", code)
	}
	for _, path := range []string{retirePath + "/", retirePath + "/x"} {
		if code, _ := post(path, retire("git", seed.gitInstance)); code != http.StatusNotFound {
			t.Fatalf("%s = %d, want the library mux 404", path, code)
		}
	}

	after := db.auditReasons(t)
	want := map[string]int{reasonAccepted: 4, reasonUnknownRefused: 1, reasonActiveRefused: 1}
	for reason, n := range want {
		if after[reason]-before[reason] != n {
			t.Errorf("audit %s delta = %d, want %d (before %v after %v)", reason, after[reason]-before[reason], n, before, after)
		}
	}
	if total := sum(after) - sum(before); total != 6 {
		t.Errorf("audit rows appended = %d, want 6: 400, 401, and 404 slash twins stay silent", total)
	}
	var actors []string
	rows, err := db.admin.Query(db.ctx, `SELECT DISTINCT actor_class FROM governance_audit_events WHERE reason_code LIKE 'retire_unclaimed_%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		actors = append(actors, a)
	}
	rows.Close()
	if !slices.Equal(actors, []string{"shared_token"}) {
		t.Errorf("audit actor classes = %v, want [shared_token] (the forwarded calls' actor)", actors)
	}
}

func sum(m map[string]int) int {
	n := 0
	for v := range maps.Values(m) {
		n += v
	}
	return n
}

// retireLaneEnv is the ON lane environment over the two role DSNs.
func retireLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		retireFlag:                "true",
		retireWriterDSNEnv:        writerDSN,
		retireWriterMaxConnsEnv:   "",
		retireAuditDSNEnv:         auditDSN,
		retireAuditMaxConnsEnv:    "",
		"ESHU_API_AUTH_COMPUTE":   "",
		"ESHU_LOCAL_AUTH":         "",
		"ESHU_API_ADMIN_READ_DSN": "",
		"ESHU_API_AUTH_READ_DSN":  "",
	}
}

// bootRetireLane runs the real build() over env and a JSON log buffer. A
// boot error returns a nil boot.
func bootRetireLane(t *testing.T, coreURL string, env map[string]string) (*boot, *bytes.Buffer) {
	t.Helper()
	b, logs, err := tryBootRetireLane(t, coreURL, env)
	if err != nil {
		t.Fatalf("build() error = %v", err)
	}
	return b, logs
}

func tryBootRetireLane(t *testing.T, coreURL string, env map[string]string) (*boot, *bytes.Buffer, error) {
	t.Helper()
	for k, v := range env {
		t.Setenv(k, v)
	}
	logs := &bytes.Buffer{}
	srv := newServer(coreURL, "key", slog.New(slog.NewJSONHandler(&syncWriter{w: logs}, nil)))
	b, err := srv.build()
	if err != nil {
		return nil, logs, err
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	return b, logs, nil
}

// syncWriter serializes concurrent log writes into one buffer.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// retirePost sends one retire POST with key through h.
func retirePost(h http.Handler, path, key, body string) (int, string) {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

// retireCount reads the count of a 200 retire answer.
func retireCount(t *testing.T, body string) int {
	t.Helper()
	var out struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("retire body %q: %v", body, err)
	}
	return out.Count
}
