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
		{"content_files", "repo_id"},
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
		`DELETE FROM ingestion_scopes`,
		`DELETE FROM content_files`,
		`DELETE FROM repository_retirements`,
		`UPDATE repository_retirements SET readmitted_at = NOW()`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		`SELECT payload FROM fact_work_items`,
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
	shortFenceDelete := db.createLoginRole(t, "rr_shortfencedel",
		slices.Concat(withoutGrants(grants, "repository_reindex_requests"), probeRows))
	noProbe := db.createLoginRole(t, "rr_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"sequence unit removed at provision", db.roleDSN(shortSeq, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the admin_write role: incompatible",
		},
		{
			"fence reindex delete unit removed", db.roleDSN(shortFenceDelete, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the admin_write role: incompatible",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the admin_write role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit_write role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "schema probe for the admin_write role: incompatible (missing: governance_audit_events.actor_class INSERT"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + repositoryRetirementsWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seed := rrSeedRepo(t, db, fmt.Sprintf("f%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, rrLaneEnv(tc.writerDSN, tc.auditDSN))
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
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, rrLaneEnv(same, same)); err == nil ||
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

// requireRRLaneRevokedAfterBoot proves the L6 leg: revoking the single
// fence DELETE (repository_reindex_requests) after a passing boot probe
// answers core's fixed 500 with SQLSTATE 42501 only in the logs (never
// the role, password, SQL, or grants in the body), the durable state is
// exactly the committed step (mark survives while the failed fence tx
// rolls back), a retry answers the same 500, and re-grant plus same-key
// re-POST converges to the fenced retiring handoff state.
func requireRRLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	writer := db.createLoginRole(t, "rr_rev", slices.Concat(grants, probeRows))
	b, logs := bootRetireLane(t, rrLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
	seed := rrSeedRepo(t, db, "rv1")
	db.exec(t, fmt.Sprintf(`REVOKE DELETE ON repository_reindex_requests FROM %s`, writer.name))
	a := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key))
	if a.code != http.StatusInternalServerError || !strings.Contains(a.raw, "retirement request failed") {
		t.Fatalf("after revoke = %d %s, want core's fixed 500", a.code, a.raw)
	}
	for _, leaked := range []string{writer.name, writer.password, "repository_reindex_requests", "DELETE", "42501"} {
		if strings.Contains(a.raw, leaked) {
			t.Fatalf("500 body leaks %q: %s", leaked, a.raw)
		}
	}
	state, phase, fenced, _ := rrTombstone(t, db, seed.repo)
	if state != "pending" || phase != "fenced" || fenced {
		t.Fatalf("revoked tombstone = %q/%q fenced=%v, want pending/fenced unfenced after fence tx rollback", state, phase, fenced)
	}
	if n := db.count(t, `SELECT count(*) FROM repository_reindex_requests WHERE scope_id = $1`, seed.scope); n != 1 {
		t.Fatalf("reindex request row = %d, want 1: the failed fence tx rolled back", n)
	}
	if n := db.count(t, `SELECT count(*) FROM scope_generations WHERE scope_id = $1 AND status = 'superseded'`, seed.scope); n != 0 {
		t.Fatalf("superseded generations = %d, want 0: the failed fence tx rolled back", n)
	}
	if retry := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key)); retry.code != http.StatusInternalServerError {
		t.Fatalf("retry = %d %s, want the same 500", retry.code, retry.raw)
	}
	db.exec(t, fmt.Sprintf(`GRANT DELETE ON repository_reindex_requests TO %s`, writer.name))
	resumed := rrPost(b.handler, rrRequest([]string{seed.scope}, seed.key))
	if resumed.code != http.StatusAccepted {
		t.Fatalf("resume = %d %s, want 202", resumed.code, resumed.raw)
	}
	if entry := rrEntry(t, resumed); entry["outcome"] != "retiring" || !resumed.duplicate() {
		t.Fatalf("resumed entry = %v duplicate=%v, want retiring duplicate", entry, resumed.duplicate())
	}
	rrRequireFencedRetiring(t, db, seed)
	if got := replayMetric(t, b.handler, "eshu_api_admin_mutation_lane_total", `operation="repository_retirements"`, `result="failed"`); got < 1 {
		t.Fatalf("lane failed counter = %v, want >= 1", got)
	}
	if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
		t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
	}
}
