// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// requireRRLaneDeniedOutsideManifests proves the L4 leg: every access
// outside the writer and audit manifests answers SQLSTATE 42501, each
// with a positive control (a granted read of the same table first) and
// every denied column first confirmed present in information_schema.
func requireRRLaneDeniedOutsideManifests(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	columnPresent := func(table, column string) {
		t.Helper()
		if got := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, table, column); got != 1 {
			t.Fatalf("information_schema lacks %s.%s: the denial would prove nothing", table, column)
		}
	}
	for _, c := range [][2]string{
		{"fact_work_items", "payload"},
		{"fact_work_items", "work_item_id"},
		{"ingestion_scopes", "status"},
		{"repository_retirements", "readmitted_at"},
		{"governance_audit_events", "event_id"},
		{"governance_audit_events", "reason_code"},
		{"scope_generations", "trigger_kind"},
		{"admin_replay_requests", "idempotency_key"},
		{"fact_records", "fact_id"},
	} {
		columnPresent(c[0], c[1])
	}
	if got := db.sqlStateAs(t, writer, `SELECT scope_id FROM ingestion_scopes LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading a granted column = SQLSTATE %q", got)
	}
	if got := db.sqlStateAs(t, writer, `SELECT scope_id FROM fact_records LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted fact_records.scope_id = SQLSTATE %q", got)
	}
	for _, stmt := range []string{
		`DELETE FROM repository_retirements`,
		`UPDATE repository_retirements SET readmitted_at = NOW()`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		`SELECT idempotency_key FROM admin_replay_requests`,
		`SELECT payload FROM fact_work_items`,
		`SELECT status FROM ingestion_scopes`,
		`UPDATE scope_generations SET trigger_kind = 'x'`,
		`DELETE FROM fact_records`,
		`SELECT setval('container_image_identity_activation_epoch_seq', 1, false)`,
		`TRUNCATE content_files`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	if got := db.sqlStateAs(t, audit, `SELECT scope_id FROM ingestion_scopes LIMIT 1`); got == "" {
		t.Fatal("negative control: audit reading ingestion_scopes must be denied")
	}
	for _, stmt := range []string{
		`SELECT work_item_id FROM fact_work_items`,
		`SELECT idempotency_key FROM admin_replay_requests`,
		`UPDATE fact_work_items SET status = 'pending'`,
		`SELECT reason_code FROM governance_audit_events`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

// requireRRLaneFailsClosed proves the L5 leg: every fail-closed
// provisioning answers the local 503 with rows unchanged, no ledger
// row, no audit row, and the missing piece in the boot log. The D5
// guard's live leg rests on the hermetic seam: no PG17 server exists
// here, so no live 17 run is claimed.
func requireRRLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	shortSeq := db.createLoginRole(t, "rr_shortseq",
		slices.Concat(withoutGrants(grants, "container_image_identity_activation_epoch_seq"), probeRows))
	shortPurge := db.createLoginRole(t, "rr_shortpurge",
		slices.Concat(withoutGrants(grants, "content_files"), probeRows))
	noProbe := db.createLoginRole(t, "rr_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"sequence unit removed at provision", db.roleDSN(shortSeq, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the repository_retirements writer role: incompatible",
		},
		{
			"one purge delete unit removed", db.roleDSN(shortPurge, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the repository_retirements writer role: incompatible",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the repository_retirements writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + repositoryRetirementsAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + repositoryRetirementsWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := rrSeedRepo(t, db, fmt.Sprintf("f%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, rrLaneEnv(tc.writerDSN, tc.auditDSN))
			a := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := db.count(t, `SELECT count(*) FROM ingestion_scopes WHERE scope_id = $1`, seed.scope); got != 1 {
				t.Fatalf("a fail-closed boot touched the scope: %d rows", got)
			}
			if n := rrTombstones(t, db, seed.repo); n != 0 {
				t.Fatalf("a fail-closed boot opened a tombstone: %d rows", n)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, core.URL, rrLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// withoutGrants returns grants minus every row naming table, whatever
// its privilege or kind: dropping a whole table unit, which is how the
// L5 provision cases remove one manifest unit.
func withoutGrants(grants []coreserve.AdminMutationGrant, table string) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, 0, len(grants))
	for _, g := range grants {
		if g.Table == table {
			continue
		}
		out = append(out, g)
	}
	return out
}

// requireRRLaneRevokedAfterBoot proves the L6 leg: revoking one purge
// DELETE after a passing boot probe answers core's fixed 500 with
// SQLSTATE 42501 only in the logs (never the role, password, SQL, or
// grants in the body), the durable state is exactly the committed
// steps (mark and fence survive while the failed purge tx rolls back),
// a retry answers the same 500, and re-grant plus same-key re-POST
// converges to the full end state.
func requireRRLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	writer := db.createLoginRole(t, "rr_rev", slices.Concat(grants, probeRows))
	core := screamingCore(t)
	defer core.Close()
	b, logs := bootRetireLane(t, core.URL, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	seed := rrSeedRepo(t, db, "rv1")
	db.exec(t, fmt.Sprintf(`REVOKE DELETE ON content_files FROM %s`, writer.name))
	a := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key))
	if a.code != http.StatusInternalServerError || !strings.Contains(a.raw, "retirement request failed") {
		t.Fatalf("after revoke = %d %s, want core's fixed 500", a.code, a.raw)
	}
	for _, leaked := range []string{writer.name, writer.password, "content_files", "DELETE", "42501"} {
		if strings.Contains(a.raw, leaked) {
			t.Fatalf("500 body leaks %q: %s", leaked, a.raw)
		}
	}
	state, _, _ := rrTombstone(t, db, seed.repo)
	if state == "complete" {
		t.Fatal("revoked tombstone completed: the failed purge tx must roll back")
	}
	if n := db.count(t, `SELECT count(*) FROM content_files WHERE repo_id = $1`, seed.repo); n != 1 {
		t.Fatalf("content row = %d, want 1: the failed purge tx rolled back", n)
	}
	if retry := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key)); retry.code != http.StatusInternalServerError {
		t.Fatalf("retry = %d %s, want the same 500", retry.code, retry.raw)
	}
	db.exec(t, fmt.Sprintf(`GRANT DELETE ON content_files TO %s`, writer.name))
	resumed := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume = %d %s, want 202", resumed.code, resumed.raw)
	}
	if entry := rrEntry(t, resumed); entry["outcome"] != "completed" {
		t.Fatalf("resumed entry = %v, want completed", entry)
	}
	if n := db.count(t, `SELECT count(*) FROM content_files WHERE repo_id = $1`, seed.repo); n != 0 {
		t.Fatalf("content row survived the resume: %d rows", n)
	}
	if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="repository_retirements"`, `result="failed"`); got < 1 {
		t.Fatalf("lane failed counter = %v, want >= 1", got)
	}
	if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
		t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
	}
}
