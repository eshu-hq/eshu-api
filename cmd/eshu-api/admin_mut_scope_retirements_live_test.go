// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAdminMutationScopeRetirementsLive is the #878 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent (corebootstrap over
// ESHU_POSTGRES_DSN inside newRetireLiveDB), a writer role holding
// only core's 17-row scope-retirements manifest and a separate audit
// role holding only GovernanceAuditAppendGrants (each plus the probe
// rows), pools in all three plan_cache_mode values, the dry-run
// preview, the confirmed mark-and-fence with same-key resume and
// different-key conflict, the status readback, the denials outside
// both manifests, every fail-closed boot, and OFF rollback. It needs
// ESHU_TEST_PG_DSN naming a superuser on a throwaway PostgreSQL 18
// cluster; the live-postgres CI job runs it and fails on a skip.
func TestAdminMutationScopeRetirementsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the scope-retirements lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	if v := rrText(t, db, `SELECT current_setting('server_version_num')::int`); v < "180000" {
		t.Fatalf("scratch server_version_num = %s, want >= 180000: the D5 guard refuses older servers", v)
	}
	db.exec(t, `ALTER DATABASE `+db.name+` SET deadlock_timeout = '10s'`)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationScopeRetirements)
	if !ok {
		t.Fatal("coreserve lists no scope_retirements manifest")
	}
	if len(manifest.Grants) != 17 {
		t.Fatalf("scope retirements manifest has %d grants, want 17", len(manifest.Grants))
	}
	t.Logf("scope retirements manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "sr_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "sr_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireSRLaneServes(t, db, writer, audit, mode, "m"+string(rune('0'+i)))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireSRLaneDeniedOutsideManifests(t, db, writer, audit)
	})

	t.Run("fails closed", func(t *testing.T) {
		requireSRLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		env := srLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[scopeRetirementsFlag] = ""
		b, _ := bootRetireLane(t, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		if a := srPost(b.handler, map[string]any{"scope_ids": []string{"x"}}); a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
			t.Fatalf("OFF POST = %d %s, want the local unconfigured 503", a.code, a.raw)
		}
		scopeRetirementsWantUnconfigured(t, scopeRetirementsServeStatus(b.handler, scopeRetirementsStatusPath))
	})
}

