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

var statusOperatorControlPlaneLiveInputs = []statusSnapshotLiveInput{
	{"control-plane plain", "/api/v0/status/operator-control-plane", "", http.StatusOK},
	{"control-plane envelope", "/api/v0/status/operator-control-plane", api.EnvelopeMIME, http.StatusOK},
	{"control-plane trailing slash", "/api/v0/status/operator-control-plane/", "", http.StatusNotFound},
	{"control-plane with query", "/api/v0/status/operator-control-plane?ignored=1", "", http.StatusOK},
}

// TestStatusOperatorControlPlaneLive is the #292 live proof:
// a role holding only the statusread manifest (this leaf adds
// no grant rows) must answer operator-control-plane through
// the real boot byte-identically (after the volatile scrub)
// to the owner-backed mux, over dead-letter work items in six
// domains. The handler writes flat JSON on any Accept; the
// matrix leg pins the envelope answer byte-identical to the
// flat one. Shared legs live in status_snapshot_live_test.go.
func TestStatusOperatorControlPlaneLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status operator-control-plane proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusOperatorControlPlaneLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stc", slices.Concat(manifest, probeRows))
	seedStatusControlPlaneLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/operator-control-plane"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusOperatorControlPlaneLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		plain := bootScannerIdentical(b.handler, "key", "/api/v0/status/operator-control-plane", "")
		if !strings.Contains(plain.Body.String(), `"domain":"st_dl_f"`) || !strings.Contains(plain.Body.String(), `"dead_letter":6`) {
			t.Errorf("seeded control plane lacks the sixth dead-letter domain or the count 6: %.600s", plain.Body.String())
		}
		envelope := bootScannerIdentical(b.handler, "key", "/api/v0/status/operator-control-plane", api.EnvelopeMIME)
		if scrubbedStatusBody(t, envelope.Body.String()) != scrubbedStatusBody(t, plain.Body.String()) {
			t.Errorf("envelope accept did not answer the flat body byte-identically")
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusOperatorControlPlaneLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT scope_id, generation_id, collector_kind, collector_instance_id, evidence_source, source_system, observation_count, last_observed_at, last_ingested_at FROM collector_evidence_summary`,
				`SELECT * FROM fact_work_items`,
				`SELECT collector_kind, failure_class, status FROM collector_generation_dead_letters`,
			},
			[]string{
				`SELECT materialized_at FROM collector_evidence_summary`,
				`SELECT stable_fact_key FROM fact_records`,
				`SELECT * FROM fact_records`,
				`INSERT INTO fact_work_items DEFAULT VALUES`,
				`DELETE FROM fact_work_items`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"collector_evidence_summary", "observation_count"},
			{"fact_work_items", "domain"},
			{"fact_work_items", "status"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "fact_work_items", "domain", "/api/v0/status/operator-control-plane")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusControlPlaneScaled(t, db, reader, reference) })
}
