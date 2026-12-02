// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/statusread"
)

var statusGovernanceLiveInputs = []statusSnapshotLiveInput{
	{"governance plain", "/api/v0/status/governance", "", http.StatusOK},
	{"governance envelope", "/api/v0/status/governance", api.EnvelopeMIME, http.StatusOK},
	{"governance trailing slash", "/api/v0/status/governance/", "", http.StatusNotFound},
	{"governance with query", "/api/v0/status/governance?ignored=1", "", http.StatusOK},
}

// statusGovernanceSetArm is the governance-set env arm: the
// mode/state posture surfaces in the payload, while the audit
// seed counts (99/88) must be overridden by the seeded DB
// summary (4/2) on both the dest lane and the owner reference.
var statusGovernanceSetArm = map[string]string{
	"ESHU_GOVERNANCE_MODE":                             "hosted_single_tenant",
	"ESHU_GOVERNANCE_STATE":                            "enforcing",
	"ESHU_GOVERNANCE_TENANT_MODE":                      "single_tenant",
	"ESHU_GOVERNANCE_WORKSPACE_MODE":                   "single_workspace",
	"ESHU_GOVERNANCE_AUDIT_EVENT_COUNT":                "99",
	"ESHU_GOVERNANCE_AUDIT_DENIED_DECISION_COUNT":      "88",
	"ESHU_GOVERNANCE_AUDIT_UNAVAILABLE_DECISION_COUNT": "77",
}

// TestStatusGovernanceLive is the #286 live proof: a role
// holding only the extended statusread manifest (PR4 adds
// governance_audit_events for the audit summary leg) must
// answer governance through the real boot byte-identically
// (after the volatile scrub) to the owner-backed mux, over
// seeded audit events whose decisions carry the payload
// counts, in both governance env arms — unset, and set
// (mode/state change the answer; the DB summary overrides the
// env seed counts). Shared legs live in
// status_snapshot_live_test.go.
func TestStatusGovernanceLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status governance proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusGovernanceLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stg", slices.Concat(manifest, probeRows))
	seedStatusGovernanceLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/governance"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusGovernanceLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		gov := bootScannerIdentical(b.handler, "key", "/api/v0/status/governance", "")
		for _, want := range []string{`"event_count":4`, `"denied_decision_count":2`, `"unavailable_decision_count":1`, `"event_type_count":2`, `"state":"observed"`} {
			if !strings.Contains(gov.Body.String(), want) {
				t.Errorf("seeded governance lacks %s: %.600s", want, gov.Body.String())
			}
		}
	})
	t.Run("governance env set", func(t *testing.T) {
		ref := supplyReferenceMux(t, ownerDB, statusGovernanceSetArm)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusGovernanceLiveInputs, statusGovernanceSetArm)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), statusGovernanceSetArm))
		gov := bootScannerIdentical(b.handler, "key", "/api/v0/status/governance", "")
		for _, want := range []string{`"mode":"hosted_single_tenant"`, `"state":"enforcing"`, `"event_count":4`, `"denied_decision_count":2`} {
			if !strings.Contains(gov.Body.String(), want) {
				t.Errorf("governance-set arm lacks %s: %.600s", want, gov.Body.String())
			}
		}
		if strings.Contains(gov.Body.String(), `"event_count":99`) {
			t.Errorf("env seed count overrode the DB summary: %.400s", gov.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusGovernanceLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT event_type, actor_class, scope_class, decision, reason_code, occurred_at FROM governance_audit_events`,
				`SELECT collector_kind, scope_id FROM ingestion_scopes`,
				`SELECT observation_count, evidence_source FROM collector_evidence_summary`,
			},
			[]string{
				`SELECT actor_id_hash FROM governance_audit_events`,
				`SELECT scope_id_hash FROM governance_audit_events`,
				`SELECT correlation_id FROM governance_audit_events`,
				`SELECT * FROM governance_audit_events`,
				`INSERT INTO governance_audit_events DEFAULT VALUES`,
				`DELETE FROM governance_audit_events`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"governance_audit_events", "decision"},
			{"governance_audit_events", "occurred_at"},
			{"collector_evidence_summary", "observation_count"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "governance_audit_events", "decision", "/api/v0/status/governance")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
}