// requireSRLaneServes proves the sufficiency leg in one
// plan_cache_mode: the lane boots through the schema probe and the
// PostgreSQL 18 version guard, the dry-run preview returns Postgres
// counts with no graph preview and writes nothing, the confirmed POST
// marks and fences 202, the same key resumes as a duplicate, a
// different key conflicts 409, and the status GET reads the tombstone
// back (200, and 404 for an unknown id), with the audit rows the
// audit role appended.
func requireSRLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, p string) {
	t.Helper()
	b, logs := bootRetireLane(t, srLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"scope_retirements"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	s := srSeedScope(t, db, "s1-"+p)
	before := db.auditReasons(t)

	dry := srPost(b.handler, map[string]any{"scope_ids": []string{s.scope}})
	if dry.code != http.StatusOK {
		t.Fatalf("serves/%s dry-run = %d %s, want 200", mode, dry.code, dry.raw)
	}
	if dry.body["status"] != "dry_run" || dry.body["graph_preview_available"] != false {
		t.Fatalf("dry-run = %v, want status dry_run with graph_preview_available=false (the lane holds no graph handle)", dry.body)
	}
	rows := srPreviewRows(t, dry)
	if rows["scope_generations"] != float64(1) || rows["collector_generation_dead_letters"] != float64(1) {
		t.Fatalf("dry-run postgres_rows = %v, want scope_generations=1 and collector_generation_dead_letters=1", rows)
	}
	if n := srTombstones(t, db, s.scope); n != 0 {
		t.Fatalf("dry-run wrote %d tombstones, want 0", n)
	}

	enq := srPost(b.handler, srConfirmed(s.scope, s.key))
	if enq.code != http.StatusAccepted {
		t.Fatalf("serves/%s confirmed = %d %s, want 202", mode, enq.code, enq.raw)
	}
	entry := srEntry(t, enq)
	retID, _ := entry["retirement_id"].(string)
	if enq.duplicate() || entry["scope_id"] != s.scope || entry["state"] != "pending" || entry["phase"] != "fenced" || !strings.HasPrefix(retID, "sr_") {
		t.Fatalf("entry = %v duplicate=%v, want pending/fenced non-duplicate for %s", entry, enq.duplicate(), s.scope)
	}
	if n := srTombstones(t, db, s.scope); n != 1 {
		t.Fatalf("tombstones for %s = %d, want exactly 1", s.scope, n)
	}
	if n := db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1 AND active_generation_id IS NULL`, s.scope); n != 1 {
		t.Fatalf("fenced scopes = %d, want 1 with the active pointer nulled", n)
	}
	if n := db.count(t, `SELECT count(*) FROM scope_generations WHERE scope_id = $1 AND superseded_at IS NOT NULL`, s.scope); n != 1 {
		t.Fatalf("superseded generations = %d, want 1", n)
	}

	dup := srPost(b.handler, srConfirmed(s.scope, s.key))
	if dup.code != http.StatusAccepted || !dup.duplicate() {
		t.Fatalf("same-key re-POST = %d %s, want 202 duplicate=true", dup.code, dup.raw)
	}
	if got := srEntry(t, dup)["retirement_id"]; got != retID {
		t.Fatalf("resumed retirement_id = %v, want the original %s", got, retID)
	}
	if n := srTombstones(t, db, s.scope); n != 1 {
		t.Fatalf("tombstones after resume = %d, want exactly 1", n)
	}

	clash := srPost(b.handler, srConfirmed(s.scope, s.key+"-other"))
	if clash.code != http.StatusConflict {
		t.Fatalf("different-key re-POST = %d %s, want 409", clash.code, clash.raw)
	}
	if n := srTombstones(t, db, s.scope); n != 1 {
		t.Fatalf("tombstones after clash = %d, want exactly 1", n)
	}

	rec := scopeRetirementsServeStatus(b.handler, scopeRetirementsPath+"/"+retID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), retID) || !strings.Contains(rec.Body.String(), `"phase":"fenced"`) {
		t.Fatalf("GET status = %d %s, want 200 fenced containing %s", rec.Code, rec.Body.String(), retID)
	}
	if rec := scopeRetirementsServeStatus(b.handler, scopeRetirementsPath+"/sr_does_not_exist"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET unknown id = %d %s, want 404", rec.Code, rec.Body.String())
	}

	delta := replayAuditDelta(before, db.auditReasons(t))
	want := map[string]int{"scope_retire_dry_run": 1, "scope_retire_accepted": 2, "scope_retire_refused_already_open": 1}
	if !replayAuditEqual(delta, want) {
		t.Fatalf("audit delta = %v, want %v", delta, want)
	}
	if got := rrText(t, db, `SELECT count(*) FROM governance_audit_events WHERE actor_class <> 'shared_token' AND reason_code LIKE 'scope_retire_%'`); got != "0" {
		t.Fatalf("non-shared-token audit rows = %s, want 0", got)
	}
	t.Logf("serves/%s: dry-run preview, fenced %s as %s, duplicate resume, 409 clash, status readback", mode, s.scope, retID)
}

// requireSRLaneDeniedOutsideManifests proves every access outside the
// writer and audit manifests answers SQLSTATE 42501, each with a
// positive control (a granted read of the same table first) and every
// denied column first confirmed present in information_schema. The
// writer holds no DELETE anywhere: Postgres purge runs in the reducer
// runner, never in this process.
func requireSRLaneDeniedOutsideManifests(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	for _, c := range [][2]string{
		{"scope_retirements", "retirement_id"},
		{"scope_retirements", "state"},
		{"ingestion_scopes", "payload"},
		{"fact_records", "payload"},
		{"governance_audit_events", "event_id"},
		{"admin_replay_requests", "idempotency_key"},
	} {
		if got := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); got != 1 {
			t.Fatalf("information_schema lacks %s.%s: the denial would prove nothing", c[0], c[1])
		}
	}
	if got := db.sqlStateAs(t, writer, `SELECT scope_id FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading a granted column = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `SELECT retirement_id FROM scope_retirements LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted scope_retirements.retirement_id = SQLSTATE %q", got)
	}
	for _, stmt := range []string{
		`DELETE FROM scope_retirements`,
		`DELETE FROM ingestion_scopes`,
		`UPDATE scope_retirements SET state = 'complete'`,
		`SELECT payload FROM ingestion_scopes`,
		`SELECT payload FROM fact_records`,
		`DELETE FROM fact_records`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		`SELECT idempotency_key FROM admin_replay_requests`,
		`TRUNCATE scope_retirements`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT scope_id FROM ingestion_scopes`,
		`SELECT retirement_id FROM scope_retirements`,
		`DELETE FROM scope_retirements`,
		`UPDATE scope_retirements SET state = 'complete'`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireSRLaneFailsClosed proves every fail-closed provisioning
// answers the local 503 on both routes with rows unchanged, no
// tombstone, no audit row, and the missing piece in the boot log. The
// D5 guard's live leg rests on the hermetic seam: no PG17 server
// exists here, so no live 17 run is claimed.
func requireSRLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	shortSeq := db.createLoginRole(t, "sr_shortseq",
		slices.Concat(withoutGrants(grants, "container_image_identity_activation_epoch_seq"), probeRows))
	shortTomb := db.createLoginRole(t, "sr_shorttomb",
		slices.Concat(withoutGrants(grants, "scope_retirements"), probeRows))
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"sequence unit removed at provision", db.roleDSN(shortSeq, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the scope_retirements writer role: incompatible",
		},
		{
			"tombstone unit removed at provision", db.roleDSN(shortTomb, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the scope_retirements writer role: incompatible",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the scope_retirements writer role: failed (reason=connect_superuser)",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + scopeRetirementsAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + scopeRetirementsWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seed := srSeedScope(t, db, fmt.Sprintf("f%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, srLaneEnv(tc.writerDSN, tc.auditDSN))
			a := srPost(b.handler, srConfirmed(seed.scope, seed.key))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			scopeRetirementsWantUnconfigured(t, scopeRetirementsServeStatus(b.handler, scopeRetirementsStatusPath))
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1 AND active_generation_id = $2`, seed.scope, seed.gen); got != 1 {
				t.Fatalf("a fail-closed boot touched the scope: %d unfenced rows", got)
			}
			if n := srTombstones(t, db, seed.scope); n != 0 {
				t.Fatalf("a fail-closed boot opened a tombstone: %d rows", n)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, srLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}
